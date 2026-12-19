package areas

// Geographic restrictions (Go ADR-0003 §2.6, §4.3; geography slice 7): where
// activities are restricted, with scheduling, expiry, lift and history. A new
// build with its own contract, no Express parity, and nothing consumes it yet
// (evaluation is slice 8). A restriction targets exactly one of its own
// boundary, a marketplace area or an operational zone; an area or zone target
// uses that row's geometry when it is evaluated, so none is copied.
//
//	GET   /api/admin/v1/geography/restrictions                ListRestrictions (?state=&countryId=&targetKind=&areaId=&zoneId=)
//	POST  /api/admin/v1/geography/restrictions                CreateRestriction (immediate, or scheduled with startsAt)
//	GET   /api/admin/v1/geography/restrictions/{id}           GetRestriction
//	PATCH /api/admin/v1/geography/restrictions/{id}           ModifyRestriction (while scheduled or active)
//	POST  /api/admin/v1/geography/restrictions/{id}/lift      LiftRestriction (before startsAt it is a cancellation)
//	GET   /api/admin/v1/geography/restrictions/{id}/history   RestrictionHistory
//
// There is no DELETE: restrictions are never deleted (§4.3). Permissions
// (§7, decision 14): reads settings:restrictions:read; create, modify and
// lift settings:restrictions:write. Scope is the restriction's country:
// GLOBAL all, COUNTRY its own, MARKET (read-only, §18) those targeting its
// area or one of its zones, never an own-boundary one; out of scope is 404. There is no
// approval step (decision 15).
//
// State is derived from the clock and the row; nothing runs when a
// restriction starts or expires, and no event fires then (§9).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TopicRestrictionChanged is ADR-0003 §9's restriction event.
const TopicRestrictionChanged = "geography.restriction.changed"

// RestrictionChanged is its payload: ids and the action, no copied data.
type RestrictionChanged struct {
	RestrictionID string `json:"restrictionId"`
	CountryID     string `json:"countryId"`
	Action        string `json:"action"` // created | modified | lifted
	ActorAdminID  string `json:"actorAdminId"`
	RevisionID    string `json:"revisionId"`
}

// RestrictionEntityType is the restrictions' GeographyRevision.entityType.
const RestrictionEntityType = "RESTRICTION"

// The restriction states (§4.3), derived at an instant.
const (
	RestrictionScheduled = "SCHEDULED"
	RestrictionActive    = "ACTIVE"
	RestrictionExpired   = "EXPIRED"
	RestrictionLifted    = "LIFTED"
)

// The target kinds: exactly one per restriction.
const (
	TargetBoundary = "BOUNDARY"
	TargetArea     = "MARKETPLACE_AREA"
	TargetZone     = "OPERATIONAL_ZONE"
)

// RestrictionCategories are the closed set of ADR-0003 §2.6 (L12).
var RestrictionCategories = []string{"SECURITY", "CIVIL_UNREST", "INFRASTRUCTURE", "REGULATORY", "ENVIRONMENTAL", "PERMANENT_NO_SERVICE", "OTHER"}

// RestrictionStateAt is the one definition of a restriction's state (§4.3):
// a lift wins; before startsAt it is scheduled; from startsAt (inclusive) it
// is active until endsAt (exclusive, so at the exact endsAt instant it is
// already expired); a null endsAt means until lifted. The list filter in
// restrictions.sql transcribes it clause by clause and a test pins the two
// together at the boundary instants.
func RestrictionStateAt(liftedAt *time.Time, startsAt time.Time, endsAt *time.Time, now time.Time) string {
	switch {
	case liftedAt != nil:
		return RestrictionLifted
	case now.Before(startsAt):
		return RestrictionScheduled
	case endsAt != nil && !now.Before(*endsAt):
		return RestrictionExpired
	default:
		return RestrictionActive
	}
}

