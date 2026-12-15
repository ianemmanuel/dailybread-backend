package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// HandlerFunc is a route handler. A returned error is mapped to the error
// envelope (WriteError), as next(err) reaches the Express error handler.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Route describes one registered route, for the policy test and for docs.
type Route struct {
	Method   string
	Path     string
	Audience auth.Audience // "" for root routes (/health, /ready, webhooks)
	Policy   auth.Policy
}

// Router is a stdlib ServeMux plus a registry of every route and its policy.
// Unmatched paths, and known paths with another method, answer the JSON
// 404 NOT_FOUND envelope (never HTML, never 405).
type Router struct {
	mux    *http.ServeMux
	routes []Route
	groups map[auth.Audience]*Group
	inner  []func(http.Handler) http.Handler
}

// Use adds a middleware between the global ones (correlation id, access log,
// panic recovery) and the routes, so what it answers is logged and carries
// the correlation id (the rate limiter, recon 05 PR C). First added runs first.
func (rt *Router) Use(mw func(http.Handler) http.Handler) { rt.inner = append(rt.inner, mw) }

// NewRouter returns an empty router.
func NewRouter() *Router {
	rt := &Router{mux: http.NewServeMux(), groups: map[auth.Audience]*Group{}}
	// "/" matches every method and path no other pattern matches, so it also
	// absorbs what would otherwise be the mux's plain-text 405.
	rt.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, ErrRouteNotFound)
	})
	return rt
}

// Routes returns every registered route, sorted by path then method.
func (rt *Router) Routes() []Route {
	out := slices.Clone(rt.routes)
	slices.SortFunc(out, func(a, b Route) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Method, b.Method)
	})
	return out
}

// Root returns the group for routes outside the audience prefixes
// (/health, /ready, webhooks). It has no Authenticator: a Required root
// route always answers 401.
func (rt *Router) Root() *Group { return &Group{rt: rt} }

// Group returns the audience's group, creating it on first call. It owns the
// given path prefixes (e.g. merchant: /api/merchant/v1 and /api/meta/v1); a
// route outside them is a programming error.
func (rt *Router) Group(a auth.Audience, authn auth.Authenticator, prefixes ...string) *Group {
	if g, ok := rt.groups[a]; ok {
		return g
	}
	if authn == nil || len(prefixes) == 0 {
		panic(fmt.Sprintf("httpx: group %q needs an Authenticator and at least one prefix", a))
	}
	g := &Group{rt: rt, audience: a, authn: authn, prefixes: prefixes}
	g.resolver, _ = authn.(auth.Resolver)
	rt.groups[a] = g
	return g
}

// Routes is what a module receives to mount its handlers: one group per
// audience, plus Root for routes outside /api (webhooks) and Internal for
// /internal/v1 (the Express backend, authenticated by a shared secret; never
// routed by the gateway, Go ADR-0003 §6).
type Routes struct {
	Root     *Group
	Admin    *Group
	Merchant *Group
	Customer *Group
	Courier  *Group
	Internal *Group
}

// Group is a set of routes sharing an audience, its Authenticator and its prefixes.
type Group struct {
	rt       *Router
	audience auth.Audience
	authn    auth.Authenticator
	resolver auth.Resolver // authn, when it also loads the account (IAM)
	prefixes []string
}

// Audience returns the group's audience ("" for the root group).
func (g *Group) Audience() auth.Audience { return g.audience }

// Prefixes returns the path prefixes the group owns.
func (g *Group) Prefixes() []string { return slices.Clone(g.prefixes) }

// Handle registers pattern ("GET /api/admin/v1/users/{id}": method and the
// FULL path, exactly as Express serves it) with a policy. Every route must
// pass auth.Required or auth.Public; an unset policy is enforced as Required,
// and the route test fails on it.
func (g *Group) Handle(pattern string, policy auth.Policy, h HandlerFunc) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || method == "" || !strings.HasPrefix(path, "/") {
		panic(fmt.Sprintf("httpx: pattern %q must be \"METHOD /path\"", pattern))
	}
	if g.audience == "" {
		if strings.HasPrefix(path, "/api/") {
			panic(fmt.Sprintf("httpx: %q is an API route; register it on its audience group", pattern))
		}
	} else if !slices.ContainsFunc(g.prefixes, func(p string) bool { return path == p || strings.HasPrefix(path, p+"/") }) {
		panic(fmt.Sprintf("httpx: %q is outside the %s group's prefixes %v", pattern, g.audience, g.prefixes))
	}

	g.rt.routes = append(g.rt.routes, Route{Method: method, Path: path, Audience: g.audience, Policy: policy})
	g.rt.mux.Handle(pattern, g.wrap(policy, h))
}

// wrap identifies the caller, resolves its account, then applies the policy:
//
//  1. Authenticate (never refuses). No credentials, or credentials that do
//     not verify, leave the caller anonymous.
//  2. Resolve, when the Authenticator is also a Resolver. On a route that
//     requires an identity its error is the response (403 ACCOUNT_SUSPENDED…);
//     on a Public route the caller just stays anonymous.
//  3. Policy: an anonymous caller on a non-public route gets 401
//     MISSING_TOKEN, or the Authenticator's own *Error (401 MFA_REQUIRED), or
//     401 INVALID_TOKEN.
//  4. The policy's Gate (an admin permission), then the handler.
func (g *Group) wrap(policy auth.Policy, h HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		missing := true // no usable credentials (or no Authenticator at all)
		var authnErr error
		if g.authn != nil {
			p, err := g.authn.Authenticate(r)
			missing = errors.Is(err, auth.ErrNoCredentials)
			switch {
			case err == nil && p.Audience == g.audience && p.ExternalAuthID != "":
				ctx, rerr := g.resolve(r.Context(), p)
				if rerr == nil {
					r = r.WithContext(auth.WithPrincipal(ctx, p))
					break
				}
				if !policy.AllowsAnonymous() {
					WriteError(w, r, rerr)
					return
				}
				logger.FromContext(r.Context()).Debug("account did not resolve; continuing anonymously", slog.Any("err", rerr))
			case err == nil:
				logger.FromContext(r.Context()).Error("authenticator returned a principal for another audience",
					slog.String("group", string(g.audience)), slog.String("principal", string(p.Audience)))
			case !missing:
				authnErr = err
				logger.FromContext(r.Context()).Debug("credentials did not verify", slog.Any("err", err))
			}
		}
		if !policy.AllowsAnonymous() {
			if _, ok := auth.PrincipalFrom(r.Context()); !ok {
				var apiErr *Error
				switch {
				case missing:
					WriteError(w, r, ErrMissingToken)
				case errors.As(authnErr, &apiErr):
					WriteError(w, r, apiErr)
				default:
					WriteError(w, r, ErrUnauthorized)
				}
				return
			}
		}
		if gate := policy.Gate(); gate != nil {
			if err := gate(r); err != nil {
				WriteError(w, r, err)
				return
			}
		}
		if err := h(w, r); err != nil {
			WriteError(w, r, err)
		}
	})
}

func (g *Group) resolve(ctx context.Context, p auth.Principal) (context.Context, error) {
	if g.resolver == nil {
		return ctx, nil
	}
	return g.resolver.Resolve(ctx, p)
}

// Handler returns the router wrapped in the global middleware
// (correlation id → access log → panic recovery).
func (rt *Router) Handler() http.Handler {
	var h http.Handler = rt.mux
	for i := len(rt.inner) - 1; i >= 0; i-- {
		h = rt.inner[i](h)
	}
	return correlate(accessLog(recoverPanics(h)))
}
