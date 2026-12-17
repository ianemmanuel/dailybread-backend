package merchantgeo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the merchant geography routes (slice 9): every row is
// written inside one transaction that is always rolled back; skipped without
// DATABASE_URL. Shapes sit in the South Indian Ocean (around 80°E 55°S).
//
//	A  (X, authorized, registration on)   lng 80..81
//	B  (X, authorized, registration off)  lng 81..82
//	C  (Y, authorized, registration on)   lng 82..83
//	D  (X, draft)                         lng 83..84
//	R  X's restriction blocking registration over lng 80.5..81 of A

var (
	pA        = policy.Point{Latitude: -54.5, Longitude: 80.2}
	pB        = policy.Point{Latitude: -54.5, Longitude: 81.5}
	pC        = policy.Point{Latitude: -54.5, Longitude: 82.5}
	pDraft    = policy.Point{Latitude: -54.5, Longitude: 83.5}
	pRestrict = policy.Point{Latitude: -54.5, Longitude: 80.7}
	pNowhere  = policy.Point{Latitude: -30, Longitude: 70}
)

type fakeMerchants map[string]string

func (f fakeMerchants) MerchantCountry(_ context.Context, merchantID string) (string, error) {
	if c, ok := f[merchantID]; ok {
		return c, nil
	}
	return "", database.ErrNotFound
}

type fix struct {
	t      *testing.T
	tx     pgx.Tx
	h      *Handlers
	checks *policy.Handlers
	x, y   string
}

func rect(lng0, lat0, lng1, lat1 float64) string {
	return fmt.Sprintf(`{"type":"Polygon","coordinates":[[[%g,%g],[%g,%g],[%g,%g],[%g,%g],[%g,%g]]]}`,
		lng0, lat0, lng1, lat0, lng1, lat1, lng0, lat1, lng0, lat0)
}

func newFix(t *testing.T) *fix {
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
	f := &fix{t: t, tx: tx, x: "s9-country-x", y: "s9-country-y"}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, c := range [][2]string{{f.x, "QX"}, {f.y, "QY"}} {
		exec(`INSERT INTO "Country" ("id", "name", "code", "currency", "phoneCode", "slug", "status", "readyForMerchantOnboarding", "readyForCustomerOperations")
			VALUES ($1, $2, $3, 'KES', '+999', $4, 'ACTIVE', true, true)`, c[0], "Geo Merchant "+c[1], c[1], "geo-merchant-"+c[1])
	}
	city := func(id, name, country, status string) {
		exec(`INSERT INTO "City" ("id", "name", "countryId", "status") VALUES ($1, $2, $3, $4::"GeoStatus")`,
			id, name, country, status)
	}
	city("s9-city-x2", "Zeta X", f.x, "ACTIVE")
	city("s9-city-x1", "Alpha X", f.x, "ACTIVE")
	city("s9-city-x3", "Inactive X", f.x, "INACTIVE")
	city("s9-city-y1", "Alpha Y", f.y, "ACTIVE")
	area := func(id, country, geo string, registration, authorized bool) {
		exec(`INSERT INTO "MarketplaceArea" ("id", "countryId", "name", "publicName", "slug", "timezone", "boundaries",
				"outletRegistrationEnabled", "authorizedAt")
			VALUES ($1, $2, $1, $1 || ' public', $1, 'Indian/Kerguelen', $3::jsonb, $4, CASE WHEN $5 THEN now() END)`,
			id, country, geo, registration, authorized)
	}
	area("s9-a", f.x, rect(80, -55, 81, -54), true, true)
	area("s9-b", f.x, rect(81, -55, 82, -54), false, true)
	area("s9-c", f.y, rect(82, -55, 83, -54), true, true)
	area("s9-d", f.x, rect(83, -55, 84, -54), true, false)
	exec(`INSERT INTO "GeographicRestriction" ("id", "countryId", "boundaries", "category", "reason", "blocksRegistration", "startsAt")
		VALUES ('s9-r', $1, $2::jsonb, 'SECURITY', 'internal reason never sent', true, now() - interval '1 hour')`,
		f.x, rect(80.5, -55, 81, -54))
	eval := &policy.Evaluator{Store: store.NewPolicy(tx)}
	f.h = &Handlers{Store: store.NewMerchantGeo(tx), Eval: eval, Merchants: fakeMerchants{"m-x": f.x}}
	f.checks = &policy.Handlers{Eval: eval}
	return f
}

type result struct {
	Status int
	Code   string          `json:"code"`
	Data   json.RawMessage `json:"data"`
	Body   string
}

func (f *fix) get(hf httpx.HandlerFunc, merchantID, query string) result {
	f.t.Helper()
	req := httptest.NewRequest("GET", "/api/merchant/v1/geography/x?"+query, nil)
	req = req.WithContext(merchanttest.WithMerchant(req.Context(), "mu-1", merchantID))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var r result
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	r.Status, r.Body = rec.Code, rec.Body.String()
	return r
}

func TestCities(t *testing.T) {
	f := newFix(t)
	r := f.get(f.h.Cities, "m-x", "")
	var cs []cityJSON
	_ = json.Unmarshal(r.Data, &cs)
	var names []string
	for _, c := range cs {
		names = append(names, c.Name)
	}
	if r.Status != 200 || !slices.Equal(names, []string{"Alpha X", "Zeta X"}) {
		t.Errorf("cities: %d %v", r.Status, names)
	}
	// Each item is exactly {id, name}: the legacy City code went with its
	// column in slice 12.
	var raw []map[string]any
	_ = json.Unmarshal(r.Data, &raw)
	for _, c := range raw {
		if len(c) != 2 || c["id"] == nil || c["name"] == nil {
			t.Errorf("city item %v: want exactly id and name", c)
		}
	}
	if r := f.get(f.h.Cities, "m-unknown", ""); r.Status != 404 || r.Code != "NOT_FOUND" {
		t.Errorf("no account: %d %s", r.Status, r.Code)
	}
	if r := f.get(f.h.Cities, "", ""); r.Status != 404 || r.Code != "MERCHANT_NOT_FOUND" {
		t.Errorf("no merchant: %d %s", r.Status, r.Code)
	}
}