func restrictionState(r store.Restriction, now time.Time) string {
	return RestrictionStateAt(r.LiftedAt, r.StartsAt, r.EndsAt, now)
}

// startsAtSlack is how far in the past a requested startsAt may be: a client
// that sends "now" arrives a moment later. Anything older is refused (a
// restriction cannot start retroactively).
const startsAtSlack = time.Minute

var (
	errRestrictionNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Geographic restriction not found")
	errRestrictionStale    = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION",
		"This restriction was changed by someone else just now. Reload and try again")
	errRestrictionLifted = httpx.NewError(http.StatusConflict, "RESTRICTION_LIFTED",
		"This restriction has been lifted; lifted restrictions are kept for history and cannot be changed")
	errRestrictionExpired = httpx.NewError(http.StatusConflict, "RESTRICTION_EXPIRED",
		"This restriction has expired; expired restrictions are kept for history and cannot be changed")
	errRestrictionStarted = httpx.NewError(http.StatusConflict, "RESTRICTION_STARTED",
		"This restriction has already started, so its start cannot be changed")
	errTargetRetired = httpx.NewError(http.StatusConflict, "RESTRICTION_TARGET_RETIRED",
		"The marketplace area or operational zone is retired, so it cannot be restricted")
	errZoneNotFoundForRestriction = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Operational zone not found")
)

// ---- presentation -----------------------------------------------------------

// RestrictionActions is what the viewer may do to the restriction now: the
// ERP renders these, never its own reading of the state or the clock.
type RestrictionActions struct {
	Modify      bool `json:"modify"`
	ModifyStart bool `json:"modifyStart"` // only while scheduled
	Lift        bool `json:"lift"`
}

// RestrictionActionsFor is the lifecycle table (§4.3): a scheduled or active
// restriction may be modified and lifted; an expired or lifted one is immutable.
func RestrictionActionsFor(state string, canWrite bool) RestrictionActions {
	if !canWrite {
		return RestrictionActions{}
	}
	switch state {
	case RestrictionScheduled:
		return RestrictionActions{Modify: true, ModifyStart: true, Lift: true}
	case RestrictionActive:
		return RestrictionActions{Modify: true, Lift: true}
	}
	return RestrictionActions{}
}

// Effects are what a restriction blocks. "All delivery" is both delivery
// flags (L13). "Effective" capability is derived at evaluation time, never here.
type Effects struct {
	BlocksRegistration     bool `json:"blocksRegistration"`
	BlocksOrdering         bool `json:"blocksOrdering"`
	BlocksPlatformDelivery bool `json:"blocksPlatformDelivery"`
	BlocksMerchantDelivery bool `json:"blocksMerchantDelivery"`
	BlocksPickup           bool `json:"blocksPickup"`
}

func (e Effects) any() bool {
	return e.BlocksRegistration || e.BlocksOrdering || e.BlocksPlatformDelivery || e.BlocksMerchantDelivery || e.BlocksPickup
}

type restrictionAreaRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

type restrictionZoneRef struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	State             string `json:"state"`
	MarketplaceAreaID string `json:"marketplaceAreaId"`
	AreaName          string `json:"areaName"`
}

// GeographicRestriction is the API shape.
type GeographicRestriction struct {
	ID         string     `json:"id"`
	CountryID  string     `json:"countryId"`
	Country    countryRef `json:"country"`
	TargetKind string     `json:"targetKind"`
	// Boundaries is the restriction's own GeoJSON (null for an area or zone
	// target); Geometry is what it covers now: its own, or the target's
	// current one, for drawing. Neither is a stored copy of the target.
	Boundaries      json.RawMessage     `json:"boundaries"`
	Geometry        json.RawMessage     `json:"geometry"`
	MarketplaceArea *restrictionAreaRef `json:"marketplaceArea"`
	OperationalZone *restrictionZoneRef `json:"operationalZone"`
	Category        string              `json:"category"`
	Reason          string              `json:"reason"`
	Effects         Effects             `json:"effects"`
	StartsAt        httpx.Time          `json:"startsAt"`
	EndsAt          *httpx.Time         `json:"endsAt"`
	State           string              `json:"state"`
	LiftedAt        *httpx.Time         `json:"liftedAt"`
	LiftedByID      *string             `json:"liftedById"`
	LiftReason      *string             `json:"liftReason"`
	CreatedByID     *string             `json:"createdById"`
	CreatedAt       httpx.Time          `json:"createdAt"`
	UpdatedAt       httpx.Time          `json:"updatedAt"`
	Actions         *RestrictionActions `json:"actions,omitempty"`
}

