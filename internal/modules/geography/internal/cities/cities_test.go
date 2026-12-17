package cities

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the city routes (geography slice 11) against a migrated
// database: skip without DATABASE_URL; every row is written inside one
// transaction that is always rolled back. Merchant Management's and
// Compliance's counts are stubs.

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

type stubs struct {
	outlets  map[string]int            // by city
	byStatus map[string]map[string]int // by city, then admin status
	docs     map[string]int
}

func (s *stubs) OutletCountsByCity(_ context.Context, ids []string) (map[string]int, error) {
	out := map[string]int{}
	for _, id := range ids {
		if n, ok := s.outlets[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}
func (s *stubs) OutletStatusCountsForCity(_ context.Context, id string) (map[string]int, error) {
	return s.byStatus[id], nil
}
func (s *stubs) DocumentTypeCountForCity(_ context.Context, id string) (int, error) {
	return s.docs[id], nil
}

type fx struct {
	t                                  *testing.T
	tx                                 pgx.Tx
	h                                  *Handlers
	stubs                              *stubs
	actor                              string
	countryA, countryB, countryOff     string // A and B are ACTIVE; Off is INACTIVE
	alpha, beta, gamma                 string // alpha, beta in A; gamma in B
	alphaUpdatedAt, betaUpdatedAt      time.Time
	legacySlug, legacyTimezone, legacy string
}

var now0 = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

func newFx(t *testing.T) *fx {
	tx := testTx(t)
	ctx := context.Background()
	f := &fx{t: t, tx: tx, stubs: &stubs{outlets: map[string]int{}, byStatus: map[string]map[string]int{}, docs: map[string]int{}}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('cities@geo.test', 'Cy', 'Ty') RETURNING "id"`).Scan(&f.actor))
	// Codes QM-QZ are ISO 3166 user-assigned: never a real country, so they cannot
	// collide with seeded data. Other test packages use QX, QY and QZ; the unique
	// index would make parallel packages wait on each other, so these stay distinct.
	country := func(name, code, slug, status string, dst *string) {
		must(tx.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status", "updatedAt")
			VALUES ($1, $2, 'KES', '+999', $3, $4::"GeoStatus", '2026-01-01T00:00:00Z') RETURNING "id"`, name, code, slug, status).Scan(dst))
	}
	country("Cities A", "QM", "cities-a", "ACTIVE", &f.countryA)
	country("Cities B", "QN", "cities-b", "ACTIVE", &f.countryB)
	country("Cities Off", "QP", "cities-off", "INACTIVE", &f.countryOff)
	// A city as Express made it: with the legacy slug, code and timezone, which
	// Go must leave alone. Its updatedAt is fixed so a stale write is testable.
	city := func(country, name, slug string, dst *string, at *time.Time) {
		must(tx.QueryRow(ctx, `INSERT INTO "City" ("name", "slug", "code", "countryId", "timezone", "status", "createdAt", "updatedAt")
			VALUES ($1, $2, upper($2), $3, 'Africa/Nairobi', 'ACTIVE', '2026-01-01T00:00:00Z', '2026-06-01T00:00:00Z') RETURNING "id", "updatedAt"`,
			name, slug, country).Scan(dst, at))
	}
	city(f.countryA, "Alpha", "cities-alpha", &f.alpha, &f.alphaUpdatedAt)
	city(f.countryA, "Beta", "cities-beta", &f.beta, &f.betaUpdatedAt)
	var unused time.Time
	city(f.countryB, "Gamma", "cities-gamma", &f.gamma, &unused)
	f.legacy, f.legacySlug, f.legacyTimezone = f.alpha, "cities-alpha", "Africa/Nairobi"
	f.h = &Handlers{Store: store.NewCities(tx), Outlets: f.stubs, DocumentTypes: f.stubs,
		Now: func() time.Time { return now0 }}
	return f
}

type result struct {
	Status  int
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Raw     string
}

// call runs one handler as admin (the id of f.actor unless asId is set) with
// the given scope and the geography write permission.
func (f *fx) call(scope iam.Scope, route, id, query, body string) result {
	f.t.Helper()
	return f.callAs(f.actor, scope, route, id, query, body)
}

