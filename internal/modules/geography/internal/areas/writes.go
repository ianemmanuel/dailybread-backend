package areas

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// ---- request bodies -----------------------------------------------------------

// boundaryField distinguishes an absent "boundaries" from an explicit null.
type boundaryField struct {
	set bool
	raw json.RawMessage // nil when null
}

func (b *boundaryField) UnmarshalJSON(p []byte) error {
	b.set = true
	if string(p) != "null" {
		b.raw = append(json.RawMessage(nil), p...)
	}
	return nil
}

type createBody struct {
	CountryID  string        `json:"countryId"`
	Name       string        `json:"name"`
	PublicName string        `json:"publicName"`
	Slug       string        `json:"slug"`
	Timezone   string        `json:"timezone"`
	Boundaries boundaryField `json:"boundaries"`
	Reason     string        `json:"reason"`
}

type updateBody struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	Name              *string     `json:"name"`
	PublicName        *string     `json:"publicName"`
	Slug              *string     `json:"slug"`
	Timezone          *string     `json:"timezone"`
	Reason            string      `json:"reason"`
}

type boundaryBody struct {
	ExpectedUpdatedAt *httpx.Time   `json:"expectedUpdatedAt"`
	Boundaries        boundaryField `json:"boundaries"`
	Reason            string        `json:"reason"`
}

type policyBody struct {
	ExpectedUpdatedAt               *httpx.Time `json:"expectedUpdatedAt"`
	OutletRegistrationEnabled       *bool       `json:"outletRegistrationEnabled"`
	ExternalPlatformDeliveryEnabled *bool       `json:"externalPlatformDeliveryEnabled"`
	ExternalMerchantDeliveryEnabled *bool       `json:"externalMerchantDeliveryEnabled"`
	Reason                          string      `json:"reason"`
}

type transitionBody struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	Reason            string      `json:"reason"`
}

const (
	maxName   = 120
	maxSlug   = 64
	maxReason = 500
)

func checkText(field, v string, max int, fields *[]httpx.FieldError) string {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > max {
		*fields = append(*fields, httpx.FieldError{Field: field, Message: field + " is required (at most " + itoa(max) + " characters)"})
	}
	return v
}

func checkSlug(v string, fields *[]httpx.FieldError) string {
	v = strings.TrimSpace(v)
	if len(v) > maxSlug || !slugRE.MatchString(v) {
		*fields = append(*fields, httpx.FieldError{Field: "slug",
			Message: "slug must be lowercase letters, digits and single hyphens (at most 64 characters), e.g. nairobi-west"})
	}
	return v
}

func checkTimezone(v string, fields *[]httpx.FieldError) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "Local" || !strings.Contains(v, "/") && v != "UTC" {
		*fields = append(*fields, httpx.FieldError{Field: "timezone", Message: "timezone must be an IANA zone such as Africa/Nairobi"})
		return v
	}
	if _, err := time.LoadLocation(v); err != nil {
		*fields = append(*fields, httpx.FieldError{Field: "timezone", Message: "timezone must be an IANA zone such as Africa/Nairobi"})
	}
	return v
}

func checkReason(v string, required bool, fields *[]httpx.FieldError) string {
	return checkReasonField("reason", v, required, fields)
}

// checkReasonField is checkReason for a note that is not called "reason" in
// the body (the restriction modify's changeReason), so a refusal names the
// field the client actually sent.
func checkReasonField(field, v string, required bool, fields *[]httpx.FieldError) string {
	v = strings.TrimSpace(v)
	if (required && v == "") || utf8.RuneCountInString(v) > maxReason {
		msg := field + " is at most 500 characters"
		if required {
			msg = field + " is required (at most 500 characters)"
		}
		*fields = append(*fields, httpx.FieldError{Field: field, Message: msg})
	}
	return v
}

