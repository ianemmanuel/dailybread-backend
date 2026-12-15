package areas

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// nullableTime distinguishes an absent field from an explicit null.
type nullableTime struct {
	set bool
	t   *time.Time
}

func (n *nullableTime) UnmarshalJSON(p []byte) error {
	n.set = true
	if string(p) == "null" {
		return nil
	}
	var t httpx.Time
	if err := json.Unmarshal(p, &t); err != nil {
		return err
	}
	v := time.Time(t).UTC()
	n.t = &v
	return nil
}

// effectsBody is a partial set of effects: absent = unchanged (modify), false (create).
type effectsBody struct {
	BlocksRegistration     *bool `json:"blocksRegistration"`
	BlocksOrdering         *bool `json:"blocksOrdering"`
	BlocksPlatformDelivery *bool `json:"blocksPlatformDelivery"`
	BlocksMerchantDelivery *bool `json:"blocksMerchantDelivery"`
	BlocksPickup           *bool `json:"blocksPickup"`
}

func (b effectsBody) over(e Effects) Effects {
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&e.BlocksRegistration, b.BlocksRegistration)
	set(&e.BlocksOrdering, b.BlocksOrdering)
	set(&e.BlocksPlatformDelivery, b.BlocksPlatformDelivery)
	set(&e.BlocksMerchantDelivery, b.BlocksMerchantDelivery)
	set(&e.BlocksPickup, b.BlocksPickup)
	return e
}

type createRestrictionBody struct {
	CountryID         string        `json:"countryId"`
	Boundaries        boundaryField `json:"boundaries"`
	MarketplaceAreaID string        `json:"marketplaceAreaId"`
	OperationalZoneID string        `json:"operationalZoneId"`
	Category          string        `json:"category"`
	Reason            string        `json:"reason"`
	Effects           effectsBody   `json:"effects"`
	StartsAt          nullableTime  `json:"startsAt"`
	EndsAt            nullableTime  `json:"endsAt"`
}

type modifyRestrictionBody struct {
	ExpectedUpdatedAt *httpx.Time   `json:"expectedUpdatedAt"`
	Boundaries        boundaryField `json:"boundaries"`
	Category          *string       `json:"category"`
	Reason            *string       `json:"reason"`
	Effects           effectsBody   `json:"effects"`
	StartsAt          nullableTime  `json:"startsAt"`
	EndsAt            nullableTime  `json:"endsAt"`
	// ChangeReason is the note on the revision (required while active); the
	// restriction's own "reason" is the field above.
	ChangeReason string `json:"changeReason"`
}

func effectsMap(e Effects) map[string]bool {
	return map[string]bool{"blocksRegistration": e.BlocksRegistration, "blocksOrdering": e.BlocksOrdering,
		"blocksPlatformDelivery": e.BlocksPlatformDelivery, "blocksMerchantDelivery": e.BlocksMerchantDelivery, "blocksPickup": e.BlocksPickup}
}

func checkCategory(v string, fields *[]httpx.FieldError) string {
	v = strings.ToUpper(strings.TrimSpace(v))
	if !slices.Contains(RestrictionCategories, v) {
		*fields = append(*fields, httpx.FieldError{Field: "category", Message: "category must be one of " + strings.Join(RestrictionCategories, ", ")})
	}
	return v
}

// rchange is one restriction write. check and mutate run inside the
// transaction; check also gets the request's clock reading.
type rchange struct {
	countryID string
	action    string // revision action; the audit action is "restriction."+action
	reason    string // the revision's note
	changes   any
	boundary  []byte // an own boundary to validate in PostGIS; nil = none
	check     func(ctx context.Context, tx *store.RestrictionTx, now time.Time) error
	mutate    func(ctx context.Context, tx *store.RestrictionTx, now time.Time) (string, error)
}

