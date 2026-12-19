// Package cities serves City as a locality (Go ADR-0003 §2.3, §16; geography
// slice 11). A City is a named place used for addresses, municipal compliance
// and map centring: it is not the market (that is the MarketplaceArea) and it
// grants nothing. Geography is the only writer of "City".
//
//	GET   /api/admin/v1/geography/cities                      List   (?countryId=&status=&search=&sort=&dir=&page=&pageSize=)
//	POST  /api/admin/v1/geography/cities                      Create
//	GET   /api/admin/v1/geography/cities/leaderboard          Leaderboard (?countryId=): active cities by outlet count
//	GET   /api/admin/v1/geography/cities/{id}                 Get
//	PATCH /api/admin/v1/geography/cities/{id}                 Update (name, latitude, longitude; status is refused)
//	GET   /api/admin/v1/geography/cities/{id}/snapshot        Snapshot (outlets by status, document types)
//	POST  /api/admin/v1/geography/cities/{id}/activate        Activate
//	POST  /api/admin/v1/geography/cities/{id}/deactivate      Deactivate (a reason is required)
//
// There is no delete: the City is referenced by outlets, document types and
// admin scopes (several of them ON DELETE CASCADE).
//
// Scope (decision D1 of slice 11, ADR-0003 §7; slice 13 decision 5): GLOBAL
// sees every city, COUNTRY its country's, MARKET the ACTIVE cities of its
// area's country (a City is reference data and grants nothing). GLOBAL and
// COUNTRY write; a MARKET admin cannot (403 SCOPE_FORBIDDEN for a city it
// reads) and gets no outlet aggregates (leaderboard, snapshot). A city outside
// the scope is 404, the same bytes as an unknown id.
//
// Every write is one transaction: the City change and its AuditLog row. Every
// write but create is conditional on the expectedUpdatedAt the client read (409
// CONCURRENT_MODIFICATION). Names are unique per country ignoring case (409
// DUPLICATE_CITY). Go never writes a City's slug, code, timezone or boundary.
package cities

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Outlets is what the city routes read from Merchant Management, which owns
// outlets: Geography shows their counts beside a city and never reads "Outlet".
type Outlets interface {
	OutletCountsByCity(ctx context.Context, cityIDs []string) (map[string]int, error)
	OutletStatusCountsForCity(ctx context.Context, cityID string) (map[string]int, error)
}

// DocumentTypes is what the city snapshot reads from Compliance, which owns
// document types.
type DocumentTypes interface {
	DocumentTypeCountForCity(ctx context.Context, cityID string) (int, error)
}

// Handlers serves the routes.
type Handlers struct {
	Store         *store.Cities
	Outlets       Outlets
	DocumentTypes DocumentTypes
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// The refusals. Codes are API contract (the ERP branches on them).
var (
	errCityNotFound    = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "City not found")
	errCountryNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Country not found")
	errScopeForbidden  = httpx.NewError(http.StatusForbidden, "SCOPE_FORBIDDEN", "Operation beyond your current scope")
	errStale           = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION",
		"This city was changed by someone else just now. Reload and try again")
	errDuplicate = httpx.NewError(http.StatusConflict, "DUPLICATE_CITY",
		"A city with this name already exists in this country")
	errCountryInactive = httpx.NewError(http.StatusBadRequest, "COUNTRY_INACTIVE", "Cannot add a city to an inactive country")
	errAlreadyActive   = httpx.NewError(http.StatusBadRequest, "ALREADY_ACTIVE", "City is already active")
	errAlreadyInactive = httpx.NewError(http.StatusBadRequest, "ALREADY_INACTIVE", "City is already inactive")
)

// ---- scope ------------------------------------------------------------------

type viewer struct {
	id       string
	scope    store.Scope
	tier     iam.Tier
	canWrite bool // settings:geography:write
	none     bool // no valid scope
}

