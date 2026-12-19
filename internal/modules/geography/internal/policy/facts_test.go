package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// Database tests of the evaluation (ADR-0003 §5, ADR-0004 §7): every row is
// written inside one transaction that is always rolled back; skipped without
// DATABASE_URL. The shapes sit in the South Pacific (around 149°W 49°S),
// where no real area will ever be drawn. Ids are chosen so the "lowest id
// wins" cases are explicit.
//
//	lng -150 ─────── -149 ── -148.5 ── -148 ─────── -147 ── -146
//	 lat -48  A1 (country X)            │ A2 (country Y, lower id)
//	          ·Psched  ·Pforeign        │
//	          ·Punzoned   Z4 (retired)  │
//	 lat -49  ───────────────────────── │ ─────────
//	          Z1 (active) │ Z2 (draft)  │ Z3 (active)
//	 lat -50  ───────────────────────── ┴ ─────────
//	A3 (X, draft) at -146..-145; A4 (X, retired) at lat -46..-45.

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

func rect(lng0, lat0, lng1, lat1 float64) string {
	return fmt.Sprintf(`{"type":"Polygon","coordinates":[[[%g,%g],[%g,%g],[%g,%g],[%g,%g],[%g,%g]]]}`,
		lng0, lat0, lng1, lat0, lng1, lat1, lng0, lat1, lng0, lat0)
}

// The instant the scheduled restriction starts.
var tStart = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// Points.
var (
	pZ1        = Point{Latitude: -49.5, Longitude: -149.5}   // A1, Z1 active
	pZ2        = Point{Latitude: -49.5, Longitude: -148.75}  // A1, Z2 draft
	pUnzoned   = Point{Latitude: -48.2, Longitude: -149.8}   // A1, no zone
	pZ4        = Point{Latitude: -48.75, Longitude: -148.75} // A1, retired zone Z4's ground (no zone)
	pForeign   = Point{Latitude: -48.2, Longitude: -149.2}   // A1, under Y's own-boundary restriction
	pSched     = Point{Latitude: -48.6, Longitude: -149.8}   // A1, under X's scheduled restriction
	pA2        = Point{Latitude: -49.5, Longitude: -147.5}   // A2, Z3 active
	pEdgeAreas = Point{Latitude: -49.5, Longitude: -148}     // the A1|A2 edge: A2 (lower id)
	pEdgeZones = Point{Latitude: -49.5, Longitude: -149}     // the Z1|Z2 edge: Z1 (lower id)
	pOuterEdge = Point{Latitude: -49.5, Longitude: -150}     // A1's outer edge: inside
	pDraftArea = Point{Latitude: -49.5, Longitude: -145.5}   // A3, a draft: no placement
	pRetired   = Point{Latitude: -45.5, Longitude: -149.5}   // A4, retired: no placement
	pNowhere   = Point{Latitude: -40, Longitude: -130}       // no area anywhere
)

type fix struct {
	t    *testing.T
	tx   pgx.Tx
	h    *Handlers
	x, y string // country ids
	now  time.Time
}

