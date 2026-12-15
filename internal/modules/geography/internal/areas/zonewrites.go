package areas

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

type createZoneBody struct {
	MarketplaceAreaID string        `json:"marketplaceAreaId"`
	Name              string        `json:"name"`
	PublicName        string        `json:"publicName"`
	Boundaries        boundaryField `json:"boundaries"`
	FromAreaBoundary  bool          `json:"fromAreaBoundary"`
	Reason            string        `json:"reason"`
}

type updateZoneBody struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	Name              *string     `json:"name"`
	PublicName        *string     `json:"publicName"`
	Reason            string      `json:"reason"`
}

type capabilitiesBody struct {
	ExpectedUpdatedAt       *httpx.Time `json:"expectedUpdatedAt"`
	OrderingEnabled         *bool       `json:"orderingEnabled"`
	PlatformDeliveryEnabled *bool       `json:"platformDeliveryEnabled"`
	MerchantDeliveryEnabled *bool       `json:"merchantDeliveryEnabled"`
	PickupEnabled           *bool       `json:"pickupEnabled"`
	MealPlansEnabled        *bool       `json:"mealPlansEnabled"`
	Reason                  string      `json:"reason"`
}

// zchange is one zone write: check and mutate run inside the transaction,
// after the global boundary lock and the geometry checks when boundary is set.
type zchange struct {
	zone     store.Zone // as read (for create: AreaID and CountryID only)
	action   string     // revision action; the audit action is "operational_zone."+action
	event    bool       // enqueue TopicZoneChanged (§9 lists the action)
	reason   string
	boundary []byte // checked GeoJSON to validate, cover-check and overlap-check; nil = none
	// resolve, when set, supplies the effective boundary inside the transaction
	// (after the lock) so a boundary the caller does not send, such as a copy
	// of the area's, goes through the very same checks as a drawn one.
	resolve    func(ctx context.Context, tx *store.ZoneTx) ([]byte, error)
	changes    any // AuditLog.changes
	check      func(ctx context.Context, tx *store.ZoneTx) error
	mutate     func(ctx context.Context, tx *store.ZoneTx) (string, error)
	snapshotOf func() []byte
}

// commit runs c in one transaction and delivers its event after the commit.
// Every zone write takes the global boundary lock first: that is what keeps
// "a zone is covered by its area, siblings never overlap" true while an area
// boundary changes, an area retires or another zone activates.
func (h *ZoneHandlers) commit(ctx context.Context, v viewer, c zchange) (string, error) {
	now := h.now()
	var id, msgID string
	err := h.Store.Write(ctx, func(tx *store.ZoneTx) error {
		if err := tx.LockBoundaries(ctx); err != nil {
			return err
		}
		// The area's state first: a clearer refusal than a geometry one.
		if c.check != nil {
			if err := c.check(ctx, tx); err != nil {
				return err
			}
		}
		if c.resolve != nil {
			b, err := c.resolve(ctx, tx)
			if err != nil {
				return err
			}
			c.boundary = b
		}
		if c.boundary != nil {
			valid, why, err := tx.CheckGeometry(ctx, c.boundary)
			if err != nil {
				return err
			}
			if !valid {
				return invalidGeometry(why)
			}
			outside, err := tx.OutsideArea(ctx, c.zone.AreaID, c.boundary)
			if err != nil {
				return err
			}
			if outside {
				return errZoneOutsideArea
			}
			overlaps, err := tx.SiblingOverlaps(ctx, c.zone.AreaID, c.boundary, c.zone.ID)
			if err != nil {
				return err
			}
			if len(overlaps) > 0 {
				return httpx.NewError(http.StatusConflict, "ZONE_OVERLAP",
					"This boundary overlaps the operational zone “"+overlaps[0].Name+"” in the same marketplace area. Zones may share an edge but never overlap")
			}
			if h.afterOverlapCheck != nil {
				h.afterOverlapCheck()
			}
		}
		var err error
		id, err = c.mutate(ctx, tx)
		if err != nil {
			return err
		}
		var snap []byte
		if c.snapshotOf != nil {
			snap = c.snapshotOf()
		} else if snap, err = tx.Snapshot(ctx, id); err != nil {
			return err
		}
		revID, err := tx.Revise(ctx, store.RevisionEntry{EntityType: ZoneEntityType, EntityID: id, Action: c.action,
			Reason: c.reason, ActorID: v.id, Snapshot: snap}, now)
		if err != nil {
			return err
		}
		changes, err := json.Marshal(c.changes)
		if err != nil {
			return err
		}
		meta, err := json.Marshal(map[string]any{"revisionId": revID, "reason": optStr(c.reason), "marketplaceAreaId": c.zone.AreaID})
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, v.id, "operational_zone."+c.action, id, changes, meta, now); err != nil {
			return err
		}
		if !c.event {
			return nil
		}
		msgID, err = outbox.Enqueue(ctx, tx.Tx, outbox.Message{Topic: TopicZoneChanged, Key: id,
			Payload: ZoneChanged{ZoneID: id, AreaID: c.zone.AreaID, CountryID: c.zone.CountryID, Action: c.action,
				ActorAdminID: v.id, RevisionID: revID}})
		return err
	})
	switch {
	case errors.Is(err, store.ErrStale):
		return "", errZoneStale
	case errors.Is(err, store.ErrZoneNameTaken):
		return "", errZoneNameTaken
	case errors.Is(err, store.ErrBadGeometry):
		return "", invalidGeometry("PostGIS could not read it")
	case err != nil:
		return "", err
	}
	if msgID != "" && h.Outbox != nil {
		// A failed delivery stays pending for the worker; the write stands.
		if _, derr := h.Outbox.Dispatch(context.WithoutCancel(ctx), msgID); derr != nil {
			logger.FromContext(ctx).Warn(TopicZoneChanged+" not delivered yet; the outbox will retry",
				"outboxId", msgID, "err", derr.Error())
		}
	}
	return id, nil
}

