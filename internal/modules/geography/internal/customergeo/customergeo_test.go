package customergeo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the customer geography routes (slice 10): every row is
// written inside one transaction that is always rolled back; skipped without
// DATABASE_URL. Shapes sit in the South Indian Ocean (around 90°E 55°S).
//
//	A  (X open, authorized)  lng 90..91   zones: zA "Zeta zone" active, ordering   lng 90..90.4
//	                                             zB "alpha zone" active, ordering  lng 90.4..90.7
//	                                             zC "Draft zone" draft, ordering   lng 90.7..90.9
//	                                             zD "Quiet zone" active, no ordering lng 90.9..91
//	   R  X's restriction blocking ordering over lng 90.2..90.4, reason never sent
//	B  (X, draft)            lng 91..92
//	C  (Y not open, authorized) lng 92..93
//	D  (X, retired)          lng 93..94

var (
	pZoneA    = policy.Point{Latitude: -54.5, Longitude: 90.1}
	pRestrict = policy.Point{Latitude: -54.5, Longitude: 90.3}
	pDraft    = policy.Point{Latitude: -54.5, Longitude: 90.8}
	pQuiet    = policy.Point{Latitude: -54.5, Longitude: 90.95}
	pDraftA   = policy.Point{Latitude: -54.5, Longitude: 91.5}
	pClosed   = policy.Point{Latitude: -54.5, Longitude: 92.5}
	pNowhere  = policy.Point{Latitude: -30, Longitude: 60}
)