func raw(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

func areaStateOf(authorized, retired bool) string {
	switch {
	case retired:
		return StateRetired
	case authorized:
		return StateAuthorized
	}
	return StateDraft
}

func presentRestriction(r store.Restriction, now time.Time, v *viewer) GeographicRestriction {
	out := GeographicRestriction{ID: r.ID, CountryID: r.CountryID, Country: countryRef{r.CountryID, r.CountryName, r.CountryCode},
		Boundaries: raw(r.OwnBoundaries), Geometry: raw(r.EffectiveBoundaries), TargetKind: TargetBoundary,
		Category: r.Category, Reason: r.Reason,
		Effects:  Effects{r.BlocksRegistration, r.BlocksOrdering, r.BlocksPlatformDelivery, r.BlocksMerchantDelivery, r.BlocksPickup},
		StartsAt: httpx.Time(r.StartsAt), EndsAt: optTime(r.EndsAt), State: restrictionState(r, now),
		LiftedAt: optTime(r.LiftedAt), LiftedByID: optStr(r.LiftedByID), LiftReason: optStr(r.LiftReason), CreatedByID: optStr(r.CreatedByID),
		CreatedAt: httpx.Time(r.CreatedAt), UpdatedAt: httpx.Time(r.UpdatedAt.Time.UTC())}
	switch {
	case r.AreaID != "":
		out.TargetKind = TargetArea
		out.MarketplaceArea = &restrictionAreaRef{r.AreaID, r.AreaName, areaStateOf(r.AreaAuthorized, r.AreaRetired)}
	case r.ZoneID != "":
		out.TargetKind = TargetZone
		zs := ZoneDraft
		switch {
		case r.ZoneRetired:
			zs = ZoneRetired
		case r.ZoneActive:
			zs = ZoneActive
		}
		out.OperationalZone = &restrictionZoneRef{r.ZoneID, r.ZoneName, zs, r.ZoneAreaID, r.ZoneAreaName}
	}
	if v != nil {
		a := RestrictionActionsFor(out.State, v.canWriteRestrictions)
		out.Actions = &a
	}
	return out
}

// RestrictionHandlers serves the restriction routes.
type RestrictionHandlers struct {
	Store *store.Restrictions
	// Outbox delivers the restriction event right after a write commits; nil
	// (tests): enqueued only, the worker delivers.
	Outbox *outbox.Outbox
	// Now is the clock (tests); nil is time.Now. Every state in a response,
	// every list filter and every rule of a write reads it once per request.
	Now func() time.Time
	// afterCheck runs between a write's checks and the write (the concurrency test).
	afterCheck func()
}

func (h *RestrictionHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// loadRead is load for the read routes: a MARKET viewer also reads a
// restriction targeting its own area or one of that area's zones (never an
// own-boundary restriction).
func (h *RestrictionHandlers) loadRead(ctx context.Context, v viewer, id string) (store.Restriction, error) {
	if v.none || id == "" {
		return store.Restriction{}, errRestrictionNotFound
	}
	r, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Restriction{}, errRestrictionNotFound
	}
	if err != nil {
		return store.Restriction{}, err
	}
	area := r.AreaID
	if area == "" {
		area = r.ZoneAreaID
	}
	if !v.reads(r.CountryID, area) {
		return store.Restriction{}, errRestrictionNotFound
	}
	return r, nil
}

// load is the restriction by id when the viewer's scope covers its country;
// 404 otherwise. The write paths use it, so a MARKET viewer never passes.
func (h *RestrictionHandlers) load(ctx context.Context, v viewer, id string) (store.Restriction, error) {
	if v.none || id == "" {
		return store.Restriction{}, errRestrictionNotFound
	}
	r, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Restriction{}, errRestrictionNotFound
	}
	if err != nil {
		return store.Restriction{}, err
	}
	if !v.covers(r.CountryID) {
		return store.Restriction{}, errRestrictionNotFound
	}
	return r, nil
}

