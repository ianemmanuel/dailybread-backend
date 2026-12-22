package merchants

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// get calls a read handler with a query string.
func (f *fixture) get(scope iam.Scope, hf httpx.HandlerFunc, id, query string) (resp, string) {
	f.t.Helper()
	f.h.Sessions = session.New(f.db)
	req := httptest.NewRequest("GET", "/x?"+query, nil)
	req.SetPathValue("id", id)
	req = req.WithContext(admintest.WithAdmin(req.Context(), f.admin, scope))
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var r resp
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	r.Status = rec.Code
	return r, rec.Body.String()
}

type listResult struct {
	Accounts []struct {
		ID           string                `json:"id"`
		Status       string                `json:"status"`
		Country      struct{ Name string } `json:"country"`
		MerchantType struct{ Name string } `json:"merchantType"`
		Count        struct{ Outlets int } `json:"_count"`
	} `json:"accounts"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	TotalPages int `json:"totalPages"`
}

func (f *fixture) list(scope iam.Scope, query string) (resp, listResult) {
	f.t.Helper()
	r, _ := f.get(scope, f.h.List, "", query)
	var out listResult
	_ = json.Unmarshal(r.Data, &out)
	return r, out
}

func ids(l listResult) []string {
	var out []string
	for _, a := range l.Accounts {
		out = append(out, a.ID)
	}
	return out
}

func TestAccountDirectoryScopeAndFilters(t *testing.T) {
	f := newFixture(t)

	// GLOBAL sees both of this test's merchants; the search keeps the dev
	// database's other rows out.
	r, all := f.list(iam.GlobalScope, "search=ZZ%20one&search=ZZ%20one")
	want(t, r, 200, "")
	if all.Total != 1 || all.Accounts[0].ID != f.merchant || all.Accounts[0].Country.Name != "ZZ Life A" || all.Accounts[0].MerchantType.Name != "ZZ Life Type" {
		t.Fatalf("global list: %+v", all)
	}

	// A COUNTRY admin of A never sees B's merchant (not even by search), and
	// a country filter naming B is 404, the same as an unknown country.
	_, a := f.list(iam.CountryScope(f.country), "search=ZZ%20two")
	if a.Total != 0 || len(a.Accounts) != 0 {
		t.Fatalf("country A admin saw B's merchant: %+v", a)
	}
	r, _ = f.list(iam.CountryScope(f.country), "countrySlug=zz-life-b")
	want(t, r, 404, "COUNTRY_NOT_FOUND")
	r, _ = f.list(iam.CountryScope(f.country), "countrySlug=no-such-country")
	want(t, r, 404, "COUNTRY_NOT_FOUND")
	_, withSlug := f.list(iam.CountryScope(f.country), "countrySlug=zz-life-a&search=ZZ%20one")
	if withSlug.Total != 1 {
		t.Fatalf("country filter by slug: %+v", withSlug)
	}

	// A MARKET admin has no merchant accounts: country-wide data is a COUNTRY admin's.
	_, m := f.list(iam.MarketScope("area-x", f.country), "search=ZZ%20one")
	if m.Total != 0 {
		t.Fatalf("market admin saw a merchant: %+v", m)
	}

	// Filters: status, banned only, an invalid status, wildcard characters are literal.
	f.one(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED', "suspensionReason" = 'x', "suspendedAt" = now() WHERE "id" = $1 RETURNING "id"`, f.merchant)
	_, susp := f.list(iam.GlobalScope, "status=SUSPENDED&search=ZZ%20one")
	if susp.Total != 1 {
		t.Fatalf("status filter: %+v", susp)
	}
	_, none := f.list(iam.GlobalScope, "status=ACTIVE&search=ZZ%20one")
	if none.Total != 0 {
		t.Fatalf("status filter excludes: %+v", none)
	}
	r, _ = f.list(iam.GlobalScope, "status=DELETED")
	want(t, r, 400, "VALIDATION_ERROR")
	_, wild := f.list(iam.GlobalScope, "search=ZZ%25")
	if wild.Total != 0 {
		t.Fatalf("a percent sign in the search must be literal: %+v", wild)
	}
	f.one(`UPDATE "MerchantAccount" SET "status" = 'BANNED', "bannedAt" = now(), "banReason" = 'x' WHERE "id" = $1 RETURNING "id"`, f.foreign)
	_, banned := f.list(iam.GlobalScope, "bannedOnly=true&search=ZZ%20two")
	if banned.Total != 1 || banned.Accounts[0].Status != "BANNED" {
		t.Fatalf("bannedOnly: %+v", banned)
	}

	// Paging and sorting: both of ours, by name, descending, one per page.
	_, p1 := f.list(iam.GlobalScope, "search=zz%20&sort=legalBusinessName&dir=desc&page=1&pageSize=1")
	_, p2 := f.list(iam.GlobalScope, "search=zz%20&sort=legalBusinessName&dir=desc&page=2&pageSize=1")
	if len(p1.Accounts) != 1 || len(p2.Accounts) != 1 || p1.Accounts[0].ID != f.foreign || p2.Accounts[0].ID != f.merchant || p1.TotalPages < 2 {
		t.Fatalf("paging/sort: %v then %v (pages %d)", ids(p1), ids(p2), p1.TotalPages)
	}
}