func expected(t *httpx.Time, fields *[]httpx.FieldError) store.Version {
	if t == nil {
		*fields = append(*fields, httpx.FieldError{Field: "expectedUpdatedAt",
			Message: "expectedUpdatedAt is required: the updatedAt you last read"})
		return store.Version{}
	}
	return pgtype.Timestamp{Time: time.Time(*t).UTC(), Valid: true}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// ---- the write transaction ----------------------------------------------------

// change is one write: mutate runs inside the transaction, after the
// boundary lock and overlap check when boundary is set.
type change struct {
	area       store.Area // as read (for create: CountryID only)
	action     string     // revision action; the audit action is "marketplace_area."+action
	event      bool       // enqueue TopicAreaChanged (§9 lists the action)
	reason     string
	boundary   []byte                                            // checked GeoJSON to lock, validate and overlap-check; nil = none
	lock       bool                                              // take the global boundary lock even without a boundary (retire, delete: they read zones)
	check      func(ctx context.Context, tx *store.AreaTx) error // after the lock, before the write (rules about the area's zones)
	changes    any                                               // AuditLog.changes
	mutate     func(ctx context.Context, tx *store.AreaTx) (id string, err error)
	snapshotOf func() []byte // read after mutate; a delete has no row left, so it captures one before
	// outside detects the outlets the change leaves outside every authorized
	// area (decision 7): its candidates are the area country's outlet points,
	// read before the transaction; nil = no detection.
	outside *leftOutside
}

// commit runs c in one transaction and delivers its event after the commit.
func (h *Handlers) commit(ctx context.Context, v viewer, c change) (string, error) {
	now := h.now()
	var id, msgID, outsideMsgID string
	err := h.Store.Write(ctx, func(tx *store.AreaTx) error {
		if c.boundary != nil || c.lock {
			if err := tx.LockBoundaries(ctx); err != nil {
				return err
			}
		}
		if c.boundary != nil {
			valid, why, err := tx.CheckGeometry(ctx, c.boundary)
			if err != nil {
				return err
			}
			if !valid {
				return invalidGeometry(why)
			}
			overlaps, err := tx.Overlaps(ctx, c.boundary, c.area.ID)
			if err != nil {
				return err
			}
			if len(overlaps) > 0 {
				return overlapError(v, overlaps)
			}
			if h.afterOverlapCheck != nil {
				h.afterOverlapCheck()
			}
		}
		if c.check != nil {
			if err := c.check(ctx, tx); err != nil {
				return err
			}
		}
		if c.outside != nil {
			if err := c.outside.before(ctx, tx, c.area.ID); err != nil {
				return err
			}
		}
		var err error
		id, err = c.mutate(ctx, tx)
		if err != nil {
			return err
		}
		var leftOut []string
		if c.outside != nil {
			if leftOut, err = c.outside.after(ctx, tx); err != nil {
				return err
			}
		}
		var snap []byte
		if c.snapshotOf != nil {
			snap = c.snapshotOf()
		} else if snap, err = tx.Snapshot(ctx, id); err != nil {
			return err
		}
		revID, err := tx.Revise(ctx, store.RevisionEntry{EntityType: EntityType, EntityID: id, Action: c.action,
			Reason: c.reason, ActorID: v.id, Snapshot: snap}, now)
		if err != nil {
			return err
		}
		changes, err := json.Marshal(c.changes)
		if err != nil {
			return err
		}
		meta, err := json.Marshal(map[string]any{"revisionId": revID, "reason": optStr(c.reason)})
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, v.id, "marketplace_area."+c.action, id, changes, meta, now); err != nil {
			return err
		}
		if !c.event {
			return nil
		}
		msgID, err = outbox.Enqueue(ctx, tx.Tx, outbox.Message{Topic: TopicAreaChanged, Key: id,
			Payload: AreaChanged{AreaID: id, CountryID: c.area.CountryID, Action: c.action, ActorAdminID: v.id, RevisionID: revID}})
		if err != nil || len(leftOut) == 0 {
			return err
		}
		outsideMsgID, err = outbox.Enqueue(ctx, tx.Tx, outbox.Message{Topic: TopicOutletsLeftOutside, Key: id,
			Payload: OutletsLeftOutside{AreaID: id, CountryID: c.area.CountryID, Action: c.action, ActorAdminID: v.id,
				RevisionID: revID, OutletIDs: leftOut}})
		return err
	})
	switch {
	case errors.Is(err, store.ErrStale):
		return "", errStale
	case errors.Is(err, store.ErrAreaNameTaken):
		return "", errNameTaken
	case errors.Is(err, store.ErrAreaSlugTaken):
		return "", errSlugTaken
	case errors.Is(err, store.ErrBadGeometry):
		return "", invalidGeometry("PostGIS could not read it")
	case err != nil:
		return "", err
	}
	for topic, mid := range map[string]string{TopicAreaChanged: msgID, TopicOutletsLeftOutside: outsideMsgID} {
		if mid == "" || h.Outbox == nil {
			continue
		}
		// A failed delivery stays pending for the worker; the write stands.
		if _, derr := h.Outbox.Dispatch(context.WithoutCancel(ctx), mid); derr != nil {
			logger.FromContext(ctx).Warn(topic+" not delivered yet; the outbox will retry",
				"outboxId", mid, "err", derr.Error())
		}
	}
	return id, nil
}

