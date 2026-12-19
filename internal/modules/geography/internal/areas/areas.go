// Package areas serves the marketplace areas (Go ADR-0003 §2.4, §4.1;
// geography slice 5): a new build with its own contract, no Express parity.
//
//	GET    /api/admin/v1/geography/marketplace-areas                 List
//	POST   /api/admin/v1/geography/marketplace-areas                 Create (a draft)
//	GET    /api/admin/v1/geography/marketplace-areas/osm-preview     OSMPreview (?countryId=&q=)
//	GET    /api/admin/v1/geography/marketplace-areas/{id}            Get
//	PATCH  /api/admin/v1/geography/marketplace-areas/{id}            Update (names, slug, timezone)
//	PUT    /api/admin/v1/geography/marketplace-areas/{id}/boundary   Boundary
//	PATCH  /api/admin/v1/geography/marketplace-areas/{id}/policy     Policy (registration, external delivery)
//	POST   /api/admin/v1/geography/marketplace-areas/{id}/authorize  Authorize
//	POST   /api/admin/v1/geography/marketplace-areas/{id}/retire     Retire
//	DELETE /api/admin/v1/geography/marketplace-areas/{id}            Delete (a draft; ?expectedUpdatedAt=)
//	GET    /api/admin/v1/geography/marketplace-areas/{id}/history    History
//
// Scope (ADR-0003 §7, §18): GLOBAL sees every area, COUNTRY its country's,
// MARKET its own area only and read-only (list, get, history; every write
// path loads through covers(), which never covers a MARKET viewer). Out of
// scope is 404, the same bytes as an unknown id.
//
// Every write is one transaction: the change, its GeographyRevision, its
// AuditLog row and (for the actions §9 lists) its outbox event. Every write
// but create is conditional on the expectedUpdatedAt the client read (409
// CONCURRENT_MODIFICATION). A boundary write first takes the global
// area-boundary lock, then refuses any interior overlap with a non-retired
// area anywhere (decision 2); touching edges are allowed.
package areas

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // IANA zones on every host (Windows has none)

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/osm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TopicAreaChanged is ADR-0003 §9's area event.
const TopicAreaChanged = "geography.marketplace_area.changed"

// AreaChanged is its payload: ids and the action, no copied data.
type AreaChanged struct {
	AreaID       string `json:"areaId"`
	CountryID    string `json:"countryId"`
	Action       string `json:"action"` // authorized | boundary_changed | policy_changed | retired
	ActorAdminID string `json:"actorAdminId"`
	RevisionID   string `json:"revisionId"`
}

// EntityType is the areas' GeographyRevision.entityType.
const EntityType = "MARKETPLACE_AREA"

// The lifecycle states (§4.1), derived from the timestamps.
const (
	StateDraft      = "DRAFT"
	StateAuthorized = "AUTHORIZED"
	StateRetired    = "RETIRED"
)

// The refusals. Codes are API contract (the ERP branches on them).
var (
	errAreaNotFound    = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Marketplace area not found")
	errCountryNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Country not found")
	errStale           = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION",
		"This marketplace area was changed by someone else just now. Reload and try again")
	errRetired = httpx.NewError(http.StatusConflict, "AREA_RETIRED",
		"This marketplace area is retired; retired areas are kept for history and cannot be changed")
	errNotDraft = httpx.NewError(http.StatusConflict, "AREA_NOT_DRAFT",
		"Only a draft marketplace area can be authorized or deleted")
	errNotAuthorized = httpx.NewError(http.StatusConflict, "AREA_NOT_AUTHORIZED",
		"Only an authorized marketplace area can be retired")
	errBoundaryRequired = httpx.NewError(http.StatusBadRequest, "BOUNDARY_REQUIRED",
		"An authorized marketplace area must have a boundary: draw one before authorizing, and do not remove it afterwards")
	errNameTaken = httpx.NewError(http.StatusConflict, "AREA_NAME_TAKEN",
		"Another marketplace area in this country already has this name")
	errSlugTaken = httpx.NewError(http.StatusConflict, "AREA_SLUG_TAKEN",
		"Another marketplace area already uses this slug")
	errAreaHasActiveZones = httpx.NewError(http.StatusConflict, "AREA_HAS_ACTIVE_ZONES",
		"This marketplace area has active operational zones. Deactivate or retire them first")
	errAreaHasRestrictions = httpx.NewError(http.StatusConflict, "AREA_HAS_RESTRICTIONS",
		"This marketplace area has geographic restrictions, which are never deleted, so it cannot be deleted")
	errAreaHasZones = httpx.NewError(http.StatusConflict, "AREA_HAS_ZONES",
		"This marketplace area has operational zones, so it cannot be deleted. Retire it instead once its zones are inactive")
	errZonesNeedBoundary = httpx.NewError(http.StatusConflict, "ZONE_OUTSIDE_AREA",
		"Operational zones in this marketplace area have boundaries, so the area's boundary cannot be removed")
	errOSMUnavailable = httpx.NewError(http.StatusBadGateway, "OSM_UNAVAILABLE",
		"OpenStreetMap did not answer. Try again in a moment, or draw the boundary by hand")
)