func (f *fx) callAs(adminID string, scope iam.Scope, route, id, query, body string) result {
	f.t.Helper()
	var h httpx.HandlerFunc
	method := "POST"
	switch route {
	case "list":
		h, method = f.h.List, "GET"
	case "get":
		h, method = f.h.Get, "GET"
	case "leaderboard":
		h, method = f.h.Leaderboard, "GET"
	case "snapshot":
		h, method = f.h.Snapshot, "GET"
	case "create":
		h = f.h.Create
	case "update":
		h, method = f.h.Update, "PATCH"
	case "activate":
		h = f.h.Activate
	case "deactivate":
		h = f.h.Deactivate
	default:
		f.t.Fatalf("route %q", route)
	}
	url := "/api/admin/v1/geography/cities"
	if query != "" {
		url += "?" + query
	}
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, url, nil)
	}
	req.SetPathValue("id", id)
	req = req.WithContext(admintest.WithAdminPermissions(req.Context(), adminID, scope,
		iam.PermSettingsGeographyRead, iam.PermSettingsGeographyWrite))
	rec := httptest.NewRecorder()
	if err := h(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var out result
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	out.Status, out.Raw = rec.Code, rec.Body.String()
	return out
}

func (f *fx) want(r result, status int, code string) {
	f.t.Helper()
	if r.Status != status || r.Code != code {
		f.t.Fatalf("got %d %q (%s), want %d %q", r.Status, r.Code, r.Message, status, code)
	}
}

type cityRow struct {
	Name, Status                         string
	Slug, Code, Timezone                 *string
	Latitude, Longitude                  *float64
	UpdatedAt                            time.Time
	DeactivatedAt                        *time.Time
	DeactivatedBy, DeactivationReason    *string
	CreatedBy                            *string
	Audits                               int
	LastAction, LastMetadata, LastChange string
}

func (f *fx) row(id string) cityRow {
	f.t.Helper()
	var c cityRow
	err := f.tx.QueryRow(context.Background(), `SELECT "name", "status"::text, "slug", "code", "timezone", "latitude", "longitude", "updatedAt",
		"deactivatedAt", "deactivatedByAdminId", "deactivationReason", "createdByAdminId",
		(SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id"),
		coalesce((SELECT "action" FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), ''),
		coalesce((SELECT "metadata"::text FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), ''),
		coalesce((SELECT "changes"::text FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), '')
		FROM "City" c WHERE "id" = $1`, id).Scan(&c.Name, &c.Status, &c.Slug, &c.Code, &c.Timezone, &c.Latitude, &c.Longitude, &c.UpdatedAt,
		&c.DeactivatedAt, &c.DeactivatedBy, &c.DeactivationReason, &c.CreatedBy, &c.Audits, &c.LastAction, &c.LastMetadata, &c.LastChange)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// actions are the actions of a city's AuditLog rows (the fixed test clock gives
// every row of a test the same createdAt, so "the last one" is not defined).
func (f *fx) actions(id string) map[string]int {
	f.t.Helper()
	rows, err := f.tx.Query(context.Background(), `SELECT "action" FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = $1`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			f.t.Fatal(err)
		}
		out[a]++
	}
	return out
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

type cityOut struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	CountryID   string  `json:"countryId"`
	OutletCount *int    `json:"outletCount"`
	UpdatedAt   string  `json:"updatedAt"`
	Actions     Actions `json:"actions"`
	DeactBy     *string `json:"deactivatedByName"`
}

type listOut struct {
	Items                             []cityOut `json:"items"`
	Total, Page, PageSize, TotalPages int
}

func decodeList(t *testing.T, r result) listOut {
	t.Helper()
	var l listOut
	if err := json.Unmarshal(r.Data, &l); err != nil {
		t.Fatalf("%v: %s", err, r.Raw)
	}
	return l
}

func names(l listOut) []string {
	out := []string{}
	for _, c := range l.Items {
		out = append(out, c.Name)
	}
	return out
}

