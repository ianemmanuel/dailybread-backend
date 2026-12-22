package outlets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/merchants"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type fakeGeo struct {
	ok      bool
	reasons []string
	err     error
}

func (g *fakeGeo) OrderingAt(context.Context, float64, float64, time.Time) (bool, []string, error) {
	return g.ok, g.reasons, g.err
}

// fakeClearance is Compliance's live verdict. The stored column is ignored.
type fakeClearance struct {
	status string
	err    error
}

func (c *fakeClearance) Status(context.Context, string, time.Time) (string, error) {
	return c.status, c.err
}

func (c *fakeClearance) Recompute(context.Context, string, time.Time) (string, error) {
	return c.status, c.err
}

type fixture struct {
	clr      *fakeClearance
	t        *testing.T
	db       pgx.Tx
	h        *Lifecycle
	st       *store.Store
	geo      *fakeGeo
	clock    time.Time
	admin    string
	country  string
	merchant string
	city     string
}

func (f *fixture) one(sql string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	tx := testdb.Tx(t)
	f := &fixture{t: t, db: tx, clock: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), geo: &fakeGeo{ok: true}}
	f.st = store.New(tx, nil)
	f.clr = &fakeClearance{status: "CLEARED"}
	f.h = &Lifecycle{Store: f.st, Geography: f.geo, Clearance: f.clr, Now: func() time.Time { return f.clock }}
	f.admin = f.one(`INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ('zz-outlet-admin@example.test','Z','Z') RETURNING "id"`)
	f.country = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Out A','ZZOA','KES','+99961','zz-out-a') RETURNING "id"`)
	f.city = f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Out City',$1,'ACTIVE') RETURNING "id"`, f.country)
	mtype := f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Out Type','zz-out-type') RETURNING "id"`)
	user := f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_out','zz-out@example.test') RETURNING "id"`)
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, f.country, mtype, user)
	f.merchant = f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'ZZ Out Ltd','zz-out-biz@example.test','+99960','Z','Z','Somewhere',$4) RETURNING "id"`, mtype, app, f.country, user)
	return f
}

func (f *fixture) outlet(status string) string {
	return f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status","isMainOutlet")
		VALUES ($1,$2,'ZZ Outlet','1 Road',-1.28,36.82,$3,true) RETURNING "id"`, f.merchant, f.city, status)
}

type resp struct {
	Status int
	Code   string             `json:"code"`
	Data   State              `json:"data"`
	Errors []httpx.FieldError `json:"errors"`
}