func TestAccountExport(t *testing.T) {
	f := newFixture(t)
	f.one(`UPDATE "MerchantAccount" SET "commissionRateBps" = 1250, "legalBusinessName" = 'ZZ "quoted", one' WHERE "id" = $1 RETURNING "id"`, f.merchant)
	// Its own City: CI's database has none.
	city := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Export City',$1,'ACTIVE') RETURNING "id"`, f.country)
	f.one(`INSERT INTO "Outlet" ("merchantId","name","cityId","addressLine1","latitude","longitude") VALUES ($1,'o1',$2,'a',0,0) RETURNING "id"`, f.merchant, city)

	r, body := f.get(iam.GlobalScope, f.h.Export, "", "search=quoted")
	want(t, r, 200, "")
	lines := strings.Split(body, "\r\n")
	if lines[0] != "Business Name,Business Email,Country,Category,Status,Outlets,Commission Rate,Joined" {
		t.Fatalf("header: %q", lines[0])
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[1], `"ZZ ""quoted"", one",zz-life-biz-one@example.test,ZZ Life A,ZZ Life Type,ACTIVE,`) || !strings.Contains(lines[1], ",ACTIVE,1,12.5%,") {
		t.Fatalf("row: %q", lines)
	}

	// Another country's admin exports nothing of it.
	_, other := f.get(iam.CountryScope(f.country2), f.h.Export, "", "search=quoted")
	if strings.Count(other, "\r\n") != 0 {
		t.Fatalf("out-of-scope export leaked: %q", other)
	}
	if c := commission(nil); c != "" {
		t.Fatalf("no rate must be empty, got %q", c)
	}
}

func TestAccountDetail(t *testing.T) {
	f := newFixture(t)
	f.one(`INSERT INTO "MerchantSuspension" ("merchantId","source","reason","startsAt") VALUES ($1,'PLATFORM','late filings',$2) RETURNING "id"`, f.merchant, f.clock)

	r, _ := f.get(iam.GlobalScope, f.h.Get, f.merchant, "")
	want(t, r, 200, "")
	var d struct {
		ID              string                            `json:"id"`
		LegalName       string                            `json:"legalBusinessName"`
		Country         struct{ Name, Slug string }       `json:"country"`
		Application     struct{ ID, Status string }       `json:"application"`
		User            struct{ IsBanned bool }           `json:"user"`
		Outlets         []any                             `json:"outlets"`
		GoLive          struct{ CanGoLive bool }          `json:"goLiveStatus"`
		OpenSuspensions []struct{ Source, Reason string } `json:"openSuspensions"`
		LegalEntity     any                               `json:"legalEntity"`
	}
	if err := json.Unmarshal(r.Data, &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != f.merchant || d.LegalName != "ZZ one" || d.Country.Slug != "zz-life-a" || d.Application.Status != "APPROVED" ||
		len(d.OpenSuspensions) != 1 || d.OpenSuspensions[0].Source != "PLATFORM" || d.LegalEntity != nil || d.Outlets == nil {
		t.Fatalf("detail: %s", r.Data)
	}

	// Another country's admin, a MARKET admin and an unknown id all read as missing.
	for _, s := range []iam.Scope{iam.CountryScope(f.country2), iam.MarketScope("area-x", f.country)} {
		r, _ = f.get(s, f.h.Get, f.merchant, "")
		want(t, r, 404, "NOT_FOUND")
	}
	r, _ = f.get(iam.GlobalScope, f.h.Get, "no-such-id", "")
	want(t, r, 404, "NOT_FOUND")
}
