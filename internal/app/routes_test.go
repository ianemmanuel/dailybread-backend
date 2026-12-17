package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// unsetPolicies returns the routes registered without auth.Required or auth.Public.
func unsetPolicies(routes []httpx.Route) []httpx.Route {
	var out []httpx.Route
	for _, r := range routes {
		if !r.Policy.IsSet() {
			out = append(out, r)
		}
	}
	return out
}

// TestEveryRouteHasAnExplicitPolicy walks every route the real app mounts and
// fails on any without an explicit policy (Go ADR-0001 rule 3, secure by
// default). A route is public only when someone wrote auth.Public.
func TestEveryRouteHasAnExplicitPolicy(t *testing.T) {
	mods := newModules(Deps{})
	rt := buildRouter(health.New(nil), mods.authenticators(), mods.enabled())
	routes := rt.Routes()
	if len(routes) == 0 {
		t.Fatal("no routes registered")
	}
	for _, r := range unsetPolicies(routes) {
		t.Errorf("%s %s (%s group) has no policy: pass auth.Required or auth.Public", r.Method, r.Path, r.Audience)
	}
	for _, r := range routes {
		t.Logf("%-6s %-40s %-9s %s", r.Method, r.Path, r.Audience, r.Policy)
	}
}

// The walker must catch a module that forgets its policy.
type forgetfulModule struct{}

func (forgetfulModule) Name() string { return "forgetful" }
func (forgetfulModule) RegisterRoutes(r httpx.Routes) {
	noop := func(http.ResponseWriter, *http.Request) error { return nil }
	r.Customer.Handle("GET /api/customer/v1/explicit", auth.Public, noop)
	var zero auth.Policy
	r.Customer.Handle("GET /api/customer/v1/forgotten", zero, noop)
}

func TestPolicyWalkerCatchesAForgottenPolicy(t *testing.T) {
	rt := buildRouter(health.New(nil), newModules(Deps{}).authenticators(), []Module{forgetfulModule{}})
	unset := unsetPolicies(rt.Routes())
	if len(unset) != 1 || unset[0].Path != "/api/customer/v1/forgotten" {
		t.Fatalf("walker found %v, want exactly the forgotten route", unset)
	}
}

func TestAudienceGroupsOwnTheirPrefixes(t *testing.T) {
	type mount struct {
		group   func(httpx.Routes) *httpx.Group
		pattern string
	}
	ok := []mount{
		{func(r httpx.Routes) *httpx.Group { return r.Admin }, "GET /api/admin/v1/users"},
		{func(r httpx.Routes) *httpx.Group { return r.Merchant }, "GET /api/merchant/v1/outlets"},
		{func(r httpx.Routes) *httpx.Group { return r.Merchant }, "GET /api/meta/v1/countries"},
		{func(r httpx.Routes) *httpx.Group { return r.Customer }, "GET /api/customer/v1/markets"},
		{func(r httpx.Routes) *httpx.Group { return r.Courier }, "GET /api/courier/v1/jobs"},
		{func(r httpx.Routes) *httpx.Group { return r.Root }, "POST /webhooks/clerk/admin"},
	}
	bad := []mount{
		{func(r httpx.Routes) *httpx.Group { return r.Customer }, "GET /api/admin/v1/users"},
		{func(r httpx.Routes) *httpx.Group { return r.Admin }, "GET /api/meta/v1/countries"},
		{func(r httpx.Routes) *httpx.Group { return r.Root }, "GET /api/customer/v1/markets"},
		{func(r httpx.Routes) *httpx.Group { return r.Admin }, "/api/admin/v1/no-method"},
	}
	noop := func(http.ResponseWriter, *http.Request) error { return nil }
	try := func(m mount) (panicked bool) {
		defer func() { panicked = recover() != nil }()
		var captured httpx.Routes
		buildRouter(health.New(nil), nil, []Module{captureModule{&captured}})
		m.group(captured).Handle(m.pattern, auth.Public, noop)
		return false
	}
	for _, m := range ok {
		if try(m) {
			t.Errorf("%q was refused", m.pattern)
		}
	}
	for _, m := range bad {
		if !try(m) {
			t.Errorf("%q was accepted", m.pattern)
		}
	}
}