func viewerOf(r *http.Request) viewer {
	a, _ := iam.ActorFrom(r.Context())
	au, ok := iam.AdminAuthorityOf(a)
	if a == nil || !ok || !au.ScopeValid {
		return viewer{none: true}
	}
	args := au.Scope.Args()
	s := store.Scope{Global: args.Global, CountryIDs: args.CountryIDs}
	switch au.Scope.Tier() {
	case iam.TierGlobal, iam.TierCountry:
	case iam.TierMarket:
		s.MarketCountryIDs = []string{au.Scope.MarketCountryID()}
	default:
		return viewer{none: true}
	}
	return viewer{id: a.ID, tier: au.Scope.Tier(), canWrite: au.Permissions.Has(iam.PermSettingsGeographyWrite), scope: s}
}

// covers reports whether the city is inside the scope: GLOBAL all, COUNTRY its
// country's, MARKET its area's country's ACTIVE cities (as the list query).
func (v viewer) covers(c store.City) bool {
	switch {
	case v.none:
		return false
	case v.scope.Global:
		return true
	case slices.Contains(v.scope.CountryIDs, c.CountryID):
		return true
	}
	return slices.Contains(v.scope.MarketCountryIDs, c.CountryID) && c.Status == StatusActive
}

// aggregates reports whether the viewer may read outlet counts per city:
// GLOBAL or COUNTRY. They are country-level figures, not records of one
// market (slice 13 decision 4).
func (v viewer) aggregates() bool {
	return !v.none && (v.tier == iam.TierGlobal || v.tier == iam.TierCountry)
}

// writes reports whether the viewer's tier may write a city at all: GLOBAL or
// COUNTRY (D1). A MARKET admin only reads. The route policy has
// already required settings:geography:write; canWrite only shapes the actions
// the response offers.
func (v viewer) writes() bool {
	return !v.none && (v.tier == iam.TierGlobal || v.tier == iam.TierCountry)
}

func (v viewer) coversCountry(countryID string) bool {
	if v.none {
		return false
	}
	if v.scope.Global {
		return true
	}
	return slices.Contains(v.scope.CountryIDs, countryID)
}

// load is the city by id when the viewer's scope covers it; 404 otherwise,
// whether it is unknown or out of scope.
func (h *Handlers) load(ctx context.Context, v viewer, id string) (store.City, error) {
	if v.none || id == "" {
		return store.City{}, errCityNotFound
	}
	c, err := h.Store.Get(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return store.City{}, errCityNotFound
	}
	if err != nil {
		return store.City{}, err
	}
	if !v.covers(c) {
		return store.City{}, errCityNotFound
	}
	return c, nil
}

// loadForWrite is load, then the write gate: a MARKET admin (or one without
// settings:geography:write) may not write even a city it reads.
func (h *Handlers) loadForWrite(ctx context.Context, v viewer, id string) (store.City, error) {
	c, err := h.load(ctx, v, id)
	if err != nil {
		return c, err
	}
	if !v.writes() {
		return store.City{}, errScopeForbidden
	}
	return c, nil
}

// ---- presentation -----------------------------------------------------------

const (
	StatusActive   = "ACTIVE"
	StatusInactive = "INACTIVE"
)

type countryRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
	Slug string `json:"slug"`
}

// Actions is what the viewer may do to the city now: the ERP renders these.
type Actions struct {
	Edit       bool `json:"edit"`
	Activate   bool `json:"activate"`
	Deactivate bool `json:"deactivate"`
}

