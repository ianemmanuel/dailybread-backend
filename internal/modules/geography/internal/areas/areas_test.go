package areas

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/osm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the marketplace area routes against a migrated
// database: skipped without DATABASE_URL; every row is written inside one
// transaction that is always rolled back. The shapes sit in the South
// Atlantic (around 30°W 40°S), where no real area will ever be drawn, so
// the global overlap check meets only the test's own rows.

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	u := os.Getenv("DATABASE_URL")
	if u == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

// square is a closed Polygon ring with its south-west corner at (lng, lat).
func square(lng, lat, size float64) string {
	return fmt.Sprintf(`{"type":"Polygon","coordinates":[[[%g,%g],[%g,%g],[%g,%g],[%g,%g],[%g,%g]]]}`,
		lng, lat, lng+size, lat, lng+size, lat+size, lng, lat+size, lng, lat)
}

type fixture struct {
	t        *testing.T
	tx       pgx.Tx
	h        *Handlers
	actor    string
	countryA string // "Geo Area QX"
	countryB string
	cityA    string
	clock    time.Time
}

func newFixture(t *testing.T) *fixture {
	tx := testTx(t)
	ctx := context.Background()
	f := &fixture{t: t, tx: tx, clock: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('area-writes@geo.test', 'Area', 'Tester') RETURNING "id"`).Scan(&f.actor); err != nil {
		t.Fatal(err)
	}
	for i, dst := range []*string{&f.countryA, &f.countryB} {
		code := []string{"QX", "QY"}[i] // unassigned ISO codes
		if err := tx.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
			VALUES ($1, $2, 'KES', '+999', $3, 'INACTIVE') RETURNING "id"`, "Geo Area "+code, code, "geo-area-"+strings.ToLower(code)).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.QueryRow(ctx, `INSERT INTO "City" ("name", "countryId", "status") VALUES ('Geo Area City', $1, 'ACTIVE') RETURNING "id"`, f.countryA).Scan(&f.cityA); err != nil {
		t.Fatal(err)
	}
	f.h = &Handlers{Store: store.NewAreas(tx), Now: func() time.Time { f.clock = f.clock.Add(time.Second); return f.clock }}
	return f
}

type result struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
	Errors  []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"errors"`
	Data json.RawMessage
}

// fieldNames are the fields a validation refusal names.
func (r result) fieldNames() []string {
	var n []string
	for _, e := range r.Errors {
		n = append(n, e.Field)
	}
	return n
}

func (r result) area(t *testing.T) Area {
	t.Helper()
	var a Area
	if err := json.Unmarshal(r.Data, &a); err != nil {
		t.Fatalf("decode area: %v (%s)", err, r.Data)
	}
	return a
}

// call runs one handler as actor with scope. path is the URL after the
// collection ("" for the collection itself).
func (f *fixture) call(scope iam.Scope, actor string, hf httpx.HandlerFunc, method, id, query, body string) result {
	f.t.Helper()
	target := "/api/admin/v1/geography/marketplace-areas"
	if id != "" {
		target += "/" + id
	}
	if query != "" {
		target += "?" + query
	}
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	req.SetPathValue("id", id)
	req = req.WithContext(admintest.WithAdmin(req.Context(), actor, scope))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var res result
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	res.Status = rec.Code
	return res
}

func (f *fixture) global() iam.Scope { return iam.GlobalScope }

func (f *fixture) create(scope iam.Scope, country, name, slug, boundary string) result {
	f.t.Helper()
	b := map[string]any{"countryId": country, "name": name, "publicName": name + " (public)", "slug": slug,
		"timezone": "Africa/Nairobi"}
	if boundary != "" {
		b["boundaries"] = json.RawMessage(boundary)
	}
	body, _ := json.Marshal(b)
	return f.call(scope, f.actor, f.h.Create, "POST", "", "", string(body))
}

func (f *fixture) mustCreate(country, name, slug, boundary string) Area {
	f.t.Helper()
	r := f.create(f.global(), country, name, slug, boundary)
	if r.Status != http.StatusCreated {
		f.t.Fatalf("create %s: %d %s %s", name, r.Status, r.Code, r.Message)
	}
	return r.area(f.t)
}

func ver(a Area) string { return time.Time(a.UpdatedAt).UTC().Format("2006-01-02T15:04:05.000Z") }

func (f *fixture) transition(hf httpx.HandlerFunc, a Area, reason string) result {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": ver(a), "reason": reason})
	return f.call(f.global(), f.actor, hf, "POST", a.ID, "", string(body))
}

func (f *fixture) authorize(a Area) Area {
	f.t.Helper()
	r := f.transition(f.h.Authorize, a, "")
	if r.Status != http.StatusOK {
		f.t.Fatalf("authorize: %d %s %s", r.Status, r.Code, r.Message)
	}
	return r.area(f.t)
}

func (f *fixture) setBoundary(scope iam.Scope, a Area, boundary string) result {
	f.t.Helper()
	body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"boundaries":%s}`, ver(a), boundary)
	return f.call(scope, f.actor, f.h.Boundary, "PUT", a.ID, "", body)
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.tx.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func expectCode(t *testing.T, what string, r result, status int, code string) {
	t.Helper()
	if r.Status != status || r.Code != code {
		t.Errorf("%s: got %d %s (%s), want %d %s", what, r.Status, r.Code, r.Message, status, code)
	}
}