func (h *ZoneHandlers) respond(w http.ResponseWriter, r *http.Request, v viewer, id string, status int, msg string) error {
	z, err := h.load(r.Context(), v, id)
	if err != nil {
		return err
	}
	return httpx.Success(w, status, msg, presentZone(z, &v))
}

// ensureAreaOpen is the in-transaction rule for a zone's area: it exists, is
// not retired, and (launch) is authorized with a boundary when needed.
func areaOf(ctx context.Context, tx *store.ZoneTx, id string) (store.ZoneArea, error) {
	a, err := tx.Area(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return a, errAreaNotFound
	}
	if err == nil && a.Retired {
		return a, errRetired
	}
	return a, err
}

// CreateZone serves POST …/operational-zones: a draft, with a boundary
// drawn, copied from the area (fromAreaBoundary), or none yet.
func (h *ZoneHandlers) CreateZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	var b createZoneBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	if b.MarketplaceAreaID == "" {
		fields = append(fields, httpx.FieldError{Field: "marketplaceAreaId", Message: "marketplaceAreaId is required"})
	}
	n := store.NewZone{AreaID: b.MarketplaceAreaID, CreatedByID: v.id,
		Name:       checkText("name", b.Name, maxName, &fields),
		PublicName: checkText("publicName", b.PublicName, maxName, &fields)}
	reason := checkReason(b.Reason, false, &fields)
	if b.FromAreaBoundary && b.Boundaries.set && b.Boundaries.raw != nil {
		fields = append(fields, httpx.FieldError{Field: "boundaries", Message: "send either boundaries or fromAreaBoundary, not both"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	area, err := h.Store.Area(ctx, b.MarketplaceAreaID)
	if errors.Is(err, database.ErrNotFound) || (err == nil && !v.covers(area.CountryID)) {
		return errAreaNotFound
	}
	if err != nil {
		return err
	}
	boundary, err := checkedBoundary(b.Boundaries)
	if err != nil {
		return err
	}
	n.Boundaries = boundary
	z := store.Zone{AreaID: area.ID, CountryID: area.CountryID}
	id, err := h.commit(ctx, v, zchange{zone: z, action: "created", reason: reason, boundary: boundary,
		changes: map[string]any{"after": map[string]any{"marketplaceAreaId": area.ID, "name": n.Name, "publicName": n.PublicName,
			"hasBoundary": boundary != nil || b.FromAreaBoundary, "fromAreaBoundary": b.FromAreaBoundary}},
		check: func(ctx context.Context, tx *store.ZoneTx) error {
			a, err := areaOf(ctx, tx, area.ID)
			if err != nil {
				return err
			}
			if (boundary != nil || b.FromAreaBoundary) && !a.HasBoundary {
				return errAreaBoundaryRequired
			}
			return nil
		},
		resolve: func(ctx context.Context, tx *store.ZoneTx) ([]byte, error) {
			if !b.FromAreaBoundary {
				return boundary, nil
			}
			// The area's boundary as it is now, under the lock: it is then
			// validated, cover-checked and overlap-checked like a drawn one.
			ab, err := tx.AreaBoundary(ctx, area.ID)
			if errors.Is(err, database.ErrNotFound) || (err == nil && len(ab) == 0) {
				return nil, errAreaBoundaryRequired
			}
			n.Boundaries = ab
			return ab, err
		},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return tx.Insert(ctx, n, h.now())
		}})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, id, http.StatusCreated, "Operational zone created")
}

