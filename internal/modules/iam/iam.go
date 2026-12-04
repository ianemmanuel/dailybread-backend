// Package iam is Identity and Access Management (Go ADR-0002): per-realm token
// verification, principal resolution, admin authority (role, grants, one
// scope) and the route policies built on it. Other modules use its Actor,
// Scope, policies and TenantResolver; they never read its tables.
package iam

import (
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/token"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// resolvableRealms have a principal store today. Courier joins with its
// table, store and policies (ADR-0002 §2.1); until then it stays DenyAll even
// when configured.
var resolvableRealms = []auth.Audience{auth.Admin, auth.Merchant, auth.Customer}

// Deps are what IAM is built from.
type Deps struct {
	Directory  Directory
	Tenants    TenantResolver
	Log        *slog.Logger
	HTTPClient *http.Client // JWKS fetches; nil for the default
	Sessions   SessionContributors
}

// Module is IAM as the app sees it.
type Module struct {
	realms   map[auth.Audience]*realm
	sessions SessionContributors
}

// New builds a realm for every configured, resolvable realm.
func New(realms map[auth.Audience]config.ClerkRealm, d Deps) *Module {
	m := &Module{realms: map[auth.Audience]*realm{}, sessions: d.Sessions}
	for _, a := range resolvableRealms {
		rc := realms[a]
		if !rc.Enabled() {
			if d.Log != nil {
				d.Log.Warn("IAM realm disabled: not configured; its routes answer 401", slog.String("realm", string(a)))
			}
			continue
		}
		m.realms[a] = &realm{
			audience: a,
			verifier: token.NewVerifier(token.Config{
				Issuer:            rc.Issuer,
				JWKSURL:           rc.JWKSURL,
				AuthorizedParties: rc.AuthorizedParties,
				RequireAZP:        true, // every resolvable realm is a browser realm
				RequireMFA:        rc.RequireMFA,
				HTTPClient:        d.HTTPClient,
			}),
			dir:     d.Directory,
			tenants: d.Tenants,
		}
		if d.Log != nil {
			d.Log.Info("IAM realm enabled", slog.String("realm", string(a)),
				slog.Int("authorizedParties", len(rc.AuthorizedParties)), slog.Bool("requireMFA", rc.RequireMFA))
		}
	}
	return m
}

// Name implements app.Module.
func (*Module) Name() string { return "iam" }

// RegisterRoutes implements app.Module: the three session endpoints (8D).
func (m *Module) RegisterRoutes(r httpx.Routes) { m.registerSessionRoutes(r) }

// Authenticators returns the Authenticator (also a Resolver) of every enabled
// realm. The app gives the other audiences auth.DenyAll.
func (m *Module) Authenticators() map[auth.Audience]auth.Authenticator {
	out := map[auth.Audience]auth.Authenticator{}
	for a, r := range m.realms {
		out[a] = r
	}
	return out
}