// ---- geometry -----------------------------------------------------------------

func TestValidPolygonMultiPolygonAndHole(t *testing.T) {
	f := newFixture(t)
	poly := f.mustCreate(f.countryA, "Poly", "geo-t-poly", square(-30, -40, 0.1))
	multi := f.mustCreate(f.countryA, "Multi", "geo-t-multi",
		`{"type":"MultiPolygon","coordinates":[[[[-29,-40],[-28.9,-40],[-28.9,-39.9],[-29,-39.9],[-29,-40]]],[[[-28.5,-40],[-28.4,-40],[-28.4,-39.9],[-28.5,-39.9],[-28.5,-40]]]]}`)
	holed := f.mustCreate(f.countryA, "Holed", "geo-t-holed",
		`{"type":"Polygon","coordinates":[[[-27,-40],[-26,-40],[-26,-39],[-27,-39],[-27,-40]],[[-26.6,-39.6],[-26.4,-39.6],[-26.4,-39.4],[-26.6,-39.4],[-26.6,-39.6]]]}`)
	for _, a := range []Area{poly, multi, holed} {
		if a.State != StateDraft || string(a.Boundaries) == "null" {
			t.Errorf("%s: state %s, boundaries %s", a.Name, a.State, a.Boundaries)
		}
	}
	// The generated column holds a MultiPolygon in SRID 4326 for each.
	var n int
	if err := f.tx.QueryRow(context.Background(), `SELECT count(*) FROM "MarketplaceArea"
		WHERE "id" = ANY($1) AND extensions.ST_GeometryType("geom") = 'ST_MultiPolygon' AND extensions.ST_SRID("geom") = 4326`,
		[]string{poly.ID, multi.ID, holed.ID}).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("generated geometries: %d of 3 are SRID 4326 MultiPolygons", n)
	}
	// A draft may exist without a boundary.
	if a := f.mustCreate(f.countryA, "Empty", "geo-t-empty", ""); string(a.Boundaries) != "null" {
		t.Errorf("draft without boundary: %s", a.Boundaries)
	}
	// A new area's switches: registration closed, external delivery open (L9).
	if poly.OutletRegistrationEnabled || !poly.ExternalPlatformDeliveryEnabled || !poly.ExternalMerchantDeliveryEnabled {
		t.Errorf("defaults: %+v", poly)
	}
}

func TestInvalidGeometryIsRefused(t *testing.T) {
	f := newFixture(t)
	for name, b := range map[string]string{
		"self-intersecting (bow tie)": `{"type":"Polygon","coordinates":[[[-30,-40],[-29.9,-39.9],[-29.9,-40],[-30,-39.9],[-30,-40]]]}`,
		"ring not closed":             `{"type":"Polygon","coordinates":[[[-30,-40],[-29.9,-40],[-29.9,-39.9],[-30,-39.9]]]}`,
		"too few positions":           `{"type":"Polygon","coordinates":[[[-30,-40],[-29.9,-40],[-30,-40]]]}`,
		"a point":                     `{"type":"Point","coordinates":[-30,-40]}`,
		"latitude out of range":       `{"type":"Polygon","coordinates":[[[-30,-95],[-29.9,-95],[-29.9,-39.9],[-30,-95]]]}`,
		"not an object":               `[1,2,3]`,
		"string coordinates":          `{"type":"Polygon","coordinates":"x"}`,
	} {
		r := f.create(f.global(), f.countryA, "Bad", "geo-t-bad", b)
		expectCode(t, name, r, http.StatusBadRequest, "INVALID_GEOMETRY")
		if name == "self-intersecting (bow tie)" && !strings.Contains(r.Message, "Self-intersection") {
			t.Errorf("bow tie: the reason should be PostGIS's, got %q", r.Message)
		}
	}
	if n := f.count(`SELECT count(*) FROM "MarketplaceArea" WHERE "countryId" = $1`, f.countryA); n != 0 {
		t.Errorf("%d areas written by refused creates", n)
	}
}

func TestCheckShape(t *testing.T) {
	out, why := checkShape(json.RawMessage(`{"type":"Polygon","coordinates":[[[1,1],[2,1],[2,2],[1,1]]],"properties":{"x":1}}`))
	if why != "" || string(out) != `{"type":"Polygon","coordinates":[[[1,1],[2,1],[2,2],[1,1]]]}` {
		t.Errorf("foreign members dropped: %s %q", out, why)
	}
	if _, why := checkShape(json.RawMessage(`{"type":"MultiPolygon","coordinates":[]}`)); why == "" {
		t.Error("an empty MultiPolygon passed")
	}
}