// commit runs c in one transaction and delivers its event after the commit.
// A restriction touches no other row, so no boundary lock is needed: a
// modify and a lift serialise on the restriction's own row, and a create
// share-locks its target so a retirement cannot slip in before the insert.
func (h *RestrictionHandlers) commit(ctx context.Context, v viewer, c rchange) (string, error) {
	now := h.now()
	var id, msgID string
	err := h.Store.Write(ctx, func(tx *store.RestrictionTx) error {
		if c.check != nil {
			if err := c.check(ctx, tx, now); err != nil {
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
		}
		if h.afterCheck != nil {
			h.afterCheck()
		}
		var err error
		if id, err = c.mutate(ctx, tx, now); err != nil {
			return err
		}
		snap, err := tx.Snapshot(ctx, id)
		if err != nil {
			return err
		}
		revID, err := tx.Revise(ctx, store.RevisionEntry{EntityType: RestrictionEntityType, EntityID: id, Action: c.action,
			Reason: c.reason, ActorID: v.id, Snapshot: snap}, now)
		if err != nil {
			return err
		}
		changes, err := json.Marshal(c.changes)
		if err != nil {
			return err
		}
		meta, err := json.Marshal(map[string]any{"revisionId": revID, "reason": optStr(c.reason), "countryId": c.countryID})
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, v.id, "restriction."+c.action, id, changes, meta, now); err != nil {
			return err
		}
		msgID, err = outbox.Enqueue(ctx, tx.Tx, outbox.Message{Topic: TopicRestrictionChanged, Key: id,
			Payload: RestrictionChanged{RestrictionID: id, CountryID: c.countryID, Action: c.action, ActorAdminID: v.id, RevisionID: revID}})
		return err
	})
	switch {
	case errors.Is(err, store.ErrStale):
		return "", errRestrictionStale
	case errors.Is(err, store.ErrBadGeometry):
		return "", invalidGeometry("PostGIS could not read it")
	case err != nil:
		return "", err
	}
	if msgID != "" && h.Outbox != nil {
		// A failed delivery stays pending for the worker; the write stands.
		if _, derr := h.Outbox.Dispatch(context.WithoutCancel(ctx), msgID); derr != nil {
			logger.FromContext(ctx).Warn(TopicRestrictionChanged+" not delivered yet; the outbox will retry",
				"outboxId", msgID, "err", derr.Error())
		}
	}
	return id, nil
}

func (h *RestrictionHandlers) respond(w http.ResponseWriter, r *http.Request, v viewer, id string, status int, msg string) error {
	row, err := h.load(r.Context(), v, id)
	if err != nil {
		return err
	}
	return httpx.Success(w, status, msg, presentRestriction(row, h.now(), &v))
}

