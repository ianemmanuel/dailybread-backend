package app

import (
	"net/http"
	"testing"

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
	rt := buildRouter(health.New(nil), authenticators(Deps{}), enabledModules(Deps{}))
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
	rt := buildRouter(health.New(nil), authenticators(Deps{}), []Module{forgetfulModule{}})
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