// overlapError refuses the boundary. It names an overlapping area only when
// the viewer's scope covers it (ADR-0003 §2.4: a refusal never names an area
// outside the caller's scope).
func overlapError(v viewer, overlaps []store.Overlap) error {
	msg := "This boundary overlaps another marketplace area. Areas may share an edge but never overlap"
	for _, o := range overlaps {
		if v.covers(o.CountryID) {
			msg = "This boundary overlaps the marketplace area “" + o.Name + "”. Areas may share an edge but never overlap"
			break
		}
	}
	return httpx.NewError(http.StatusConflict, "AREA_OVERLAP", msg)
}

// checkedBoundary shape-checks a set, non-null boundary.
func checkedBoundary(b boundaryField) ([]byte, error) {
	if b.raw == nil {
		return nil, nil
	}
	out, why := checkShape(b.raw)
	if why != "" {
		return nil, invalidGeometry(why)
	}
	return out, nil
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, v viewer, id string, status int, msg string) error {
	a, err := h.load(r.Context(), v, id)
	if err != nil {
		return err
	}
	return httpx.Success(w, status, msg, present(a, &v))
}

// ---- the routes -------------------------------------------------------------

// Create serves POST …/marketplace-areas: a draft, with or without a boundary.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	var b createBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	if b.CountryID == "" {
		fields = append(fields, httpx.FieldError{Field: "countryId", Message: "countryId is required"})
	}
	n := store.NewArea{CountryID: b.CountryID, CreatedByID: v.id,
		Name:       checkText("name", b.Name, maxName, &fields),
		PublicName: checkText("publicName", b.PublicName, maxName, &fields),
		Slug:       checkSlug(b.Slug, &fields),
		Timezone:   checkTimezone(b.Timezone, &fields)}
	reason := checkReason(b.Reason, false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if !v.covers(b.CountryID) {
		return errCountryNotFound
	}
	if _, err := h.Store.Country(ctx, b.CountryID); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return errCountryNotFound
		}
		return err
	}
	boundary, err := checkedBoundary(b.Boundaries)
	if err != nil {
		return err
	}
	n.Boundaries = boundary
	id, err := h.commit(ctx, v, change{area: store.Area{CountryID: b.CountryID}, action: "created", reason: reason,
		boundary: boundary,
		changes: map[string]any{"after": map[string]any{"name": n.Name, "publicName": n.PublicName, "slug": n.Slug,
			"timezone": n.Timezone, "hasBoundary": boundary != nil}},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) { return tx.Insert(ctx, n, h.now()) }})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, id, http.StatusCreated, "Marketplace area created")
}