// ---- scope (G-1..G-4, D1) -----------------------------------------------------

func TestScopeMatrixReads(t *testing.T) {
	f := newFx(t)
	global, countryA, cityAlpha := iam.GlobalScope, iam.CountryScope(f.countryA), iam.CityScope(f.alpha, f.countryA)

	// GLOBAL sees both countries' cities; COUNTRY its own country's; CITY its own city.
	r := f.call(global, "list", "", "countryId="+f.countryA, "")
	f.want(r, 200, "")
	if got := names(decodeList(t, r)); strings.Join(got, ",") != "Alpha,Beta" {
		t.Fatalf("global country A: %v", got)
	}
	if got := names(decodeList(t, f.call(global, "list", "", "countryId="+f.countryB, ""))); strings.Join(got, ",") != "Gamma" {
		t.Fatalf("global country B: %v", got)
	}
	if got := names(decodeList(t, f.call(countryA, "list", "", "", ""))); strings.Join(got, ",") != "Alpha,Beta" {
		t.Fatalf("country A admin, no filter: %v", got)
	}
	if got := names(decodeList(t, f.call(countryA, "list", "", "countryId="+f.countryB, ""))); len(got) != 0 {
		t.Fatalf("country A admin must see nothing of B: %v", got)
	}
	l := decodeList(t, f.call(cityAlpha, "list", "", "", ""))
	if strings.Join(names(l), ",") != "Alpha" || l.Total != 1 {
		t.Fatalf("a CITY admin must see its own city only: %v total %d", names(l), l.Total)
	}
	if got := names(decodeList(t, f.call(cityAlpha, "list", "", "countryId="+f.countryA+"&search=beta", ""))); len(got) != 0 {
		t.Fatalf("a CITY admin searching another city: %v", got)
	}

	// Get: in scope 200; out of scope or unknown 404 with identical bytes.
	f.want(f.call(cityAlpha, "get", f.alpha, "", ""), 200, "")
	f.want(f.call(countryA, "get", f.beta, "", ""), 200, "")
	unknown := f.call(cityAlpha, "get", "00000000-0000-0000-0000-000000000000", "", "")
	f.want(unknown, 404, "NOT_FOUND")
	for _, c := range []struct {
		scope iam.Scope
		id    string
	}{{cityAlpha, f.beta}, {cityAlpha, f.gamma}, {countryA, f.gamma}, {iam.NoScope, f.alpha}} {
		r := f.call(c.scope, "get", c.id, "", "")
		f.want(r, 404, "NOT_FOUND")
		if r.Raw != unknown.Raw {
			t.Fatalf("out-of-scope 404 differs from the unknown 404:\n%s\n%s", r.Raw, unknown.Raw)
		}
		// The same on every id route.
		for _, route := range []string{"snapshot"} {
			f.want(f.call(c.scope, route, c.id, "", ""), 404, "NOT_FOUND")
		}
	}
	// A CITY admin's snapshot and leaderboard are its own.
	f.want(f.call(cityAlpha, "snapshot", f.alpha, "", ""), 200, "")
	f.stubs.outlets[f.alpha], f.stubs.outlets[f.beta] = 2, 5
	r = f.call(cityAlpha, "leaderboard", "", "countryId="+f.countryA, "")
	f.want(r, 200, "")
	if strings.Contains(r.Raw, "Beta") || !strings.Contains(r.Raw, "Alpha") {
		t.Fatalf("a CITY admin's leaderboard must hold its city only: %s", r.Raw)
	}
}

