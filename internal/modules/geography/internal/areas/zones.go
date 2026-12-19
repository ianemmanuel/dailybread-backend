package areas

// Operational zones (Go ADR-0003 §2.5, §3, §4.2; geography slice 6): the
// smallest independently launchable unit, inside one marketplace area. A new
// build with its own contract, no Express parity. They live beside the areas
// because a zone is always read and written through its area: scope is the
// area's country, and the two share the boundary lock.
//
//	GET    /api/admin/v1/geography/operational-zones                 ListZones (?areaId=&countryId=&state=)
//	POST   /api/admin/v1/geography/operational-zones                 CreateZone (a draft; fromAreaBoundary copies the area's)
//	GET    /api/admin/v1/geography/operational-zones/{id}            GetZone
//	PATCH  /api/admin/v1/geography/operational-zones/{id}            UpdateZone (names)
//	PUT    /api/admin/v1/geography/operational-zones/{id}/boundary   ZoneBoundary
//	PATCH  /api/admin/v1/geography/operational-zones/{id}/capabilities  ZoneCapabilities (the five flags)
//	POST   /api/admin/v1/geography/operational-zones/{id}/activate   ActivateZone
//	POST   /api/admin/v1/geography/operational-zones/{id}/deactivate DeactivateZone
//	POST   /api/admin/v1/geography/operational-zones/{id}/retire     RetireZone
//	DELETE /api/admin/v1/geography/operational-zones/{id}            DeleteZone (a draft never activated)
//	GET    /api/admin/v1/geography/operational-zones/{id}/history    ZoneHistory
//
// Permissions (§7): reads settings:zones:read; create, edit, boundary,
// retire and delete settings:zones:write; capabilities, activate and
// deactivate settings:zones:set_capabilities. Scope is the area's country:
// GLOBAL all, COUNTRY its own, MARKET (read-only, §18) its own area's zones;
// out of scope is 404.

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

// TopicZoneChanged is ADR-0003 §9's zone event.
const TopicZoneChanged = "geography.operational_zone.changed"

// ZoneChanged is its payload: ids and the action, no copied data.
type ZoneChanged struct {
	ZoneID       string `json:"zoneId"`
	AreaID       string `json:"areaId"`
	CountryID    string `json:"countryId"`
	Action       string `json:"action"` // activated | deactivated | capabilities_changed | boundary_changed | retired
	ActorAdminID string `json:"actorAdminId"`
	RevisionID   string `json:"revisionId"`
}

// ZoneEntityType is the zones' GeographyRevision.entityType.
const ZoneEntityType = "OPERATIONAL_ZONE"

// The zone lifecycle states (§4.2), derived from the timestamps.
const (
	ZoneDraft   = "DRAFT"
	ZoneActive  = "ACTIVE"
	ZoneRetired = "RETIRED"
)

var (
	errZoneNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Operational zone not found")
	errZoneStale    = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION",
		"This operational zone was changed by someone else just now. Reload and try again")
	errZoneRetired = httpx.NewError(http.StatusConflict, "ZONE_RETIRED",
		"This operational zone is retired; retired zones are kept for history and cannot be changed")
	errZoneAlreadyActive = httpx.NewError(http.StatusConflict, "ZONE_ALREADY_ACTIVE", "This operational zone is already active")
	errZoneNotActive     = httpx.NewError(http.StatusConflict, "ZONE_NOT_ACTIVE", "Only an active operational zone can be deactivated")
	errZoneNotDraft      = httpx.NewError(http.StatusConflict, "ZONE_NOT_DRAFT", "Only a draft operational zone can be deleted")
	errZoneWasActivated  = httpx.NewError(http.StatusConflict, "ZONE_WAS_ACTIVATED",
		"This operational zone has been active before, so it cannot be deleted. Retire it instead; its history is kept")
	errZoneHasRestrictions = httpx.NewError(http.StatusConflict, "ZONE_HAS_RESTRICTIONS",
		"This operational zone has geographic restrictions, which are never deleted, so it cannot be deleted. Retire it instead")
	errZoneBoundaryRequired = httpx.NewError(http.StatusBadRequest, "ZONE_BOUNDARY_REQUIRED",
		"An active operational zone must have a boundary: draw one before activating, and do not remove it afterwards")
	errAreaBoundaryRequired = httpx.NewError(http.StatusConflict, "AREA_BOUNDARY_REQUIRED",
		"The marketplace area has no boundary yet. Draw the area's boundary first")
	errAreaNotAuthorizedForZone = httpx.NewError(http.StatusConflict, "AREA_NOT_AUTHORIZED",
		"Authorize the marketplace area before activating its zones")
	errZoneNameTaken = httpx.NewError(http.StatusConflict, "ZONE_NAME_TAKEN",
		"Another operational zone in this marketplace area already has this name")
	errZoneOutsideArea = httpx.NewError(http.StatusConflict, "ZONE_OUTSIDE_AREA",
		"The zone boundary must lie inside its marketplace area. Redraw it, or clip it to the area")
)

