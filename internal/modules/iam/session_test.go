package iam_test

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The session handlers' exact bytes, with fake contributors. The diff harness
// (cmd/sessiondiff) proves the same bytes against Express with real data; this
// pins the assembly rules (which nav dots, null vs [], key order).

type navCalls struct{ compliance, appeals, profiles, meals int }

type fakeNav struct{ calls *navCalls }

// MarketNames knows one area; an unknown id is absent, as in Geography.
func (fakeNav) MarketNames(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if id == "nbo" {
			out[id] = "Nairobi Metro"
		}
	}
	return out, nil
}

func (f fakeNav) HasOpenComplianceIssues(context.Context, []string) (bool, error) {
	f.calls.compliance++
	return true, nil
}

func (f fakeNav) HasOpenAppealIssues(context.Context, []string) (bool, error) {
	f.calls.appeals++
	return false, nil
}

func (f fakeNav) HasFlaggedProfiles(context.Context, []string) (bool, error) {
	f.calls.profiles++
	return true, nil
}

func (f fakeNav) HasFlaggedMeals(context.Context, []string) (bool, error) {
	f.calls.meals++
	return false, nil
}

type fakeLifecycle struct{}

func (fakeLifecycle) MerchantLifecycle(context.Context, string) (iam.MerchantLifecycle, error) {
	return iam.MerchantLifecycle{State: "DRAFT", Application: map[string]string{"id": "app_1"}}, nil
}

type fakeCustomer struct{}

func (fakeCustomer) CustomerSession(_ context.Context, id string) (any, error) {
	return map[string]string{"customerId": id}, nil
}

func sessionServer(t *testing.T, dir fakeDir, calls *navCalls) (func(path, token string) string, map[auth.Audience]*iamtest.Instance) {
	t.Helper()
	inst := map[auth.Audience]*iamtest.Instance{}
	realms := map[auth.Audience]config.ClerkRealm{}
	origins := map[auth.Audience]string{auth.Admin: erp, auth.Merchant: dash, auth.Customer: shop}
	for a, o := range origins {
		i := iamtest.NewInstance(string(a))
		t.Cleanup(i.Close)
		inst[a] = i
		realms[a] = config.ClerkRealm{Issuer: i.Issuer, JWKSURL: i.JWKSURL(), AuthorizedParties: []string{o}}
	}
	nav := fakeNav{calls: calls}
	m := iam.New(realms, iam.Deps{Directory: dir, Tenants: fakeTenants{}, Sessions: iam.SessionContributors{
		MerchantNav: nav, MealNav: nav, Markets: nav, Merchant: fakeLifecycle{}, Customer: fakeCustomer{},
	}})
	authns := m.Authenticators()
	rt := httpx.NewRouter()
	m.RegisterRoutes(httpx.Routes{
		Root:     rt.Root(),
		Admin:    rt.Group(auth.Admin, authns[auth.Admin], "/api/admin/v1"),
		Merchant: rt.Group(auth.Merchant, authns[auth.Merchant], "/api/merchant/v1", "/api/meta/v1"),
		Customer: rt.Group(auth.Customer, authns[auth.Customer], "/api/customer/v1"),
		Courier:  rt.Group(auth.Courier, auth.DenyAll{}, "/api/courier/v1"),
	})
	h := rt.Handler()
	return func(path, token string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		b, _ := io.ReadAll(rec.Body)
		return string(b)
	}, inst
}

func adminRecord(role string, scope iam.ScopeRow, grants ...iam.PermissionKey) iam.AdminRecord {
	a := iam.AdminRecord{
		ID: "adm_1", Email: "ops@example.test", Status: "active", RoleName: role, HasRole: true,
		Profile: iam.AdminProfile{FirstName: "Ada", LastName: "Ops", RoleDisplayName: "Merchant Ops"},
		Scopes:  []iam.ScopeRow{scope},
	}
	for _, g := range grants {
		a.RolePool = append(a.RolePool, iam.PermissionRow{Key: g, IsActive: true})
		a.Grants = append(a.Grants, iam.PermissionRow{Key: g, IsActive: true})
	}
	return a
}