func TestCityTierCannotWrite(t *testing.T) {
	f := newFx(t)
	own, countryA := iam.CityScope(f.alpha, f.countryA), iam.CountryScope(f.countryA)
	before := f.row(f.alpha)
	body := `{"expectedUpdatedAt":"` + ts(f.alphaUpdatedAt) + `","name":"Renamed","reason":"x"}`

	f.want(f.call(own, "create", "", "", `{"countryId":"`+f.countryA+`","name":"Newtown"}`), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "update", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "deactivate", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "activate", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	// Another city is simply not there for a CITY admin, writes included.
	unknown := f.call(own, "update", "00000000-0000-0000-0000-000000000000", "", body)
	for _, route := range []string{"update", "activate", "deactivate"} {
		r := f.call(own, route, f.beta, "", body)
		f.want(r, 404, "NOT_FOUND")
		if r.Raw != unknown.Raw {
			t.Fatalf("%s: out-of-scope 404 differs from unknown: %s vs %s", route, r.Raw, unknown.Raw)
		}
	}
	// A COUNTRY admin cannot write another country's city.
	f.want(f.call(countryA, "update", f.gamma, "", body), 404, "NOT_FOUND")
	f.want(f.call(countryA, "create", "", "", `{"countryId":"`+f.countryB+`","name":"Newtown"}`), 404, "NOT_FOUND")
	f.want(f.call(iam.NoScope, "create", "", "", `{"countryId":"`+f.countryA+`","name":"Newtown"}`), 403, "SCOPE_FORBIDDEN")

	if after := f.row(f.alpha); after.Name != before.Name || !after.UpdatedAt.Equal(before.UpdatedAt) || after.Audits != 0 {
		t.Fatalf("a refused write changed the city: %+v", after)
	}
}

// ---- create -------------------------------------------------------------------

func TestCreate(t *testing.T) {
	f := newFx(t)
	global := iam.GlobalScope
	r := f.call(global, "create", "", "", `{"countryId":"`+f.countryA+`","name":"  Delta  ","latitude":-1.28,"longitude":36.82}`)
	f.want(r, 201, "")
	var c cityOut
	if err := json.Unmarshal(r.Data, &c); err != nil || c.Name != "Delta" || c.Status != "ACTIVE" || c.CountryID != f.countryA {
		t.Fatalf("%v %s", err, r.Raw)
	}
	row := f.row(c.ID)
	if row.Slug != nil || row.Code != nil || row.Timezone != nil {
		t.Fatalf("Go wrote a legacy slug, code or timezone: %+v", row)
	}
	if row.Latitude == nil || *row.Latitude != -1.28 || row.CreatedBy == nil || *row.CreatedBy != f.actor {
		t.Fatalf("row %+v", row)
	}
	if !row.UpdatedAt.Equal(now0) {
		t.Fatalf("updatedAt not set by the write: %v", row.UpdatedAt)
	}
	if row.Audits != 1 || row.LastAction != "city.created" {
		t.Fatalf("audit %+v", row)
	}
	// A COUNTRY admin creates in its own country, in the name's own case.
	f.want(f.call(iam.CountryScope(f.countryB), "create", "", "", `{"countryId":"`+f.countryB+`","name":"Delta"}`), 201, "")

	// Validation: every problem, no row.
	for _, body := range []string{
		`{"countryId":"` + f.countryA + `","name":""}`,
		`{"countryId":"` + f.countryA + `","name":"` + strings.Repeat("x", 121) + `"}`,
		`{"name":"No Country"}`,
		`{"countryId":"` + f.countryA + `","name":"Half","latitude":1}`,
		`{"countryId":"` + f.countryA + `","name":"Far","latitude":91,"longitude":0}`,
		`{"countryId":"` + f.countryA + `","name":"Far","latitude":0,"longitude":181}`,
	} {
		f.want(f.call(global, "create", "", "", body), 400, "VALIDATION_ERROR")
	}
	f.want(f.call(global, "create", "", "", `{"countryId":"no-such-country","name":"Ghost"}`), 404, "NOT_FOUND")
}

// A city is never added to a country that is not ACTIVE (Express refused it with
// 400 COUNTRY_INACTIVE; the check moved with the write). Authorization and
// validation answer first, and a refused create leaves no row and no audit.
func TestCreateRefusesAnInactiveCountry(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	global := iam.GlobalScope
	body := `{"countryId":"` + f.countryOff + `","name":"Nowhere"}`
	count := func() (cities, audits int) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(f.tx.QueryRow(ctx, `SELECT count(*) FROM "City" WHERE "countryId" = $1`, f.countryOff).Scan(&cities))
		must(f.tx.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action" = 'city.created' AND "changes"->'after'->>'countryId' = $1`, f.countryOff).Scan(&audits))
		return
	}

	// GLOBAL and COUNTRY admins are refused the same way.
	f.want(f.call(global, "create", "", "", body), 400, "COUNTRY_INACTIVE")
	f.want(f.call(iam.CountryScope(f.countryOff), "create", "", "", body), 400, "COUNTRY_INACTIVE")
	if c, a := count(); c != 0 || a != 0 {
		t.Fatalf("a refused create left %d cities and %d audit rows", c, a)
	}

	// What still answers first: scope (a CITY tier is forbidden, a foreign
	// country is the same 404 as an unknown one) and validation.
	f.want(f.call(iam.CityScope(f.alpha, f.countryA), "create", "", "", body), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(iam.CountryScope(f.countryA), "create", "", "", body), 404, "NOT_FOUND")
	f.want(f.call(global, "create", "", "", `{"countryId":"`+f.countryOff+`","name":""}`), 400, "VALIDATION_ERROR")
	f.want(f.call(global, "create", "", "", `{"countryId":"no-such-country","name":"Ghost"}`), 404, "NOT_FOUND")

	// The same request succeeds once the country is ACTIVE (and an ACTIVE country
	// already accepts it: TestCreate).
	if _, err := f.tx.Exec(ctx, `UPDATE "Country" SET "status" = 'ACTIVE', "updatedAt" = now() WHERE "id" = $1`, f.countryOff); err != nil {
		t.Fatal(err)
	}
	f.want(f.call(global, "create", "", "", body), 201, "")
	if c, a := count(); c != 1 || a != 1 {
		t.Fatalf("after activation: %d cities, %d audit rows", c, a)
	}
}

func TestDuplicateNamesAreRefusedIgnoringCase(t *testing.T) {
	f := newFx(t)
	g := iam.GlobalScope
	for _, name := range []string{"Alpha", "alpha", "ALPHA", " aLpHa "} {
		f.want(f.call(g, "create", "", "", `{"countryId":"`+f.countryA+`","name":"`+name+`"}`), 409, "DUPLICATE_CITY")
	}
	// The same name in another country is fine.
	f.want(f.call(g, "create", "", "", `{"countryId":"`+f.countryB+`","name":"Alpha"}`), 201, "")
	// Rename onto another city's name, in another case: refused.
	f.want(f.call(g, "update", f.beta, "", `{"expectedUpdatedAt":"`+ts(f.betaUpdatedAt)+`","name":"ALPHA"}`), 409, "DUPLICATE_CITY")
	if f.row(f.beta).Name != "Beta" {
		t.Fatal("the refused rename was written")
	}
	// A city may change its own name's case.
	f.want(f.call(g, "update", f.beta, "", `{"expectedUpdatedAt":"`+ts(f.betaUpdatedAt)+`","name":"BETA"}`), 200, "")
}

// ---- update -------------------------------------------------------------------

func TestUpdate(t *testing.T) {
	f := newFx(t)
	g := iam.GlobalScope
	exp := ts(f.alphaUpdatedAt)

	// status is never patchable (G-7), alone or beside a valid field.
	for _, body := range []string{
		`{"expectedUpdatedAt":"` + exp + `","status":"INACTIVE"}`,
		`{"expectedUpdatedAt":"` + exp + `","name":"Renamed","status":"ACTIVE"}`,
	} {
		r := f.call(g, "update", f.alpha, "", body)
		f.want(r, 400, "VALIDATION_ERROR")
		if !strings.Contains(r.Raw, "status") {
			t.Fatalf("the refusal must name status: %s", r.Raw)
		}
	}
	if row := f.row(f.alpha); row.Name != "Alpha" || row.Status != "ACTIVE" || row.Audits != 0 {
		t.Fatalf("a refused status patch wrote: %+v", row)
	}
	// An expectedUpdatedAt is required; an empty change is refused.
	f.want(f.call(g, "update", f.alpha, "", `{"name":"Renamed"}`), 400, "VALIDATION_ERROR")
	f.want(f.call(g, "update", f.alpha, "", `{"expectedUpdatedAt":"`+exp+`"}`), 400, "VALIDATION_ERROR")

	// A stale write is 409 and writes nothing.
	stale := ts(f.alphaUpdatedAt.Add(-time.Second))
	f.want(f.call(g, "update", f.alpha, "", `{"expectedUpdatedAt":"`+stale+`","name":"Renamed"}`), 409, "CONCURRENT_MODIFICATION")
	if row := f.row(f.alpha); row.Name != "Alpha" || row.Audits != 0 || !row.UpdatedAt.Equal(f.alphaUpdatedAt) {
		t.Fatalf("a stale write changed the city: %+v", row)
	}

	// The write: name and centre, the legacy columns untouched, updatedAt moved,
	// one audit row; the old version is now stale.
	r := f.call(g, "update", f.alpha, "", `{"expectedUpdatedAt":"`+exp+`","name":"Alpha Prime","latitude":1.5,"longitude":2.5}`)
	f.want(r, 200, "")
	row := f.row(f.alpha)
	if row.Name != "Alpha Prime" || row.Latitude == nil || *row.Latitude != 1.5 || !row.UpdatedAt.Equal(now0) {
		t.Fatalf("row %+v", row)
	}
	if row.Slug == nil || *row.Slug != f.legacySlug || row.Timezone == nil || *row.Timezone != f.legacyTimezone || row.Code == nil {
		t.Fatalf("Go changed a legacy slug, code or timezone: %+v", row)
	}
	if row.Audits != 1 || row.LastAction != "city.updated" {
		t.Fatalf("audit %+v", row)
	}
	f.want(f.call(g, "update", f.alpha, "", `{"expectedUpdatedAt":"`+exp+`","name":"Again"}`), 409, "CONCURRENT_MODIFICATION")
}

// ---- activate and deactivate ---------------------------------------------------

func TestDeactivateAndActivate(t *testing.T) {
	f := newFx(t)
	g := iam.GlobalScope
	exp := ts(f.betaUpdatedAt)
	f.stubs.byStatus[f.beta] = map[string]int{"ACTIVE": 3, "SUSPENDED": 1}

	// A reason is required, stale is 409, active cannot be activated.
	f.want(f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+exp+`"}`), 400, "VALIDATION_ERROR")
	f.want(f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+exp+`","reason":"   "}`), 400, "VALIDATION_ERROR")
	f.want(f.call(g, "deactivate", f.beta, "", `{"reason":"closing"}`), 400, "VALIDATION_ERROR")
	f.want(f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+ts(f.betaUpdatedAt.Add(time.Second))+`","reason":"closing"}`), 409, "CONCURRENT_MODIFICATION")
	f.want(f.call(g, "activate", f.beta, "", `{"expectedUpdatedAt":"`+exp+`"}`), 400, "ALREADY_ACTIVE")

	r := f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+exp+`","reason":"  Market closed  "}`)
	f.want(r, 200, "")
	row := f.row(f.beta)
	if row.Status != "INACTIVE" || row.DeactivatedAt == nil || !row.DeactivatedAt.Equal(now0) ||
		row.DeactivatedBy == nil || *row.DeactivatedBy != f.actor || row.DeactivationReason == nil || *row.DeactivationReason != "Market closed" {
		t.Fatalf("temporary deactivation columns: %+v", row)
	}
	// The reason is also in the AuditLog row of the same transaction.
	if row.Audits != 1 || row.LastAction != "city.deactivated" ||
		!strings.Contains(row.LastMetadata, `"reason": "Market closed"`) || !strings.Contains(row.LastMetadata, `"activeOutletCount": 3`) {
		t.Fatalf("audit %+v", row)
	}
	var out cityOut
	_ = json.Unmarshal(r.Data, &out)
	if out.Status != "INACTIVE" || out.DeactBy == nil || *out.DeactBy != "Cy Ty" {
		t.Fatalf("response %s", r.Raw)
	}
	f.want(f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+out.UpdatedAt+`","reason":"again"}`), 400, "ALREADY_INACTIVE")

	// Inactive cities are listed as such and filterable.
	l := decodeList(t, f.call(g, "list", "", "countryId="+f.countryA+"&status=inactive", ""))
	if strings.Join(names(l), ",") != "Beta" {
		t.Fatalf("inactive list %v", names(l))
	}

	r = f.call(g, "activate", f.beta, "", `{"expectedUpdatedAt":"`+out.UpdatedAt+`"}`)
	f.want(r, 200, "")
	row = f.row(f.beta)
	if row.Status != "ACTIVE" || row.DeactivatedAt != nil || row.DeactivatedBy != nil || row.DeactivationReason != nil || row.Audits != 2 {
		t.Fatalf("after activate: %+v", row)
	}
	if a := f.actions(f.beta); a["city.deactivated"] != 1 || a["city.activated"] != 1 {
		t.Fatalf("audit actions %v", a)
	}
}

