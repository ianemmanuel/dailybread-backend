package iam_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// fakeDir is a Directory over maps keyed by Clerk user id.
type fakeDir struct {
	admins    map[string]iam.AdminRecord
	merchants map[string]iam.MerchantUserRecord
	customers map[string]iam.CustomerRecord
	fail      bool
}

var errDB = errors.New("database is down")

func (f fakeDir) Admin(_ context.Context, id string) (*iam.AdminRecord, error) {
	if f.fail {
		return nil, errDB
	}
	if r, ok := f.admins[id]; ok {
		return &r, nil
	}
	return nil, nil
}

func (f fakeDir) MerchantUser(_ context.Context, id string) (*iam.MerchantUserRecord, error) {
	if r, ok := f.merchants[id]; ok {
		return &r, nil
	}
	return nil, nil
}

func (f fakeDir) Customer(_ context.Context, id string) (*iam.CustomerRecord, error) {
	if r, ok := f.customers[id]; ok {
		return &r, nil
	}
	return nil, nil
}

type fakeTenants map[string][]iam.MerchantAccess

func (f fakeTenants) MerchantsFor(_ context.Context, userID string) ([]iam.MerchantAccess, error) {
	return f[userID], nil
}

const (
	erp      = "http://localhost:3002"
	dash     = "http://localhost:3000"
	shop     = "http://localhost:3003"
	readKey  = iam.PermissionKey("merchants:meals:read")
	otherKey = iam.PermissionKey("finance:payouts:read")
)

type world struct {
	h                         http.Handler
	admin, merchant, customer *iamtest.Instance
}

func kenyaAdmin(status string, grants ...iam.PermissionKey) iam.AdminRecord {
	a := iam.AdminRecord{
		ID: "adm_" + status, Email: status + "@example.test", Status: status,
		RoleName: "merchant_ops", HasRole: true,
		RolePool: []iam.PermissionRow{{Key: readKey, IsActive: true}, {Key: otherKey, IsActive: true}},
		Scopes:   []iam.ScopeRow{{ScopeType: "COUNTRY", CountryID: "ke"}},
	}
	for _, g := range grants {
		a.Grants = append(a.Grants, iam.PermissionRow{Key: g, IsActive: true})
	}
	return a
}

func newWorld(t *testing.T, dir fakeDir, mfa bool) world {
	t.Helper()
	w := world{admin: iamtest.NewInstance("admin"), merchant: iamtest.NewInstance("merchant"), customer: iamtest.NewInstance("customer")}
	t.Cleanup(func() { w.admin.Close(); w.merchant.Close(); w.customer.Close() })
	realm := func(i *iamtest.Instance, origin string) config.ClerkRealm {
		return config.ClerkRealm{Issuer: i.Issuer, JWKSURL: i.JWKSURL(), AuthorizedParties: []string{origin}, RequireMFA: mfa}
	}
	m := iam.New(map[auth.Audience]config.ClerkRealm{
		auth.Admin: realm(w.admin, erp), auth.Merchant: realm(w.merchant, dash), auth.Customer: realm(w.customer, shop),
	}, iam.Deps{Directory: dir, Tenants: fakeTenants{"mu_1": {{MerchantID: "m_1", Role: iam.RoleMerchantAdmin, Outlets: iam.OutletScope{All: true}}}}})
	authns := m.Authenticators()

	rt := httpx.NewRouter()
	whoami := func(w http.ResponseWriter, r *http.Request) error {
		a, ok := iam.ActorFrom(r.Context())
		if !ok {
			return httpx.OK(w, "anonymous")
		}
		out := map[string]any{"id": a.ID, "realm": a.Realm}
		if ad, ok := iam.AdminAuthorityOf(a); ok {
			out["permissions"], out["scopeValid"] = ad.Permissions.Keys(), ad.ScopeValid
		}
		if mi, ok := iam.MerchantIdentityOf(a); ok {
			out["banned"] = mi.Banned
			if acc, err := iam.ActingMerchant(r); err == nil {
				out["merchant"] = acc.MerchantID
			}
		}
		return httpx.OK(w, out)
	}
	ad := rt.Group(auth.Admin, authns[auth.Admin], "/api/admin/v1")
	ad.Handle("GET /api/admin/v1/read", iam.Permission(readKey), whoami)
	ad.Handle("GET /api/admin/v1/other", iam.Permission(otherKey), whoami)
	ad.Handle("GET /api/admin/v1/any", iam.AnyPermission(otherKey, readKey), whoami)
	ad.Handle("GET /api/admin/v1/me", iam.SelfScoped("own session"), whoami)
	me := rt.Group(auth.Merchant, authns[auth.Merchant], "/api/merchant/v1")
	me.Handle("GET /api/merchant/v1/me", auth.Required, whoami)
	cu := rt.Group(auth.Customer, authns[auth.Customer], "/api/customer/v1")
	cu.Handle("GET /api/customer/v1/me", auth.Required, whoami)
	cu.Handle("GET /api/customer/v1/feed", auth.Public, whoami)
	w.h = rt.Handler()
	return w
}