// ---- overlap ------------------------------------------------------------------

func TestOverlapIsRefusedTouchingIsAllowed(t *testing.T) {
	f := newFixture(t)
	base := f.mustCreate(f.countryA, "Base", "geo-t-base", square(-30, -40, 1))

	cases := []struct {
		name, boundary, country string
		want                    int
	}{
		{"overlapping", square(-29.5, -40, 1), f.countryA, http.StatusConflict},
		{"contained", square(-29.8, -39.8, 0.2), f.countryA, http.StatusConflict},
		{"containing", square(-31, -41, 3), f.countryA, http.StatusConflict},
		{"identical", square(-30, -40, 1), f.countryA, http.StatusConflict},
		{"overlapping across countries", square(-29.5, -39.5, 1), f.countryB, http.StatusConflict},
		{"shares an edge", square(-29, -40, 1), f.countryA, http.StatusCreated},
		{"touches at a corner", square(-31, -41, 1), f.countryB, http.StatusCreated},
		{"apart", square(-25, -40, 1), f.countryA, http.StatusCreated},
	}
	for i, c := range cases {
		r := f.create(f.global(), c.country, fmt.Sprintf("Case %d", i), fmt.Sprintf("geo-t-case-%d", i), c.boundary)
		if r.Status != c.want {
			t.Errorf("%s: got %d %s (%s), want %d", c.name, r.Status, r.Code, r.Message, c.want)
		}
		if c.want == http.StatusConflict && r.Code != "AREA_OVERLAP" {
			t.Errorf("%s: code %s", c.name, r.Code)
		}
	}
	// A boundary edit never conflicts with the area's own old boundary.
	if r := f.setBoundary(f.global(), base, square(-30, -40, 0.9)); r.Status != http.StatusOK {
		t.Errorf("shrinking its own boundary: %d %s %s", r.Status, r.Code, r.Message)
	}
}

func TestRetiredAreasDoNotCountForOverlap(t *testing.T) {
	f := newFixture(t)
	old := f.authorize(f.mustCreate(f.countryA, "Old", "geo-t-old", square(-30, -40, 1)))
	if r := f.transition(f.h.Retire, old, "replaced"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d %s", r.Status, r.Code)
	}
	// Same ground, same slug: a retired market's slug and name may be reused.
	if r := f.create(f.global(), f.countryA, "Old", "geo-t-old", square(-30, -40, 1)); r.Status != http.StatusCreated {
		t.Errorf("recreate over a retired area: %d %s %s", r.Status, r.Code, r.Message)
	}
}

func TestOverlapRefusalDoesNotLeakAnotherCountrysArea(t *testing.T) {
	f := newFixture(t)
	f.mustCreate(f.countryA, "Secret Market", "geo-t-secret", square(-30, -40, 1))
	r := f.create(iam.CountryScope(f.countryB), f.countryB, "Mine", "geo-t-mine", square(-29.5, -39.5, 1))
	expectCode(t, "out of scope overlap", r, http.StatusConflict, "AREA_OVERLAP")
	if strings.Contains(r.Message, "Secret") {
		t.Errorf("the refusal names an area outside the caller's scope: %q", r.Message)
	}
	r = f.create(f.global(), f.countryB, "Mine", "geo-t-mine", square(-29.5, -39.5, 1))
	if !strings.Contains(r.Message, "Secret Market") {
		t.Errorf("a GLOBAL admin should be told which area: %q", r.Message)
	}
}

// ---- lifecycle ----------------------------------------------------------------