// CreateRestriction serves POST …/restrictions. Exactly one target: its own
// boundary (with countryId), a marketplace area or an operational zone (the
// country is the target's). Omitting startsAt means immediately.
func (h *RestrictionHandlers) CreateRestriction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	var b createRestrictionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	now := h.now()
	var fields []httpx.FieldError
	targets := 0
	if b.Boundaries.set && b.Boundaries.raw != nil {
		targets++
	}
	if b.MarketplaceAreaID != "" {
		targets++
	}
	if b.OperationalZoneID != "" {
		targets++
	}
	if targets != 1 {
		fields = append(fields, httpx.FieldError{Field: "boundaries",
			Message: "send exactly one target: boundaries (with countryId), marketplaceAreaId or operationalZoneId"})
	}
	if b.Boundaries.raw != nil && b.CountryID == "" {
		fields = append(fields, httpx.FieldError{Field: "countryId", Message: "countryId is required for a restriction with its own boundary"})
	}
	cols := store.RestrictionColumns{CreatedByID: v.id, AreaID: b.MarketplaceAreaID, ZoneID: b.OperationalZoneID,
		Category: checkCategory(b.Category, &fields), Reason: checkText("reason", b.Reason, maxReason, &fields)}
	e := b.Effects.over(Effects{})
	if !e.any() {
		fields = append(fields, httpx.FieldError{Field: "effects", Message: "block at least one of registration, ordering, platform delivery, merchant delivery or pickup"})
	}
	cols.BlocksRegistration, cols.BlocksOrdering, cols.BlocksPlatformDelivery = e.BlocksRegistration, e.BlocksOrdering, e.BlocksPlatformDelivery
	cols.BlocksMerchantDelivery, cols.BlocksPickup = e.BlocksMerchantDelivery, e.BlocksPickup
	cols.StartsAt = now
	if b.StartsAt.t != nil {
		if b.StartsAt.t.Before(now.Add(-startsAtSlack)) {
			fields = append(fields, httpx.FieldError{Field: "startsAt", Message: "startsAt cannot be in the past; omit it to start now"})
		}
		cols.StartsAt = b.StartsAt.t.Truncate(time.Millisecond)
	}
	cols.EndsAt = b.EndsAt.t
	if cols.EndsAt != nil {
		t := cols.EndsAt.Truncate(time.Millisecond)
		cols.EndsAt = &t
		if !t.After(cols.StartsAt) {
			fields = append(fields, httpx.FieldError{Field: "endsAt", Message: "endsAt must be after startsAt"})
		} else if !t.After(now) {
			fields = append(fields, httpx.FieldError{Field: "endsAt", Message: "endsAt is already in the past"})
		}
	}
	boundary, berr := checkedBoundary(b.Boundaries)
	if berr != nil {
		return berr
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	cols.Boundaries = boundary

	// The country, and scope: an out-of-scope or missing target is a 404 that
	// does not say which.
	var country string
	switch {
	case b.MarketplaceAreaID != "":
		c, err := h.Store.Area(ctx, b.MarketplaceAreaID)
		if errors.Is(err, database.ErrNotFound) || (err == nil && !v.covers(c)) {
			return errAreaNotFound
		}
		if err != nil {
			return err
		}
		country = c
	case b.OperationalZoneID != "":
		c, err := h.Store.Zone(ctx, b.OperationalZoneID)
		if errors.Is(err, database.ErrNotFound) || (err == nil && !v.covers(c)) {
			return errZoneNotFoundForRestriction
		}
		if err != nil {
			return err
		}
		country = c
	default:
		if _, err := h.Store.Country(ctx, b.CountryID); errors.Is(err, database.ErrNotFound) || (err == nil && !v.covers(b.CountryID)) {
			return errCountryNotFound
		} else if err != nil {
			return err
		}
		country = b.CountryID
	}
	if b.CountryID != "" && b.CountryID != country {
		return httpx.Validation(httpx.FieldError{Field: "countryId", Message: "countryId must be the country of the marketplace area or operational zone"})
	}
	cols.CountryID = country
	target := map[string]any{"countryId": country}
	switch {
	case cols.AreaID != "":
		target["marketplaceAreaId"] = cols.AreaID
	case cols.ZoneID != "":
		target["operationalZoneId"] = cols.ZoneID
	default:
		target["boundaries"] = true
	}
	id, err := h.commit(ctx, v, rchange{countryID: country, action: "created", boundary: boundary,
		changes: map[string]any{"after": map[string]any{"target": target, "category": cols.Category, "effects": effectsMap(e),
			"startsAt": cols.StartsAt, "endsAt": cols.EndsAt}},
		check: func(ctx context.Context, tx *store.RestrictionTx, _ time.Time) error {
			var t store.RestrictionTarget
			var err error
			switch {
			case cols.AreaID != "":
				t, err = tx.ShareLockArea(ctx, cols.AreaID)
				if errors.Is(err, database.ErrNotFound) {
					return errAreaNotFound
				}
			case cols.ZoneID != "":
				t, err = tx.ShareLockZone(ctx, cols.ZoneID)
				if errors.Is(err, database.ErrNotFound) {
					return errZoneNotFoundForRestriction
				}
			default:
				return nil
			}
			if err != nil {
				return err
			}
			if t.Retired {
				return errTargetRetired
			}
			if t.CountryID != country {
				return errRestrictionStale
			}
			return nil
		},
		mutate: func(ctx context.Context, tx *store.RestrictionTx, now time.Time) (string, error) {
			return tx.Insert(ctx, cols, now)
		}})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, id, http.StatusCreated, "Restriction created")
}

