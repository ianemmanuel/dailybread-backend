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

// Database tests of the city routes (geography slices 11 and 12) against a migrated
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
	t                              *testing.T
	tx                             pgx.Tx
	h                              *Handlers
	stubs                          *stubs
	actor                          string
	countryA, countryB, countryOff string // A and B are ACTIVE; Off is INACTIVE
	alpha, beta, gamma             string // alpha, beta in A; gamma in B
	alphaUpdatedAt, betaUpdatedAt  time.Time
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
	// A city with a fixed updatedAt, so a stale write is testable.
	city := func(country, name string, dst *string, at *time.Time) {
		must(tx.QueryRow(ctx, `INSERT INTO "City" ("name", "countryId", "status", "createdAt", "updatedAt")
			VALUES ($1, $2, 'ACTIVE', '2026-01-01T00:00:00Z', '2026-06-01T00:00:00Z') RETURNING "id", "updatedAt"`,
			name, country).Scan(dst, at))
	}
	city(f.countryA, "Alpha", &f.alpha, &f.alphaUpdatedAt)
	city(f.countryA, "Beta", &f.beta, &f.betaUpdatedAt)
	var unused time.Time
	city(f.countryB, "Gamma", &f.gamma, &unused)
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
	Latitude, Longitude                  *float64
	UpdatedAt                            time.Time
	CreatedBy                            *string
	Audits                               int
	LastAction, LastMetadata, LastChange string
}