func TestAuditFailureRollsTheWriteBack(t *testing.T) {
	f := newFx(t)
	// AuditLog.adminUserId is a foreign key: an unknown admin fails the audit insert.
	r := f.callAs("no-such-admin", iam.GlobalScope, "create", "", "", `{"countryId":"`+f.countryA+`","name":"Orphan"}`)
	if r.Status < 400 {
		t.Fatalf("an audit failure must fail the write: %d %s", r.Status, r.Raw)
	}
	var n int
	if err := f.tx.QueryRow(context.Background(), `SELECT count(*) FROM "City" WHERE "name" = 'Orphan'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the City row survived its audit failure: %d %v", n, err)
	}
	r = f.callAs("no-such-admin", iam.GlobalScope, "update", f.alpha, "", `{"expectedUpdatedAt":"`+ts(f.alphaUpdatedAt)+`","name":"Orphaned"}`)
	if r.Status < 400 || f.row(f.alpha).Name != "Alpha" || !f.row(f.alpha).UpdatedAt.Equal(f.alphaUpdatedAt) {
		t.Fatalf("update survived its audit failure: %d %s", r.Status, r.Raw)
	}
}

// ---- reads: list, leaderboard, snapshot -----------------------------------------

func TestListSortsPagesAndShowsOutletCounts(t *testing.T) {
	f := newFx(t)
	g := iam.GlobalScope
	f.stubs.outlets[f.alpha], f.stubs.outlets[f.beta] = 7, 2
	q := "countryId=" + f.countryA

	r := f.call(g, "list", "", q, "")
	f.want(r, 200, "")
	l := decodeList(t, r)
	if l.Total != 2 || l.Page != 1 || l.PageSize != 10 || l.TotalPages != 1 || *l.Items[0].OutletCount != 7 || *l.Items[1].OutletCount != 2 {
		t.Fatalf("%s", r.Raw)
	}
	if !l.Items[0].Actions.Edit || !l.Items[0].Actions.Deactivate || l.Items[0].Actions.Activate {
		t.Fatalf("actions %+v", l.Items[0].Actions)
	}
	if got := names(decodeList(t, f.call(g, "list", "", q+"&sort=name&dir=desc", ""))); strings.Join(got, ",") != "Beta,Alpha" {
		t.Fatalf("name desc: %v", got)
	}
	if got := names(decodeList(t, f.call(g, "list", "", q+"&sort=outletCount&dir=asc", ""))); strings.Join(got, ",") != "Beta,Alpha" {
		t.Fatalf("outletCount asc: %v", got)
	}
	if got := names(decodeList(t, f.call(g, "list", "", q+"&sort=outletCount&dir=desc", ""))); strings.Join(got, ",") != "Alpha,Beta" {
		t.Fatalf("outletCount desc: %v", got)
	}
	// Paging, in the database and in memory, keeps the total.
	for _, sort := range []string{"name", "outletCount"} {
		p2 := decodeList(t, f.call(g, "list", "", q+"&sort="+sort+"&pageSize=1&page=2", ""))
		if len(p2.Items) != 1 || p2.Total != 2 || p2.TotalPages != 2 || p2.Page != 2 {
			t.Fatalf("%s page 2: %+v", sort, p2)
		}
		if past := decodeList(t, f.call(g, "list", "", q+"&sort="+sort+"&pageSize=1&page=3", "")); len(past.Items) != 0 || past.Total != 2 {
			t.Fatalf("%s past the end: %+v", sort, past)
		}
	}
	if got := names(decodeList(t, f.call(g, "list", "", q+"&search=ALP", ""))); strings.Join(got, ",") != "Alpha" {
		t.Fatalf("search: %v", got)
	}
	// A '%' in a search is a character, not a wildcard.
	if got := names(decodeList(t, f.call(g, "list", "", q+"&search=%25", ""))); len(got) != 0 {
		t.Fatalf("search %%: %v", got)
	}
	for _, bad := range []string{"status=bogus", "sort=slug", "dir=up", "page=0", "pageSize=201", "page=x"} {
		f.want(f.call(g, "list", "", q+"&"+bad, ""), 400, "VALIDATION_ERROR")
	}
}

func TestLeaderboardAndSnapshot(t *testing.T) {
	f := newFx(t)
	g := iam.GlobalScope
	f.stubs.outlets[f.alpha], f.stubs.outlets[f.beta] = 2, 9
	var rows []LeaderboardEntry
	r := f.call(g, "leaderboard", "", "countryId="+f.countryA, "")
	f.want(r, 200, "")
	if err := json.Unmarshal(r.Data, &rows); err != nil || len(rows) != 2 || rows[0].Name != "Beta" || rows[0].Count != 9 || rows[1].CityID != f.alpha {
		t.Fatalf("%v %s", err, r.Raw)
	}
	// Only ACTIVE cities rank.
	d := f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+ts(f.betaUpdatedAt)+`","reason":"x"}`)
	f.want(d, 200, "")
	r = f.call(g, "leaderboard", "", "countryId="+f.countryA, "")
	if strings.Contains(r.Raw, "Beta") {
		t.Fatalf("an inactive city ranked: %s", r.Raw)
	}
	f.want(f.call(g, "leaderboard", "", "", ""), 400, "VALIDATION_ERROR")
	if r = f.call(iam.CountryScope(f.countryA), "leaderboard", "", "countryId="+f.countryB, ""); string(r.Data) != "[]" {
		t.Fatalf("another country's leaderboard must be empty: %s", r.Raw)
	}

	f.stubs.byStatus[f.alpha] = map[string]int{"ACTIVE": 4, "SUSPENDED": 2, "BANNED": 1, "SUSPENDED_COMPLIANCE": 3}
	f.stubs.docs[f.alpha] = 5
	r = f.call(g, "snapshot", f.alpha, "", "")
	f.want(r, 200, "")
	if want := `{"outlets":{"total":10,"active":4,"suspended":2,"banned":1},"documentTypes":5}`; string(r.Data) != want {
		t.Fatalf("snapshot %s, want %s", r.Data, want)
	}
}

// The slice's stop condition: no statement that writes "City" names a legacy
// column Go does not own (slug, code, timezone, the boundary columns, osmId).
func TestGoNeverWritesLegacyColumns(t *testing.T) {
	b, err := os.ReadFile("../store/queries/cities.sql")
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			code = append(code, l)
		}
	}
	writes := 0
	for stmt := range strings.SplitSeq(strings.Join(code, "\n"), ";") {
		if !strings.Contains(stmt, `INSERT INTO "City"`) && !strings.Contains(stmt, `UPDATE "City"`) {
			continue
		}
		writes++
		for _, col := range []string{`"slug"`, `"code"`, `"timezone"`, `"boundary`, `"osmId"`} {
			if strings.Contains(stmt, col) {
				t.Errorf("a City write names legacy column %s:\n%s", col, stmt)
			}
		}
	}
	if writes != 4 {
		t.Fatalf("found %d City write statements, expected 4 (insert, update, activate, deactivate): update this test with the file", writes)
	}
}