func TestLifecycleTransitions(t *testing.T) {
	f := newFixture(t)
	noBoundary := f.mustCreate(f.countryA, "No boundary", "geo-t-nb", "")
	expectCode(t, "authorize without a boundary", f.transition(f.h.Authorize, noBoundary, ""), http.StatusBadRequest, "BOUNDARY_REQUIRED")
	expectCode(t, "retire a draft", f.transition(f.h.Retire, noBoundary, "x"), http.StatusConflict, "AREA_NOT_AUTHORIZED")

	draft := f.mustCreate(f.countryA, "Lifecycle", "geo-t-life", square(-30, -40, 1))
	// admintest grants no permission, so every action is off (TestActionsFor covers the table).
	if draft.Actions == nil || *draft.Actions != (Actions{}) {
		t.Errorf("actions without the write permission: %+v", draft.Actions)
	}
	auth := f.authorize(draft)
	if auth.State != StateAuthorized || auth.AuthorizedAt == nil || auth.AuthorizedByID == nil || *auth.AuthorizedByID != f.actor {
		t.Errorf("authorized: %+v", auth)
	}
	expectCode(t, "authorize twice", f.transition(f.h.Authorize, auth, ""), http.StatusConflict, "AREA_NOT_DRAFT")
	expectCode(t, "delete an authorized area", f.call(f.global(), f.actor, f.h.Delete, "DELETE", auth.ID, "expectedUpdatedAt="+url.QueryEscape(ver(auth)), ""),
		http.StatusConflict, "AREA_NOT_DRAFT")
	expectCode(t, "clear an authorized boundary", f.setBoundary(f.global(), auth, "null"), http.StatusBadRequest, "BOUNDARY_REQUIRED")
	expectCode(t, "retire without a reason", f.transition(f.h.Retire, auth, ""), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "stale version", f.transition(f.h.Retire, draft, "late"), http.StatusConflict, "CONCURRENT_MODIFICATION")

	// An authorized boundary may change (audited).
	r := f.setBoundary(f.global(), auth, square(-30, -40, 0.5))
	if r.Status != http.StatusOK {
		t.Fatalf("edit an authorized boundary: %d %s %s", r.Status, r.Code, r.Message)
	}
	auth = r.area(t)

	ret := f.transition(f.h.Retire, auth, "market closed")
	if ret.Status != http.StatusOK || ret.area(t).State != StateRetired {
		t.Fatalf("retire: %d %s", ret.Status, ret.Code)
	}
	retired := ret.area(t)
	for name, r := range map[string]result{
		"retire again": f.transition(f.h.Retire, retired, "again"),
		"authorize":    f.transition(f.h.Authorize, retired, ""),
		"boundary":     f.setBoundary(f.global(), retired, square(-30, -40, 0.4)),
		"update":       f.call(f.global(), f.actor, f.h.Update, "PATCH", retired.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"name":"X"}`, ver(retired))),
		"policy":       f.call(f.global(), f.actor, f.h.Policy, "PATCH", retired.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"outletRegistrationEnabled":true}`, ver(retired))),
	} {
		expectCode(t, "retired: "+name, r, http.StatusConflict, "AREA_RETIRED")
	}
	expectCode(t, "delete retired", f.call(f.global(), f.actor, f.h.Delete, "DELETE", retired.ID, "expectedUpdatedAt="+url.QueryEscape(ver(retired)), ""),
		http.StatusConflict, "AREA_NOT_DRAFT")

	// A draft is deleted; its history stays.
	del := f.call(f.global(), f.actor, f.h.Delete, "DELETE", noBoundary.ID, "expectedUpdatedAt="+url.QueryEscape(ver(noBoundary)), "")
	if del.Status != http.StatusOK {
		t.Fatalf("delete draft: %d %s %s", del.Status, del.Code, del.Message)
	}
	if n := f.count(`SELECT count(*) FROM "MarketplaceArea" WHERE "id" = $1`, noBoundary.ID); n != 0 {
		t.Error("draft still there")
	}
	if n := f.count(`SELECT count(*) FROM "GeographyRevision" WHERE "entityId" = $1 AND "action" = 'deleted' AND "snapshot"->>'slug' = 'geo-t-nb'`, noBoundary.ID); n != 1 {
		t.Errorf("deleted draft's revision with its last snapshot: %d", n)
	}
}

func TestActionsFor(t *testing.T) {
	cases := []struct {
		state       string
		hasBoundary bool
		want        Actions
	}{
		{StateDraft, false, Actions{Edit: true, EditBoundary: true, EditPolicy: true, Delete: true}},
		{StateDraft, true, Actions{Edit: true, EditBoundary: true, EditPolicy: true, Authorize: true, Delete: true}},
		{StateAuthorized, true, Actions{Edit: true, EditBoundary: true, EditPolicy: true, Retire: true}},
		{StateRetired, true, Actions{}},
	}
	for _, c := range cases {
		if got := ActionsFor(c.state, c.hasBoundary, true); got != c.want {
			t.Errorf("%s boundary=%v: %+v, want %+v", c.state, c.hasBoundary, got, c.want)
		}
		if got := ActionsFor(c.state, c.hasBoundary, false); got != (Actions{}) {
			t.Errorf("%s without write: %+v", c.state, got)
		}
	}
}