type captureModule struct{ into *httpx.Routes }

func (captureModule) Name() string                    { return "capture" }
func (c captureModule) RegisterRoutes(r httpx.Routes) { *c.into = r }

// adminPolicyViolations returns admin routes without iam.Permission,
// iam.AnyPermission or iam.SelfScoped, and non-admin routes that carry one
// (an admin permission means nothing in another realm).
func adminPolicyViolations(routes []httpx.Route) []string {
	var out []string
	for _, r := range routes {
		isAdmin := r.Audience == auth.Admin
		if isAdmin != iam.IsAdminPolicy(r.Policy) {
			out = append(out, r.Method+" "+r.Path+" ("+string(r.Audience)+", "+r.Policy.String()+")")
		}
	}
	return out
}

// TestEveryAdminRouteHasAPermission is the Express route-manifest rule: every
// admin route is gated by a permission, or declared self-scoped with a reason.
func TestEveryAdminRouteHasAPermission(t *testing.T) {
	mods := newModules(Deps{})
	for _, v := range adminPolicyViolations(buildRouter(health.New(nil), mods.authenticators(), mods.enabled()).Routes()) {
		t.Errorf("%s: admin routes need iam.Permission/AnyPermission/SelfScoped, and only admin routes may have them", v)
	}
}

type adminSlipModule struct{}

func (adminSlipModule) Name() string { return "slip" }
func (adminSlipModule) RegisterRoutes(r httpx.Routes) {
	noop := func(http.ResponseWriter, *http.Request) error { return nil }
	r.Admin.Handle("GET /api/admin/v1/gated", iam.Permission("merchants:meals:read"), noop)
	r.Admin.Handle("GET /api/admin/v1/me", iam.SelfScoped("own session"), noop)
	r.Admin.Handle("GET /api/admin/v1/ungated", auth.Required, noop)
	r.Customer.Handle("GET /api/customer/v1/misplaced", iam.Permission("merchants:meals:read"), noop)
}