func (f *fixture) call(scope iam.Scope, hf httpx.HandlerFunc, id, body string) resp {
	f.t.Helper()
	req := httptest.NewRequest("POST", "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("outletId", id)
	req = req.WithContext(admintest.WithAdmin(req.Context(), f.admin, scope))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var r resp
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	r.Status = rec.Code
	return r
}

func want(t *testing.T, r resp, status int, code string) {
	t.Helper()
	if r.Status != status || (code != "" && r.Code != code) {
		t.Fatalf("got %d %s, want %d %s", r.Status, r.Code, status, code)
	}
}

func (f *fixture) status(id string) string {
	return f.one(`SELECT "status"::text||'/'||coalesce("adminSuspensionReason",'-') FROM "Outlet" WHERE "id" = $1`, id)
}

func TestOutletTransitions(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope
	o := f.outlet("ACTIVE")
	want(t, f.call(g, f.h.Reinstate, o, ``), 400, "NOT_SUSPENDED")
	want(t, f.call(g, f.h.Suspend, o, `{}`), 400, "MISSING_FIELDS")
	want(t, f.call(g, f.h.Suspend, o, `{"reason":"hygiene"}`), 200, "")
	if s := f.status(o); s != "SUSPENDED/hygiene" {
		t.Fatalf("after suspend: %s", s)
	}
	want(t, f.call(g, f.h.Suspend, o, `{"reason":"x"}`), 400, "ALREADY_SUSPENDED")
	want(t, f.call(g, f.h.Activate, o, ``), 400, "NOT_PENDING_ACTIVATION")
	want(t, f.call(g, f.h.Reinstate, o, ``), 200, "")
	if s := f.status(o); s != "ACTIVE/-" {
		t.Fatalf("after reinstate: %s", s)
	}
	// A listing at the outlet survives its decommission.
	r := f.call(g, f.h.Decommission, o, `{"reason":"closed for good"}`)
	want(t, r, 200, "")
	if r.Data.Status != "DECOMMISSIONED" {
		t.Fatalf("answer: %+v", r.Data)
	}
	if s := f.one(`SELECT "status"::text||'/'||"decommissionReason"||'/'||"isMainOutlet"::text||'/'||("deletedAt" IS NULL)::text FROM "Outlet" WHERE "id" = $1`, o); s != "DECOMMISSIONED/closed for good/false/true" {
		t.Fatalf("after decommission: %s", s)
	}
	want(t, f.call(g, f.h.Decommission, o, `{"reason":"again"}`), 400, "ALREADY_DECOMMISSIONED")
	want(t, f.call(g, f.h.Unban, o, ``), 409, "DECOMMISSION_IS_TERMINAL")
	want(t, f.call(g, f.h.Suspend, o, `{"reason":"x"}`), 400, "OUTLET_DECOMMISSIONED")
	want(t, f.call(g, f.h.Reinstate, o, ``), 400, "OUTLET_DECOMMISSIONED")
	for _, a := range []string{"outlet.suspended", "outlet.reinstated", "outlet.decommissioned"} {
		if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId" = $1 AND "action" = $2 AND "adminUserId" = $3`, o, a, f.admin); n != "1" {
			t.Fatalf("%s audit rows: %s", a, n)
		}
	}
	if n := f.one(`SELECT count(*)::text FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.changed' AND "key" = $1`, o); n != "3" {
		t.Fatalf("events: %s", n)
	}
	// The adminStatus compliance marker is never written here.
	if s := f.one(`SELECT "adminStatus"::text FROM "Outlet" WHERE "id" = $1`, o); s != "ACTIVE" {
		t.Fatalf("adminStatus written: %s", s)
	}
}

func TestManualActivation(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope
	o := f.outlet("PENDING_ACTIVATION")
	// Blockers: the outlet's own, the merchant's state, and Geography.
	// The stored value says CLEARED; the live verdict says otherwise, and wins.
	f.one(`UPDATE "Outlet" SET "clearanceStatus" = 'CLEARED', "reviewStatus" = 'MANUALLY_REJECTED' WHERE "id" = $1 RETURNING "id"`, o)
	f.clr.status = "PENDING_DOCUMENTS"
	f.geo.ok, f.geo.reasons = false, []string{"ORDERING_NOT_ACTIVATED"}
	r := f.call(g, f.h.Activate, o, ``)
	want(t, r, 409, "OUTLET_NOT_READY")
	var got []string
	for _, e := range r.Errors {
		got = append(got, e.Message)
	}
	if strings.Join(got, ",") != "PENDING_DOCUMENTS,REVIEW_REJECTED,ORDERING_NOT_ACTIVATED" {
		t.Fatalf("blockers: %v", got)
	}
	f.geo.err = errors.New("down")
	want(t, f.call(g, f.h.Activate, o, ``), 503, "GEOGRAPHY_UNAVAILABLE")
	f.geo.err, f.geo.ok = nil, true
	// Compliance that cannot answer is never approval.
	f.clr.err = errors.New("down")
	want(t, f.call(g, f.h.Activate, o, ``), 503, "CLEARANCE_UNAVAILABLE")
	f.clr.err, f.clr.status = nil, "CLEARED"
	f.one(`UPDATE "Outlet" SET "clearanceStatus" = 'PENDING_DOCUMENTS', "reviewStatus" = 'AUTO_APPROVED' WHERE "id" = $1 RETURNING "id"`, o)
	// A suspension recorded while pending applies on activation.
	want(t, f.call(g, f.h.Suspend, o, `{"reason":"pending check"}`), 200, "")
	if s := f.status(o); s != "PENDING_ACTIVATION/pending check" {
		t.Fatalf("pending stays pending: %s", s)
	}
	r = f.call(g, f.h.Activate, o, ``)
	want(t, r, 200, "")
	if r.Data.Status != "SUSPENDED" {
		t.Fatalf("activation under suspension: %+v", r.Data)
	}
	want(t, f.call(g, f.h.Reinstate, o, ``), 200, "")
	if s := f.one(`SELECT "status"::text||'/'||("activatedAt" IS NOT NULL)::text||'/'||("activatedByAdminId" = $2)::text FROM "Outlet" WHERE "id" = $1`, o, f.admin); s != "ACTIVE/true/true" {
		t.Fatalf("after activation: %s", s)
	}
}

