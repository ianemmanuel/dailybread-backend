// Package iam is Identity and Access Management (Go ADR-0002): per-realm token
// verification, principal resolution, admin authority (role, grants, one
// scope) and the route policies built on it. Other modules use its Actor,
// Scope, policies and TenantResolver; they never read its tables.
//
// This root package is IAM's public contract and its wiring only (Go
// ADR-0001 rule 1). The implementation is under internal/: domain (the
// model, re-exported in contract.go), realm (token verification and principal
// resolution), store (Postgres), session (the session endpoints), token,
// clerkapi (Clerk's Backend API), provision (the one writer of merchant and
// customer principals) and webhook (Svix verification and the inbox).
package iam

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/provision"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/token"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/webhook"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// resolvableRealms have a principal store today. Courier joins with its
// table, store and policies (ADR-0002 §2.1); until then it stays DenyAll even
// when configured.
var resolvableRealms = []auth.Audience{auth.Admin, auth.Merchant, auth.Customer}

// WebhookPaths are the Clerk webhook endpoints Go serves (ADR-0002 §2.10).
// The admin realm's stays in the Express backend until 8F.
var WebhookPaths = map[auth.Audience]string{
	auth.Merchant: "/webhooks/clerk/merchant",
	auth.Customer: "/webhooks/clerk/customer",
}

// webhookAliases are old paths, served for one release after a rename and
// logged at warn on every hit (§2.10). /webhooks/clerk/vendor became
// /webhooks/clerk/merchant in the Merchant rename (Express ADR-0001); Clerk
// still retried deliveries there on 2026-12-03. Remove after 8E's release.
var webhookAliases = map[string]auth.Audience{
	"/webhooks/clerk/vendor": auth.Merchant,
}

// Deps are what IAM is built from.
type Deps struct {
	Directory  Directory
	Tenants    TenantResolver
	Log        *slog.Logger
	HTTPClient *http.Client // JWKS and Clerk Backend API calls; nil for the defaults
	Sessions   SessionContributors
	// DB is where IAM writes (the webhook inbox and the principal columns it
	// owns, ADR-0004 §2 exception): a pool, or a transaction in tests.
	DB store.TxDB
	// ClerkAPIURL overrides Clerk's Backend API base URL (tests).
	ClerkAPIURL string
}

// Module is IAM as the app sees it.
type Module struct {
	realms   map[auth.Audience]*realm.Realm
	sessions SessionContributors
	prov     *provision.Provisioner
	hooks    map[auth.Audience]*webhook.Handler
	db       store.TxDB
}

// New builds a realm for every configured, resolvable realm, and the
// merchant and customer webhook endpoints.
func New(realms map[auth.Audience]config.ClerkRealm, d Deps) *Module {
	clients := map[auth.Audience]*clerkapi.Client{}
	for a := range WebhookPaths {
		clients[a] = &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: realms[a].SecretKey, HTTP: d.HTTPClient}
	}
	m := &Module{
		realms: map[auth.Audience]*realm.Realm{}, sessions: d.Sessions,
		prov: provision.New(d.DB, clients), hooks: map[auth.Audience]*webhook.Handler{}, db: d.DB,
	}
	for a := range WebhookPaths {
		m.hooks[a] = &webhook.Handler{Realm: a, Secret: realms[a].WebhookSecret, DB: d.DB, Prov: m.prov}
	}
	m.logWebhookConfig(realms, d.Log)
	for _, a := range resolvableRealms {
		rc := realms[a]
		if !rc.Enabled() {
			if d.Log != nil {
				d.Log.Warn("IAM realm disabled: not configured; its routes answer 401", slog.String("realm", string(a)))
			}
			continue
		}
		rl := realm.New(a,
			token.NewVerifier(token.Config{
				Issuer:            rc.Issuer,
				JWKSURL:           rc.JWKSURL,
				AuthorizedParties: rc.AuthorizedParties,
				RequireAZP:        true, // every resolvable realm is a browser realm
				RequireMFA:        rc.RequireMFA,
				HTTPClient:        d.HTTPClient,
			}),
			d.Directory, d.Tenants)
		if rc.SecretKey != "" { // first-request provisioning reads Clerk's Backend API
			rl.WithProvisioner(m.prov)
		}
		m.realms[a] = rl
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

	// Clerk webhooks: Public (no bearer token); each verifies its own Svix
	// signature. Any other POST under /webhooks/ is logged as an error.
	for a, path := range WebhookPaths {
		r.Root.Handle("POST "+path, auth.Public, m.hooks[a].Serve)
	}
	for old, a := range webhookAliases {
		r.Root.Handle("POST "+old, auth.Public, webhook.Alias(old, WebhookPaths[a], m.hooks[a]))
	}
	r.Root.Handle("POST /webhooks/", auth.Public, webhook.Unmatched)
}

// logWebhookConfig is the startup check (§2.10): which paths are served and
// whether each realm's secrets are set. Production refuses to start without
// them (config). Clerk's configured endpoint URL cannot be read back, so the
// fallback counter and WebhookHealth cover Clerk's side.
func (m *Module) logWebhookConfig(realms map[auth.Audience]config.ClerkRealm, log *slog.Logger) {
	if log == nil {
		return
	}
	for _, a := range []auth.Audience{auth.Merchant, auth.Customer} {
		var aliases []string
		for old, to := range webhookAliases {
			if to == a {
				aliases = append(aliases, old)
			}
		}
		sort.Strings(aliases)
		rc := realms[a]
		attrs := []any{slog.String("realm", string(a)), slog.String("path", WebhookPaths[a]),
			slog.Any("aliases", aliases), slog.Bool("webhookSecretSet", rc.WebhookSecret != ""),
			slog.Bool("secretKeySet", rc.SecretKey != "")}
		if rc.WebhookSecret == "" || rc.SecretKey == "" {
			log.Warn("Clerk webhook endpoint NOT ready: deliveries answer 503 without CLERK_<REALM>_WEBHOOK_SECRET, "+
				"and new users cannot be provisioned without CLERK_<REALM>_SECRET_KEY", attrs...)
			continue
		}
		log.Info("Clerk webhook endpoint ready", attrs...)
	}
}

// WebhookHealth is each webhook realm's health for the ERP (§2.10): the
// inbox's last received / processed, failures and oldest unprocessed in the
// last 24 h, and first-request provisions (each a missed webhook).
func (m *Module) WebhookHealth(ctx context.Context) ([]WebhookRealmHealth, error) {
	since := time.Now().UTC().Add(-24 * time.Hour)
	rows, err := store.Health(ctx, m.db, since)
	if err != nil {
		return nil, err
	}
	byRealm := map[string]store.HealthRow{}
	for _, r := range rows {
		byRealm[r.Realm] = r
	}
	var out []WebhookRealmHealth
	for _, a := range []auth.Audience{auth.Merchant, auth.Customer} {
		r := byRealm[string(a)]
		n, countingSince := m.prov.FallbackSince(a, since)
		out = append(out, WebhookRealmHealth{
			Realm: string(a), Path: WebhookPaths[a], SecretSet: m.hooks[a].Secret != "",
			LastReceived: r.LastReceived, LastProcessed: r.LastProcessed,
			Failures24h: r.FailuresSince, OldestUnprocessed: r.OldestUnprocessed,
			FallbackProvisions24h: n, CountingSince: countingSince,
		})
	}
	return out, nil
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