func zonesOutsideError(z []store.ZoneRef) error {
	names := make([]string, len(z))
	for i, r := range z {
		names[i] = "“" + r.Name + "”"
	}
	return httpx.NewError(http.StatusConflict, "ZONE_OUTSIDE_AREA",
		"This boundary would leave operational zone "+strings.Join(names, ", ")+" outside the marketplace area. Adjust or retire the zone first")
}

// ZoneHandlers serves the zone routes.
type ZoneHandlers struct {
	Store *store.Zones
	// Outbox delivers the zone event right after a write commits; nil
	// (tests): enqueued only, the worker delivers.
	Outbox *outbox.Outbox
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
	// afterOverlapCheck runs between the checks and the write (the concurrency test).
	afterOverlapCheck func()
}

func (h *ZoneHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// loadRead is load for the read routes: a MARKET viewer also reads the zones
// of its own area.
func (h *ZoneHandlers) loadRead(ctx context.Context, v viewer, id string) (store.Zone, error) {
	if v.none || id == "" {
		return store.Zone{}, errZoneNotFound
	}
	z, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Zone{}, errZoneNotFound
	}
	if err != nil {
		return store.Zone{}, err
	}
	if !v.reads(z.CountryID, z.AreaID) {
		return store.Zone{}, errZoneNotFound
	}
	return z, nil
}

// load is the zone by id when the viewer's scope covers its area's country;
// 404 otherwise. The write paths use it, so a MARKET viewer never passes.
func (h *ZoneHandlers) load(ctx context.Context, v viewer, id string) (store.Zone, error) {
	if v.none || id == "" {
		return store.Zone{}, errZoneNotFound
	}
	z, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Zone{}, errZoneNotFound
	}
	if err != nil {
		return store.Zone{}, err
	}
	if !v.covers(z.CountryID) {
		return store.Zone{}, errZoneNotFound
	}
	return z, nil
}

// ZoneStateOf derives the lifecycle state (§4.2).
func ZoneStateOf(z store.Zone) string {
	switch {
	case z.RetiredAt != nil:
		return ZoneRetired
	case z.ActivatedAt != nil:
		return ZoneActive
	default:
		return ZoneDraft
	}
}

// ZoneActions is what the viewer may do to the zone now: the ERP renders
// these, never its own reading of the state.
type ZoneActions struct {
	Edit             bool `json:"edit"`
	EditBoundary     bool `json:"editBoundary"`
	EditCapabilities bool `json:"editCapabilities"`
	Activate         bool `json:"activate"`
	Deactivate       bool `json:"deactivate"`
	Retire           bool `json:"retire"`
	Delete           bool `json:"delete"`
}

// ZoneActionsFor is the lifecycle table (§4.2) for a viewer: a draft may be
// edited, activated (it has a boundary, its area is authorized), retired, or
// deleted if it never was active; an active zone edited, switched,
// deactivated or retired; a retired one nothing. Editing needs
// settings:zones:write, the flags and the launch settings:zones:set_capabilities.
func ZoneActionsFor(state string, hasBoundary, areaAuthorized, everActivated, canWrite, canSetCaps bool) ZoneActions {
	var a ZoneActions
	switch state {
	case ZoneDraft:
		a = ZoneActions{Edit: canWrite, EditBoundary: canWrite, EditCapabilities: canSetCaps,
			Activate: canSetCaps && hasBoundary && areaAuthorized, Retire: canWrite, Delete: canWrite && !everActivated}
	case ZoneActive:
		a = ZoneActions{Edit: canWrite, EditBoundary: canWrite, EditCapabilities: canSetCaps, Deactivate: canSetCaps, Retire: canWrite}
	}
	return a
}

// Capabilities are a zone's five operating flags as configured. "Effective"
// is derived at evaluation time (§3) and never stored or served here.
type Capabilities struct {
	OrderingEnabled         bool `json:"orderingEnabled"`
	PlatformDeliveryEnabled bool `json:"platformDeliveryEnabled"`
	MerchantDeliveryEnabled bool `json:"merchantDeliveryEnabled"`
	PickupEnabled           bool `json:"pickupEnabled"`
	MealPlansEnabled        bool `json:"mealPlansEnabled"`
}

type zoneAreaRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// Zone is the API shape.
type Zone struct {
	ID                string          `json:"id"`
	MarketplaceAreaID string          `json:"marketplaceAreaId"`
	Area              zoneAreaRef     `json:"area"`
	CountryID         string          `json:"countryId"`
	Country           countryRef      `json:"country"`
	Name              string          `json:"name"`
	PublicName        string          `json:"publicName"`
	Boundaries        json.RawMessage `json:"boundaries"`
	State             string          `json:"state"`
	Capabilities      Capabilities    `json:"capabilities"`
	ActivatedAt       *httpx.Time     `json:"activatedAt"`
	ActivatedByID     *string         `json:"activatedById"`
	RetiredAt         *httpx.Time     `json:"retiredAt"`
	RetiredByID       *string         `json:"retiredById"`
	CreatedAt         httpx.Time      `json:"createdAt"`
	UpdatedAt         httpx.Time      `json:"updatedAt"`
	Actions           *ZoneActions    `json:"actions,omitempty"`
}

func presentZone(z store.Zone, v *viewer) Zone {
	b := json.RawMessage("null")
	if len(z.Boundaries) > 0 {
		b = z.Boundaries
	}
	areaState := StateAuthorized
	switch {
	case z.AreaRetired:
		areaState = StateRetired
	case !z.AreaAuthorized:
		areaState = StateDraft
	}
	out := Zone{ID: z.ID, MarketplaceAreaID: z.AreaID, Area: zoneAreaRef{z.AreaID, z.AreaName, areaState},
		CountryID: z.CountryID, Country: countryRef{z.CountryID, z.CountryName, z.CountryCode},
		Name: z.Name, PublicName: z.PublicName, Boundaries: b, State: ZoneStateOf(z),
		Capabilities: Capabilities{z.OrderingEnabled, z.PlatformDeliveryEnabled, z.MerchantDeliveryEnabled, z.PickupEnabled, z.MealPlansEnabled},
		ActivatedAt:  optTime(z.ActivatedAt), ActivatedByID: optStr(z.ActivatedByID),
		RetiredAt: optTime(z.RetiredAt), RetiredByID: optStr(z.RetiredByID),
		CreatedAt: httpx.Time(z.CreatedAt), UpdatedAt: httpx.Time(z.UpdatedAt.Time.UTC())}
	if v != nil {
		acts := ZoneActionsFor(out.State, len(z.Boundaries) > 0, z.AreaAuthorized, z.EverActivated, v.canWriteZones, v.canSetCapabilities)
		out.Actions = &acts
	}
	return out
}

var zoneStates = map[string]string{"": "", "all": "", "draft": ZoneDraft, "active": ZoneActive, "retired": ZoneRetired}

// ListZones serves GET …/operational-zones.
func (h *ZoneHandlers) ListZones(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	q := r.URL.Query()
	state, ok := zoneStates[strings.ToLower(q.Get("state"))]
	if !ok {
		return httpx.Validation(httpx.FieldError{Field: "state", Message: "state must be draft, active, retired or all"})
	}
	items := []Zone{}
	if !v.none {
		rows, err := h.Store.List(r.Context(), v.scope, store.ZoneFilter{AreaID: q.Get("areaId"), CountryID: q.Get("countryId"), State: state})
		if err != nil {
			return err
		}
		for _, z := range rows {
			items = append(items, presentZone(z, nil))
		}
	}
	return httpx.OK(w, struct {
		Items []Zone `json:"items"`
		Total int    `json:"total"`
		// CanCreate: whether this viewer may create one at all (the write key and a
		// GLOBAL or COUNTRY scope; a MARKET admin writes no geography, slice 13),
		// so a client offers the action only when the write could succeed.
		CanCreate bool `json:"canCreate"`
	}{items, len(items), v.canWriteZones && !v.none && !v.market})
}

// GetZone serves GET …/operational-zones/{id}.
func (h *ZoneHandlers) GetZone(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	z, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	return httpx.OK(w, presentZone(z, &v))
}

// ZoneHistory serves GET …/operational-zones/{id}/history, newest first.
func (h *ZoneHandlers) ZoneHistory(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	z, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := h.Store.Revisions(r.Context(), z.ID)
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

// AcknowledgeZoneChanged is the topic's handler until a consumer exists
// (ADR-0003 §9: an unhandled topic is dead-lettered).
func AcknowledgeZoneChanged(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info(TopicZoneChanged+" acknowledged (no consumer yet)", "outboxId", d.ID, "zoneId", d.Key)
	return nil
}
