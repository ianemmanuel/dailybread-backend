package outlets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// regGeo is Geography's registration eligibility.
type regGeo struct {
	allowed bool
	reasons []string
	err     error
	asked   int
}

func (g *regGeo) RegistrationAt(_ context.Context, _ string, _, _ float64, _ time.Time) (bool, []string, error) {
	g.asked++
	return g.allowed, g.reasons, g.err
}

type outletResp struct {
	Status int
	Code   string `json:"code"`
	Data   struct {
		ID              string   `json:"id"`
		Name            string   `json:"name"`
		Status          string   `json:"status"`
		ReviewStatus    string   `json:"reviewStatus"`
		FlagReasons     []string `json:"flagReasons"`
		IsMainOutlet    bool     `json:"isMainOutlet"`
		ClearanceStatus string   `json:"clearanceStatus"`
		DeliveryRadius  *float64 `json:"deliveryRadius"`
		RejectionReason *string  `json:"rejectionReason"`
	} `json:"data"`
	Errors []httpx.FieldError `json:"errors"`
}

type regFx struct {
	*fixture
	h    *Registration
	geo  *regGeo
	user string
}

func newRegFx(t *testing.T) *regFx {
	f := newFixture(t)
	user := f.one(`SELECT "id" FROM "MerchantUser" WHERE "externalAuthId" = 'user_zz_out'`)
	g := &regGeo{allowed: true}
	return &regFx{fixture: f, geo: g, user: user,
		h: &Registration{Store: f.st, Geography: g, Clearance: f.clr, Now: func() time.Time { return f.clock }}}
}

func (f *regFx) call(hf httpx.HandlerFunc, method, id, body string) outletResp {
	f.t.Helper()
	req := httptest.NewRequest(method, "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", id)
	req = req.WithContext(merchanttest.WithMerchant(req.Context(), f.user, f.merchant))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var o outletResp
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	o.Status = rec.Code
	return o
}

func (f *regFx) create(body string) outletResp { return f.call(f.h.Create, "POST", "", body) }

func (f *regFx) body(extra string) string {
	b := `{"name":"Westlands","addressLine1":"1 Road","cityId":"` + f.city + `","latitude":-1.2,"longitude":36.8`
	if extra != "" {
		b += "," + extra
	}
	return b + "}"
}

func expect(t *testing.T, o outletResp, status int, code string) {
	t.Helper()
	if o.Status != status || (code != "" && o.Code != code) {
		t.Fatalf("got %d %s %+v, want %d %s", o.Status, o.Code, o.Data, status, code)
	}
}

func TestCreateOutletIsPendingActivationAndFailsClosed(t *testing.T) {
	f := newRegFx(t)
	first := f.create(f.body(""))
	expect(t, first, 201, "")
	if first.Data.Status != "PENDING_ACTIVATION" || !first.Data.IsMainOutlet || first.Data.ReviewStatus != "AUTO_APPROVED" {
		t.Fatalf("first: %+v", first.Data)
	}
	// The row is closed until Compliance has decided: the INSERT writes no clearance.
	if first.Data.ClearanceStatus != "PENDING_DOCUMENTS" {
		t.Fatalf("clearance written by Merchant: %s", first.Data.ClearanceStatus)
	}
	second := f.create(f.body(`"name":"Karen","latitude":-1.3,"longitude":36.9`))
	expect(t, second, 201, "")
	if second.Data.IsMainOutlet {
		t.Fatal("only the first outlet is main")
	}
	if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "action" = 'outlet.created' AND "entityId" IN ($1,$2)`, first.Data.ID, second.Data.ID); n != "2" {
		t.Fatalf("audit: %s", n)
	}
	if n := f.one(`SELECT count(*)::text FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.changed' AND "key" = $1`, first.Data.ID); n != "1" {
		t.Fatalf("event: %s", n)
	}
}

