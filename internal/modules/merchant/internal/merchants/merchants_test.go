package merchants

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type fixture struct {
	t        *testing.T
	db       pgx.Tx
	h        *Handlers
	st       *store.Store
	clock    time.Time
	admin    string
	country  string
	country2 string
	merchant string
	foreign  string
	mtype    string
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
	f := &fixture{t: t, db: tx, clock: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	f.st = store.New(tx, nil)
	f.h = &Handlers{Store: f.st, Now: func() time.Time { return f.clock }}
	f.admin = f.one(`INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ('zz-lifecycle-admin@example.test','Z','Z') RETURNING "id"`)
	f.country = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Life A','ZZLA','KES','+99971','zz-life-a') RETURNING "id"`)
	f.country2 = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Life B','ZZLB','KES','+99972','zz-life-b') RETURNING "id"`)
	f.mtype = f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Life Type','zz-life-type') RETURNING "id"`)
	f.merchant = f.account(f.country, "one")
	f.foreign = f.account(f.country2, "two")
	return f
}

func (f *fixture) account(country, name string) string {
	f.t.Helper()
	mtype := f.mtype
	user := f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ($1,$2) RETURNING "id"`, "user_zz_life_"+name, "zz-life-"+name+"@example.test")
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, mtype, user)
	return f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
			"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
			VALUES ($1,$2,$3,$4,$5,'+999'||length($4)||$4,'Z','Z','Somewhere',$6) RETURNING "id"`, mtype, app, country, "ZZ "+name, "zz-life-biz-"+name+"@example.test", user)
}

type resp struct {
	Status  int
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (f *fixture) call(scope iam.Scope, hf httpx.HandlerFunc, method, id, body string) resp {
	f.t.Helper()
	req := httptest.NewRequest(method, "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", id)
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
		t.Fatalf("got %d %s %q, want %d %s", r.Status, r.Code, r.Message, status, code)
	}
}

func (f *fixture) status(id string) string {
	return f.one(`SELECT "status"::text||'/'||coalesce("suspensionReason",'-') FROM "MerchantAccount" WHERE "id" = $1`, id)
}

