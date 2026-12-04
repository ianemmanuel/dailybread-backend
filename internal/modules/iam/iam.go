// Package iam is Identity and Access Management (Go ADR-0002): per-realm token
// verification, principal resolution, admin authority (role, grants, one
// scope) and the route policies built on it. Other modules use its Actor,
// Scope, policies and TenantResolver; they never read its tables.
//
// This root package is IAM's public contract and its wiring only (Go
// ADR-0001 rule 1). The implementation is under internal/: domain (the
// model, re-exported in contract.go), realm (token verification and principal
// resolution), store (Postgres), session (the session endpoints) and token.
package iam

import (
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store"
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
	realms   map[auth.Audience]*realm.Realm
	sessions SessionContributors
}

// New builds a realm for every configured, resolvable realm.
func New(realms map[auth.Audience]config.ClerkRealm, d Deps) *Module {
	m := &Module{realms: map[auth.Audience]*realm.Realm{}, sessions: d.Sessions}
	for _, a := range resolvableRealms {
		rc := realms[a]
		if !rc.Enabled() {
			if d.Log != nil {
				d.Log.Warn("IAM realm disabled: not configured; its routes answer 401", slog.String("realm", string(a)))
			}
			continue
		}
		m.realms[a] = realm.New(a,
			token.NewVerifier(token.Config{
				Issuer:            rc.Issuer,
				JWKSURL:           rc.JWKSURL,
				AuthorizedParties: rc.AuthorizedParties,
				RequireAZP:        true, // every resolvable realm is a browser realm
				RequireMFA:        rc.RequireMFA,
				HTTPClient:        d.HTTPClient,
			}),
			d.Directory, d.Tenants)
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
func (m *Module) RegisterRoutes(r httpx.Routes) {
	h := &session.Handlers{Sessions: m.sessions}
	r.Admin.Handle("GET /api/admin/v1/auth/session", SelfScoped("the admin's own session"), h.Admin)
	r.Merchant.Handle("GET /api/merchant/v1/auth/session", auth.Required, h.Merchant)
	r.Customer.Handle("GET /api/customer/v1/auth/session", auth.Required, h.Customer)
}

// NewPostgresDirectory is the Directory internal/app gives New: principals
// read from Postgres with the Express backend's statements.
func NewPostgresDirectory(db store.DB) Directory { return store.NewDirectory(db) }

// Authenticators returns the Authenticator (also a Resolver) of every enabled
// realm. The app gives the other audiences auth.DenyAll.
func (m *Module) Authenticators() map[auth.Audience]auth.Authenticator {
	out := map[auth.Audience]auth.Authenticator{}
	for a, r := range m.realms {
		out[a] = r
	}
	return out
}