func invalidGeometry(reason string) error {
	return httpx.NewError(http.StatusBadRequest, "INVALID_GEOMETRY", "The boundary is not a valid shape: "+reason)
}

// Handlers serves the routes.
type Handlers struct {
	Store *store.Areas
	OSM   *osm.Client
	// Outbox delivers the area event right after a write commits; nil
	// (tests): enqueued only, the worker delivers.
	Outbox *outbox.Outbox
	// Outlets reads outlet points from Merchant Management, for the
	// left-outside event (decision 7); nil: no detection (tests).
	Outlets OutletLocations
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
	// afterOverlapCheck runs between the overlap check and the write (the
	// concurrency test widens the race window with it); nil in production.
	afterOverlapCheck func()
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// ---- scope ------------------------------------------------------------------

type viewer struct {
	id    string
	scope store.Scope
	none  bool // an invalid scope sees no area
	// market is a MARKET scope (slice 13 decision 5): it READS its own area,
	// that area's zones and their restrictions (scope.AreaIDs), through the
	// read loaders only. covers() — the write paths' check — never covers
	// it, and its write flags are false, so it writes nothing.
	market   bool
	canWrite bool
	// Zones (slice 6): settings:zones:write, and settings:zones:set_capabilities
	// (activation and the capability flags, ADR-0003 §7).
	canWriteZones, canSetCapabilities bool
	// Restrictions (slice 7): settings:restrictions:write (create, modify, lift).
	canWriteRestrictions bool
}

func viewerOf(r *http.Request) viewer {
	a, _ := iam.ActorFrom(r.Context())
	au, ok := iam.AdminAuthorityOf(a)
	if a == nil || !ok || !au.ScopeValid {
		return viewer{none: true}
	}
	v := viewer{id: a.ID, canWrite: au.Permissions.Has(iam.PermSettingsGeographyWrite),
		canWriteZones:        au.Permissions.Has(iam.PermSettingsZonesWrite),
		canSetCapabilities:   au.Permissions.Has(iam.PermSettingsZonesSetCapabilities),
		canWriteRestrictions: au.Permissions.Has(iam.PermSettingsRestrictionsWrite)}
	switch au.Scope.Tier() {
	case iam.TierGlobal:
		v.scope = store.Scope{Global: true}
	case iam.TierCountry:
		v.scope = store.Scope{CountryIDs: au.Scope.CountryIDs()}
	case iam.TierMarket:
		v = viewer{id: a.ID, market: true, scope: store.Scope{AreaIDs: au.Scope.MarketplaceAreaIDs()}}
	default:
		v.none = true
	}
	return v
}

// reads reports whether the viewer may READ a record of countryID in
// marketplace area areaID: covers() for GLOBAL and COUNTRY, the own area for
// MARKET. Never used on a write path.
func (v viewer) reads(countryID, areaID string) bool {
	if v.covers(countryID) {
		return true
	}
	return v.market && areaID != "" && slices.Contains(v.scope.AreaIDs, areaID)
}

// loadRead is load for the read routes (get, history): a MARKET viewer also
// reads its own area. 404 otherwise.
func (h *Handlers) loadRead(ctx context.Context, v viewer, id string) (store.Area, error) {
	if v.none || id == "" {
		return store.Area{}, errAreaNotFound
	}
	a, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Area{}, errAreaNotFound
	}
	if err != nil {
		return store.Area{}, err
	}
	if !v.reads(a.CountryID, a.ID) {
		return store.Area{}, errAreaNotFound
	}
	return a, nil
}