var restrictionStates = map[string]string{"": "", "all": "", "scheduled": RestrictionScheduled, "active": RestrictionActive,
	"expired": RestrictionExpired, "lifted": RestrictionLifted}

var restrictionKinds = map[string]string{"": "", "boundary": TargetBoundary, "marketplace_area": TargetArea, "operational_zone": TargetZone}

// ListRestrictions serves GET …/restrictions, newest start first.
func (h *RestrictionHandlers) ListRestrictions(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	q := r.URL.Query()
	state, ok := restrictionStates[strings.ToLower(q.Get("state"))]
	if !ok {
		return httpx.Validation(httpx.FieldError{Field: "state", Message: "state must be scheduled, active, expired, lifted or all"})
	}
	kind, ok := restrictionKinds[strings.ToLower(q.Get("targetKind"))]
	if !ok {
		return httpx.Validation(httpx.FieldError{Field: "targetKind", Message: "targetKind must be boundary, marketplace_area or operational_zone"})
	}
	now := h.now()
	items := []GeographicRestriction{}
	if !v.none {
		rows, err := h.Store.List(r.Context(), v.scope, store.RestrictionFilter{CountryID: q.Get("countryId"), State: state,
			TargetKind: kind, AreaID: q.Get("areaId"), ZoneID: q.Get("zoneId"), Now: now})
		if err != nil {
			return err
		}
		for _, row := range rows {
			items = append(items, presentRestriction(row, now, nil))
		}
	}
	return httpx.OK(w, struct {
		Items []GeographicRestriction `json:"items"`
		Total int                     `json:"total"`
		// CanCreate: whether this viewer may create one at all (the write key and a
		// GLOBAL or COUNTRY scope; a MARKET admin writes no geography, slice 13),
		// so a client offers the action only when the write could succeed.
		CanCreate bool `json:"canCreate"`
	}{items, len(items), v.canWriteRestrictions && !v.none && !v.market})
}

// GetRestriction serves GET …/restrictions/{id}.
func (h *RestrictionHandlers) GetRestriction(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	row, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	return httpx.OK(w, presentRestriction(row, h.now(), &v))
}

// RestrictionHistory serves GET …/restrictions/{id}/history, newest first.
func (h *RestrictionHandlers) RestrictionHistory(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	row, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := h.Store.Revisions(r.Context(), row.ID)
	if err != nil {
		return err
	}
	out := make([]Revision, len(rows))
	for i, rv := range rows {
		out[i] = Revision{ID: rv.ID, Action: rv.Action, Reason: optStr(rv.Reason), Snapshot: rv.Snapshot,
			Actor: revisionActor{rv.ActorID, rv.ActorName, rv.ActorEmail}, CreatedAt: httpx.Time(rv.CreatedAt)}
	}
	return httpx.OK(w, out)
}

// AcknowledgeRestrictionChanged is the topic's handler until a consumer
// exists (ADR-0003 §9: an unhandled topic is dead-lettered).
func AcknowledgeRestrictionChanged(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info(TopicRestrictionChanged+" acknowledged (no consumer yet)", "outboxId", d.ID, "restrictionId", d.Key)
	return nil
}
