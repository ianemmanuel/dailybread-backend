package httpx

import (
	"context"
	"net/http"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// resolvingAuthn verifies like fakeAuthn, and resolves the account: "good"
// resolves, "suspended" is a verified caller whose account is refused, and
// "mfa" is refused at authentication with the authenticator's own response.
type resolvingAuthn struct{}

type accountKey struct{}

func (resolvingAuthn) Authenticate(r *http.Request) (auth.Principal, error) {
	token, ok := auth.BearerToken(r)
	switch {
	case !ok:
		return auth.Principal{}, auth.ErrNoCredentials
	case token == "good" || token == "suspended":
		return auth.Principal{Audience: auth.Admin, ExternalAuthID: token}, nil
	case token == "mfa":
		return auth.Principal{}, NewError(http.StatusUnauthorized, "MFA_REQUIRED", "Multi-factor authentication is required.")
	default:
		return auth.Principal{}, auth.ErrInvalidCredentials
	}
}

func (resolvingAuthn) Resolve(ctx context.Context, p auth.Principal) (context.Context, error) {
	if p.ExternalAuthID == "suspended" {
		return ctx, NewError(http.StatusForbidden, "ACCOUNT_SUSPENDED", "This account has been suspended. Contact your administrator.")
	}
	return context.WithValue(ctx, accountKey{}, "account-of-"+p.ExternalAuthID), nil
}

func resolvingRouter() http.Handler {
	rt := NewRouter()
	g := rt.Group(auth.Admin, resolvingAuthn{}, "/api/admin/v1")
	who := func(w http.ResponseWriter, r *http.Request) error {
		if a, ok := r.Context().Value(accountKey{}).(string); ok {
			return OK(w, a)
		}
		return OK(w, "anonymous")
	}
	g.Handle("GET /api/admin/v1/private", auth.Required, who)
	g.Handle("GET /api/admin/v1/public", auth.Public, who)
	g.Handle("GET /api/admin/v1/gated", auth.Gated("permission:x", func(r *http.Request) error {
		if r.Context().Value(accountKey{}) == nil {
			panic("a gate must only run for a resolved caller")
		}
		return NewError(http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action")
	}), who)
	return rt.Handler()
}

func TestResolverAndGate(t *testing.T) {
	h := resolvingRouter()
	bearer := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }
	for _, c := range []struct {
		name, path string
		header     map[string]string
		status     int
		body       string
	}{
		{"resolved caller reaches the handler with its account", "/api/admin/v1/private", bearer("good"), 200,
			`{"status":"success","data":"account-of-good"}`},
		{"an account refused by the resolver is the response", "/api/admin/v1/private", bearer("suspended"), 403,
			`{"status":"error","message":"This account has been suspended. Contact your administrator.","code":"ACCOUNT_SUSPENDED"}`},
		{"on a public route a refused account is anonymous", "/api/admin/v1/public", bearer("suspended"), 200,
			`{"status":"success","data":"anonymous"}`},
		{"the authenticator's own error is the 401", "/api/admin/v1/private", bearer("mfa"), 401,
			`{"status":"error","message":"Multi-factor authentication is required.","code":"MFA_REQUIRED"}`},
		{"and is anonymous on a public route", "/api/admin/v1/public", bearer("mfa"), 200,
			`{"status":"success","data":"anonymous"}`},
		{"a gate refuses after resolution", "/api/admin/v1/gated", bearer("good"), 403,
			`{"status":"error","message":"You do not have permission to perform this action","code":"FORBIDDEN"}`},
		{"a gate never runs for an anonymous caller", "/api/admin/v1/gated", nil, 401,
			`{"status":"error","message":"Missing or malformed token","code":"MISSING_TOKEN"}`},
		{"nor for a refused account", "/api/admin/v1/gated", bearer("suspended"), 403,
			`{"status":"error","message":"This account has been suspended. Contact your administrator.","code":"ACCOUNT_SUSPENDED"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, body := serve(t, h, "GET", c.path, nil, c.header)
			expect(t, res, body, c.status, c.body)
		})
	}
}

func TestGatedPolicyIsRequiredAndTagged(t *testing.T) {
	p := auth.Gated("permission:x", func(*http.Request) error { return nil })
	if !p.IsSet() || p.AllowsAnonymous() || p.Tag() != "permission:x" || p.Gate() == nil || p.String() != "required permission:x" {
		t.Fatalf("gated policy: %v", p)
	}
}