func (v viewer) covers(countryID string) bool {
	if v.none {
		return false
	}
	if v.scope.Global {
		return true
	}
	for _, id := range v.scope.CountryIDs {
		if id == countryID {
			return true
		}
	}
	return false
}

// load is the area by id when the viewer's scope covers its country; 404
// otherwise. The write paths use it, so a MARKET viewer never passes.
func (h *Handlers) load(ctx context.Context, v viewer, id string) (store.Area, error) {
	if v.none || id == "" {
		return store.Area{}, errAreaNotFound
	}
	a, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.Area{}, errAreaNotFound
	}
	if err != nil {
		return store.Area{}, err
	}
	if !v.covers(a.CountryID) {
		return store.Area{}, errAreaNotFound
	}
	return a, nil
}

// ---- presentation -----------------------------------------------------------

// StateOf derives the lifecycle state (§4.1).
func StateOf(a store.Area) string {
	switch {
	case a.RetiredAt != nil:
		return StateRetired
	case a.AuthorizedAt != nil:
		return StateAuthorized
	default:
		return StateDraft
	}
}

// Actions is what the viewer may do to the area now: the ERP renders these,
// never its own reading of the state.
type Actions struct {
	Edit         bool `json:"edit"`
	EditBoundary bool `json:"editBoundary"`
	EditPolicy   bool `json:"editPolicy"`
	Authorize    bool `json:"authorize"`
	Retire       bool `json:"retire"`
	Delete       bool `json:"delete"`
}

// ActionsFor is the lifecycle table (§4.1) for a viewer who may (or may
// not) write: a draft may be edited, authorized once it has a boundary, or
// deleted; an authorized area edited (boundary included, audited) or
// retired; a retired one nothing.
func ActionsFor(state string, hasBoundary, canWrite bool) Actions {
	if !canWrite {
		return Actions{}
	}
	switch state {
	case StateDraft:
		return Actions{Edit: true, EditBoundary: true, EditPolicy: true, Authorize: hasBoundary, Delete: true}
	case StateAuthorized:
		return Actions{Edit: true, EditBoundary: true, EditPolicy: true, Retire: true}
	}
	return Actions{}
}

type countryRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// Area is the API shape.
type Area struct {
	ID                              string          `json:"id"`
	CountryID                       string          `json:"countryId"`
	Country                         countryRef      `json:"country"`
	Name                            string          `json:"name"`
	PublicName                      string          `json:"publicName"`
	Slug                            string          `json:"slug"`
	Timezone                        string          `json:"timezone"`
	Boundaries                      json.RawMessage `json:"boundaries"`
	State                           string          `json:"state"`
	OutletRegistrationEnabled       bool            `json:"outletRegistrationEnabled"`
	ExternalPlatformDeliveryEnabled bool            `json:"externalPlatformDeliveryEnabled"`
	ExternalMerchantDeliveryEnabled bool            `json:"externalMerchantDeliveryEnabled"`
	AuthorizedAt                    *httpx.Time     `json:"authorizedAt"`
	AuthorizedByID                  *string         `json:"authorizedById"`
	RetiredAt                       *httpx.Time     `json:"retiredAt"`
	RetiredByID                     *string         `json:"retiredById"`
	CreatedAt                       httpx.Time      `json:"createdAt"`
	UpdatedAt                       httpx.Time      `json:"updatedAt"`
	Actions                         *Actions        `json:"actions,omitempty"`
}