func TestCreateOutletRefusals(t *testing.T) {
	f := newRegFx(t)
	expect(t, f.create(`{"name":"x"}`), 400, "MISSING_FIELDS")
	expect(t, f.create(f.body(`"deliveryRadius":0.1`)), 400, "TOO_SMALL")
	expect(t, f.create(f.body(`"deliveryRadius":99`)), 400, "TOO_LARGE")
	expect(t, f.create(f.body(`"deliveryRadius":"abc"`)), 400, "NOT_A_NUMBER")

	other := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Out C','ZZOC','KES','+99963','zz-out-c') RETURNING "id"`)
	foreign := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Foreign',$1,'ACTIVE') RETURNING "id"`, other)
	expect(t, f.create(strings.Replace(f.body(""), f.city, foreign, 1)), 400, "CITY_COUNTRY_MISMATCH")
	closed := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Closed',$1,'INACTIVE') RETURNING "id"`, f.country)
	expect(t, f.create(strings.Replace(f.body(""), f.city, closed, 1)), 400, "CITY_INACTIVE")
	expect(t, f.create(strings.Replace(f.body(""), f.city, "nope", 1)), 404, "NOT_FOUND")

	// Geography refuses with its strongest reason; unreachable is 503, never allowed.
	f.geo.allowed, f.geo.reasons = false, []string{"OUTSIDE_MARKETPLACE_AREA", "REGISTRATION_CLOSED"}
	r := f.create(f.body(""))
	expect(t, r, 422, "OUTSIDE_MARKETPLACE_AREA")
	f.geo.err = errors.New("down")
	expect(t, f.create(f.body("")), 503, "GEOGRAPHY_UNAVAILABLE")
	f.geo.err, f.geo.allowed = nil, true

	f.one(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED' WHERE "id" = $1 RETURNING "id"`, f.merchant)
	expect(t, f.create(f.body("")), 403, "ACCOUNT_INACTIVE")
	if n := f.one(`SELECT count(*)::text FROM "Outlet" WHERE "merchantId" = $1`, f.merchant); n != "0" {
		t.Fatalf("a refused create wrote %s outlets", n)
	}
}

func TestOutletFlags(t *testing.T) {
	f := newRegFx(t)
	expect(t, f.create(f.body("")), 201, "")
	// Same name (any case) in the same city, and a pin within ~50 m of another outlet.
	dup := f.create(f.body(`"name":"WESTLANDS","latitude":-1.20001,"longitude":36.80001`))
	expect(t, dup, 201, "")
	if dup.Data.ReviewStatus != "FLAGGED" || strings.Join(dup.Data.FlagReasons, ",") != "DUPLICATE_NAME_IN_CITY,DUPLICATE_COORDINATES" {
		t.Fatalf("dup: %+v", dup.Data)
	}
	// Profanity in the name and the bio flags for review; it never refuses the save.
	bad := f.create(f.body(`"name":"fuck palace","latitude":-1.5,"longitude":37,"bio":"shit food"`))
	expect(t, bad, 201, "")
	if bad.Data.ReviewStatus != "FLAGGED" || strings.Join(bad.Data.FlagReasons, ",") != "INAPPROPRIATE_NAME,INAPPROPRIATE_DESCRIPTION" {
		t.Fatalf("bad: %+v", bad.Data)
	}
	if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "action" = 'outlet.flagged' AND "entityId" = $1`, bad.Data.ID); n != "1" {
		t.Fatalf("flag audit: %s", n)
	}
}

func TestUpdateOutlet(t *testing.T) {
	f := newRegFx(t)
	o := f.create(f.body(`"deliveryRadius":5`))
	expect(t, o, 201, "")
	id := o.Data.ID

	// Only what is sent changes; a null radius clears it to the platform default.
	u := f.call(f.h.Update, "PATCH", id, `{"deliveryRadius":null,"phone":"+254700"}`)
	expect(t, u, 200, "")
	if u.Data.DeliveryRadius != nil || u.Data.Name != "Westlands" {
		t.Fatalf("update: %+v", u.Data)
	}
	expect(t, f.call(f.h.Update, "PATCH", id, `{"deliveryRadius":0.2}`), 400, "TOO_SMALL")

	// Sending the same pin is not a move; moving it asks Geography again.
	before := f.geo.asked
	expect(t, f.call(f.h.Update, "PATCH", id, `{"latitude":-1.2,"longitude":36.8}`), 200, "")
	if f.geo.asked != before {
		t.Fatal("an unmoved pin was re-judged")
	}
	f.geo.allowed, f.geo.reasons = false, []string{"LOCATION_RESTRICTED"}
	expect(t, f.call(f.h.Update, "PATCH", id, `{"latitude":-1.9}`), 422, "LOCATION_RESTRICTED")
	f.geo.allowed = true

	// A fresh edit supersedes an admin rejection and is re-screened.
	f.one(`UPDATE "Outlet" SET "reviewStatus" = 'MANUALLY_REJECTED', "rejectionReason" = 'no' WHERE "id" = $1 RETURNING "id"`, id)
	r := f.call(f.h.Update, "PATCH", id, `{"name":"shit shack"}`)
	expect(t, r, 200, "")
	if r.Data.ReviewStatus != "FLAGGED" || r.Data.RejectionReason != nil {
		t.Fatalf("re-flag: %+v", r.Data)
	}

	// Another merchant's outlet, or none, is 404; a decommissioned or suspended one is 403.
	expect(t, f.call(f.h.Update, "PATCH", "nope", `{}`), 404, "NOT_FOUND")
	f.one(`UPDATE "Outlet" SET "adminStatus" = 'SUSPENDED_COMPLIANCE' WHERE "id" = $1 RETURNING "id"`, id)
	expect(t, f.call(f.h.Update, "PATCH", id, `{"phone":"1"}`), 403, "OUTLET_SUSPENDED_COMPLIANCE")
	f.one(`UPDATE "Outlet" SET "adminStatus" = 'ACTIVE', "status" = 'SUSPENDED' WHERE "id" = $1 RETURNING "id"`, id)
	expect(t, f.call(f.h.Update, "PATCH", id, `{"phone":"1"}`), 403, "OUTLET_SUSPENDED")
}

func TestSetPrimaryKeepsExactlyOne(t *testing.T) {
	f := newRegFx(t)
	a := f.create(f.body(""))
	b := f.create(f.body(`"name":"Karen","latitude":-1.3,"longitude":36.9`))
	expect(t, f.call(f.h.SetPrimary, "POST", b.Data.ID, ``), 200, "")
	if n := f.one(`SELECT string_agg("name", ',' ORDER BY "name") FROM "Outlet" WHERE "merchantId" = $1 AND "isMainOutlet"`, f.merchant); n != "Karen" {
		t.Fatalf("main: %s", n)
	}
	_ = a
	expect(t, f.call(f.h.SetPrimary, "POST", "nope", ``), 404, "NOT_FOUND")
	f.one(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'x' WHERE "id" = $1 RETURNING "id"`, a.Data.ID)
	expect(t, f.call(f.h.SetPrimary, "POST", a.Data.ID, ``), 403, "OUTLET_DECOMMISSIONED")
}