func (f *fx) row(id string) cityRow {
	f.t.Helper()
	var c cityRow
	err := f.tx.QueryRow(context.Background(), `SELECT "name", "status"::text, "latitude", "longitude", "updatedAt", "createdByAdminId",
		(SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id"),
		coalesce((SELECT "action" FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), ''),
		coalesce((SELECT "metadata"::text FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), ''),
		coalesce((SELECT "changes"::text FROM "AuditLog" WHERE "entityType" = 'City' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), '')
		FROM "City" c WHERE "id" = $1`, id).Scan(&c.Name, &c.Status, &c.Latitude, &c.Longitude, &c.UpdatedAt,
		&c.CreatedBy, &c.Audits, &c.LastAction, &c.LastMetadata, &c.LastChange)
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
	DeactAt     *string `json:"deactivatedAt"`
	DeactByID   *string `json:"deactivatedByAdminId"`
	DeactBy     *string `json:"deactivatedByName"`
	Reason      *string `json:"deactivationReason"`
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
	global, countryA := iam.GlobalScope, iam.CountryScope(f.countryA)
	// A MARKET admin (slice 13 decision 5): the ACTIVE cities of its area's
	// country, read-only, with no outlet aggregates. The area id plays no
	// part here: a City is reference data, never a market.
	market := iam.MarketScope("cities-test-area", f.countryA)
	var delta string
	if err := f.tx.QueryRow(context.Background(), `INSERT INTO "City" ("name", "countryId", "status")
		VALUES ('Delta', $1, 'INACTIVE') RETURNING "id"`, f.countryA).Scan(&delta); err != nil {
		t.Fatal(err)
	}

	// GLOBAL sees both countries' cities; COUNTRY its own country's.
	r := f.call(global, "list", "", "countryId="+f.countryA, "")
	f.want(r, 200, "")
	if got := names(decodeList(t, r)); strings.Join(got, ",") != "Alpha,Beta,Delta" {
		t.Fatalf("global country A: %v", got)
	}
	if got := names(decodeList(t, f.call(global, "list", "", "countryId="+f.countryB, ""))); strings.Join(got, ",") != "Gamma" {
		t.Fatalf("global country B: %v", got)
	}
	if got := names(decodeList(t, f.call(countryA, "list", "", "", ""))); strings.Join(got, ",") != "Alpha,Beta,Delta" {
		t.Fatalf("country A admin, no filter: %v", got)
	}
	if got := names(decodeList(t, f.call(countryA, "list", "", "countryId="+f.countryB, ""))); len(got) != 0 {
		t.Fatalf("country A admin must see nothing of B: %v", got)
	}
	l := decodeList(t, f.call(market, "list", "", "", ""))
	if strings.Join(names(l), ",") != "Alpha,Beta" || l.Total != 2 {
		t.Fatalf("a MARKET admin sees its country's ACTIVE cities only: %v total %d", names(l), l.Total)
	}
	if got := names(decodeList(t, f.call(market, "list", "", "countryId="+f.countryB, ""))); len(got) != 0 {
		t.Fatalf("a MARKET admin must see nothing of another country: %v", got)
	}
	if got := names(decodeList(t, f.call(market, "list", "", "status=INACTIVE", ""))); len(got) != 0 {
		t.Fatalf("a MARKET admin asking for inactive cities: %v", got)
	}

	// Get: in scope 200; out of scope or unknown 404 with identical bytes.
	f.want(f.call(market, "get", f.alpha, "", ""), 200, "")
	f.want(f.call(countryA, "get", f.beta, "", ""), 200, "")
	f.want(f.call(countryA, "get", delta, "", ""), 200, "")
	unknown := f.call(market, "get", "00000000-0000-0000-0000-000000000000", "", "")
	f.want(unknown, 404, "NOT_FOUND")
	for _, c := range []struct {
		scope iam.Scope
		id    string
	}{{market, delta}, {market, f.gamma}, {countryA, f.gamma}, {iam.NoScope, f.alpha}} {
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
	// Outlet aggregates are country-level figures: a MARKET admin gets none
	// (its own country's city snapshot is 403, the leaderboard empty).
	f.stubs.outlets[f.alpha], f.stubs.outlets[f.beta] = 2, 5
	f.want(f.call(market, "snapshot", f.alpha, "", ""), 403, "SCOPE_FORBIDDEN")
	r = f.call(market, "leaderboard", "", "countryId="+f.countryA, "")
	f.want(r, 200, "")
	if strings.TrimSpace(string(r.Data)) != "[]" {
		t.Fatalf("a MARKET admin's leaderboard must be empty: %s", r.Raw)
	}
	f.want(f.call(countryA, "snapshot", f.alpha, "", ""), 200, "")
	r = f.call(countryA, "leaderboard", "", "countryId="+f.countryA, "")
	if !strings.Contains(r.Raw, "Beta") || !strings.Contains(r.Raw, "Alpha") {
		t.Fatalf("a COUNTRY admin's leaderboard: %s", r.Raw)
	}
}

func TestMarketTierCannotWrite(t *testing.T) {
	f := newFx(t)
	own, countryA := iam.MarketScope("cities-test-area", f.countryA), iam.CountryScope(f.countryA)
	before := f.row(f.alpha)
	body := `{"expectedUpdatedAt":"` + ts(f.alphaUpdatedAt) + `","name":"Renamed","reason":"x"}`

	f.want(f.call(own, "create", "", "", `{"countryId":"`+f.countryA+`","name":"Newtown"}`), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "update", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "deactivate", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	f.want(f.call(own, "activate", f.alpha, "", body), 403, "SCOPE_FORBIDDEN")
	// Another country's city is simply not there for a MARKET admin, writes included.
	unknown := f.call(own, "update", "00000000-0000-0000-0000-000000000000", "", body)
	for _, route := range []string{"update", "activate", "deactivate"} {
		r := f.call(own, route, f.gamma, "", body)
		f.want(r, 404, "NOT_FOUND")
		if r.Raw != unknown.Raw {
			t.Fatalf("%s: out-of-scope 404 differs from unknown: %s vs %s", route, r.Raw, unknown.Raw)
		}
	}
	// A COUNTRY admin cannot write another country's city.
	f.want(f.call(countryA, "update", f.gamma, "", body), 404, "NOT_FOUND")
	f.want(f.call(countryA, "create", "", "", `{"countryId":"`+f.countryB+`","name":"Newtown"}`), 404, "NOT_FOUND")
	// No valid scope (tier NONE since slice 13) is treated as an invalid
	// assignment: nothing is there, 404, exactly as ScopeValid=false.
	f.want(f.call(iam.NoScope, "create", "", "", `{"countryId":"`+f.countryA+`","name":"Newtown"}`), 404, "NOT_FOUND")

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

	// What still answers first: scope (a MARKET tier is forbidden, a foreign
	// country is the same 404 as an unknown one) and validation.
	f.want(f.call(iam.MarketScope("cities-test-area", f.countryA), "create", "", "", body), 403, "SCOPE_FORBIDDEN")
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

	// The write: name and centre, updatedAt moved, one audit row; the old
	// version is now stale.
	r := f.call(g, "update", f.alpha, "", `{"expectedUpdatedAt":"`+exp+`","name":"Alpha Prime","latitude":1.5,"longitude":2.5}`)
	f.want(r, 200, "")
	row := f.row(f.alpha)
	if row.Name != "Alpha Prime" || row.Latitude == nil || *row.Latitude != 1.5 || !row.UpdatedAt.Equal(now0) {
		t.Fatalf("row %+v", row)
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
	if row.Status != "INACTIVE" || !row.UpdatedAt.Equal(now0) {
		t.Fatalf("row %+v", row)
	}
	// Who, when and why are the AuditLog row of the same transaction (slice 12,
	// D1), and the response reads them from there.
	if row.Audits != 1 || row.LastAction != "city.deactivated" ||
		!strings.Contains(row.LastMetadata, `"reason": "Market closed"`) || !strings.Contains(row.LastMetadata, `"activeOutletCount": 3`) {
		t.Fatalf("audit %+v", row)
	}
	var out cityOut
	_ = json.Unmarshal(r.Data, &out)
	wantDeactivation(t, "response", out, ts(now0), f.actor, "Cy Ty", "Market closed")
	var got cityOut
	_ = json.Unmarshal(f.call(g, "get", f.beta, "", "").Data, &got)
	wantDeactivation(t, "get", got, ts(now0), f.actor, "Cy Ty", "Market closed")
	f.want(f.call(g, "deactivate", f.beta, "", `{"expectedUpdatedAt":"`+out.UpdatedAt+`","reason":"again"}`), 400, "ALREADY_INACTIVE")

	// Inactive cities are listed as such and filterable.
	l := decodeList(t, f.call(g, "list", "", "countryId="+f.countryA+"&status=inactive", ""))
	if strings.Join(names(l), ",") != "Beta" {
		t.Fatalf("inactive list %v", names(l))
	}
	wantDeactivation(t, "list", l.Items[0], ts(now0), f.actor, "Cy Ty", "Market closed")

	r = f.call(g, "activate", f.beta, "", `{"expectedUpdatedAt":"`+out.UpdatedAt+`"}`)
	f.want(r, 200, "")
	row = f.row(f.beta)
	if row.Status != "ACTIVE" || row.Audits != 2 {
		t.Fatalf("after activate: %+v", row)
	}
	// An ACTIVE city shows no deactivation; the history stays in the AuditLog.
	_ = json.Unmarshal(r.Data, &out)
	wantNoDeactivation(t, "after activate", out)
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

func wantDeactivation(t *testing.T, what string, c cityOut, at, byID, byName, reason string) {
	t.Helper()
	if c.Status != "INACTIVE" || c.DeactAt == nil || *c.DeactAt != at || c.DeactByID == nil || *c.DeactByID != byID ||
		c.DeactBy == nil || *c.DeactBy != byName || c.Reason == nil || *c.Reason != reason {
		t.Fatalf("%s: deactivation %+v, want %s by %s (%s) because %q", what, c, at, byID, byName, reason)
	}
}

func wantNoDeactivation(t *testing.T, what string, c cityOut) {
	t.Helper()
	if c.DeactAt != nil || c.DeactByID != nil || c.DeactBy != nil || c.Reason != nil {
		t.Fatalf("%s: invented deactivation %+v", what, c)
	}
}

// ---- deactivation history from the AuditLog (slice 12, D1) -----------------------

// TestDeactivationComesFromTheAuditLog: the deactivation columns are gone, so
// an INACTIVE city's who/when/why is its latest "city.deactivated" AuditLog row
// (Express wrote the same action and metadata), and nothing is invented: an
// ACTIVE city, an INACTIVE city with no such row, or one whose latest
// deactivation was followed by an activation shows none, and a row without a
// reason or whose admin is gone shows only what it holds.
func TestDeactivationComesFromTheAuditLog(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	g := iam.GlobalScope
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var other string
	must(f.tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('cities-other@geo.test', 'Oth', 'Er') RETURNING "id"`).Scan(&other))
	inactive := func(id string) {
		_, err := f.tx.Exec(ctx, `UPDATE "City" SET "status" = 'INACTIVE', "updatedAt" = "updatedAt" WHERE "id" = $1`, id)
		must(err)
	}
	audit := func(id, action string, admin *string, metadata string, at time.Time) {
		_, err := f.tx.Exec(ctx, `INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "metadata", "createdAt")
			VALUES ($1, $2, 'City', $3, $4::jsonb, $5)`, admin, action, id, metadata, at)
		must(err)
	}
	get := func(id string) cityOut {
		t.Helper()
		r := f.call(g, "get", id, "", "")
		f.want(r, 200, "")
		var c cityOut
		must(json.Unmarshal(r.Data, &c))
		return c
	}
	t1, t2, t3 := now0.Add(-3*time.Hour), now0.Add(-2*time.Hour), now0.Add(-time.Hour)

	// Repeated cycles: deactivated, reactivated, deactivated again; the latest wins.
	audit(f.alpha, "city.deactivated", &other, `{"reason": "first"}`, t1)
	audit(f.alpha, "city.activated", &f.actor, `null`, t2)
	audit(f.alpha, "city.deactivated", &f.actor, `{"reason": "second", "activeOutletCount": 0}`, t3)
	audit(f.alpha, "city.updated", &other, `null`, now0) // other actions never count
	inactive(f.alpha)
	wantDeactivation(t, "latest cycle", get(f.alpha), ts(t3), f.actor, "Cy Ty", "second")

	// The same history on an ACTIVE city shows nothing.
	audit(f.beta, "city.deactivated", &other, `{"reason": "old"}`, t1)
	audit(f.beta, "city.activated", &other, `null`, t2)
	wantNoDeactivation(t, "active city", get(f.beta))

	// INACTIVE with no deactivation row at all: nothing is invented.
	inactive(f.gamma)
	wantNoDeactivation(t, "no audit row", get(f.gamma))

	// INACTIVE, but the latest deactivation was followed by an activation (the
	// audit does not explain the state): nothing, rather than a stale reason.
	inactive(f.beta)
	wantNoDeactivation(t, "stale audit", get(f.beta))

	// A row with no reason and no admin (the admin was deleted: SET NULL) shows
	// only its time.
	var delta string
	must(f.tx.QueryRow(ctx, `INSERT INTO "City" ("name", "countryId", "status") VALUES ('Delta', $1, 'INACTIVE') RETURNING "id"`, f.countryA).Scan(&delta))
	audit(delta, "city.deactivated", nil, `{"activeOutletCount": 0}`, t2)
	c := get(delta)
	if c.DeactAt == nil || *c.DeactAt != ts(t2) || c.DeactByID != nil || c.DeactBy != nil || c.Reason != nil {
		t.Fatalf("incomplete audit row: %+v", c)
	}

	// The list derives the same facts as the detail.
	l := decodeList(t, f.call(g, "list", "", "countryId="+f.countryA+"&status=inactive&sort=name", ""))
	byName := map[string]cityOut{}
	for _, it := range l.Items {
		byName[it.Name] = it
	}
	wantDeactivation(t, "list alpha", byName["Alpha"], ts(t3), f.actor, "Cy Ty", "second")
	wantNoDeactivation(t, "list beta", byName["Beta"])
}

// ---- the old model is gone (slice 12) --------------------------------------------

// TestLegacyGeographyModelIsGone: after migration
// 20261217191021_legacy_geography_model_removal, City has exactly its locality
// columns, and the legacy Zone and MarketSignal tables, Outlet.zoneId and their
// enum types do not exist. The new model's tables do.
func TestLegacyGeographyModelIsGone(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	rows, err := tx.Query(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'City' ORDER BY column_name`)
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	rows.Close()
	want := "countryId,createdAt,createdByAdminId,id,latitude,longitude,name,status,updatedAt"
	if strings.Join(cols, ",") != want {
		t.Errorf("City columns %v, want %s", cols, want)
	}
	exists := func(q string, args ...any) bool {
		t.Helper()
		var ok bool
		if err := tx.QueryRow(ctx, q, args...).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	table := `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)`
	for _, gone := range []string{"Zone", "MarketSignal"} {
		if exists(table, gone) {
			t.Errorf("table %s still exists", gone)
		}
	}
	for _, kept := range []string{"City", "MarketplaceArea", "OperationalZone", "GeographicRestriction", "GeographyRevision"} {
		if !exists(table, kept) {
			t.Errorf("table %s is missing", kept)
		}
	}
	if exists(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'Outlet' AND column_name = 'zoneId')`) {
		t.Error("Outlet.zoneId still exists")
	}
	for _, typ := range []string{"ZoneLevel", "ZoneOperationalStatus", "MarketSignalType", "MarketSignalStatus"} {
		if exists(`SELECT EXISTS (SELECT 1 FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = 'public' AND t.typname = $1)`, typ) {
			t.Errorf("enum type %s still exists", typ)
		}
	}
	if !exists(`SELECT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'GeoStatus')`) {
		t.Error("GeoStatus must stay (Country, City, tax rates)")
	}
}

// canCreate on the list is the create rule (slice 13): the write key with a
// GLOBAL or COUNTRY scope; a MARKET admin creates no city.
func TestListSaysWhetherTheViewerMayCreate(t *testing.T) {
	f := newFx(t)
	for _, c := range []struct {
		name  string
		scope iam.Scope
		want  bool
	}{
		{"GLOBAL", iam.GlobalScope, true},
		{"COUNTRY", iam.CountryScope(f.countryA), true},
		{"MARKET", iam.MarketScope("cities-test-area", f.countryA), false},
	} {
		r := f.call(c.scope, "list", "", "", "")
		var body struct{ CanCreate *bool }
		if err := json.Unmarshal(r.Data, &body); err != nil || body.CanCreate == nil {
			t.Fatalf("%s: no canCreate in %s", c.name, r.Raw)
		}
		if *body.CanCreate != c.want {
			t.Errorf("%s: canCreate %v, want %v", c.name, *body.CanCreate, c.want)
		}
	}
}