// Update serves PATCH …/marketplace-areas/{id}: names, slug and timezone.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b updateBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	d := store.AreaDetails{Name: a.Name, PublicName: a.PublicName, Slug: a.Slug, Timezone: a.Timezone}
	if b.Name != nil {
		d.Name = checkText("name", *b.Name, maxName, &fields)
	}
	if b.PublicName != nil {
		d.PublicName = checkText("publicName", *b.PublicName, maxName, &fields)
	}
	if b.Slug != nil {
		d.Slug = checkSlug(*b.Slug, &fields)
	}
	if b.Timezone != nil {
		d.Timezone = checkTimezone(*b.Timezone, &fields)
	}
	reason := checkReason(b.Reason, false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if StateOf(a) == StateRetired {
		return errRetired
	}
	before := store.AreaDetails{Name: a.Name, PublicName: a.PublicName, Slug: a.Slug, Timezone: a.Timezone}
	if _, err := h.commit(ctx, v, change{area: a, action: "updated", reason: reason,
		changes: map[string]any{"before": before, "after": d},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			return a.ID, tx.UpdateDetails(ctx, a.ID, exp, h.now(), d)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, a.ID, http.StatusOK, "Marketplace area updated")
}

// Boundary serves PUT …/marketplace-areas/{id}/boundary: replaces the
// boundary, or clears a draft's with null. An authorized area's boundary may
// change (audited) but not disappear.
func (h *Handlers) Boundary(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b boundaryBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	if !b.Boundaries.set {
		fields = append(fields, httpx.FieldError{Field: "boundaries", Message: "boundaries is required (GeoJSON, or null to clear a draft's)"})
	}
	reason := checkReason(b.Reason, false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	switch StateOf(a) {
	case StateRetired:
		return errRetired
	case StateAuthorized:
		if b.Boundaries.raw == nil {
			return errBoundaryRequired
		}
	}
	boundary, err := checkedBoundary(b.Boundaries)
	if err != nil {
		return err
	}
	cands, err := h.candidates(ctx, a)
	if err != nil {
		return err
	}
	if _, err := h.commit(ctx, v, change{area: a, action: "boundary_changed", event: true, reason: reason, boundary: boundary,
		check: zonesStayInside(a.ID, boundary), outside: &leftOutside{candidates: cands},
		changes: map[string]any{"before": map[string]any{"hasBoundary": len(a.Boundaries) > 0},
			"after": map[string]any{"hasBoundary": boundary != nil}},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			return a.ID, tx.SetBoundary(ctx, a.ID, exp, h.now(), boundary)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, a.ID, http.StatusOK, "Boundary saved")
}

// Policy serves PATCH …/marketplace-areas/{id}/policy: outlet registration
// and the two external delivery switches (absent = unchanged).
func (h *Handlers) Policy(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b policyBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := checkReason(b.Reason, false, &fields)
	if b.OutletRegistrationEnabled == nil && b.ExternalPlatformDeliveryEnabled == nil && b.ExternalMerchantDeliveryEnabled == nil {
		fields = append(fields, httpx.FieldError{Message: "send at least one of outletRegistrationEnabled, externalPlatformDeliveryEnabled, externalMerchantDeliveryEnabled"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if StateOf(a) == StateRetired {
		return errRetired
	}
	before := store.AreaPolicy{OutletRegistration: a.OutletRegistrationEnabled,
		ExternalPlatformDelivery: a.ExternalPlatformDeliveryEnabled, ExternalMerchantDelivery: a.ExternalMerchantDeliveryEnabled}
	p := before
	if b.OutletRegistrationEnabled != nil {
		p.OutletRegistration = *b.OutletRegistrationEnabled
	}
	if b.ExternalPlatformDeliveryEnabled != nil {
		p.ExternalPlatformDelivery = *b.ExternalPlatformDeliveryEnabled
	}
	if b.ExternalMerchantDeliveryEnabled != nil {
		p.ExternalMerchantDelivery = *b.ExternalMerchantDeliveryEnabled
	}
	asMap := func(p store.AreaPolicy) map[string]bool {
		return map[string]bool{"outletRegistrationEnabled": p.OutletRegistration,
			"externalPlatformDeliveryEnabled": p.ExternalPlatformDelivery, "externalMerchantDeliveryEnabled": p.ExternalMerchantDelivery}
	}
	if _, err := h.commit(ctx, v, change{area: a, action: "policy_changed", event: true, reason: reason,
		changes: map[string]any{"before": asMap(before), "after": asMap(p)},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			return a.ID, tx.SetPolicy(ctx, a.ID, exp, h.now(), p)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, a.ID, http.StatusOK, "Policy saved")
}

// Authorize serves POST …/marketplace-areas/{id}/authorize (DRAFT → AUTHORIZED, needs a boundary).
func (h *Handlers) Authorize(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b transitionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := checkReason(b.Reason, false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	switch StateOf(a) {
	case StateRetired:
		return errRetired
	case StateAuthorized:
		return errNotDraft
	}
	if len(a.Boundaries) == 0 {
		return errBoundaryRequired
	}
	if _, err := h.commit(ctx, v, change{area: a, action: "authorized", event: true, reason: reason,
		changes: map[string]any{"before": map[string]any{"state": StateDraft}, "after": map[string]any{"state": StateAuthorized}},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			return a.ID, tx.Authorize(ctx, a.ID, exp, h.now(), v.id)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, a.ID, http.StatusOK, "Marketplace area authorized")
}

// Retire serves POST …/marketplace-areas/{id}/retire (AUTHORIZED → RETIRED,
// terminal; a reason is required; refused while a zone is active, §4.1).
func (h *Handlers) Retire(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b transitionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := checkReason(b.Reason, true, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	switch StateOf(a) {
	case StateRetired:
		return errRetired
	case StateDraft:
		return errNotAuthorized
	}
	cands, err := h.candidates(ctx, a)
	if err != nil {
		return err
	}
	if _, err := h.commit(ctx, v, change{area: a, action: "retired", event: true, reason: reason, lock: true,
		outside: &leftOutside{candidates: cands},
		check: func(ctx context.Context, tx *store.AreaTx) error {
			n, err := tx.ZoneCounts(ctx, a.ID)
			if err != nil {
				return err
			}
			if n.Active > 0 {
				return errAreaHasActiveZones
			}
			return nil
		},
		changes: map[string]any{"before": map[string]any{"state": StateAuthorized}, "after": map[string]any{"state": StateRetired}},
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			return a.ID, tx.Retire(ctx, a.ID, exp, h.now(), v.id)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, a.ID, http.StatusOK, "Marketplace area retired")
}

// Delete serves DELETE …/marketplace-areas/{id}?expectedUpdatedAt=: a draft
// with no zone, ever (a zone keeps its area: FK RESTRICT). Its history stays.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	a, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var fields []httpx.FieldError
	var exp store.Version
	if raw := r.URL.Query().Get("expectedUpdatedAt"); raw == "" {
		expected(nil, &fields)
	} else if t, perr := time.Parse(time.RFC3339Nano, raw); perr != nil {
		fields = append(fields, httpx.FieldError{Field: "expectedUpdatedAt", Message: "expectedUpdatedAt must be an ISO 8601 time"})
	} else {
		exp = pgtype.Timestamp{Time: t.UTC(), Valid: true}
	}
	reason := checkReason(r.URL.Query().Get("reason"), false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if StateOf(a) != StateDraft {
		return errNotDraft
	}
	var snap []byte
	if _, err := h.commit(ctx, v, change{area: a, action: "deleted", reason: reason, lock: true,
		check: func(ctx context.Context, tx *store.AreaTx) error {
			n, err := tx.ZoneCounts(ctx, a.ID)
			if err != nil {
				return err
			}
			if n.Every > 0 {
				return errAreaHasZones
			}
			if rs, err := tx.RestrictionsOfArea(ctx, a.ID); err != nil {
				return err
			} else if rs > 0 {
				return errAreaHasRestrictions
			}
			return nil
		},
		changes:    map[string]any{"before": map[string]any{"name": a.Name, "slug": a.Slug, "state": StateDraft}},
		snapshotOf: func() []byte { return snap },
		mutate: func(ctx context.Context, tx *store.AreaTx) (string, error) {
			s, err := tx.Snapshot(ctx, a.ID)
			if err != nil {
				return "", err
			}
			snap = s
			return a.ID, tx.DeleteDraft(ctx, a.ID, exp)
		}}); err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Draft marketplace area deleted", struct {
		ID string `json:"id"`
	}{a.ID})
}

// zonesStayInside is the area boundary rule of slice 6 (closes G-8): a
// boundary change is refused when a non-retired zone would fall outside the
// new boundary, or when the boundary is cleared under zones that have one.
func zonesStayInside(areaID string, boundary []byte) func(context.Context, *store.AreaTx) error {
	return func(ctx context.Context, tx *store.AreaTx) error {
		if boundary == nil {
			n, err := tx.ZoneCounts(ctx, areaID)
			if err != nil {
				return err
			}
			if n.WithBoundary > 0 {
				return errZonesNeedBoundary
			}
			return nil
		}
		outside, err := tx.ZonesOutside(ctx, areaID, boundary)
		if err != nil {
			return err
		}
		if len(outside) > 0 {
			return zonesOutsideError(outside)
		}
		return nil
	}
}