func TestCoverage(t *testing.T) {
	f := newFix(t)
	r := f.get(f.h.Coverage, "m-x", "")
	var body struct{ Areas []areaJSON }
	if err := json.Unmarshal(r.Data, &body); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range body.Areas {
		if len(a.Boundaries) == 0 {
			t.Errorf("%s has no boundary", a.ID)
		}
		got = append(got, fmt.Sprintf("%s:%v", a.PublicName, a.OutletRegistrationEnabled))
	}
	// Authorized areas of the merchant's own country only: no draft, nothing of Y.
	if want := []string{"s9-a public:true", "s9-b public:false"}; !slices.Equal(got, want) {
		t.Errorf("coverage: %v, want %v", got, want)
	}
	for _, leak := range []string{"zone", "restriction", "s9-c", "s9-d", "internal reason"} {
		if bytes.Contains([]byte(r.Body), []byte(leak)) {
			t.Errorf("coverage carries %q: %s", leak, r.Body)
		}
	}
}

// placement is the preview; internal is what the Express outlet create path
// asks (POST /internal/v1/geography/registration-eligibility).
func (f *fix) placement(p policy.Point) (PlacementResult, string) {
	f.t.Helper()
	r := f.get(f.h.Placement, "m-x", fmt.Sprintf("latitude=%g&longitude=%g", p.Latitude, p.Longitude))
	if r.Status != 200 {
		f.t.Fatalf("placement %v: %d %s", p, r.Status, r.Body)
	}
	var out PlacementResult
	if err := json.Unmarshal(r.Data, &out); err != nil {
		f.t.Fatal(err)
	}
	return out, r.Body
}

func (f *fix) internal(p policy.Point) policy.Decision {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"countryId": f.x, "point": p})
	req := httptest.NewRequest("POST", "/internal/v1/geography/registration-eligibility", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := f.checks.RegistrationEligibility(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var out struct{ Data policy.Decision }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		f.t.Fatalf("internal %v: %d %s", p, rec.Code, rec.Body)
	}
	return out.Data
}

func TestPlacementRefusalCodesAndAgreementWithCreate(t *testing.T) {
	f := newFix(t)
	cases := []struct {
		name string
		p    policy.Point
		want []policy.ReasonCode
		area string
	}{
		{"allowed", pA, []policy.ReasonCode{}, "s9-a"},
		{"registration closed", pB, []policy.ReasonCode{policy.RegistrationClosed}, "s9-b"},
		{"another country's area", pC, []policy.ReasonCode{policy.OutsideMarketplaceArea}, ""},
		{"draft area", pDraft, []policy.ReasonCode{policy.OutsideMarketplaceArea}, ""},
		{"nowhere", pNowhere, []policy.ReasonCode{policy.OutsideMarketplaceArea}, ""},
		{"restricted", pRestrict, []policy.ReasonCode{policy.LocationRestricted}, "s9-a"},
	}
	check := func(c struct {
		name string
		p    policy.Point
		want []policy.ReasonCode
		area string
	}) {
		got, body := f.placement(c.p)
		if !slices.Equal(got.Reasons, c.want) || got.Allowed != (len(c.want) == 0) {
			t.Errorf("%s: %v %v, want %v", c.name, got.Allowed, got.Reasons, c.want)
		}
		if (got.Area == nil) != (c.area == "") || (got.Area != nil && got.Area.ID != c.area) {
			t.Errorf("%s: area %+v, want %q", c.name, got.Area, c.area)
		}
		if bytes.Contains([]byte(body), []byte("internal reason")) || bytes.Contains([]byte(body), []byte("SECURITY")) {
			t.Errorf("%s: a restriction's reason or category reached the merchant: %s", c.name, body)
		}
		// The preview and the create path's decision agree.
		in := f.internal(c.p)
		if in.Allowed != got.Allowed || !slices.Equal(in.Reasons, got.Reasons) {
			t.Errorf("%s: preview %v %v, create path %v %v", c.name, got.Allowed, got.Reasons, in.Allowed, in.Reasons)
		}
	}
	for _, c := range cases {
		check(c)
	}
	// The country gate, strongest first.
	if _, err := f.tx.Exec(context.Background(), `UPDATE "Country" SET "readyForMerchantOnboarding" = false WHERE "id" = $1`, f.x); err != nil {
		t.Fatal(err)
	}
	check(struct {
		name string
		p    policy.Point
		want []policy.ReasonCode
		area string
	}{"country not open", pRestrict, []policy.ReasonCode{policy.CountryNotOpen, policy.LocationRestricted}, "s9-a"})
}

func TestPlacementValidation(t *testing.T) {
	f := newFix(t)
	for _, q := range []string{"", "latitude=91&longitude=0", "latitude=0&longitude=-181", "latitude=x&longitude=1", "latitude=NaN&longitude=1"} {
		if r := f.get(f.h.Placement, "m-x", q); r.Status != 400 || r.Code != "INVALID_COORDINATES" {
			t.Errorf("%q: %d %s", q, r.Status, r.Code)
		}
	}
}