func TestOutletScope(t *testing.T) {
	f := newFixture(t)
	o := f.outlet("ACTIVE")
	other := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Out B','ZZOB','KES','+99962','zz-out-b') RETURNING "id"`)
	for _, s := range []iam.Scope{iam.CountryScope(other), iam.MarketScope("area", f.country), iam.NoScope} {
		want(t, f.call(s, f.h.Suspend, o, `{"reason":"x"}`), 404, "NOT_FOUND")
		want(t, f.call(s, f.h.Decommission, o, `{"reason":"x"}`), 404, "NOT_FOUND")
	}
	want(t, f.call(iam.CountryScope(f.country), f.h.Suspend, o, `{"reason":"x"}`), 200, "")
	want(t, f.call(iam.GlobalScope, f.h.Suspend, "no-such-outlet", `{"reason":"x"}`), 404, "NOT_FOUND")
}

func TestTimedOutletSuspensionExpires(t *testing.T) {
	f := newFixture(t)
	o := f.outlet("ACTIVE")
	until := f.clock.Add(time.Hour).Format(time.RFC3339)
	want(t, f.call(iam.GlobalScope, f.h.Suspend, o, `{"reason":"cool off","suspendUntil":"`+until+`"}`), 200, "")
	f.clock = f.clock.Add(2 * time.Hour)
	// The job lock is database-wide: another package's open test transaction
	// can hold it for a moment, so a miss is retried.
	var n int
	var err error
	for i := 0; i < 100 && n == 0; i++ {
		if n, err = merchants.ExpireDue(context.Background(), f.st, f.clock, ExpireDue); n == 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err != nil || n < 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	if s := f.status(o); s != "ACTIVE/-" {
		t.Fatalf("after expiry: %s", s)
	}
}

// TestNoQueryMovesAnOutletToAnotherMerchant: merchantId is written only by
// the INSERT that creates an outlet (architecture §2.3: no transfer).
func TestNoQueryMovesAnOutletToAnotherMerchant(t *testing.T) {
	for _, q := range testdb.QueryFiles(t) {
		for _, stmt := range strings.Split(q.SQL, ";") {
			u := strings.ToUpper(stmt)
			if strings.Contains(u, `UPDATE "OUTLET"`) && strings.Contains(stmt, `"merchantId" =`) {
				set := u[strings.Index(u, "SET"):]
				if w := strings.Index(set, "WHERE"); w >= 0 {
					set = set[:w]
				}
				if strings.Contains(set, `"MERCHANTID"`) {
					t.Errorf("%s writes Outlet.merchantId:\n%s", q.Name, stmt)
				}
			}
		}
	}
}

type fakeInspections struct {
	ok  bool
	err error
}

func (i *fakeInspections) InspectionValid(context.Context, string, time.Time) (bool, error) {
	return i.ok, i.err
}