// UpdateZone serves PATCH …/operational-zones/{id}: names only.
func (h *ZoneHandlers) UpdateZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b updateZoneBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	d := store.ZoneDetails{Name: z.Name, PublicName: z.PublicName}
	if b.Name != nil {
		d.Name = checkText("name", *b.Name, maxName, &fields)
	}
	if b.PublicName != nil {
		d.PublicName = checkText("publicName", *b.PublicName, maxName, &fields)
	}
	reason := checkReason(b.Reason, false, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if ZoneStateOf(z) == ZoneRetired {
		return errZoneRetired
	}
	before := store.ZoneDetails{Name: z.Name, PublicName: z.PublicName}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "updated", reason: reason,
		changes: map[string]any{"before": before, "after": d},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.UpdateDetails(ctx, z.ID, exp, h.now(), d)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Operational zone updated")
}

// ZoneBoundary serves PUT …/operational-zones/{id}/boundary: replaces the
// boundary, or clears a draft's with null. An active zone's boundary may
// change (audited) but not disappear. The server never clips a boundary to
// the area: one that leaves it is refused.
func (h *ZoneHandlers) ZoneBoundary(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, err := h.load(ctx, v, r.PathValue("id"))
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
	reason := checkReason(b.Reason, ZoneStateOf(z) == ZoneActive, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	switch ZoneStateOf(z) {
	case ZoneRetired:
		return errZoneRetired
	case ZoneActive:
		if b.Boundaries.raw == nil {
			return errZoneBoundaryRequired
		}
	}
	boundary, err := checkedBoundary(b.Boundaries)
	if err != nil {
		return err
	}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "boundary_changed", event: true, reason: reason, boundary: boundary,
		changes: map[string]any{"before": map[string]any{"hasBoundary": len(z.Boundaries) > 0},
			"after": map[string]any{"hasBoundary": boundary != nil}},
		check: func(ctx context.Context, tx *store.ZoneTx) error {
			_, err := areaOf(ctx, tx, z.AreaID)
			return err
		},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.SetBoundary(ctx, z.ID, exp, h.now(), boundary)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Boundary saved")
}

// ZoneCapabilities serves PATCH …/operational-zones/{id}/capabilities: the
// five flags (absent = unchanged), in any non-retired state without changing
// it. A reason is required while the zone is active (§4.2).
func (h *ZoneHandlers) ZoneCapabilities(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b capabilitiesBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := checkReason(b.Reason, ZoneStateOf(z) == ZoneActive, &fields)
	if b.OrderingEnabled == nil && b.PlatformDeliveryEnabled == nil && b.MerchantDeliveryEnabled == nil &&
		b.PickupEnabled == nil && b.MealPlansEnabled == nil {
		fields = append(fields, httpx.FieldError{Message: "send at least one of orderingEnabled, platformDeliveryEnabled, merchantDeliveryEnabled, pickupEnabled, mealPlansEnabled"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if ZoneStateOf(z) == ZoneRetired {
		return errZoneRetired
	}
	before := store.ZoneCapabilities{Ordering: z.OrderingEnabled, PlatformDelivery: z.PlatformDeliveryEnabled,
		MerchantDelivery: z.MerchantDeliveryEnabled, Pickup: z.PickupEnabled, MealPlans: z.MealPlansEnabled}
	c := before
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&c.Ordering, b.OrderingEnabled)
	set(&c.PlatformDelivery, b.PlatformDeliveryEnabled)
	set(&c.MerchantDelivery, b.MerchantDeliveryEnabled)
	set(&c.Pickup, b.PickupEnabled)
	set(&c.MealPlans, b.MealPlansEnabled)
	asMap := func(c store.ZoneCapabilities) map[string]bool {
		return map[string]bool{"orderingEnabled": c.Ordering, "platformDeliveryEnabled": c.PlatformDelivery,
			"merchantDeliveryEnabled": c.MerchantDelivery, "pickupEnabled": c.Pickup, "mealPlansEnabled": c.MealPlans}
	}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "capabilities_changed", event: true, reason: reason,
		changes: map[string]any{"before": asMap(before), "after": asMap(c)},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.SetCapabilities(ctx, z.ID, exp, h.now(), c)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Capabilities saved")
}

// ActivateZone serves POST …/operational-zones/{id}/activate (DRAFT → ACTIVE:
// it needs a boundary and an authorized, non-retired area).
func (h *ZoneHandlers) ActivateZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, _, exp, reason, err := h.transition(w, r, v, false)
	if err != nil {
		return err
	}
	switch ZoneStateOf(z) {
	case ZoneRetired:
		return errZoneRetired
	case ZoneActive:
		return errZoneAlreadyActive
	}
	if len(z.Boundaries) == 0 {
		return errZoneBoundaryRequired
	}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "activated", event: true, reason: reason,
		changes: map[string]any{"before": map[string]any{"state": ZoneDraft}, "after": map[string]any{"state": ZoneActive}},
		check: func(ctx context.Context, tx *store.ZoneTx) error {
			a, err := areaOf(ctx, tx, z.AreaID)
			if err != nil {
				return err
			}
			if !a.Authorized {
				return errAreaNotAuthorizedForZone
			}
			return nil
		},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.Activate(ctx, z.ID, exp, h.now(), v.id)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Operational zone activated")
}

// DeactivateZone serves POST …/operational-zones/{id}/deactivate (ACTIVE →
// DRAFT, clears activatedAt; a reason is required).
func (h *ZoneHandlers) DeactivateZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, _, exp, reason, err := h.transition(w, r, v, true)
	if err != nil {
		return err
	}
	switch ZoneStateOf(z) {
	case ZoneRetired:
		return errZoneRetired
	case ZoneDraft:
		return errZoneNotActive
	}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "deactivated", event: true, reason: reason,
		changes: map[string]any{"before": map[string]any{"state": ZoneActive}, "after": map[string]any{"state": ZoneDraft}},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.Deactivate(ctx, z.ID, exp, h.now())
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Operational zone deactivated")
}

// RetireZone serves POST …/operational-zones/{id}/retire (DRAFT or ACTIVE →
// RETIRED, terminal; a reason is required). A zone that was ever active is
// retired, never deleted, so its history stays whole.
func (h *ZoneHandlers) RetireZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, _, exp, reason, err := h.transition(w, r, v, true)
	if err != nil {
		return err
	}
	if ZoneStateOf(z) == ZoneRetired {
		return errZoneRetired
	}
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "retired", event: true, reason: reason,
		changes: map[string]any{"before": map[string]any{"state": ZoneStateOf(z)}, "after": map[string]any{"state": ZoneRetired}},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			return z.ID, tx.Retire(ctx, z.ID, exp, h.now(), v.id)
		}}); err != nil {
		return err
	}
	return h.respond(w, r, v, z.ID, http.StatusOK, "Operational zone retired")
}