func TestAdminPolicyRuleCatchesSlips(t *testing.T) {
	got := adminPolicyViolations(buildRouter(health.New(nil), nil, []Module{adminSlipModule{}}).Routes())
	want := []string{
		"GET /api/admin/v1/ungated (admin, required)",
		"GET /api/customer/v1/misplaced (customer, required permission:merchants:meals:read)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestZoneRoutesPermissions pins the permission of every operational zone
// route (Go ADR-0003 §7): reads settings:zones:read; create, edit, boundary,
// retire and delete settings:zones:write; the capability flags, activation
// and deactivation settings:zones:set_capabilities. A zone route added
// without a line here fails, so none can ship gated by the wrong key.
func TestZoneRoutesPermissions(t *testing.T) {
	const p = "/api/admin/v1/geography/operational-zones"
	read, write, launch := string(iam.PermSettingsZonesRead), string(iam.PermSettingsZonesWrite), string(iam.PermSettingsZonesSetCapabilities)
	want := map[string]string{
		"GET " + p:                          read,
		"POST " + p:                         write,
		"GET " + p + "/{id}":                read,
		"PATCH " + p + "/{id}":              write,
		"DELETE " + p + "/{id}":             write,
		"PUT " + p + "/{id}/boundary":       write,
		"PATCH " + p + "/{id}/capabilities": launch,
		"POST " + p + "/{id}/activate":      launch,
		"POST " + p + "/{id}/deactivate":    launch,
		"POST " + p + "/{id}/retire":        write,
		"GET " + p + "/{id}/history":        read,
	}
	mods := newModules(Deps{})
	seen := map[string]bool{}
	for _, r := range buildRouter(health.New(nil), mods.authenticators(), mods.enabled()).Routes() {
		if !strings.HasPrefix(r.Path, p) {
			continue
		}
		key := r.Method + " " + r.Path
		seen[key] = true
		perm, ok := want[key]
		if !ok {
			t.Errorf("%s is a zone route with no expected permission", key)
			continue
		}
		if r.Audience != auth.Admin || !strings.Contains(r.Policy.String(), perm) || strings.Count(r.Policy.String(), "settings:") != 1 {
			t.Errorf("%s: policy %q, want exactly %s", key, r.Policy.String(), perm)
		}
	}
	for k := range want {
		if !seen[k] {
			t.Errorf("%s is not registered", k)
		}
	}
}

// TestRestrictionRoutesPermissions pins the permission of every geographic
// restriction route (Go ADR-0003 §7, decision 14): reads
// settings:restrictions:read; create, modify and lift
// settings:restrictions:write. There is no DELETE route: restrictions are
// never deleted, and the test fails if one appears.
func TestRestrictionRoutesPermissions(t *testing.T) {
	const p = "/api/admin/v1/geography/restrictions"
	read, write := string(iam.PermSettingsRestrictionsRead), string(iam.PermSettingsRestrictionsWrite)
	want := map[string]string{
		"GET " + p:                   read,
		"POST " + p:                  write,
		"GET " + p + "/{id}":         read,
		"PATCH " + p + "/{id}":       write,
		"POST " + p + "/{id}/lift":   write,
		"GET " + p + "/{id}/history": read,
	}
	mods := newModules(Deps{})
	seen := map[string]bool{}
	for _, r := range buildRouter(health.New(nil), mods.authenticators(), mods.enabled()).Routes() {
		if !strings.HasPrefix(r.Path, p) {
			continue
		}
		key := r.Method + " " + r.Path
		seen[key] = true
		perm, ok := want[key]
		if !ok {
			t.Errorf("%s is a restriction route with no expected permission", key)
			continue
		}
		if r.Audience != auth.Admin || !strings.Contains(r.Policy.String(), perm) || strings.Count(r.Policy.String(), "settings:") != 1 {
			t.Errorf("%s: policy %q, want exactly %s", key, r.Policy.String(), perm)
		}
	}
	for k := range want {
		if !seen[k] {
			t.Errorf("%s is not registered", k)
		}
	}
}

// TestCityRoutesPermissions pins the permission of every city route (Go
// ADR-0003 §7, geography slice 11): reads settings:geography:read; create,
// update, activate and deactivate settings:geography:write. There is no DELETE
// route (a city is referenced by outlets, document types and admin scopes),
// and the test fails if one appears. A CITY admin's refusal is the handler's
// (D1), tested with the handlers.
func TestCityRoutesPermissions(t *testing.T) {
	const p = "/api/admin/v1/geography/cities"
	read, write := string(iam.PermSettingsGeographyRead), string(iam.PermSettingsGeographyWrite)
	want := map[string]string{
		"GET " + p:                       read,
		"POST " + p:                      write,
		"GET " + p + "/leaderboard":      read,
		"GET " + p + "/{id}":             read,
		"PATCH " + p + "/{id}":           write,
		"GET " + p + "/{id}/snapshot":    read,
		"POST " + p + "/{id}/activate":   write,
		"POST " + p + "/{id}/deactivate": write,
	}
	mods := newModules(Deps{})
	seen := map[string]bool{}
	for _, r := range buildRouter(health.New(nil), mods.authenticators(), mods.enabled()).Routes() {
		if !strings.HasPrefix(r.Path, p) {
			continue
		}
		key := r.Method + " " + r.Path
		seen[key] = true
		perm, ok := want[key]
		if !ok {
			t.Errorf("%s is a city route with no expected permission", key)
			continue
		}
		if r.Audience != auth.Admin || !strings.Contains(r.Policy.String(), perm) || strings.Count(r.Policy.String(), "settings:") != 1 {
			t.Errorf("%s: policy %q, want exactly %s", key, r.Policy.String(), perm)
		}
	}
	for k := range want {
		if !seen[k] {
			t.Errorf("%s is not registered", k)
		}
	}
}
