package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The isolation matrix (Go ADR-0002 §2.3): every realm's token against every
// other realm's routes, and every way a realm's own token can be wrong. It is
// generated from Router.Routes(), so a route added by any module is covered
// without editing this test. Probe routes (one Required and one Public per
// realm) make the matrix meaningful while modules have few routes, and are the
// only routes the positive cases call: a real handler is never run, because
// every negative case is refused before it.

var origins = map[auth.Audience]string{
	auth.Admin: "http://localhost:3002", auth.Merchant: "http://localhost:3000", auth.Customer: "http://localhost:3003",
}

// The same Clerk user id exists in every realm's directory: identity is per
// realm, so a match must never let one realm's token act in another.
const sameUser = "user_shared"

type matrixDir struct{}

func (matrixDir) Admin(context.Context, string) (*iam.AdminRecord, error) {
	return &iam.AdminRecord{ID: "adm", Status: "active", RoleName: "super_admin", HasRole: true,
		Scopes: []iam.ScopeRow{{ScopeType: "GLOBAL"}}}, nil
}

func (matrixDir) MerchantUser(context.Context, string) (*iam.MerchantUserRecord, error) {
	return &iam.MerchantUserRecord{ID: "mu", IsActive: true}, nil
}

func (matrixDir) Customer(context.Context, string) (*iam.CustomerRecord, error) {
	return &iam.CustomerRecord{ID: "cu", Status: "ACTIVE"}, nil
}

type noTenants struct{}

func (noTenants) MerchantsFor(context.Context, string) ([]iam.MerchantAccess, error) { return nil, nil }

type probeModule struct{}

const probeSegment = "/zz-isolation-probe"

func (probeModule) Name() string { return "probe" }
func (probeModule) RegisterRoutes(r httpx.Routes) {
	who := func(w http.ResponseWriter, r *http.Request) error {
		if a, ok := iam.ActorFrom(r.Context()); ok {
			return httpx.OK(w, string(a.Realm))
		}
		return httpx.OK(w, "anonymous")
	}
	r.Admin.Handle("GET /api/admin/v1"+probeSegment, iam.SelfScoped("isolation probe"), who)
	r.Admin.Handle("GET /api/admin/v1"+probeSegment+"/public", auth.Public, who)
	r.Merchant.Handle("GET /api/merchant/v1"+probeSegment, auth.Required, who)
	r.Merchant.Handle("GET /api/meta/v1"+probeSegment, auth.Required, who)
	r.Merchant.Handle("GET /api/merchant/v1"+probeSegment+"/public", auth.Public, who)
	r.Customer.Handle("GET /api/customer/v1"+probeSegment, auth.Required, who)
	r.Customer.Handle("GET /api/customer/v1"+probeSegment+"/public", auth.Public, who)
	r.Courier.Handle("GET /api/courier/v1"+probeSegment, auth.Required, who)
	r.Internal.Handle("POST /internal/v1"+probeSegment, auth.Required, func(w http.ResponseWriter, r *http.Request) error {
		if p, ok := auth.PrincipalFrom(r.Context()); ok {
			return httpx.OK(w, string(p.Audience))
		}
		return httpx.OK(w, "anonymous")
	})
}

type matrix struct {
	h         http.Handler
	routes    []httpx.Route
	instances map[auth.Audience]*iamtest.Instance
}

func newMatrix(t *testing.T) matrix {
	t.Helper()
	inst := map[auth.Audience]*iamtest.Instance{}
	realms := map[auth.Audience]config.ClerkRealm{}
	for _, a := range auth.Audiences {
		i := iamtest.NewInstance(string(a))
		t.Cleanup(i.Close)
		inst[a] = i
		realms[a] = config.ClerkRealm{Issuer: i.Issuer, JWKSURL: i.JWKSURL(), AuthorizedParties: []string{origins[a]}}
	}
	// The real modules (their routes join the matrix), with IAM configured
	// for test Clerk instances and a directory that knows everyone.
	mods := newModules(Deps{Config: config.Config{Clerk: realms}})
	mods.iam = iam.New(realms, iam.Deps{Directory: matrixDir{}, Tenants: noTenants{}})
	rt := buildRouter(health.New(nil), mods.authenticators(), append(mods.enabled(), probeModule{}))
	return matrix{h: rt.Handler(), routes: rt.Routes(), instances: inst}
}