// transition loads the zone and reads the shared body of activate,
// deactivate and retire.
func (h *ZoneHandlers) transition(w http.ResponseWriter, r *http.Request, v viewer, reasonRequired bool) (store.Zone, transitionBody, store.Version, string, error) {
	z, err := h.load(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return z, transitionBody{}, store.Version{}, "", err
	}
	var b transitionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return z, b, store.Version{}, "", err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := checkReason(b.Reason, reasonRequired, &fields)
	if len(fields) > 0 {
		return z, b, exp, reason, httpx.Validation(fields...)
	}
	return z, b, exp, reason, nil
}

// DeleteZone serves DELETE …/operational-zones/{id}?expectedUpdatedAt=: a
// draft that was never active. Its history stays.
func (h *ZoneHandlers) DeleteZone(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v := viewerOf(r)
	z, err := h.load(ctx, v, r.PathValue("id"))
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
	if ZoneStateOf(z) != ZoneDraft {
		return errZoneNotDraft
	}
	var snap []byte
	if _, err := h.commit(ctx, v, zchange{zone: z, action: "deleted", reason: reason,
		changes:    map[string]any{"before": map[string]any{"name": z.Name, "state": ZoneDraft}},
		snapshotOf: func() []byte { return snap },
		check: func(ctx context.Context, tx *store.ZoneTx) error {
			was, err := tx.WasActivated(ctx, z.ID)
			if err != nil {
				return err
			}
			if was {
				return errZoneWasActivated
			}
			if rs, err := tx.RestrictionsOfZone(ctx, z.ID); err != nil {
				return err
			} else if rs > 0 {
				return errZoneHasRestrictions
			}
			return nil
		},
		mutate: func(ctx context.Context, tx *store.ZoneTx) (string, error) {
			s, err := tx.Snapshot(ctx, z.ID)
			if err != nil {
				return "", err
			}
			snap = s
			return z.ID, tx.DeleteDraft(ctx, z.ID, exp)
		}}); err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Draft operational zone deleted", struct {
		ID string `json:"id"`
	}{z.ID})
}
