package outlets

import (
	"context"
	"encoding/json"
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

// existing is an outlet the merchant already has (applications_test.go covers
// how one comes to exist).
func (f *regFx) existing(name string, lat, lng float64, main bool) string {
	return f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","deliveryRadius","isMainOutlet")
		VALUES ($1,$2,$3,'1 Road',$4,$5,5,$6) RETURNING "id"`, f.merchant, f.city, name, lat, lng, main)
}

func expect(t *testing.T, o outletResp, status int, code string) {
	t.Helper()
	if o.Status != status || (code != "" && o.Code != code) {
		t.Fatalf("got %d %s %+v, want %d %s", o.Status, o.Code, o.Data, status, code)
	}
}

func TestUpdateOutlet(t *testing.T) {
	f := newRegFx(t)
	id := f.existing("Westlands", -1.2, 36.8, true)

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
	a := f.existing("Westlands", -1.2, 36.8, true)
	b := f.existing("Karen", -1.3, 36.9, false)
	expect(t, f.call(f.h.SetPrimary, "POST", b, ``), 200, "")
	if n := f.one(`SELECT string_agg("name", ',' ORDER BY "name") FROM "Outlet" WHERE "merchantId" = $1 AND "isMainOutlet"`, f.merchant); n != "Karen" {
		t.Fatalf("main: %s", n)
	}
	expect(t, f.call(f.h.SetPrimary, "POST", "nope", ``), 404, "NOT_FOUND")
	f.one(`UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'x' WHERE "id" = $1 RETURNING "id"`, a)
	expect(t, f.call(f.h.SetPrimary, "POST", a, ``), 403, "OUTLET_DECOMMISSIONED")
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