func (w world) get(t *testing.T, path, token string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: %v %s", path, err, rec.Body.String())
	}
	return rec.Code, body
}

func code(body map[string]any) string {
	if c, ok := body["code"].(string); ok {
		return c
	}
	return "OK"
}

func defaultDir() fakeDir {
	return fakeDir{
		admins: map[string]iam.AdminRecord{
			"u_active":      kenyaAdmin("active", readKey),
			"u_suspended":   kenyaAdmin("suspended", readKey),
			"u_deactivated": kenyaAdmin("deactivated", readKey),
			"u_invited":     kenyaAdmin("invited", readKey),
			"u_noscope": func() iam.AdminRecord {
				a := kenyaAdmin("active", readKey)
				a.Scopes = nil
				return a
			}(),
		},
		merchants: map[string]iam.MerchantUserRecord{
			"u_m":        {ID: "mu_1", IsActive: true},
			"u_deleted":  {ID: "mu_2", IsActive: true, IsDeleted: true},
			"u_inactive": {ID: "mu_3"},
			"u_banned":   {ID: "mu_1", IsActive: true, IsBanned: true, BanReason: ptr("fraud")},
			"u_new":      {ID: "mu_4", IsActive: true},
		},
		customers: map[string]iam.CustomerRecord{
			"u_c":         {ID: "c_1", Status: "ACTIVE"},
			"u_csus":      {ID: "c_2", Status: "SUSPENDED", SuspensionReason: "Repeated chargebacks"},
			"u_csus_bare": {ID: "c_3", Status: "SUSPENDED"},
			"u_cdel":      {ID: "c_4", Status: "DELETED"},
			"u_cdel_at":   {ID: "c_5", Status: "ACTIVE", Deleted: true},
		},
	}
}

func TestAdminResolution(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	tok := func(sub string) string { return w.admin.Token(sub, erp) }
	for _, c := range []struct {
		name, path, sub string
		status          int
		code            string
	}{
		{"active admin with the key", "/api/admin/v1/read", "u_active", 200, "OK"},
		{"active admin without the key", "/api/admin/v1/other", "u_active", 403, "FORBIDDEN"},
		{"any of several keys", "/api/admin/v1/any", "u_active", 200, "OK"},
		{"self-scoped needs no key", "/api/admin/v1/me", "u_active", 200, "OK"},
		{"unknown admin", "/api/admin/v1/me", "u_nobody", 401, "ADMIN_USER_NOT_FOUND"},
		{"suspended", "/api/admin/v1/read", "u_suspended", 403, "ACCOUNT_SUSPENDED"},
		{"deactivated", "/api/admin/v1/read", "u_deactivated", 403, "ACCOUNT_DEACTIVATED"},
		{"invited", "/api/admin/v1/me", "u_invited", 403, "ACCOUNT_NOT_ACTIVATED"},
		{"invalid scope: no authority", "/api/admin/v1/read", "u_noscope", 403, "FORBIDDEN"},
		{"invalid scope still reaches its own session", "/api/admin/v1/me", "u_noscope", 200, "OK"},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, body := w.get(t, c.path, tok(c.sub))
			if status != c.status || code(body) != c.code {
				t.Fatalf("got %d %s, want %d %s: %v", status, code(body), c.status, c.code, body)
			}
		})
	}
	_, body := w.get(t, "/api/admin/v1/me", tok("u_noscope"))
	if data := body["data"].(map[string]any); data["scopeValid"] != false || data["permissions"] != nil {
		t.Fatalf("invalid scope actor: %v", data)
	}
}

func TestAdminMessagesAreExpress(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	_, body := w.get(t, "/api/admin/v1/read", w.admin.Token("u_suspended", erp))
	if body["message"] != "This account has been suspended. Contact your administrator." {
		t.Fatalf("message %v", body["message"])
	}
	_, body = w.get(t, "/api/admin/v1/other", w.admin.Token("u_active", erp))
	if body["message"] != "You do not have permission to perform this action" {
		t.Fatalf("message %v", body["message"])
	}
}

func TestADatabaseFailureIsNotAnAuthAnswer(t *testing.T) {
	dir := defaultDir()
	dir.fail = true
	w := newWorld(t, dir, false)
	status, body := w.get(t, "/api/admin/v1/me", w.admin.Token("u_active", erp))
	if status != 500 || code(body) != "INTERNAL_SERVER_ERROR" {
		t.Fatalf("got %d %v", status, body)
	}
}