func TestUpdatePolicyAndUniqueness(t *testing.T) {
	f := newFixture(t)
	a := f.mustCreate(f.countryA, "Alpha", "geo-t-alpha", square(-30, -40, 1))
	f.mustCreate(f.countryA, "Beta", "geo-t-beta", square(-25, -40, 1))
	f.mustCreate(f.countryB, "Gamma", "geo-t-gamma", square(-20, -40, 1))

	expectCode(t, "duplicate name in a country", f.create(f.global(), f.countryA, "Beta", "geo-t-beta2", ""), http.StatusConflict, "AREA_NAME_TAKEN")
	if r := f.create(f.global(), f.countryB, "Beta", "geo-t-beta3", ""); r.Status != http.StatusCreated {
		t.Errorf("same name in another country: %d %s", r.Status, r.Code)
	}
	expectCode(t, "duplicate slug anywhere", f.create(f.global(), f.countryB, "Delta", "geo-t-gamma", ""), http.StatusConflict, "AREA_SLUG_TAKEN")
	expectCode(t, "bad slug", f.create(f.global(), f.countryA, "Eps", "Not A Slug", ""), http.StatusBadRequest, "VALIDATION_ERROR")
	bad := f.call(f.global(), f.actor, f.h.Create, "POST", "", "", fmt.Sprintf(`{"countryId":%q,"name":"Z","publicName":"Z","slug":"geo-t-z","timezone":"Mars/Base"}`, f.countryA))
	expectCode(t, "bad timezone", bad, http.StatusBadRequest, "VALIDATION_ERROR")

	r := f.call(f.global(), f.actor, f.h.Update, "PATCH", a.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"publicName":"Alpha City","timezone":"Africa/Kampala"}`, ver(a)))
	if r.Status != http.StatusOK {
		t.Fatalf("update: %d %s %s", r.Status, r.Code, r.Message)
	}
	a = r.area(t)
	if a.PublicName != "Alpha City" || a.Timezone != "Africa/Kampala" || a.Name != "Alpha" {
		t.Errorf("update: %+v", a)
	}
	expectCode(t, "rename onto a taken name",
		f.call(f.global(), f.actor, f.h.Update, "PATCH", a.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"name":"Beta"}`, ver(a))),
		http.StatusConflict, "AREA_NAME_TAKEN")
	expectCode(t, "update without a version",
		f.call(f.global(), f.actor, f.h.Update, "PATCH", a.ID, "", `{"name":"Alpha 2"}`), http.StatusBadRequest, "VALIDATION_ERROR")

	r = f.call(f.global(), f.actor, f.h.Policy, "PATCH", a.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"outletRegistrationEnabled":true,"externalMerchantDeliveryEnabled":false}`, ver(a)))
	if r.Status != http.StatusOK {
		t.Fatalf("policy: %d %s %s", r.Status, r.Code, r.Message)
	}
	if p := r.area(t); !p.OutletRegistrationEnabled || !p.ExternalPlatformDeliveryEnabled || p.ExternalMerchantDeliveryEnabled {
		t.Errorf("policy: %+v", p)
	}
}

// ---- revision, audit, outbox: one transaction ----------------------------------

func TestEveryWriteRecordsRevisionAuditAndEvent(t *testing.T) {
	f := newFixture(t)
	a := f.mustCreate(f.countryA, "Recorded", "geo-t-rec", square(-30, -40, 1))
	a = f.authorize(a)
	a = f.setBoundary(f.global(), a, square(-30, -40, 0.8)).area(t)
	pol := f.call(f.global(), f.actor, f.h.Policy, "PATCH", a.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"outletRegistrationEnabled":true}`, ver(a)))
	a = pol.area(t)
	a = f.call(f.global(), f.actor, f.h.Update, "PATCH", a.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"publicName":"Rec"}`, ver(a))).area(t)
	if r := f.transition(f.h.Retire, a, "done"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d", r.Status)
	}
	ctx := context.Background()
	rows, err := f.tx.Query(ctx, `SELECT r."action", r."reason", r."snapshot"->>'publicName', l."action", l."metadata"->>'revisionId' = r."id"
		FROM "GeographyRevision" r JOIN "AuditLog" l ON l."entityId" = r."entityId" AND l."metadata"->>'revisionId' = r."id"
		WHERE r."entityId" = $1 ORDER BY r."createdAt"`, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var action, audit, pub string
		var reason *string
		var linked bool
		if err := rows.Scan(&action, &reason, &pub, &audit, &linked); err != nil {
			t.Fatal(err)
		}
		if audit != "marketplace_area."+action || !linked {
			t.Errorf("%s: audit %s linked=%v", action, audit, linked)
		}
		got = append(got, action)
	}
	if want := "created authorized boundary_changed policy_changed updated retired"; strings.Join(got, " ") != want {
		t.Errorf("revisions: %v, want %s", got, want)
	}
	var events []string
	erows, err := f.tx.Query(ctx, `SELECT "payload"->>'action' FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $2 ORDER BY "createdAt", "payload"->>'action'`, TopicAreaChanged, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for erows.Next() {
		var s string
		_ = erows.Scan(&s)
		events = append(events, s)
	}
	// §9 lists authorized, boundary_changed, policy_changed, retired; create and rename emit nothing.
	if len(events) != 4 {
		t.Errorf("events: %v", events)
	}
	// History route, newest first, with the actor named.
	h := f.call(f.global(), f.actor, f.h.History, "GET", a.ID, "", "")
	var revs []Revision
	if err := json.Unmarshal(h.Data, &revs); err != nil || len(revs) != 6 || revs[0].Action != "retired" || revs[0].Actor.Name != "Area Tester" {
		t.Errorf("history: %d %s err=%v", len(revs), h.Data, err)
	}
	if revs[0].Reason == nil || *revs[0].Reason != "done" {
		t.Errorf("retire reason not kept: %+v", revs[0].Reason)
	}
}

func TestAuditFailureRollsBackTheWrite(t *testing.T) {
	f := newFixture(t)
	a := f.mustCreate(f.countryA, "Rollback", "geo-t-rb", square(-30, -40, 1))
	// An actor with no AdminUser row: the AuditLog FK refuses the audit row,
	// after the update and its revision were written in the same transaction.
	ghost := "00000000-0000-0000-0000-00000000dead"
	body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": ver(a)})
	r := f.call(iam.GlobalScope, ghost, f.h.Authorize, "POST", a.ID, "", string(body))
	if r.Status < 400 {
		t.Fatalf("authorize with an unauditable actor succeeded: %d", r.Status)
	}
	after := f.call(f.global(), f.actor, f.h.Get, "GET", a.ID, "", "").area(t)
	if after.State != StateDraft || ver(after) != ver(a) {
		t.Errorf("the area changed although its audit row failed: %+v", after)
	}
	if n := f.count(`SELECT count(*) FROM "GeographyRevision" WHERE "entityId" = $1 AND "actorAdminId" = $2`, a.ID, ghost); n != 0 {
		t.Errorf("%d revisions kept from the rolled-back write", n)
	}
	if n := f.count(`SELECT count(*) FROM "OutboxMessage" WHERE "key" = $1 AND "payload"->>'action' = 'authorized'`, a.ID); n != 0 {
		t.Errorf("%d events kept from the rolled-back write", n)
	}
}

// ---- scope ----------------------------------------------------------------------

func TestScopeMatrix(t *testing.T) {
	f := newFixture(t)
	inA := f.mustCreate(f.countryA, "In A", "geo-t-ina", square(-30, -40, 1))
	inB := f.mustCreate(f.countryB, "In B", "geo-t-inb", square(-25, -40, 1))
	inA2 := f.mustCreate(f.countryA, "In A two", "geo-t-ina2", square(-35, -40, 1))

	list := func(s iam.Scope) []string {
		r := f.call(s, f.actor, f.h.List, "GET", "", "", "")
		var body struct{ Items []Area }
		_ = json.Unmarshal(r.Data, &body)
		var ids []string
		for _, a := range body.Items {
			if a.ID == inA.ID || a.ID == inB.ID || a.ID == inA2.ID {
				ids = append(ids, a.ID)
			}
		}
		return ids
	}
	if got := list(iam.GlobalScope); len(got) != 3 {
		t.Errorf("GLOBAL list sees %d of 3", len(got))
	}
	if got := list(iam.CountryScope(f.countryA)); len(got) != 2 {
		t.Errorf("COUNTRY list: %v", got)
	}
	// MARKET (slice 13 decision 5): its own area only, never its country's others.
	market := iam.MarketScope(inA.ID, f.countryA)
	if got := list(market); len(got) != 1 || got[0] != inA.ID {
		t.Errorf("MARKET list: %v", got)
	}
	if got := list(iam.NoScope); len(got) != 0 {
		t.Errorf("no scope list: %v", got)
	}

	country := iam.CountryScope(f.countryA)
	if r := f.call(country, f.actor, f.h.Get, "GET", inA.ID, "", ""); r.Status != http.StatusOK {
		t.Errorf("COUNTRY get own: %d", r.Status)
	}
	// MARKET reads its own area and its history, with no actions offered.
	if r := f.call(market, f.actor, f.h.Get, "GET", inA.ID, "", ""); r.Status != http.StatusOK {
		t.Errorf("MARKET get own: %d", r.Status)
	} else {
		var a Area
		_ = json.Unmarshal(r.Data, &a)
		if a.Actions == nil || *a.Actions != (Actions{}) {
			t.Errorf("MARKET must be offered no action: %+v", a.Actions)
		}
	}
	if r := f.call(market, f.actor, f.h.History, "GET", inA.ID, "", ""); r.Status != http.StatusOK {
		t.Errorf("MARKET history own: %d", r.Status)
	}
	verB := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","name":"x","outletRegistrationEnabled":true,"boundaries":null}`, ver(inB))
	verA := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","name":"x","outletRegistrationEnabled":true,"boundaries":null}`, ver(inA))
	verA2 := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","name":"x","outletRegistrationEnabled":true,"boundaries":null}`, ver(inA2))
	for _, c := range []struct {
		name  string
		scope iam.Scope
		id    string
		body  string
	}{
		{"COUNTRY, another country's area", country, inB.ID, verB},
		{"MARKET, another area of its country", market, inA2.ID, verA2},
		{"MARKET, another country's area", market, inB.ID, verB},
		{"unknown id", iam.GlobalScope, "00000000-0000-0000-0000-000000000000", verA},
	} {
		for name, call := range map[string]func() result{
			"get":       func() result { return f.call(c.scope, f.actor, f.h.Get, "GET", c.id, "", "") },
			"history":   func() result { return f.call(c.scope, f.actor, f.h.History, "GET", c.id, "", "") },
			"update":    func() result { return f.call(c.scope, f.actor, f.h.Update, "PATCH", c.id, "", c.body) },
			"boundary":  func() result { return f.call(c.scope, f.actor, f.h.Boundary, "PUT", c.id, "", c.body) },
			"policy":    func() result { return f.call(c.scope, f.actor, f.h.Policy, "PATCH", c.id, "", c.body) },
			"authorize": func() result { return f.call(c.scope, f.actor, f.h.Authorize, "POST", c.id, "", c.body) },
			"retire":    func() result { return f.call(c.scope, f.actor, f.h.Retire, "POST", c.id, "", c.body) },
			"delete": func() result {
				return f.call(c.scope, f.actor, f.h.Delete, "DELETE", c.id, "expectedUpdatedAt=2026-01-01T00:00:00.000Z", "")
			},
		} {
			r := call()
			if r.Status != http.StatusNotFound || r.Message != "Marketplace area not found" {
				t.Errorf("%s, %s: %d %s %q (want the unknown-id 404)", c.name, name, r.Status, r.Code, r.Message)
			}
		}
	}
	// Creating outside the scope: the country is "not found".
	expectCode(t, "COUNTRY creates in another country", f.create(country, f.countryB, "X", "geo-t-x", ""), http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "MARKET creates in its own country", f.create(market, f.countryA, "X", "geo-t-x", ""), http.StatusNotFound, "NOT_FOUND")
	// MARKET never writes, not even its own area: every write path is the
	// unknown-id 404 (the write loader covers countries only), and the row is
	// unchanged.
	for name, call := range map[string]func() result{
		"update":    func() result { return f.call(market, f.actor, f.h.Update, "PATCH", inA.ID, "", verA) },
		"boundary":  func() result { return f.call(market, f.actor, f.h.Boundary, "PUT", inA.ID, "", verA) },
		"policy":    func() result { return f.call(market, f.actor, f.h.Policy, "PATCH", inA.ID, "", verA) },
		"authorize": func() result { return f.call(market, f.actor, f.h.Authorize, "POST", inA.ID, "", verA) },
		"retire":    func() result { return f.call(market, f.actor, f.h.Retire, "POST", inA.ID, "", verA) },
		"delete": func() result {
			return f.call(market, f.actor, f.h.Delete, "DELETE", inA.ID, "expectedUpdatedAt="+ver(inA), "")
		},
	} {
		if r := call(); r.Status != http.StatusNotFound {
			t.Errorf("MARKET %s of its own area: %d %s (want 404)", name, r.Status, r.Code)
		}
	}
	if r := f.call(iam.GlobalScope, f.actor, f.h.Get, "GET", inA.ID, "", ""); !strings.Contains(string(r.Data), ver(inA)) {
		t.Errorf("a MARKET write changed its area: %s", r.Data)
	}
	if r := f.create(country, f.countryA, "Mine", "geo-t-mine-a", square(-20, -40, 1)); r.Status != http.StatusCreated {
		t.Errorf("COUNTRY creates in its own country: %d %s", r.Status, r.Code)
	}
}