func TestOutletReviewDecisions(t *testing.T) {
	f := newRegFx(t)
	o := f.outlet("ACTIVE")
	g := iam.GlobalScope
	rj := f.fixture.call(g, f.h2().Reject, o, ``)
	want(t, rj, 400, "MISSING_FIELDS")
	want(t, f.fixture.call(g, f.h2().Reject, o, `{"reason":"photo mismatch"}`), 200, "")
	want(t, f.fixture.call(g, f.h2().Reject, o, `{"reason":"again"}`), 400, "ALREADY_REJECTED")
	want(t, f.fixture.call(g, f.h2().Approve, o, ``), 200, "")
	want(t, f.fixture.call(g, f.h2().Approve, o, ``), 400, "ALREADY_APPROVED")
	if s := f.one(`SELECT "reviewStatus"::text||'/'||coalesce("rejectionReason",'-')||'/'||("adminReviewedBy" = $2)::text FROM "Outlet" WHERE "id" = $1`, o, f.admin); s != "MANUALLY_APPROVED/-/true" {
		t.Fatalf("review: %s", s)
	}
	// Outside the admin's scope is 404.
	want(t, f.fixture.call(iam.NoScope, f.h2().Approve, o, ``), 404, "NOT_FOUND")
	_ = http.StatusOK
}

func (f *regFx) h2() *Lifecycle { return f.fixture.h }