func TestMerchantResolution(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	for _, c := range []struct {
		name, sub string
		status    int
		code      string
		merchant  any
		banned    any
	}{
		{"owner acts for its merchant", "u_m", 200, "OK", "m_1", false},
		{"no merchant yet (onboarding)", "u_new", 200, "OK", nil, false},
		{"banned resolves but acts for no merchant", "u_banned", 200, "OK", nil, true},
		{"unknown", "u_nobody", 401, "MERCHANT_USER_NOT_FOUND", nil, nil},
		{"deleted", "u_deleted", 403, "MERCHANT_DELETED", nil, nil},
		{"inactive", "u_inactive", 403, "MERCHANT_INACTIVE", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, body := w.get(t, "/api/merchant/v1/me", w.merchant.Token(c.sub, dash))
			if status != c.status || code(body) != c.code {
				t.Fatalf("got %d %s: %v", status, code(body), body)
			}
			if status == 200 {
				data := body["data"].(map[string]any)
				if data["merchant"] != c.merchant || data["banned"] != c.banned {
					t.Fatalf("actor %v", data)
				}
			}
		})
	}
}

func TestCustomerResolution(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	for _, c := range []struct {
		name, sub, path string
		status          int
		code, message   string
	}{
		{"active", "u_c", "/api/customer/v1/me", 200, "OK", ""},
		{"no account yet", "u_none", "/api/customer/v1/me", 503, "CUSTOMER_ACCOUNT_PENDING", "Your account is still being set up. Try again in a moment."},
		{"suspended, with its reason", "u_csus", "/api/customer/v1/me", 403, "CUSTOMER_SUSPENDED", "Repeated chargebacks"},
		{"suspended, no reason", "u_csus_bare", "/api/customer/v1/me", 403, "CUSTOMER_SUSPENDED", "This account has been suspended."},
		{"deleted", "u_cdel", "/api/customer/v1/me", 403, "CUSTOMER_DELETED", "This account no longer exists."},
		{"deletedAt set", "u_cdel_at", "/api/customer/v1/me", 403, "CUSTOMER_DELETED", "This account no longer exists."},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, body := w.get(t, c.path, w.customer.Token(c.sub, shop))
			if status != c.status || code(body) != c.code || (c.message != "" && body["message"] != c.message) {
				t.Fatalf("got %d %v", status, body)
			}
		})
	}
}

func TestPublicRoutesAttachOnlyUsableCustomers(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	for sub, want := range map[string]any{
		"u_c": "c_1", "u_csus": nil, "u_cdel": nil, "u_none": nil,
	} {
		status, body := w.get(t, "/api/customer/v1/feed", w.customer.Token(sub, shop))
		if status != 200 {
			t.Fatalf("%s: %d", sub, status)
		}
		var got any
		if data, ok := body["data"].(map[string]any); ok {
			got = data["id"]
		}
		if got != want {
			t.Errorf("%s: actor %v, want %v", sub, got, want)
		}
	}
	// Another realm's token on a public route is anonymous, never an actor.
	_, body := w.get(t, "/api/customer/v1/feed", w.admin.Token("u_active", erp))
	if body["data"] != "anonymous" {
		t.Fatalf("cross-realm token attached: %v", body)
	}
}

func TestRequireMFA(t *testing.T) {
	w := newWorld(t, defaultDir(), true)
	claims := w.admin.Claims("u_active", erp)
	status, body := w.get(t, "/api/admin/v1/me", w.admin.Sign(claims, nil)) // fva [0,-1]
	if status != 401 || code(body) != "MFA_REQUIRED" {
		t.Fatalf("got %d %v", status, body)
	}
	claims["fva"] = []int{0, 2}
	if status, _ := w.get(t, "/api/admin/v1/me", w.admin.Sign(claims, nil)); status != 200 {
		t.Fatalf("verified second factor: %d", status)
	}
}

func TestDisabledRealmsHaveNoAuthenticator(t *testing.T) {
	m := iam.New(map[auth.Audience]config.ClerkRealm{}, iam.Deps{})
	if len(m.Authenticators()) != 0 {
		t.Fatal("no realm is configured")
	}
	courier := iamtest.NewInstance("courier")
	defer courier.Close()
	m = iam.New(map[auth.Audience]config.ClerkRealm{auth.Courier: {Issuer: courier.Issuer, JWKSURL: courier.JWKSURL()}}, iam.Deps{})
	if _, ok := m.Authenticators()[auth.Courier]; ok {
		t.Fatal("courier has no principal store yet and must stay DenyAll")
	}
}

func TestActingMerchantNeverTrustsTheClient(t *testing.T) {
	w := newWorld(t, defaultDir(), false)
	req := httptest.NewRequest("GET", "/api/merchant/v1/me?merchantId=m_999", nil)
	req.Header.Set("Authorization", "Bearer "+w.merchant.Token("u_m", dash))
	req.Header.Set("X-Merchant-Id", "m_999")
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"merchant":"m_1"`) {
		t.Fatalf("got %s", rec.Body.String())
	}
}

func ptr(s string) *string { return &s }