// City is the API shape: a locality. The deactivation fields describe an
// INACTIVE city's latest "city.deactivated" AuditLog row (slice 12, D1: the
// columns are gone); they are null for an ACTIVE city and when the audit does
// not explain the current state. Never invented.
type City struct {
	ID                   string      `json:"id"`
	CountryID            string      `json:"countryId"`
	Country              countryRef  `json:"country"`
	Name                 string      `json:"name"`
	Status               string      `json:"status"`
	Latitude             *float64    `json:"latitude"`
	Longitude            *float64    `json:"longitude"`
	OutletCount          *int        `json:"outletCount,omitempty"`
	CreatedByAdminID     *string     `json:"createdByAdminId"`
	DeactivatedAt        *httpx.Time `json:"deactivatedAt"`
	DeactivatedByAdminID *string     `json:"deactivatedByAdminId"`
	DeactivatedByName    *string     `json:"deactivatedByName"`
	DeactivationReason   *string     `json:"deactivationReason"`
	CreatedAt            httpx.Time  `json:"createdAt"`
	UpdatedAt            httpx.Time  `json:"updatedAt"`
	Actions              *Actions    `json:"actions,omitempty"`
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func present(c store.City, v viewer, outlets map[string]int) City {
	out := City{ID: c.ID, CountryID: c.CountryID,
		Country: countryRef{ID: c.CountryID, Name: c.CountryName, Code: c.CountryCode, Slug: c.CountrySlug},
		Name:    c.Name, Status: c.Status, Latitude: c.Latitude, Longitude: c.Longitude,
		CreatedByAdminID: optStr(c.CreatedByAdminID), DeactivatedByAdminID: optStr(c.DeactivatedByAdminID),
		DeactivatedByName: optStr(c.DeactivatedByName), DeactivationReason: optStr(c.DeactivationReason),
		CreatedAt: httpx.Time(c.CreatedAt), UpdatedAt: httpx.Time(c.UpdatedAt.Time.UTC())}
	if c.DeactivatedAt != nil {
		t := httpx.Time(*c.DeactivatedAt)
		out.DeactivatedAt = &t
	}
	if outlets != nil {
		n := outlets[c.ID]
		out.OutletCount = &n
	}
	w := v.writes() && v.canWrite
	out.Actions = &Actions{Edit: w, Activate: w && c.Status == StatusInactive, Deactivate: w && c.Status == StatusActive}
	return out
}

// ---- reads ------------------------------------------------------------------

const maxPageSize = 200

func intParam(q map[string][]string, name string, def, min, max int, fields *[]httpx.FieldError) int {
	vals := q[name]
	if len(vals) == 0 || vals[0] == "" {
		return def
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil || n < min || n > max {
		*fields = append(*fields, httpx.FieldError{Field: name,
			Message: name + " must be a whole number from " + strconv.Itoa(min) + " to " + strconv.Itoa(max)})
		return def
	}
	return n
}

type listResult struct {
	Items      []City `json:"items"`
	Total      int    `json:"total"`
	Page       int    `json:"page"`
	PageSize   int    `json:"pageSize"`
	TotalPages int    `json:"totalPages"`
	// CanCreate: whether this viewer may create one at all (the write key and a
	// GLOBAL or COUNTRY scope; a MARKET admin writes no geography, slice 13),
	// so a client offers the action only when the write could succeed.
	CanCreate bool `json:"canCreate"`
}

// List serves GET …/cities. Sorting by outletCount needs Merchant Management's
// counts, so that one sort reads every matching city of the scope (a country's
// cities are few) and pages in memory; name and status page in the database.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	q := r.URL.Query()
	var fields []httpx.FieldError
	status := strings.ToUpper(strings.TrimSpace(q.Get("status")))
	if status != "" && status != StatusActive && status != StatusInactive {
		fields = append(fields, httpx.FieldError{Field: "status", Message: "status must be ACTIVE or INACTIVE"})
	}
	sortBy := strings.TrimSpace(q.Get("sort"))
	switch sortBy {
	case "":
		sortBy = "name"
	case "name", "status", "outletCount":
	default:
		fields = append(fields, httpx.FieldError{Field: "sort", Message: "sort must be name, status or outletCount"})
	}
	dir := strings.ToLower(strings.TrimSpace(q.Get("dir")))
	if dir != "" && dir != "asc" && dir != "desc" {
		fields = append(fields, httpx.FieldError{Field: "dir", Message: "dir must be asc or desc"})
	}
	page := intParam(q, "page", 1, 1, 1_000_000, &fields)
	pageSize := intParam(q, "pageSize", 10, 1, maxPageSize, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	desc := dir == "desc"
	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > maxName {
		search = string([]rune(search)[:maxName])
	}
	res := listResult{Items: []City{}, Page: page, PageSize: pageSize,
		CanCreate: v.canWrite && (v.tier == iam.TierGlobal || v.tier == iam.TierCountry)}
	if v.none {
		return httpx.OK(w, res)
	}
	f := store.CityFilter{CountryID: strings.TrimSpace(q.Get("countryId")), Status: status, Search: search,
		Sort: sortBy, Descending: desc}
	ctx := r.Context()
	var rows []store.City
	var counts map[string]int
	var err error
	if sortBy == "outletCount" {
		f.Sort = "name"
		f.Descending = false
		if rows, res.Total, err = h.Store.List(ctx, v.scope, f); err != nil {
			return err
		}
		if counts, err = h.Outlets.OutletCountsByCity(ctx, ids(rows)); err != nil {
			return err
		}
		sort.SliceStable(rows, func(i, j int) bool {
			a, b := counts[rows[i].ID], counts[rows[j].ID]
			if desc {
				return a > b
			}
			return a < b
		})
		lo := min((page-1)*pageSize, len(rows))
		hi := min(lo+pageSize, len(rows))
		rows = rows[lo:hi]
	} else {
		f.Skip, f.Take = (page-1)*pageSize, pageSize
		if rows, res.Total, err = h.Store.List(ctx, v.scope, f); err != nil {
			return err
		}
		if counts, err = h.Outlets.OutletCountsByCity(ctx, ids(rows)); err != nil {
			return err
		}
	}
	if counts == nil {
		counts = map[string]int{}
	}
	for _, c := range rows {
		res.Items = append(res.Items, present(c, v, counts))
	}
	res.TotalPages = (res.Total + pageSize - 1) / pageSize
	return httpx.OK(w, res)
}

func ids(rows []store.City) []string {
	out := make([]string, len(rows))
	for i, c := range rows {
		out[i] = c.ID
	}
	return out
}

// Get serves GET …/cities/{id}.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	c, err := h.load(r.Context(), v, r.PathValue("id"))
	if err != nil {
		return err
	}
	counts, err := h.Outlets.OutletCountsByCity(r.Context(), []string{c.ID})
	if err != nil {
		return err
	}
	if counts == nil {
		counts = map[string]int{}
	}
	return httpx.OK(w, present(c, v, counts))
}

// LeaderboardEntry ranks an active city by its outlets.
type LeaderboardEntry struct {
	CityID string `json:"cityId"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

// Leaderboard serves GET …/cities/leaderboard?countryId=: the country's ACTIVE
// cities inside the caller's scope, most outlets first (every one; the ERP
// shows the top). A country outside the scope is an empty list.
func (h *Handlers) Leaderboard(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	countryID := strings.TrimSpace(r.URL.Query().Get("countryId"))
	if countryID == "" {
		return httpx.Validation(httpx.FieldError{Field: "countryId", Message: "countryId is required"})
	}
	out := []LeaderboardEntry{}
	if !v.aggregates() {
		return httpx.OK(w, out)
	}
	ctx := r.Context()
	rows, _, err := h.Store.List(ctx, v.scope, store.CityFilter{CountryID: countryID, Status: StatusActive, Sort: "name"})
	if err != nil {
		return err
	}
	counts, err := h.Outlets.OutletCountsByCity(ctx, ids(rows))
	if err != nil {
		return err
	}
	for _, c := range rows {
		out = append(out, LeaderboardEntry{CityID: c.ID, Name: c.Name, Count: counts[c.ID]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return httpx.OK(w, out)
}

type snapshot struct {
	Outlets struct {
		Total     int `json:"total"`
		Active    int `json:"active"`
		Suspended int `json:"suspended"`
		Banned    int `json:"banned"`
	} `json:"outlets"`
	DocumentTypes int `json:"documentTypes"`
}

// Snapshot serves GET …/cities/{id}/snapshot: the city's outlets by admin
// status (Merchant Management's count; the total includes every status) and
// the document types scoped to it (Compliance's count).
func (h *Handlers) Snapshot(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	ctx := r.Context()
	c, err := h.load(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	if !v.aggregates() {
		return errScopeForbidden
	}
	byStatus, err := h.Outlets.OutletStatusCountsForCity(ctx, c.ID)
	if err != nil {
		return err
	}
	docs, err := h.DocumentTypes.DocumentTypeCountForCity(ctx, c.ID)
	if err != nil {
		return err
	}
	var s snapshot
	for _, n := range byStatus {
		s.Outlets.Total += n
	}
	s.Outlets.Active, s.Outlets.Suspended, s.Outlets.Banned = byStatus["ACTIVE"], byStatus["SUSPENDED"], byStatus["BANNED"]
	s.DocumentTypes = docs
	return httpx.OK(w, s)
}

// ---- writes -----------------------------------------------------------------

const (
	maxName   = 120
	maxReason = 500
)

type createBody struct {
	CountryID string   `json:"countryId"`
	Name      string   `json:"name"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type updateBody struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	Name              *string     `json:"name"`
	Latitude          *float64    `json:"latitude"`
	Longitude         *float64    `json:"longitude"`
	// Status is never patchable (G-7): it is read only to refuse it.
	Status *string `json:"status"`
}

type transitionBody struct {
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	Reason            string      `json:"reason"`
}

func checkName(v string, fields *[]httpx.FieldError) string {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > maxName {
		*fields = append(*fields, httpx.FieldError{Field: "name", Message: "name is required (at most 120 characters)"})
	}
	return v
}

// checkCentre validates the optional map centre: both or neither, in range.
func checkCentre(lat, lng *float64, fields *[]httpx.FieldError) {
	if (lat == nil) != (lng == nil) {
		*fields = append(*fields, httpx.FieldError{Field: "latitude", Message: "latitude and longitude are set together"})
		return
	}
	if lat != nil && (*lat < -90 || *lat > 90) {
		*fields = append(*fields, httpx.FieldError{Field: "latitude", Message: "latitude must be between -90 and 90"})
	}
	if lng != nil && (*lng < -180 || *lng > 180) {
		*fields = append(*fields, httpx.FieldError{Field: "longitude", Message: "longitude must be between -180 and 180"})
	}
}

func expected(t *httpx.Time, fields *[]httpx.FieldError) store.Version {
	if t == nil {
		*fields = append(*fields, httpx.FieldError{Field: "expectedUpdatedAt",
			Message: "expectedUpdatedAt is required: the updatedAt you last read"})
		return store.Version{}
	}
	return pgtype.Timestamp{Time: time.Time(*t).UTC(), Valid: true}
}

// commit runs the write and its audit row in one transaction and maps the
// store's refusals.
func (h *Handlers) commit(ctx context.Context, fn func(tx *store.CityTx) error) error {
	err := h.Store.Write(ctx, fn)
	switch {
	case errors.Is(err, store.ErrStale):
		return errStale
	case errors.Is(err, store.ErrNameTaken):
		return errDuplicate
	case errors.Is(err, store.ErrCountryInactive):
		return errCountryInactive
	}
	return err
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, v viewer, id string, status int, msg string) error {
	c, err := h.Store.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.Success(w, status, msg, present(c, v, nil))
}

// Create serves POST …/cities: an ACTIVE city with a name and an optional map
// centre, in a country inside the caller's scope.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	ctx := r.Context()
	if v.none || !v.writes() {
		if v.none {
			return errCountryNotFound
		}
		return errScopeForbidden
	}
	var b createBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	name := checkName(b.Name, &fields)
	checkCentre(b.Latitude, b.Longitude, &fields)
	countryID := strings.TrimSpace(b.CountryID)
	if countryID == "" {
		fields = append(fields, httpx.FieldError{Field: "countryId", Message: "countryId is required"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if !v.coversCountry(countryID) {
		return errCountryNotFound
	}
	country, err := h.Store.Country(ctx, countryID)
	if errors.Is(err, database.ErrNotFound) {
		return errCountryNotFound
	}
	if err != nil {
		return err
	}
	now := h.now()
	var id string
	err = h.commit(ctx, func(tx *store.CityTx) error {
		// Inside the transaction and under a share lock on the country row, so
		// the country cannot be deactivated between this check and the insert.
		if err := tx.RequireActiveCountry(ctx, country.ID); err != nil {
			return err
		}
		if err := tx.CheckName(ctx, country.ID, name, ""); err != nil {
			return err
		}
		var err error
		if id, err = tx.Insert(ctx, country.ID, name, b.Latitude, b.Longitude, v.id, now); err != nil {
			return err
		}
		return tx.Audit(ctx, v.id, "city.created", id,
			map[string]any{"after": map[string]any{"name": name, "countryId": country.ID, "latitude": b.Latitude, "longitude": b.Longitude}},
			nil, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, id, http.StatusCreated, "City created")
}

// Update serves PATCH …/cities/{id}: the name and the map centre. status is
// refused (G-7): activate and deactivate are their own routes.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	ctx := r.Context()
	c, err := h.loadForWrite(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b updateBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	if b.Status != nil {
		fields = append(fields, httpx.FieldError{Field: "status",
			Message: "status cannot be changed here: use the activate and deactivate actions"})
	}
	exp := expected(b.ExpectedUpdatedAt, &fields)
	var name *string
	if b.Name != nil {
		n := checkName(*b.Name, &fields)
		name = &n
	}
	checkCentre(b.Latitude, b.Longitude, &fields)
	if b.Name == nil && b.Latitude == nil && b.Longitude == nil && b.Status == nil {
		fields = append(fields, httpx.FieldError{Message: "name, or latitude and longitude, is required"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	now := h.now()
	err = h.commit(ctx, func(tx *store.CityTx) error {
		if name != nil {
			if err := tx.CheckName(ctx, c.CountryID, *name, c.ID); err != nil {
				return err
			}
		}
		if err := tx.Update(ctx, c.ID, exp, now, name, b.Latitude, b.Longitude); err != nil {
			return err
		}
		return tx.Audit(ctx, v.id, "city.updated", c.ID,
			map[string]any{
				"before": map[string]any{"name": c.Name, "latitude": c.Latitude, "longitude": c.Longitude},
				"after":  map[string]any{"name": name, "latitude": b.Latitude, "longitude": b.Longitude},
			}, nil, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, c.ID, http.StatusOK, "City updated")
}

// Activate serves POST …/cities/{id}/activate.
func (h *Handlers) Activate(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	ctx := r.Context()
	c, err := h.loadForWrite(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b transitionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if c.Status == StatusActive {
		return errAlreadyActive
	}
	now := h.now()
	err = h.commit(ctx, func(tx *store.CityTx) error {
		if err := tx.Activate(ctx, c.ID, exp, now); err != nil {
			return err
		}
		return tx.Audit(ctx, v.id, "city.activated", c.ID,
			map[string]any{"before": map[string]any{"status": StatusInactive}, "after": map[string]any{"status": StatusActive}},
			nil, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, c.ID, http.StatusOK, "City activated")
}

// Deactivate serves POST …/cities/{id}/deactivate. A reason is required; it is
// kept in the AuditLog row of the same transaction and, until slice 12 drops
// the legacy columns, on the City for the ERP's deactivated list.
func (h *Handlers) Deactivate(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	ctx := r.Context()
	c, err := h.loadForWrite(ctx, v, r.PathValue("id"))
	if err != nil {
		return err
	}
	var b transitionBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	var fields []httpx.FieldError
	exp := expected(b.ExpectedUpdatedAt, &fields)
	reason := strings.TrimSpace(b.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxReason {
		fields = append(fields, httpx.FieldError{Field: "reason", Message: "reason is required (at most 500 characters)"})
	}
	if len(fields) > 0 {
		return httpx.Validation(fields...)
	}
	if c.Status == StatusInactive {
		return errAlreadyInactive
	}
	byStatus, err := h.Outlets.OutletStatusCountsForCity(ctx, c.ID)
	if err != nil {
		return err
	}
	now := h.now()
	err = h.commit(ctx, func(tx *store.CityTx) error {
		if err := tx.Deactivate(ctx, c.ID, exp, now); err != nil {
			return err
		}
		return tx.Audit(ctx, v.id, "city.deactivated", c.ID,
			map[string]any{"before": map[string]any{"status": StatusActive}, "after": map[string]any{"status": StatusInactive}},
			map[string]any{"reason": reason, "activeOutletCount": byStatus["ACTIVE"]}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, v, c.ID, http.StatusOK, "City deactivated")
}