func newFix(t *testing.T) *fix {
	tx := testTx(t)
	ctx := context.Background()
	f := &fix{t: t, tx: tx, x: "s8-country-x", y: "s8-country-y", now: tStart.Add(-time.Hour)}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var admin string
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('s8-eval@geo.test', 'Eval', 'Tester') RETURNING "id"`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{f.x, "QX"}, {f.y, "QY"}} {
		exec(`INSERT INTO "Country" ("id", "name", "code", "currency", "phoneCode", "slug", "status", "readyForMerchantOnboarding", "readyForCustomerOperations")
			VALUES ($1, $2, $3, 'KES', '+999', $4, 'ACTIVE', true, true)`, c[0], "Geo Eval "+c[1], c[1], "geo-eval-"+strings.ToLower(c[1]))
	}
	area := func(id, country, geo string, authorized, retired bool) {
		exec(`INSERT INTO "MarketplaceArea" ("id", "countryId", "name", "publicName", "slug", "timezone", "boundaries",
				"outletRegistrationEnabled", "authorizedAt", "retiredAt")
			VALUES ($1, $2, $1, $1 || ' public', $1, 'Pacific/Tahiti', $3::jsonb, true,
				CASE WHEN $4 THEN now() END, CASE WHEN $5 THEN now() END)`, id, country, geo, authorized, retired)
	}
	area("s8-a-200", f.x, rect(-150, -50, -148, -48), true, false)  // A1
	area("s8-a-100", f.y, rect(-148, -50, -146, -48), true, false)  // A2
	area("s8-a-300", f.x, rect(-146, -50, -145, -49), false, false) // A3 draft
	area("s8-a-400", f.x, rect(-150, -46, -149, -45), true, true)   // A4 retired
	zone := func(id, areaID, geo string, active, retired bool) {
		exec(`INSERT INTO "OperationalZone" ("id", "marketplaceAreaId", "name", "publicName", "boundaries",
				"orderingEnabled", "platformDeliveryEnabled", "merchantDeliveryEnabled", "pickupEnabled", "mealPlansEnabled",
				"activatedAt", "retiredAt")
			VALUES ($1, $2, $1, $1 || ' public', $3::jsonb, true, true, true, true, true,
				CASE WHEN $4 THEN now() END, CASE WHEN $5 THEN now() END)`, id, areaID, geo, active, retired)
	}
	zone("s8-z-1", "s8-a-200", rect(-150, -50, -149, -49), true, false)
	zone("s8-z-2", "s8-a-200", rect(-149, -50, -148.5, -49), false, false)
	zone("s8-z-3", "s8-a-100", rect(-148, -50, -147, -49), true, false)
	zone("s8-z-4", "s8-a-200", rect(-149, -49, -148.5, -48.5), true, true) // retired
	restr := func(id, country, target, geo, effect string, startsAt time.Time, endsAt *time.Time, lifted bool) {
		var areaID, zoneID, boundaries any
		switch {
		case strings.HasPrefix(target, "s8-a-"):
			areaID = target
		case strings.HasPrefix(target, "s8-z-"):
			zoneID = target
		default:
			boundaries = geo
		}
		exec(fmt.Sprintf(`INSERT INTO "GeographicRestriction" ("id", "countryId", "boundaries", "marketplaceAreaId", "operationalZoneId",
				"category", "reason", %q, "startsAt", "endsAt", "liftedAt", "liftedById", "liftReason")
			VALUES ($1, $2, $3::jsonb, $4, $5, 'SECURITY', 'internal reason ' || $1, true, $6, $7,
				CASE WHEN $8 THEN $6::timestamp END, CASE WHEN $8 THEN $9 END, CASE WHEN $8 THEN 'lifted' END)`, effect),
			id, country, boundaries, areaID, zoneID, startsAt, endsAt, lifted, admin)
	}
	long := tStart.Add(-48 * time.Hour)
	end := tStart.Add(time.Hour)
	// Y's own boundary drawn over X's area A1 (D1: never applies to X).
	restr("s8-r-foreign", f.y, "", rect(-149.4, -48.4, -149, -48), "blocksOrdering", long, nil, false)
	// X's restriction on the retired zone Z4 (D2: still applies over its geometry).
	restr("s8-r-retired-zone", f.x, "s8-z-4", "", "blocksPickup", long, nil, false)
	// X's restriction on the retired area A4 (D2).
	restr("s8-r-retired-area", f.x, "s8-a-400", "", "blocksRegistration", long, nil, false)
	// X's scheduled own-boundary restriction, [tStart, tStart+1h).
	restr("s8-r-sched", f.x, "", rect(-150, -48.8, -149.6, -48.4), "blocksRegistration", tStart, &end, false)
	// X's lifted restriction on Z1: never applies.
	restr("s8-r-lifted", f.x, "s8-z-1", "", "blocksOrdering", long, nil, true)
	// Y's restriction on its own zone Z3.
	restr("s8-r-z3", f.y, "s8-z-3", "", "blocksMerchantDelivery", long, nil, false)

	f.h = &Handlers{Eval: &Evaluator{Store: store.NewPolicy(tx)}, Now: func() time.Time { return f.now }}
	return f
}

func (f *fix) facts(at time.Time, qs ...store.FactsQuery) []store.Facts {
	f.t.Helper()
	fs, err := f.h.Eval.Store.Facts(context.Background(), at, qs)
	if err != nil {
		f.t.Fatal(err)
	}
	return fs
}

func q(p Point) store.FactsQuery {
	return store.FactsQuery{Latitude: p.Latitude, Longitude: p.Longitude}
}

func (f *fix) one(p Point) store.Facts { return f.facts(f.now, q(p))[0] }

func areaID(fs store.Facts) string {
	if fs.Area == nil {
		return ""
	}
	return fs.Area.ID
}

func zoneID(fs store.Facts) string {
	if fs.Zone == nil {
		return ""
	}
	return fs.Zone.ID
}

func TestPlacement(t *testing.T) {
	f := newFix(t)
	for _, c := range []struct {
		name       string
		p          Point
		area, zone string
	}{
		{"active zone", pZ1, "s8-a-200", "s8-z-1"},
		{"draft zone", pZ2, "s8-a-200", "s8-z-2"},
		{"unzoned", pUnzoned, "s8-a-200", ""},
		{"retired zone's ground", pZ4, "s8-a-200", ""},
		{"shared area edge: lowest id", pEdgeAreas, "s8-a-100", "s8-z-3"},
		{"shared zone edge: lowest id", pEdgeZones, "s8-a-200", "s8-z-1"},
		{"outer edge is inside", pOuterEdge, "s8-a-200", "s8-z-1"},
		{"a corner is inside", Point{Latitude: -50, Longitude: -150}, "s8-a-200", "s8-z-1"},
		{"swapped lng/lat is elsewhere", Point{Latitude: pUnzoned.Longitude / 4, Longitude: pUnzoned.Latitude}, "", ""},
		{"draft area", pDraftArea, "", ""},
		{"retired area", pRetired, "", ""},
		{"nowhere", pNowhere, "", ""},
	} {
		got := f.one(c.p)
		if areaID(got) != c.area || zoneID(got) != c.zone {
			t.Errorf("%s: area %q zone %q, want %q %q", c.name, areaID(got), zoneID(got), c.area, c.zone)
		}
		if c.area == "" && (got.Country != nil || got.Blocks != (store.Blocks{}) || len(got.Restrictions) > 0) {
			t.Errorf("%s: no evaluation country, yet %+v", c.name, got)
		}
	}
	// A batch keeps its order.
	fs := f.facts(f.now, q(pNowhere), q(pA2), q(pZ1), q(pNowhere))
	if areaID(fs[0]) != "" || areaID(fs[1]) != "s8-a-100" || areaID(fs[2]) != "s8-a-200" || areaID(fs[3]) != "" {
		t.Errorf("batch order lost: %q %q %q %q", areaID(fs[0]), areaID(fs[1]), areaID(fs[2]), areaID(fs[3]))
	}
}

func TestRestrictionsAreCountryScoped(t *testing.T) {
	f := newFix(t)
	// Point policy at pForeign: X's area, Y's restriction: nothing applies.
	if got := f.one(pForeign); got.Blocks.Ordering || len(got.Restrictions) != 0 || got.Country.ID != f.x {
		t.Errorf("Y's restriction applied to X's ground: %+v", got)
	}
	// Registration with Y supplied there: Y's restriction applies, and the area is not Y's.
	res, err := f.h.Eval.RegistrationEligibility(context.Background(), f.y, pForeign, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Allowed || !equalCodes(res.Reasons, OutsideMarketplaceArea) {
		t.Errorf("Y registering in X's area: %+v", res)
	}
	// Y's restriction on Z3 applies to Y's points only.
	if got := f.one(pA2); !got.Blocks.MerchantDelivery || got.Country.ID != f.y {
		t.Errorf("Y's own zone restriction: %+v", got)
	}
}

func TestRetiredTargetsStillRestrict(t *testing.T) {
	f := newFix(t)
	got := f.one(pZ4)
	if !got.Blocks.Pickup || len(got.Restrictions) != 1 || got.Restrictions[0].ID != "s8-r-retired-zone" {
		t.Errorf("restriction on a retired zone: %+v", got)
	}
	// The retired area A4 places nothing, so registration (supplied country)
	// shows its restriction: LOCATION_RESTRICTED as well as OUTSIDE.
	res, err := f.h.Eval.RegistrationEligibility(context.Background(), f.x, pRetired, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if !equalCodes(res.Reasons, LocationRestricted, OutsideMarketplaceArea) {
		t.Errorf("retired area restriction: %+v", res)
	}
	// A lifted restriction never applies.
	if got := f.one(pZ1); got.Blocks.Ordering {
		t.Errorf("lifted restriction applied: %+v", got)
	}
}

func TestRestrictionInstants(t *testing.T) {
	f := newFix(t)
	ms := time.Millisecond
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{tStart.Add(-ms), false}, {tStart, true}, {tStart.Add(time.Hour - ms), true}, {tStart.Add(time.Hour), false},
	} {
		if got := f.facts(c.at, q(pSched))[0].Blocks.Registration; got != c.want {
			t.Errorf("at %s: restricted %v, want %v", c.at.Format(time.RFC3339Nano), got, c.want)
		}
		// The SQL agrees with RestrictionStateAt's definition at every instant.
		end := tStart.Add(time.Hour)
		active := !c.at.Before(tStart) && c.at.Before(end)
		if active != c.want {
			t.Fatalf("test table disagrees with §4.3 at %s", c.at)
		}
	}
}

func TestDeliveryReadsDestinationWithTheOutletsCountry(t *testing.T) {
	f := newFix(t)
	// Destination pForeign (X's ground, Y's ordering restriction). An outlet
	// of X: Y's restriction does not apply. An outlet of Y: the destination
	// is another area for it, and Y's restriction applies there.
	res, err := f.h.Eval.DeliveryPolicy(context.Background(), pForeign,
		[]OutletQuery{{Ref: "x", Point: pZ1}, {Ref: "y", Point: pA2}, {Ref: "out", Point: pNowhere}}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Ref != "x" || !res[0].Destination.Allowed {
		t.Errorf("X outlet: %+v", res[0])
	}
	if res[1].Ref != "y" || !equalCodes(res[1].Destination.Reasons, OtherMarketplaceArea, LocationRestricted) {
		t.Errorf("Y outlet: %+v", res[1])
	}
	if res[2].Ref != "out" || !equalCodes(res[2].Pickup.Reasons, OutsideMarketplaceArea) {
		t.Errorf("outlet outside: %+v", res[2])
	}
	// Draft destination zone, and the external switch.
	if _, err := f.tx.Exec(context.Background(), `UPDATE "MarketplaceArea" SET "externalMerchantDeliveryEnabled" = false WHERE "id" = 's8-a-200'`); err != nil {
		t.Fatal(err)
	}
	res, err = f.h.Eval.DeliveryPolicy(context.Background(), pZ2, []OutletQuery{{Ref: "x", Point: pZ1}}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if !equalCodes(res[0].Destination.Reasons, DestinationNotOpen) || !res[0].Pickup.Allowed {
		t.Errorf("draft destination zone: %+v", res[0])
	}
	res, _ = f.h.Eval.DeliveryPolicy(context.Background(), pNowhere, []OutletQuery{{Ref: "x", Point: pZ1}}, f.now)
	if !res[0].PlatformDelivery.Allowed || !equalCodes(res[0].MerchantDelivery.Reasons, ExternalDeliveryDisabled) {
		t.Errorf("external switch: %+v", res[0])
	}
	res, _ = f.h.Eval.DeliveryPolicy(context.Background(), pUnzoned, []OutletQuery{{Ref: "x", Point: pZ1}}, f.now)
	if !res[0].MerchantDelivery.Allowed {
		t.Errorf("unzoned in-area destination ignores the external switch: %+v", res[0])
	}
}

func equalCodes(got []ReasonCode, want ...ReasonCode) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// ---- the routes -------------------------------------------------------------

type resp struct {
	Status int
	Body   []byte
	Code   string          `json:"code"`
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Field string `json:"field"`
	} `json:"errors"`
}

func (f *fix) post(hf httpx.HandlerFunc, path, body string) resp {
	f.t.Helper()
	if path == "" {
		path = "/internal/v1/geography/test"
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return run(f.t, hf, req)
}

func run(t *testing.T, hf httpx.HandlerFunc, req *http.Request) resp {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	r := resp{Status: rec.Code, Body: rec.Body.Bytes()}
	_ = json.Unmarshal(r.Body, &r)
	return r
}

func TestInternalRoutes(t *testing.T) {
	f := newFix(t)
	r := f.post(f.h.RegistrationEligibility, "/internal/v1/geography/registration-eligibility",
		fmt.Sprintf(`{"countryId":%q,"point":{"latitude":%g,"longitude":%g}}`, f.x, pZ1.Latitude, pZ1.Longitude))
	if r.Status != 200 || !strings.Contains(string(r.Data), `"allowed":true,"reasons":[]`) || !strings.Contains(string(r.Data), `"marketplaceAreaId":"s8-a-200"`) {
		t.Errorf("registration: %d %s", r.Status, r.Body)
	}
	// The scheduled restriction at `at`.
	r = f.post(f.h.RegistrationEligibility, "", fmt.Sprintf(`{"countryId":%q,"point":{"latitude":%g,"longitude":%g},"at":%q}`,
		f.x, pSched.Latitude, pSched.Longitude, tStart.Format(time.RFC3339Nano)))
	if !strings.Contains(string(r.Data), `"reasons":["LOCATION_RESTRICTED"]`) {
		t.Errorf("scheduled restriction at its start: %s", r.Body)
	}
	if r := f.post(f.h.RegistrationEligibility, "", `{"countryId":"no-such-country","point":{"latitude":1,"longitude":1}}`); r.Status != 400 || r.Code != "VALIDATION_ERROR" {
		t.Errorf("unknown country: %d %s", r.Status, r.Body)
	}

	r = f.post(f.h.PointPolicy, "", fmt.Sprintf(`{"points":[{"latitude":%g,"longitude":%g},{"latitude":%g,"longitude":%g},{"latitude":%g,"longitude":%g}]}`,
		pNowhere.Latitude, pNowhere.Longitude, pZ2.Latitude, pZ2.Longitude, pZ1.Latitude, pZ1.Longitude))
	var pp struct {
		Results []struct {
			Placement struct {
				MarketplaceAreaID *string `json:"marketplaceAreaId"`
				ZoneState         *string `json:"zoneState"`
			} `json:"placement"`
			Capabilities           map[string]CapabilityState `json:"capabilities"`
			DestinationEligibility *Decision                  `json:"destinationEligibility"`
		} `json:"results"`
	}
	if err := json.Unmarshal(r.Data, &pp); err != nil || len(pp.Results) != 3 {
		t.Fatalf("point policy: %v %s", err, r.Body)
	}
	if pp.Results[0].Placement.MarketplaceAreaID != nil || pp.Results[0].DestinationEligibility != nil || pp.Results[0].Capabilities["ordering"].Effective {
		t.Errorf("nowhere: %+v", pp.Results[0])
	}
	if *pp.Results[1].Placement.ZoneState != "DRAFT" || !equalCodes(pp.Results[1].DestinationEligibility.Reasons, DestinationNotOpen) {
		t.Errorf("draft zone: %+v", pp.Results[1])
	}
	if !pp.Results[2].Capabilities["mealPlans"].Effective || !pp.Results[2].DestinationEligibility.Allowed {
		t.Errorf("active zone: %+v", pp.Results[2])
	}

	r = f.post(f.h.DeliveryPolicy, "", fmt.Sprintf(`{"destination":{"latitude":%g,"longitude":%g},"outlets":[{"ref":"o-1","point":{"latitude":%g,"longitude":%g}}]}`,
		pA2.Latitude, pA2.Longitude, pZ1.Latitude, pZ1.Longitude))
	if r.Status != 200 || !strings.Contains(string(r.Data), `{"results":[{"ref":"o-1","destination":{"allowed":false,"reasons":["OTHER_MARKETPLACE_AREA"]}`) {
		t.Errorf("delivery: %d %s", r.Status, r.Body)
	}

	// Validation: unknown fields, ranges, batch sizes, missing fields.
	many := strings.TrimSuffix(strings.Repeat(`{"latitude":1,"longitude":1},`, MaxBatch+1), ",")
	for name, c := range map[string]struct {
		hf    httpx.HandlerFunc
		body  string
		field string
	}{
		"unknown field":   {f.h.PointPolicy, `{"points":[{"latitude":1,"longitude":1}],"country":"x"}`, "country"},
		"unknown nested":  {f.h.PointPolicy, `{"points":[{"latitude":1,"longitude":1,"alt":3}]}`, "alt"},
		"latitude range":  {f.h.PointPolicy, `{"points":[{"latitude":91,"longitude":1}]}`, "points.0.latitude"},
		"longitude range": {f.h.PointPolicy, `{"points":[{"latitude":1,"longitude":-181}]}`, "points.0.longitude"},
		"no points":       {f.h.PointPolicy, `{"points":[]}`, "points"},
		"too many points": {f.h.PointPolicy, `{"points":[` + many + `]}`, "points"},
		"missing coord":   {f.h.PointPolicy, `{"points":[{"latitude":1}]}`, "points.0.longitude"},
		"empty body":      {f.h.RegistrationEligibility, ``, "countryId"},
		"bad at":          {f.h.PointPolicy, `{"points":[{"latitude":1,"longitude":1}],"at":"yesterday"}`, "at"},
		"string coord":    {f.h.PointPolicy, `{"points":[{"latitude":"1","longitude":1}]}`, "points.0.latitude"},
		"no ref":          {f.h.DeliveryPolicy, `{"destination":{"latitude":1,"longitude":1},"outlets":[{"point":{"latitude":1,"longitude":1}}]}`, "outlets.0.ref"},
		"no destination":  {f.h.DeliveryPolicy, `{"outlets":[{"ref":"a","point":{"latitude":1,"longitude":1}}]}`, "destination"},
	} {
		r := f.post(c.hf, "", c.body)
		if r.Status != 400 || r.Code != "VALIDATION_ERROR" {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
			continue
		}
		found := false
		for _, e := range r.Errors {
			found = found || e.Field == c.field
		}
		if !found {
			t.Errorf("%s: errors do not name %q: %s", name, c.field, r.Body)
		}
	}
}

// ---- the admin check -------------------------------------------------------------

var allReads = []iam.PermissionKey{iam.PermSettingsGeographyRead, iam.PermSettingsZonesRead, iam.PermSettingsRestrictionsRead}

func (f *fix) check(scope iam.Scope, perms []iam.PermissionKey, query string) resp {
	f.t.Helper()
	req := httptest.NewRequest("GET", "/api/admin/v1/geography/check?"+query, nil)
	req = req.WithContext(admintest.WithAdminPermissions(req.Context(), "s8-admin", scope, perms...))
	return run(f.t, f.h.Check, req)
}

func at(p Point) string { return fmt.Sprintf("latitude=%g&longitude=%g", p.Latitude, p.Longitude) }

func TestCheckCountryIsolation(t *testing.T) {
	f := newFix(t)
	x := iam.CountryScope(f.x)
	empty := f.check(x, allReads, at(pNowhere))
	if empty.Status != 200 {
		t.Fatalf("empty ground: %d %s", empty.Status, empty.Body)
	}
	wantEmpty := `{"at":"2026-12-20T11:00:00.000Z","country":null,"area":null,"outcome":{"registration":{"allowed":false,"reasons":[]},"destinationEligibility":null,` +
		`"capabilities":{"registration":{"effective":false},"ordering":{"effective":false},"platformDelivery":{"effective":false},"merchantDelivery":{"effective":false},"pickup":{"effective":false},"mealPlans":{"effective":false}}},` +
		`"zone":null,"restrictions":[]}`
	if string(empty.Data) != wantEmpty {
		t.Errorf("empty result:\n got %s\nwant %s", empty.Data, wantEmpty)
	}
	// 1. Another country's ground is the same bytes as empty ground: its
	// area with a zone and a restriction, the shared edge where its area
	// wins, and its draft area.
	foreignIDs := []string{f.y, "s8-a-100", "s8-z-3", "s8-r-z3", "s8-r-foreign", "Geo Eval QY", "internal reason"}
	for name, p := range map[string]Point{"Y's area, zone and restriction": pA2, "shared edge, Y's lower id": pEdgeAreas, "draft area": pDraftArea} {
		r := f.check(x, allReads, at(p))
		if !bytes.Equal(r.Body, empty.Body) {
			t.Errorf("%s differs from empty ground:\n%s\n%s", name, r.Body, empty.Body)
		}
		// 2. No foreign identifier anywhere in the bytes.
		for _, s := range foreignIDs {
			if bytes.Contains(r.Body, []byte(s)) {
				t.Errorf("%s leaks %q", name, s)
			}
		}
	}
	// 3. In scope: full detail, X's restrictions only (Y's own boundary over
	// pForeign is absent and does not change the outcome).
	in := f.check(x, allReads, at(pForeign))
	for _, s := range []string{`"id":"s8-a-200"`, `"country":{"id":"s8-country-x"`, `"zone":null`, `"restrictions":[]`, `"destinationEligibility":{"allowed":true,"reasons":[]}`} {
		if !bytes.Contains(in.Data, []byte(s)) {
			t.Errorf("in scope lacks %s: %s", s, in.Data)
		}
	}
	if bytes.Contains(in.Body, []byte("s8-r-foreign")) {
		t.Error("Y's restriction shown to X")
	}
	in = f.check(x, allReads, at(pZ4))
	if !bytes.Contains(in.Data, []byte(`"id":"s8-r-retired-zone"`)) || !bytes.Contains(in.Data, []byte(`"reason":"internal reason s8-r-retired-zone"`)) {
		t.Errorf("own restriction missing: %s", in.Data)
	}
	// 4. GLOBAL sees Y in full, including at the shared edge.
	g := f.check(iam.GlobalScope, allReads, at(pEdgeAreas))
	for _, s := range []string{`"id":"s8-a-100"`, `"id":"s8-z-3"`, `"id":"s8-r-z3"`} {
		if !bytes.Contains(g.Data, []byte(s)) {
			t.Errorf("global lacks %s: %s", s, g.Data)
		}
	}
	// 5. MARKET (slice 13 decision 5): a point in its own area in full; a
	// point in another area of its own country, or another country's, is
	// the same bytes as empty ground for that viewer.
	market := iam.MarketScope("s8-a-200", f.x)
	mEmpty := f.check(market, allReads, at(pNowhere))
	if mEmpty.Status != 200 {
		t.Fatalf("market empty ground: %d %s", mEmpty.Status, mEmpty.Body)
	}
	if own := f.check(market, allReads, at(pZ1)); own.Status != 200 || !bytes.Contains(own.Data, []byte(`"id":"s8-a-200"`)) || !bytes.Contains(own.Data, []byte(`"id":"s8-z-1"`)) {
		t.Errorf("market own area: %d %s", own.Status, own.Data)
	}
	// X's own-boundary restriction over its area shapes the outcome but is
	// listed to the COUNTRY admin only, never to a MARKET admin.
	sched := at(pSched) + "&at=2026-12-20T12:30:00.000Z"
	if c := f.check(x, allReads, sched); !bytes.Contains(c.Body, []byte("s8-r-sched")) {
		t.Errorf("country check lacks its own-boundary restriction: %s", c.Data)
	}
	if own := f.check(market, allReads, sched); own.Status != 200 || bytes.Contains(own.Body, []byte("s8-r-sched")) || !bytes.Contains(own.Body, []byte(`"id":"s8-a-200"`)) {
		t.Errorf("an own-boundary restriction shown to a market: %d %s", own.Status, own.Data)
	}
	other := iam.MarketScope("s8-a-400", f.x) // another (retired) area of the same country
	for name, c := range map[string]struct {
		s iam.Scope
		p Point
	}{"another country's area": {market, pA2}, "another area of its country": {other, pZ1}} {
		empty := f.check(c.s, allReads, at(pNowhere))
		if r := f.check(c.s, allReads, at(c.p)); r.Status != 200 || !bytes.Equal(r.Body, empty.Body) {
			t.Errorf("market, %s: %d %s", name, r.Status, r.Body)
		}
	}
	// No scope: 404 everywhere, the same bytes, even for a malformed query.
	c0 := f.check(iam.NoScope, allReads, at(pZ1))
	if c0.Status != 404 {
		t.Fatalf("no scope: %d", c0.Status)
	}
	for _, query := range []string{at(pA2), at(pNowhere), "latitude=abc", ""} {
		if r := f.check(iam.NoScope, allReads, query); r.Status != 404 || !bytes.Equal(r.Body, c0.Body) {
			t.Errorf("no scope %q: %d %s", query, r.Status, r.Body)
		}
	}
	// 9. Validation is the same for GLOBAL and COUNTRY.
	for _, query := range []string{"latitude=91&longitude=1", "latitude=1", "latitude=1&longitude=1&at=soon", "latitude=1&longitude=1&extra=1", "latitude=NaN&longitude=1"} {
		a, b := f.check(x, allReads, query), f.check(iam.GlobalScope, allReads, query)
		if a.Status != 400 || !bytes.Equal(a.Body, b.Body) {
			t.Errorf("%q: country %d %s, global %d %s", query, a.Status, a.Body, b.Status, b.Body)
		}
	}
}

func TestCheckSections(t *testing.T) {
	f := newFix(t)
	x := iam.CountryScope(f.x)
	geo := []iam.PermissionKey{iam.PermSettingsGeographyRead}
	for _, c := range []struct {
		name          string
		perms         []iam.PermissionKey
		zone, restric bool
	}{
		{"geography only", geo, false, false},
		{"+zones", append(geo[:1:1], iam.PermSettingsZonesRead), true, false},
		{"+restrictions", append(geo[:1:1], iam.PermSettingsRestrictionsRead), false, true},
		{"all", allReads, true, true},
	} {
		for _, p := range []Point{pZ4, pZ1, pNowhere, pA2} {
			r := f.check(x, c.perms, at(p))
			var m map[string]json.RawMessage
			if err := json.Unmarshal(r.Data, &m); err != nil {
				t.Fatal(err)
			}
			if _, ok := m["zone"]; ok != c.zone {
				t.Errorf("%s at %v: zone present %v", c.name, p, ok)
			}
			if _, ok := m["restrictions"]; ok != c.restric {
				t.Errorf("%s at %v: restrictions present %v", c.name, p, ok)
			}
			body := string(r.Body)
			// Without settings:zones:read no zone appears, except as a
			// restriction's own target, which settings:restrictions:read
			// shows on the restriction pages too.
			outsideRestrictions := strings.Replace(body, string(m["restrictions"]), "", 1)
			if !c.zone && strings.Contains(outsideRestrictions, "s8-z-") {
				t.Errorf("%s: a zone id leaks: %s", c.name, body)
			}
			if !c.restric && strings.Contains(body, "s8-r-") {
				t.Errorf("%s: a restriction id leaks: %s", c.name, body)
			}
			for _, k := range []string{`"configured"`, `"activated"`, `"restricted"`} {
				if strings.Contains(body, k) {
					t.Errorf("%s: %s in an admin response", c.name, k)
				}
			}
		}
	}
}