func (m matrix) call(method, path, token string) (int, string, string) {
	// "{$}" is the trailing slash itself; any other wildcard becomes a literal segment.
	req := httptest.NewRequest(method, strings.ReplaceAll(strings.ReplaceAll(path, "{$}", ""), "{", "x"), nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	m.h.ServeHTTP(rec, req)
	var body struct {
		Code string `json:"code"`
		Data any    `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.Code, fmt.Sprint(body.Data)
}

// badTokens are the realm's own tokens, each wrong in one way.
func badTokens(own, other *iamtest.Instance, origin string) map[string]string {
	with := func(change func(map[string]any)) string {
		c := own.Claims(sameUser, origin)
		change(c)
		return own.Sign(c, nil)
	}
	return map[string]string{
		"expired":                with(func(c map[string]any) { c["exp"] = c["iat"].(int64) - 120 }),
		"not yet valid":          with(func(c map[string]any) { c["nbf"] = c["iat"].(int64) + 120 }),
		"wrong azp":              own.Token(sameUser, "https://evil.example"),
		"missing azp":            with(func(c map[string]any) { delete(c, "azp") }),
		"alg none":               own.Sign(own.Claims(sameUser, origin), map[string]any{"alg": "none"}),
		"alg HS256":              own.Sign(own.Claims(sameUser, origin), map[string]any{"alg": "HS256"}),
		"unknown kid":            own.Sign(own.Claims(sameUser, origin), map[string]any{"kid": "forged"}),
		"another realm's key":    other.Sign(own.Claims(sameUser, origin), nil),
		"another key, this kid":  other.Sign(own.Claims(sameUser, origin), map[string]any{"kid": own.Kid}),
		"another realm's issuer": with(func(c map[string]any) { c["iss"] = other.Issuer }),
		"not a JWT":              "definitely-not-a-jwt",
	}
}

func TestIsolationMatrix(t *testing.T) {
	m := newMatrix(t)
	checked := 0
	for _, rt := range m.routes {
		if rt.Audience == "" || rt.Policy.AllowsAnonymous() {
			continue // root routes; public routes are covered by TestPublicRoutesNeverAttachAnotherRealm
		}
		own := m.instances[rt.Audience]
		route := rt.Method + " " + rt.Path
		// 1. No token.
		if status, c, _ := m.call(rt.Method, rt.Path, ""); status != 401 || c != "MISSING_TOKEN" {
			t.Errorf("%s with no token: %d %s", route, status, c)
		}
		if rt.Audience == auth.Internal {
			// No Clerk realm's valid token opens an internal route: bearer
			// tokens are not its credentials (TestInternalRoutes covers the secret).
			for _, a := range auth.Audiences {
				tok := m.instances[a].Token(sameUser, origins[a])
				if status, c, _ := m.call(rt.Method, rt.Path, tok); status != 401 || c != "MISSING_TOKEN" {
					t.Errorf("%s with a %s token: %d %s", route, a, status, c)
				}
			}
			checked++
			continue
		}
		// 2. Every other realm's valid token for the same user id.
		for _, a := range auth.Audiences {
			if a == rt.Audience {
				continue
			}
			tok := m.instances[a].Token(sameUser, origins[a])
			if status, c, _ := m.call(rt.Method, rt.Path, tok); status != 401 || c != "INVALID_TOKEN" {
				t.Errorf("%s with a %s token: %d %s", route, a, status, c)
			}
		}
		// 3. The realm's own token, wrong in every way.
		other := m.instances[auth.Customer]
		if rt.Audience == auth.Customer {
			other = m.instances[auth.Admin]
		}
		for name, tok := range badTokens(own, other, origins[rt.Audience]) {
			if status, c, _ := m.call(rt.Method, rt.Path, tok); status != 401 || c != "INVALID_TOKEN" {
				t.Errorf("%s with own token, %s: %d %s", route, name, status, c)
			}
		}
		checked++
	}
	if checked < 6 {
		t.Fatalf("matrix covered %d routes; the Required probes alone are 6", checked)
	}
}

func TestOwnRealmTokenReachesItsProbe(t *testing.T) {
	m := newMatrix(t)
	for _, c := range []struct {
		realm auth.Audience
		path  string
	}{
		{auth.Admin, "/api/admin/v1" + probeSegment},
		{auth.Merchant, "/api/merchant/v1" + probeSegment},
		{auth.Merchant, "/api/meta/v1" + probeSegment},
		{auth.Customer, "/api/customer/v1" + probeSegment},
	} {
		tok := m.instances[c.realm].Token(sameUser, origins[c.realm])
		if status, code, data := m.call("GET", c.path, tok); status != 200 || data != string(c.realm) {
			t.Errorf("%s token on %s: %d %s %s", c.realm, c.path, status, code, data)
		}
	}
	// Courier is configured but has no principal store: DenyAll, even for its own token.
	tok := m.instances[auth.Courier].Token(sameUser, "")
	if status, _, _ := m.call("GET", "/api/courier/v1"+probeSegment, tok); status != 401 {
		t.Errorf("courier token on courier probe: %d", status)
	}
}

func TestPublicRoutesNeverAttachAnotherRealm(t *testing.T) {
	m := newMatrix(t)
	for _, realm := range []auth.Audience{auth.Admin, auth.Merchant, auth.Customer} {
		path := "/api/" + string(realm) + "/v1" + probeSegment + "/public"
		for _, a := range auth.Audiences {
			tok := m.instances[a].Token(sameUser, origins[a])
			want := "anonymous"
			if a == realm {
				want = string(realm)
			}
			if status, _, data := m.call("GET", path, tok); status != 200 || data != want {
				t.Errorf("%s token on %s public probe: %d %s, want %s", a, realm, status, data, want)
			}
		}
	}
}