func optTime(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func present(a store.Area, v *viewer) Area {
	b := json.RawMessage("null")
	if len(a.Boundaries) > 0 {
		b = a.Boundaries
	}
	out := Area{ID: a.ID, CountryID: a.CountryID, Country: countryRef{a.CountryID, a.CountryName, a.CountryCode},
		Name: a.Name, PublicName: a.PublicName, Slug: a.Slug, Timezone: a.Timezone, Boundaries: b, State: StateOf(a),
		OutletRegistrationEnabled:       a.OutletRegistrationEnabled,
		ExternalPlatformDeliveryEnabled: a.ExternalPlatformDeliveryEnabled,
		ExternalMerchantDeliveryEnabled: a.ExternalMerchantDeliveryEnabled,
		AuthorizedAt:                    optTime(a.AuthorizedAt), AuthorizedByID: optStr(a.AuthorizedByID),
		RetiredAt: optTime(a.RetiredAt), RetiredByID: optStr(a.RetiredByID),
		CreatedAt: httpx.Time(a.CreatedAt), UpdatedAt: httpx.Time(a.UpdatedAt.Time.UTC())}
	if v != nil {
		acts := ActionsFor(out.State, len(a.Boundaries) > 0, v.canWrite)
		out.Actions = &acts
	}
	return out
}

// ---- reads ------------------------------------------------------------------

var states = map[string]string{"": "", "all": "", "draft": StateDraft, "authorized": StateAuthorized, "retired": StateRetired}

// List serves GET …/marketplace-areas (?countryId=, ?state=draft|authorized|retired|all).
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	q := r.URL.Query()
	state, ok := states[strings.ToLower(q.Get("state"))]
	if !ok {
		return httpx.Validation(httpx.FieldError{Field: "state", Message: "state must be draft, authorized, retired or all"})
	}
	items := []Area{}
	if !v.none {
		rows, err := h.Store.List(r.Context(), v.scope, store.AreaFilter{CountryID: q.Get("countryId"), State: state})
		if err != nil {
			return err
		}
		for _, a := range rows {
			items = append(items, present(a, nil))
		}
	}
	return httpx.OK(w, struct {
		Items []Area `json:"items"`
		Total int    `json:"total"`
		// CanCreate: whether this viewer may create one at all (the write key and a
		// GLOBAL or COUNTRY scope; a MARKET admin writes no geography, slice 13),
		// so a client offers the action only when the write could succeed.
		CanCreate bool `json:"canCreate"`
	}{items, len(items), v.canWrite && !v.none && !v.market})
}

// Get serves GET …/marketplace-areas/{id}.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	a, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	return httpx.OK(w, present(a, &v))
}

// Revision is one history entry.
type Revision struct {
	ID        string          `json:"id"`
	Action    string          `json:"action"`
	Reason    *string         `json:"reason"`
	Snapshot  json.RawMessage `json:"snapshot"`
	Actor     revisionActor   `json:"actor"`
	CreatedAt httpx.Time      `json:"createdAt"`
}

type revisionActor struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// History serves GET …/marketplace-areas/{id}/history, newest first.
func (h *Handlers) History(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	a, err := h.loadRead(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := h.Store.Revisions(r.Context(), EntityType, a.ID)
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

// OSMPreview serves GET …/marketplace-areas/osm-preview?countryId=&q=: a
// boundary suggestion from OpenStreetMap inside a country the admin's scope
// covers (G-20: Express checked neither the reference nor the scope). data
// is null when nothing usable was found.
func (h *Handlers) OSMPreview(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	countryID := r.URL.Query().Get("countryId")
	var fields []httpx.FieldError
	if q == "" || len(q) > 200 {
		fields = append(fields, httpx.FieldError{Field: "q", Message: "q is required (at most 200 characters)"})
	}
	if countryID == "" {
		fields = append(fields, httpx.FieldError{Field: "countryId", Message: "countryId is required"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if !v.covers(countryID) {
		return errCountryNotFound
	}
	c, err := h.Store.Country(r.Context(), countryID)
	if errors.Is(err, database.ErrNotFound) {
		return errCountryNotFound
	}
	if err != nil {
		return err
	}
	if h.OSM == nil {
		return errOSMUnavailable
	}
	res, err := h.OSM.Search(r.Context(), q, strings.ToLower(c.Code))
	if errors.Is(err, osm.ErrUnavailable) {
		logger.FromContext(r.Context()).Warn("osm boundary search failed", "err", err.Error())
		return errOSMUnavailable
	}
	if err != nil {
		return err
	}
	return httpx.OK(w, res)
}

// AcknowledgeAreaChanged is the topic's handler until a consumer exists
// (ADR-0003 §9: an unhandled topic is dead-lettered).
func AcknowledgeAreaChanged(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info(TopicAreaChanged+" acknowledged (no consumer yet)", "outboxId", d.ID, "areaId", d.Key)
	return nil
}

var slugRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