// lockedState locks the restriction, refuses a stale read, and returns the
// state at now: the one place modify and lift decide what they may touch.
func lockedState(ctx context.Context, tx *store.RestrictionTx, id string, exp store.Version, now time.Time) (string, error) {
	l, err := tx.Lock(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return "", errRestrictionNotFound
	}
	if err != nil {
		return "", err
	}
	if !l.UpdatedAt.Valid || !exp.Valid || !l.UpdatedAt.Time.Equal(exp.Time) {
		return "", errRestrictionStale
	}
	switch s := RestrictionStateAt(l.LiftedAt, l.StartsAt, l.EndsAt, now); s {
	case RestrictionLifted:
		return s, errRestrictionLifted
	case RestrictionExpired:
		return s, errRestrictionExpired
	default:
		return s, nil
	}
}

// ModifyRestriction serves PATCH …/restrictions/{id}: category, reason,
// effects, end, and (own-boundary restrictions) the boundary, while the
// restriction is scheduled or active; its start only while scheduled. Absent
// = unchanged; endsAt null = until lifted. Expired and lifted rows are
// immutable (§4.3). The target never changes: lift and create another.
func (h *RestrictionHandlers) ModifyRestriction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	cur, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b modifyRestrictionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	now := h.now()
	state := restrictionState(cur, now)
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	note := checkReasonField("changeReason", b.ChangeReason, state == RestrictionActive, &fields)
	next := store.RestrictionColumns{CountryID: cur.CountryID, Boundaries: cur.OwnBoundaries, AreaID: cur.AreaID, ZoneID: cur.ZoneID,
		Category: cur.Category, Reason: cur.Reason, StartsAt: cur.StartsAt, EndsAt: cur.EndsAt}
	if b.Category != nil {
		next.Category = checkCategory(*b.Category, &fields)
	}
	if b.Reason != nil {
		next.Reason = checkText("reason", *b.Reason, maxReason, &fields)
	}
	was := Effects{cur.BlocksRegistration, cur.BlocksOrdering, cur.BlocksPlatformDelivery, cur.BlocksMerchantDelivery, cur.BlocksPickup}
	e := b.Effects.over(was)
	if !e.any() {
		fields = append(fields, httpx.FieldError{Field: "effects", Message: "a restriction must block at least one of registration, ordering, platform delivery, merchant delivery or pickup"})
	}
	next.BlocksRegistration, next.BlocksOrdering, next.BlocksPlatformDelivery = e.BlocksRegistration, e.BlocksOrdering, e.BlocksPlatformDelivery
	next.BlocksMerchantDelivery, next.BlocksPickup = e.BlocksMerchantDelivery, e.BlocksPickup
	startChanged := false
	if b.StartsAt.set {
		if b.StartsAt.t == nil {
			fields = append(fields, httpx.FieldError{Field: "startsAt", Message: "startsAt cannot be removed"})
		} else if t := b.StartsAt.t.Truncate(time.Millisecond); !t.Equal(cur.StartsAt) {
			startChanged = true
			next.StartsAt = t
			if t.Before(now.Add(-startsAtSlack)) {
				fields = append(fields, httpx.FieldError{Field: "startsAt", Message: "startsAt cannot be in the past"})
			}
		}
	}
	if b.EndsAt.set {
		next.EndsAt = nil
		if b.EndsAt.t != nil {
			t := b.EndsAt.t.Truncate(time.Millisecond)
			next.EndsAt = &t
		}
	}
	if next.EndsAt != nil {
		switch {
		case !next.EndsAt.After(next.StartsAt):
			fields = append(fields, httpx.FieldError{Field: "endsAt", Message: "endsAt must be after startsAt"})
		case b.EndsAt.set && !next.EndsAt.After(now):
			// Only a new end is judged against the clock: an unchanged one that
			// has just passed is the state check's (409 expired), not a field error.
			fields = append(fields, httpx.FieldError{Field: "endsAt", Message: "endsAt is already in the past; lift the restriction instead"})
		}
	}
	boundary, berr := checkedBoundary(b.Boundaries)
	switch {
	case b.Boundaries.set && cur.OwnBoundaries == nil:
		fields = append(fields, httpx.FieldError{Field: "boundaries", Message: "only a restriction with its own boundary has one to change; a marketplace area or operational zone is restricted as it is drawn"})
	case b.Boundaries.set && b.Boundaries.raw == nil:
		fields = append(fields, httpx.FieldError{Field: "boundaries", Message: "boundaries cannot be removed"})
	case berr != nil:
		return berr
	case boundary != nil:
		next.Boundaries = boundary
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	// Refusals by state, before a transaction: the in-transaction re-check
	// below decides again under the row lock.
	switch state {
	case RestrictionLifted:
		return errRestrictionLifted
	case RestrictionExpired:
		return errRestrictionExpired
	}
	if startChanged && state != RestrictionScheduled {
		return errRestrictionStarted
	}
	if !cur.UpdatedAt.Valid || !exp.Valid || !cur.UpdatedAt.Time.Equal(exp.Time) {
		return errRestrictionStale
	}
	changes := map[string]any{"before": map[string]any{"category": cur.Category, "reason": cur.Reason, "effects": effectsMap(was),
		"startsAt": cur.StartsAt, "endsAt": cur.EndsAt, "boundaryChanged": false},
		"after": map[string]any{"category": next.Category, "reason": next.Reason, "effects": effectsMap(e),
			"startsAt": next.StartsAt, "endsAt": next.EndsAt, "boundaryChanged": boundary != nil}}
	if _, err := h.commit(ctx, v, rchange{countryID: cur.CountryID, action: "modified", reason: note, changes: changes,
		boundary: boundary,
		check: func(ctx context.Context, tx *store.RestrictionTx, now time.Time) error {
			s, err := lockedState(ctx, tx, cur.ID, exp, now)
			if err != nil {
				return err
			}
			if startChanged && s != RestrictionScheduled {
				return errRestrictionStarted
			}
			return nil
		},
		mutate: func(ctx context.Context, tx *store.RestrictionTx, now time.Time) (string, error) {
			return cur.ID, tx.Update(ctx, cur.ID, exp, now, next)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, cur.ID, http.StatusOK, "Restriction updated")
}

// LiftRestriction serves POST …/restrictions/{id}/lift: ends a scheduled or
// active restriction now. A reason is required. A lift before startsAt is a
// cancellation. An expired or already lifted restriction cannot be lifted.
func (h *RestrictionHandlers) LiftRestriction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	cur, err := h.load(ctx, v, r.PathValue("id"))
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
	now := h.now()
	switch restrictionState(cur, now) {
	case RestrictionLifted:
		return errRestrictionLifted
	case RestrictionExpired:
		return errRestrictionExpired
	}
	if !cur.UpdatedAt.Valid || !exp.Valid || !cur.UpdatedAt.Time.Equal(exp.Time) {
		return errRestrictionStale
	}
	before := restrictionState(cur, now)
	if _, err := h.commit(ctx, v, rchange{countryID: cur.CountryID, action: "lifted", reason: reason,
		changes: map[string]any{"before": map[string]any{"state": before}, "after": map[string]any{"state": RestrictionLifted, "cancelled": before == RestrictionScheduled}},
		check: func(ctx context.Context, tx *store.RestrictionTx, now time.Time) error {
			_, err := lockedState(ctx, tx, cur.ID, exp, now)
			return err
		},
		mutate: func(ctx context.Context, tx *store.RestrictionTx, now time.Time) (string, error) {
			return cur.ID, tx.Lift(ctx, cur.ID, exp, now, v.id, reason)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, cur.ID, http.StatusOK, "Restriction lifted")
}