func (f *fixture) gate(id string) string {
	s, err := access.StoreStatus{Store: f.st, Now: func() time.Time { return f.clock }}.MerchantStatus(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestLifecycleTransitions(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope
	want(t, f.call(g, f.h.Reinstate, "POST", f.merchant, ``), 400, "INVALID_STATUS")
	want(t, f.call(g, f.h.Suspend, "POST", f.merchant, `{}`), 400, "VALIDATION_ERROR")
	want(t, f.call(g, f.h.Suspend, "POST", f.merchant, `{"reason":"late filings"}`), 200, "")
	if s := f.status(f.merchant); s != "SUSPENDED/late filings" {
		t.Fatalf("after suspend: %s", s)
	}
	want(t, f.call(g, f.h.Suspend, "POST", f.merchant, `{"reason":"again"}`), 400, "ALREADY_SUSPENDED")
	// Compliance suspends too (its own record); lifting the platform one
	// keeps the merchant SUSPENDED.
	f.one(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt") VALUES ($1,'COMPLIANCE','licence expired',$2) RETURNING "id"`, f.merchant, f.clock.Add(time.Minute))
	f.clock = f.clock.Add(time.Hour)
	want(t, f.call(g, f.h.Reinstate, "POST", f.merchant, ``), 200, "")
	if s := f.status(f.merchant); s != "SUSPENDED/licence expired" {
		t.Fatalf("after platform lift with compliance open: %s", s)
	}
	want(t, f.call(g, f.h.Reinstate, "POST", f.merchant, ``), 409, "COMPLIANCE_SUSPENSION_OPEN")
	// Ban is terminal and supersedes the open records.
	want(t, f.call(g, f.h.Ban, "POST", f.merchant, `{"reason":"fraud"}`), 200, "")
	if s := f.one(`SELECT "status"::text||'/'||"banReason"||'/'||("bannedAt" IS NOT NULL)::text FROM "MerchantAccount" WHERE "id" = $1`, f.merchant); s != "BANNED/fraud/true" {
		t.Fatalf("after ban: %s", s)
	}
	if n := f.one(`SELECT count(*)::text FROM "MerchantSuspension" WHERE "merchantId" = $1 AND "liftedAt" IS NULL`, f.merchant); n != "0" {
		t.Fatalf("open suspensions after ban: %s", n)
	}
	want(t, f.call(g, f.h.Ban, "POST", f.merchant, `{"reason":"again"}`), 400, "ALREADY_BANNED")
	want(t, f.call(g, f.h.Unban, "POST", f.merchant, ``), 409, "BAN_IS_TERMINAL")
	want(t, f.call(g, f.h.Suspend, "POST", f.merchant, `{"reason":"x"}`), 400, "INVALID_STATUS")
	want(t, f.call(g, f.h.Reinstate, "POST", f.merchant, ``), 400, "INVALID_STATUS")
	// The ban never touched the person or Finance's rows.
	if s := f.one(`SELECT u."isBanned"::text FROM "MerchantUser" u JOIN "MerchantAccount" a ON a."userId" = u."id" WHERE a."id" = $1`, f.merchant); s != "false" {
		t.Fatal("ban must not write MerchantUser")
	}
	for _, a := range []string{"merchant_account.suspended", "merchant_account.reinstated", "merchant_account.banned"} {
		if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId" = $1 AND "action" = $2 AND "adminUserId" = $3`, f.merchant, a, f.admin); n != "1" {
			t.Fatalf("%s audit rows: %s", a, n)
		}
	}
	if n := f.one(`SELECT count(*)::text FROM "OutboxMessage" WHERE "topic" = 'merchant.merchant.changed' AND "key" = $1`, f.merchant); n != "3" {
		t.Fatalf("events: %s", n)
	}
}

func TestOutOfScopeMerchantIsNotFound(t *testing.T) {
	f := newFixture(t)
	scope := iam.CountryScope(f.country)
	for _, c := range []struct {
		hf   httpx.HandlerFunc
		body string
	}{{f.h.Suspend, `{"reason":"x"}`}, {f.h.Reinstate, ``}, {f.h.Ban, `{"reason":"x"}`}, {f.h.Unban, ``},
		{f.h.CreateLegalEntity, `{"legalName":"X Ltd","registrationNumber":"R1"}`}, {f.h.UnlinkLegalEntity, ``}} {
		want(t, f.call(scope, c.hf, "POST", f.foreign, c.body), 404, "NOT_FOUND")
	}
	want(t, f.call(scope, f.h.Suspend, "POST", "no-such-id", `{"reason":"x"}`), 404, "NOT_FOUND")
	want(t, f.call(iam.MarketScope("area", f.country), f.h.Suspend, "POST", f.merchant, `{"reason":"x"}`), 404, "NOT_FOUND")
	want(t, f.call(scope, f.h.Suspend, "POST", f.merchant, `{"reason":"x"}`), 200, "")
}

func TestTimedSuspensionExpires(t *testing.T) {
	f := newFixture(t)
	until := f.clock.Add(2 * time.Hour).Format(time.RFC3339)
	want(t, f.call(iam.GlobalScope, f.h.Suspend, "POST", f.merchant, `{"reason":"cooling off","until":"`+until+`"}`), 200, "")
	want(t, f.call(iam.GlobalScope, f.h.Suspend, "POST", f.foreign, `{"reason":"open-ended"}`), 200, "")
	past := f.clock.Add(-time.Hour).Format(time.RFC3339)
	want(t, f.call(iam.GlobalScope, f.h.Suspend, "POST", f.merchant, `{"reason":"x","until":"`+past+`"}`), 400, "VALIDATION_ERROR")
	if g := f.gate(f.merchant); g != "SUSPENDED" {
		t.Fatalf("gate before the end: %s", g)
	}
	f.clock = f.clock.Add(3 * time.Hour)
	// The gate sees the end at once; the stored status follows the job.
	if g := f.gate(f.merchant); g != "ACTIVE" {
		t.Fatalf("gate after the end: %s", g)
	}
	// The job lock is database-wide: another package's open test transaction
	// can hold it for a moment, so a miss is retried.
	var n int
	var err error
	for i := 0; i < 100 && n == 0; i++ {
		if n, err = ExpireDue(context.Background(), f.st, f.clock); n == 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err != nil || n < 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	if s := f.status(f.merchant); s != "ACTIVE/-" {
		t.Fatalf("after expiry: %s", s)
	}
	if s := f.status(f.foreign); s != "SUSPENDED/open-ended" || f.gate(f.foreign) != "SUSPENDED" {
		t.Fatalf("an open-ended suspension never expires: %s", s)
	}
	if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'merchant_account.suspension_expired' AND "adminUserId" IS NULL`, f.merchant); n != "1" {
		t.Fatalf("expiry audit: %s", n)
	}
	if n, _ := ExpireDue(context.Background(), f.st, f.clock); n != 0 {
		t.Fatalf("expiry is idempotent: %d", n)
	}
}

func TestLegalEntities(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope
	want(t, f.call(g, f.h.CreateLegalEntity, "POST", f.merchant, `{"legalName":"X Ltd"}`), 400, "VALIDATION_ERROR")
	r := f.call(g, f.h.CreateLegalEntity, "POST", f.merchant, `{"legalName":" X Holdings Ltd ","registrationNumber":"REG-9","taxRegistrationNumber":"TAX-9"}`)
	want(t, r, 201, "")
	var le LegalEntity
	_ = json.Unmarshal(r.Data, &le)
	if le.LegalName != "X Holdings Ltd" || le.JurisdictionCountryID != f.country || len(le.Merchants) != 1 || le.Merchants[0].ID != f.merchant {
		t.Fatalf("created: %+v", le)
	}
	// The same registration number in the jurisdiction is a duplicate…
	third := f.account(f.country, "three")
	want(t, f.call(g, f.h.CreateLegalEntity, "POST", third, `{"legalName":"Other","registrationNumber":"REG-9"}`), 409, "DUPLICATE_RECORD")
	// …so the brand links the existing entity instead: one legal person,
	// two merchants.
	want(t, f.call(g, f.h.LinkLegalEntity, "PUT", third, `{"legalEntityId":"`+le.ID+`"}`), 200, "")
	get := func(scope iam.Scope) resp {
		req := httptest.NewRequest("GET", "/x", nil)
		req.SetPathValue("id", le.ID)
		req = req.WithContext(admintest.WithAdmin(req.Context(), f.admin, scope))
		rec := httptest.NewRecorder()
		if err := f.h.GetLegalEntity(rec, req); err != nil {
			httpx.WriteError(rec, req, err)
		}
		var r resp
		_ = json.Unmarshal(rec.Body.Bytes(), &r)
		r.Status = rec.Code
		return r
	}
	r = get(iam.CountryScope(f.country))
	want(t, r, 200, "")
	_ = json.Unmarshal(r.Data, &le)
	if len(le.Merchants) != 2 {
		t.Fatalf("shared entity: %+v", le.Merchants)
	}
	// Another country's admin does not see it.
	want(t, get(iam.CountryScope(f.country2)), 404, "NOT_FOUND")
	// An entity of another jurisdiction cannot be linked.
	want(t, f.call(g, f.h.LinkLegalEntity, "PUT", f.foreign, `{"legalEntityId":"`+le.ID+`"}`), 404, "NOT_FOUND")
	want(t, f.call(g, f.h.UnlinkLegalEntity, "DELETE", third, ``), 200, "")
	want(t, f.call(g, f.h.UnlinkLegalEntity, "DELETE", third, ``), 404, "NOT_FOUND")
	for _, a := range []string{"legal_entity.created", "merchant_account.legal_entity_linked", "merchant_account.legal_entity_unlinked"} {
		if n := f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "action" = $1 AND "adminUserId" = $2`, a, f.admin); n == "0" {
			t.Fatalf("no %s audit", a)
		}
	}
}