func TestAdminSessionBytes(t *testing.T) {
	kenya := iam.ScopeRow{ID: "s1", ScopeType: "COUNTRY", CountryID: "ke"}
	nbo := iam.ScopeRow{ID: "s2", ScopeType: "MARKET", CountryID: "ke", MarketplaceAreaID: "nbo", AreaCountryID: "ke", AreaAuthorized: true}
	all := []iam.PermissionKey{iam.PermMerchantsComplianceRead, iam.PermMerchantsAppealsRead, iam.PermMerchantsProfilesModerate, iam.PermMerchantsMealsModerate}
	noRole := adminRecord("merchant_ops", kenya)
	noRole.RoleName, noRole.HasRole, noRole.Profile.RoleDisplayName = "", false, ""
	middle := "Q"
	global := adminRecord("super_admin", iam.ScopeRow{ID: "s3", ScopeType: "GLOBAL"}, all...)
	global.Profile.MiddleName = &middle

	dir := fakeDir{admins: map[string]iam.AdminRecord{
		"u_country": adminRecord("merchant_ops", kenya, all...),
		"u_market":  adminRecord("merchant_ops", nbo, all...),
		"u_global":  global,
		"u_norole":  noRole,
	}}
	var calls navCalls
	get, inst := sessionServer(t, dir, &calls)
	tok := func(sub string) string { return inst[auth.Admin].Token(sub, erp) }

	scope := func(valid, reason, global, countries, areas, marketCountry, tier, rows string) string {
		return `"scope":{"valid":` + valid + `,"invalidReason":` + reason + `,"isGlobal":` + global + `,"countryIds":` + countries +
			`,"marketplaceAreaIds":` + areas + `,"marketCountryId":` + marketCountry + `,"tier":"` + tier + `","scopes":` + rows + `}`
	}
	perms := `["merchants:compliance:read","merchants:appeals:read","merchants:profiles:moderate","merchants:meals:moderate"]`
	for _, c := range []struct {
		sub, want string
		calls     navCalls
	}{
		{"u_country", `{"status":"success","data":{"id":"adm_1","email":"ops@example.test","firstName":"Ada","lastName":"Ops","middleName":null,` +
			`"role":{"name":"merchant_ops","displayName":"Merchant Ops"},"permissions":` + perms + `,` +
			scope("true", "null", "false", `["ke"]`, `[]`, "null", "COUNTRY", `[{"id":"s1","adminUserId":"adm_1","scopeType":"COUNTRY","countryId":"ke","marketplaceAreaId":null}]`) +
			`,"hasOpenComplianceIssues":true,"hasOpenAppealIssues":false,"hasFlaggedProfiles":true,"hasFlaggedMeals":false}}`,
			navCalls{1, 1, 1, 1}},
		// MARKET: no country in countryIds (it never acts country-wide), its
		// area and the area's country as a label, and the area's name (Go
		// only, last in scope); no dots (country-level figures) and no queries.
		{"u_market", `{"status":"success","data":{"id":"adm_1","email":"ops@example.test","firstName":"Ada","lastName":"Ops","middleName":null,` +
			`"role":{"name":"merchant_ops","displayName":"Merchant Ops"},"permissions":` + perms + `,` +
			strings.TrimSuffix(scope("true", "null", "false", `[]`, `["nbo"]`, `"ke"`, "MARKET", `[{"id":"s2","adminUserId":"adm_1","scopeType":"MARKET","countryId":"ke","marketplaceAreaId":"nbo"}]`), "}") +
			`,"market":{"id":"nbo","name":"Nairobi Metro"}}` + `}}`,
			navCalls{}},
		// GLOBAL: no dots, no queries.
		{"u_global", `{"status":"success","data":{"id":"adm_1","email":"ops@example.test","firstName":"Ada","lastName":"Ops","middleName":"Q",` +
			`"role":{"name":"super_admin","displayName":"Merchant Ops"},"permissions":` + perms + `,` +
			scope("true", "null", "true", `[]`, `[]`, "null", "GLOBAL", `[{"id":"s3","adminUserId":"adm_1","scopeType":"GLOBAL","countryId":null,"marketplaceAreaId":null}]`) + `}}`,
			navCalls{}},
		// No role: an invalid scope, empty authority, role null; still its own session.
		{"u_norole", `{"status":"success","data":{"id":"adm_1","email":"ops@example.test","firstName":"Ada","lastName":"Ops","middleName":null,` +
			`"role":null,"permissions":[],` +
			scope("false", `"NO_ROLE"`, "false", `[]`, `[]`, "null", "NONE", `[{"id":"s1","adminUserId":"adm_1","scopeType":"COUNTRY","countryId":"ke","marketplaceAreaId":null}]`) + `}}`,
			navCalls{}},
	} {
		t.Run(c.sub, func(t *testing.T) {
			calls = navCalls{}
			if got := get("/api/admin/v1/auth/session", tok(c.sub)); got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
			if calls != c.calls {
				t.Fatalf("nav queries %+v, want %+v", calls, c.calls)
			}
		})
	}
}

func TestMerchantSessionBytes(t *testing.T) {
	when := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	dir := fakeDir{merchants: map[string]iam.MerchantUserRecord{
		"u_m":      {ID: "mu_1", Email: "m@example.test", IsActive: true},
		"u_banned": {ID: "mu_2", Email: "b@example.test", IsActive: true, IsBanned: true, BanReason: ptr("fraud"), BannedAt: &when},
	}}
	get, inst := sessionServer(t, dir, &navCalls{})
	tok := func(sub string) string { return inst[auth.Merchant].Token(sub, dash) }
	want := `{"status":"success","message":"Session fetched","data":{"state":"DRAFT","merchantUser":{"id":"mu_1","email":"m@example.test",` +
		`"isActive":true,"isBanned":false,"banReason":null,"bannedAt":null},"application":{"id":"app_1"},"merchantAccount":null,"goLiveStatus":null,"membership":null}}`
	if got := get("/api/merchant/v1/auth/session", tok("u_m")); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	want = `{"status":"success","message":"Session fetched","data":{"state":"BANNED","merchantUser":{"id":"mu_2","email":"b@example.test",` +
		`"isActive":true,"isBanned":true,"banReason":"fraud","bannedAt":"2026-12-01T10:00:00.000Z"},"application":null,"merchantAccount":null,"goLiveStatus":null,"membership":null}}`
	if got := get("/api/merchant/v1/auth/session", tok("u_banned")); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestCustomerSessionIsTheContributorsPayload(t *testing.T) {
	dir := fakeDir{customers: map[string]iam.CustomerRecord{"u_c": {ID: "c_1", Status: "ACTIVE"}}}
	get, inst := sessionServer(t, dir, &navCalls{})
	want := `{"status":"success","message":"Session fetched","data":{"customerId":"c_1"}}`
	if got := get("/api/customer/v1/auth/session", inst[auth.Customer].Token("u_c", shop)); got != want {
		t.Fatalf("got %s", got)
	}
}