type fix struct {
	t    *testing.T
	h    *Handlers
	x, y string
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
	f := &fix{t: t, x: "s10-country-x", y: "s10-country-y"}
	exec := func(tx pgx.Tx, sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, c := range []struct {
		id, code string
		open     bool
	}{{f.x, "RX", true}, {f.y, "RY", false}} {
		exec(tx, `INSERT INTO "Country" ("id", "name", "code", "currency", "phoneCode", "slug", "status", "readyForMerchantOnboarding", "readyForCustomerOperations")
			VALUES ($1, $2, $3, 'KES', '+999', $4, 'ACTIVE', true, $5)`, c.id, "Geo Customer "+c.code, c.code, "geo-customer-"+strings.ToLower(c.code), c.open)
	}
	area := func(id, country, geo string, authorized, retired bool) {
		exec(tx, `INSERT INTO "MarketplaceArea" ("id", "countryId", "name", "publicName", "slug", "timezone", "boundaries",
				"authorizedAt", "retiredAt")
			VALUES ($1, $2, $1 || ' ops', $1 || ' public', $1, 'Indian/Kerguelen', $3::jsonb,
				CASE WHEN $4 THEN now() END, CASE WHEN $5 THEN now() END)`,
			id, country, geo, authorized, retired)
	}
	area("s10-a", f.x, rect(90, -55, 91, -54), true, false)
	area("s10-b", f.x, rect(91, -55, 92, -54), false, false)
	area("s10-c", f.y, rect(92, -55, 93, -54), true, false)
	area("s10-d", f.x, rect(93, -55, 94, -54), true, true)
	zone := func(id, public, geo string, active, ordering bool) {
		exec(tx, `INSERT INTO "OperationalZone" ("id", "marketplaceAreaId", "name", "publicName", "boundaries",
				"orderingEnabled", "platformDeliveryEnabled", "activatedAt")
			VALUES ($1, 's10-a', $1, $2, $3::jsonb, $4, $4, CASE WHEN $5 THEN now() END)`, id, public, geo, ordering, active)
	}
	zone("s10-za", "Zeta zone", rect(90, -55, 90.4, -54), true, true)
	zone("s10-zb", "alpha zone", rect(90.4, -55, 90.7, -54), true, true)
	zone("s10-zc", "Draft zone", rect(90.7, -55, 90.9, -54), false, true)
	zone("s10-zd", "Quiet zone", rect(90.9, -55, 91, -54), true, false)
	exec(tx, `INSERT INTO "GeographicRestriction" ("id", "countryId", "boundaries", "category", "reason", "blocksOrdering", "startsAt")
		VALUES ('s10-r', $1, $2::jsonb, 'CIVIL_UNREST', 'internal reason never sent', true, now() - interval '1 hour')`,
		f.x, rect(90.2, -55, 90.4, -54))
	f.h = &Handlers{Store: store.NewMarkets(tx), Eval: &policy.Evaluator{Store: store.NewPolicy(tx)}}
	return f
}

type result struct {
	Status int
	Code   string          `json:"code"`
	Data   json.RawMessage `json:"data"`
	Body   string
}

func (f *fix) do(hf httpx.HandlerFunc, method, target, body string, pathSlug string) result {
	f.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if pathSlug != "" {
		req.SetPathValue("slug", pathSlug)
	}
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var r result
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	r.Status, r.Body = rec.Code, rec.Body.String()
	return r
}

func (f *fix) locate(p policy.Point) (Located, string) {
	f.t.Helper()
	r := f.do(f.h.Locate, "GET", fmt.Sprintf("/api/customer/v1/geo/locate?latitude=%g&longitude=%g", p.Latitude, p.Longitude), "", "")
	if r.Status != 200 {
		f.t.Fatalf("locate %v: %d %s", p, r.Status, r.Body)
	}
	var out Located
	if err := json.Unmarshal(r.Data, &out); err != nil {
		f.t.Fatal(err)
	}
	return out, r.Body
}

func TestMarketsListOnlyListedMarkets(t *testing.T) {
	f := newFix(t)
	r := f.do(f.h.Markets, "GET", "/api/customer/v1/geo/markets", "", "")
	var body struct{ Markets []MarketGroup }
	if err := json.Unmarshal(r.Data, &body); err != nil || r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var mine []MarketGroup
	for _, g := range body.Markets {
		if g.CountryID == f.y {
			t.Errorf("a country not open to customers is listed: %+v", g)
		}
		if g.CountryID == f.x {
			mine = append(mine, g)
		}
	}
	// Authorized and not retired only: no draft B, no retired D.
	if len(mine) != 1 || len(mine[0].Cities) != 1 || mine[0].Cities[0] != (MarketCity{ID: "s10-a", Name: "s10-a public", Slug: "s10-a", Timezone: "Indian/Kerguelen"}) {
		t.Fatalf("markets of X: %+v", mine)
	}
	if mine[0].CountryCode != "RX" || mine[0].CountrySlug != "geo-customer-rx" {
		t.Errorf("country: %+v", mine[0])
	}
	if strings.Contains(r.Body, "s10-a ops") {
		t.Errorf("the operations name leaked: %s", r.Body)
	}
}

func TestMarketDetail(t *testing.T) {
	f := newFix(t)
	r := f.do(f.h.Market, "GET", "/api/customer/v1/geo/markets/s10-a", "", "s10-a")
	var d MarketDetail
	if err := json.Unmarshal(r.Data, &d); err != nil || r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Active zones with ordering, public names, localeCompare order.
	if !slices.Equal(d.Areas, []string{"alpha zone", "Zeta zone"}) {
		t.Errorf("areas: %v", d.Areas)
	}
	if d.City.ID != "s10-a" || d.City.Name != "s10-a public" || d.Country.ID != f.x {
		t.Errorf("identity: %+v", d)
	}
	b, c := d.Viewport.Bounds, d.Viewport.Center
	if b == nil || c == nil || b.West != 90 || b.East != 91 || b.South != -55 || b.North != -54 ||
		c.Longitude < 90 || c.Longitude > 91 || c.Latitude < -55 || c.Latitude > -54 {
		t.Errorf("viewport: %+v %+v", b, c)
	}
	for _, leak := range []string{"Draft zone", "Quiet zone", "s10-a ops", "internal reason", "CIVIL_UNREST", "boundar"} {
		if strings.Contains(r.Body, leak) {
			t.Errorf("detail carries %q: %s", leak, r.Body)
		}
	}
	for _, slug := range []string{"s10-b", "s10-c", "s10-d", "nope"} {
		r := f.do(f.h.Market, "GET", "/api/customer/v1/geo/markets/"+slug, "", slug)
		if r.Status != 404 || r.Code != "MARKET_NOT_FOUND" {
			t.Errorf("%s: %d %s", slug, r.Status, r.Body)
		}
	}
}

func TestLocate(t *testing.T) {
	f := newFix(t)
	l, _ := f.locate(pZoneA)
	if l.Market == nil || l.Market.Slug != "s10-a" || l.Market.Name != "s10-a public" || l.Market.CountryID != f.x ||
		l.Zone == nil || l.Zone.Name != "Zeta zone" || l.Destination == nil || !l.Destination.Allowed {
		t.Fatalf("in an open zone: %+v", l)
	}

	// Decision 16: a restriction is LOCATION_RESTRICTED and nothing more.
	l, body := f.locate(pRestrict)
	if l.Destination == nil || l.Destination.Allowed || !slices.Equal(l.Destination.Reasons, []policy.ReasonCode{policy.LocationRestricted}) {
		t.Fatalf("restricted: %+v", l)
	}
	for _, leak := range []string{"internal reason", "CIVIL_UNREST", "s10-r", "category", "reason\""} {
		if bytes.Contains([]byte(body), []byte(leak)) {
			t.Errorf("locate carries %q: %s", leak, body)
		}
	}

	// Decision 5, rule 4: a draft zone stops orders to its ground; its name is internal.
	l, _ = f.locate(pDraft)
	if l.Market == nil || l.Zone != nil || l.Destination == nil ||
		!slices.Equal(l.Destination.Reasons, []policy.ReasonCode{policy.DestinationNotOpen}) {
		t.Fatalf("draft zone: %+v", l)
	}
	l, _ = f.locate(pQuiet)
	if l.Zone == nil || l.Destination == nil || !slices.Equal(l.Destination.Reasons, []policy.ReasonCode{policy.DestinationNotOpen}) {
		t.Fatalf("zone without ordering: %+v", l)
	}

	// No listed market: a draft area, a country not open, nowhere.
	for name, p := range map[string]policy.Point{"draft area": pDraftA, "country not open": pClosed, "nowhere": pNowhere} {
		l, body := f.locate(p)
		if l.Market != nil || l.Zone != nil || l.Destination != nil {
			t.Errorf("%s: %+v", name, l)
		}
		if strings.Contains(body, "s10-c") {
			t.Errorf("%s leaks the closed market: %s", name, body)
		}
	}
}

func TestLocateValidation(t *testing.T) {
	f := newFix(t)
	for q, code := range map[string]string{
		"":                          "LOCATION_REQUIRED",
		"latitude=1":                "LOCATION_REQUIRED",
		"latitude=abc&longitude=1":  "INVALID_LOCATION",
		"latitude=91&longitude=1":   "INVALID_LOCATION",
		"latitude=1&longitude=-181": "INVALID_LOCATION",
		"latitude=NaN&longitude=1":  "INVALID_LOCATION",
	} {
		r := f.do(f.h.Locate, "GET", "/api/customer/v1/geo/locate?"+q, "", "")
		if r.Status != 400 || r.Code != code {
			t.Errorf("%q: %d %s", q, r.Status, r.Body)
		}
	}
}

func TestInternalMarket(t *testing.T) {
	f := newFix(t)
	r := f.do(f.h.InternalMarket, "POST", "/internal/v1/geography/market", `{"slug":"s10-a"}`, "")
	var body struct{ Market *MarketDetail }
	if err := json.Unmarshal(r.Data, &body); err != nil || r.Status != 200 || body.Market == nil ||
		body.Market.City.ID != "s10-a" || body.Market.Country.ID != f.x {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = f.do(f.h.InternalMarket, "POST", "/internal/v1/geography/market", `{"slug":"s10-c"}`, "")
	if r.Status != 200 || !strings.Contains(r.Body, `"market":null`) {
		t.Errorf("not listed: %d %s", r.Status, r.Body)
	}
	for _, b := range []string{`{}`, `{"slug":""}`, `{"slug":"s10-a","extra":1}`} {
		if r := f.do(f.h.InternalMarket, "POST", "/internal/v1/geography/market", b, ""); r.Status != 400 {
			t.Errorf("%s: %d %s", b, r.Status, r.Body)
		}
	}
}

// TestInternalMarkets: the listed markets Customer Management keys a
// customer's chosen markets by. Same membership as the public list (no draft,
// retired or closed-country area), public name only, and a strict body.
func TestInternalMarkets(t *testing.T) {
	f := newFix(t)
	r := f.do(f.h.InternalMarkets, "POST", "/internal/v1/geography/markets", `{}`, "")
	var body struct{ Markets []ListedMarket }
	if err := json.Unmarshal(r.Data, &body); err != nil || r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var mine []ListedMarket
	for _, m := range body.Markets {
		switch m.ID {
		case "s10-b", "s10-c", "s10-d":
			t.Errorf("not a listed market: %+v", m)
		case "s10-a":
			mine = append(mine, m)
		}
	}
	if len(mine) != 1 || mine[0] != (ListedMarket{ID: "s10-a", Slug: "s10-a", Name: "s10-a public", CountryID: f.x}) {
		t.Fatalf("listed: %+v", mine)
	}
	if strings.Contains(r.Body, "s10-a ops") {
		t.Errorf("the operations name leaked: %s", r.Body)
	}
	if r := f.do(f.h.InternalMarkets, "POST", "/internal/v1/geography/markets", ``, ""); r.Status != 200 {
		t.Errorf("an empty body is {}: %d %s", r.Status, r.Body)
	}
	if r := f.do(f.h.InternalMarkets, "POST", "/internal/v1/geography/markets", `{"slug":"s10-a"}`, ""); r.Status != 400 {
		t.Errorf("unknown field: %d %s", r.Status, r.Body)
	}
}