// TestGeomIndexIsUsed: the overlap query can use the GiST index (ADR-0004 §7, once per table).
func TestGeomIndexIsUsed(t *testing.T) {
	f := newFixture(t)
	f.mustCreate(f.countryA, "Indexed", "geo-t-idx", square(-30, -40, 1))
	ctx := context.Background()
	if _, err := f.tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := f.tx.Query(ctx, `EXPLAIN SELECT a."id" FROM "MarketplaceArea" a,
		(SELECT extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON($1::text), 4326)) AS g) s
		WHERE extensions.ST_Intersects(a."geom", s.g) AND NOT extensions.ST_Touches(a."geom", s.g)`, // the spatial predicate alone: "retiredAt IS NULL" would let the partial unique indexes compete
		square(-29.5, -39.5, 1))
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		plan.WriteString(line + "\n")
	}
	if !strings.Contains(plan.String(), "MarketplaceArea_geom_idx") {
		t.Errorf("the overlap check does not use the GiST index:\n%s", plan.String())
	}
}

// ---- OSM preview ------------------------------------------------------------------

func TestOSMPreview(t *testing.T) {
	f := newFixture(t)
	var gotQuery url.Values
	var status = http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		if r.Header.Get("User-Agent") != "geo-test" {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"features":[
			{"properties":{"osm_type":"node","osm_id":1,"display_name":"A point"},"geometry":{"type":"Point","coordinates":[1,1]}},
			{"properties":{"osm_type":"way","osm_id":2,"display_name":"A way"},"geometry":` + square(1, 1, 1) + `},
			{"properties":{"osm_type":"relation","osm_id":3,"display_name":"The city"},"geometry":` + square(2, 2, 1) + `}]}`))
	}))
	defer srv.Close()
	f.h.OSM = &osm.Client{BaseURL: srv.URL, UserAgent: "geo-test", HTTP: srv.Client(), Interval: time.Millisecond}

	r := f.call(f.global(), f.actor, f.h.OSMPreview, "GET", "", "countryId="+f.countryA+"&q=Nairobi", "")
	var res osm.Result
	if err := json.Unmarshal(r.Data, &res); err != nil || r.Status != http.StatusOK || res.OsmID != "3" || res.DisplayName != "The city" {
		t.Errorf("preview: %d %s err=%v", r.Status, r.Data, err)
	}
	if gotQuery.Get("countrycodes") != "qx" || gotQuery.Get("q") != "Nairobi" {
		t.Errorf("query sent: %v", gotQuery)
	}
	expectCode(t, "country out of scope", f.call(iam.CountryScope(f.countryB), f.actor, f.h.OSMPreview, "GET", "", "countryId="+f.countryA+"&q=x", ""),
		http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "MARKET scope", f.call(iam.MarketScope("geo-t-any-area", f.countryA), f.actor, f.h.OSMPreview, "GET", "", "countryId="+f.countryA+"&q=x", ""),
		http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "no query", f.call(f.global(), f.actor, f.h.OSMPreview, "GET", "", "countryId="+f.countryA, ""),
		http.StatusBadRequest, "VALIDATION_ERROR")
	status = http.StatusServiceUnavailable
	expectCode(t, "Nominatim down", f.call(f.global(), f.actor, f.h.OSMPreview, "GET", "", "countryId="+f.countryA+"&q=x", ""),
		http.StatusBadGateway, "OSM_UNAVAILABLE")
}

// AreaNames is the admin session's MARKET label (slice 13): the operations
// name by id, whatever the area's state; an unknown id is absent.
func TestAreaNames(t *testing.T) {
	f := newFixture(t)
	a := f.mustCreate(f.countryA, "Names Ops", "geo-names-a", square(-30, -40, 0.1))
	names, err := store.NewAreas(f.tx).AreaNames(context.Background(), []string{a.ID, "no-such-area"})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[a.ID] != "Names Ops" {
		t.Fatalf("names = %v, want only %s → Names Ops", names, a.ID)
	}
}

// canCreate on the area, zone and restriction lists is the create rule
// itself (slice 13): the write key with a GLOBAL or COUNTRY scope. A MARKET
// admin writes no geography whatever keys it holds; no key, no create.
func TestListsSayWhetherTheViewerMayCreate(t *testing.T) {
	f := newFixture(t)
	a := f.mustCreate(f.countryA, "Create Ops", "geo-cancreate", square(-30, -40, 0.1))
	zones := &ZoneHandlers{Store: store.NewZones(f.tx)}
	restrictions := &RestrictionHandlers{Store: store.NewRestrictions(f.tx)}
	canCreate := func(hf httpx.HandlerFunc, ctx context.Context) bool {
		req := httptest.NewRequest("GET", "/api/admin/v1/geography/x", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		if err := hf(rec, req); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Data struct{ CanCreate *bool }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Data.CanCreate == nil {
			t.Fatalf("no canCreate in %s", rec.Body.String())
		}
		return *body.Data.CanCreate
	}
	bg := context.Background()
	for _, c := range []struct {
		name  string
		scope iam.Scope
		want  bool
	}{
		{"GLOBAL", iam.GlobalScope, true},
		{"COUNTRY", iam.CountryScope(f.countryA), true},
		{"MARKET", iam.MarketScope(a.ID, f.countryA), false},
		{"none", iam.NoScope, false},
	} {
		ctx := admintest.WithAdminPermissions(bg, f.actor, c.scope,
			iam.PermSettingsGeographyWrite, iam.PermSettingsZonesWrite, iam.PermSettingsRestrictionsWrite)
		for what, hf := range map[string]httpx.HandlerFunc{"areas": f.h.List, "zones": zones.ListZones, "restrictions": restrictions.ListRestrictions} {
			if got := canCreate(hf, ctx); got != c.want {
				t.Errorf("%s %s: canCreate %v, want %v", c.name, what, got, c.want)
			}
		}
	}
	noKeys := admintest.WithAdminPermissions(bg, f.actor, iam.GlobalScope)
	for what, hf := range map[string]httpx.HandlerFunc{"areas": f.h.List, "zones": zones.ListZones, "restrictions": restrictions.ListRestrictions} {
		if canCreate(hf, noKeys) {
			t.Errorf("GLOBAL without the write key %s: canCreate true", what)
		}
	}
}
