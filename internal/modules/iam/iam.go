// Package iam is Identity and Access Management (Go ADR-0002): per-realm token
// verification, principal resolution, admin authority (role, grants, one
// scope) and the route policies built on it. Other modules use its Actor,
// Scope, policies and TenantResolver; they never read its tables.
//
// This root package is IAM's public contract and its wiring only (Go
// ADR-0001 rule 1). The implementation is under internal/, in two parts:
//
//   - internal/core and its subpackages: everything realm-agnostic — the
//     Actor, per-realm token verification and resolution (core), token,
//     clerkapi (Clerk's Backend API), store (the webhook inbox, system audit
//     entries, IAM's sqlc package), provision (the one upsert of a Clerk
//     user) and webhook (Svix verification and the inbox handler);
//   - internal/realms/<realm> (admin, merchant, customer): each realm's
//     principal, authority, refusals, session, policies and principal writes.
//
// The core imports no realm and no realm imports another
// (TestRealmIsolation); only this package wires them, through realmDefs.
package iam

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/token"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/webhook"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin/identity"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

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
	// AdminInviteRedirectURL is CLERK_ADMIN_INVITE_REDIRECT_URL ("" = admin
	// invitations not configured).
	AdminInviteRedirectURL string
	// Caseload answers the unavailable-reviewers list's open-application
	// counts (Merchant Management).
	Caseload ReviewerCaseload
	// AdminLastSeen (IAM_ADMIN_LAST_SEEN) makes the admin Resolver write
	// lastSeenAt (admin.TouchLastSeen). Off until the 8F-2 cutover, while
	// Express writes the column on every admin request (one writer per
	// column, ADR-0004 §2).
	AdminLastSeen bool
	// Outbox delivers the Clerk side of admin revocations (suspend,
	// deactivate, the emergency lock) after their commit, with retries; IAM
	// registers its handlers on it. nil: enqueued only (tests).
	Outbox *outbox.Outbox
	// CustomerAdmission decides whether an account IAM creates or refreshes may be
	// active (Customer Management). Without it no customer is written.
	CustomerAdmission CustomerAdmission
	// CustomerClosure closes an account whose Clerk user is gone (Customer
	// Management). Without it none is.
	CustomerClosure CustomerClosure
	// SupportEmail (CUSTOMER_SUPPORT_EMAIL) is who a suspended customer is told to ask.
	SupportEmail string
}

// WebhookRealmHealth is one realm's Clerk webhook health (§2.10), for a later
// ERP view. Times are nil when there is nothing to report.
type WebhookRealmHealth struct {
	Realm             string     `json:"realm"`
	Path              string     `json:"path"`
	SecretSet         bool       `json:"secretSet"`
	LastReceived      *time.Time `json:"lastReceived"`
	LastProcessed     *time.Time `json:"lastProcessed"`
	Failures24h       int        `json:"failures24h"`
	OldestUnprocessed *time.Time `json:"oldestUnprocessed"`
	// First-request provisions in the last 24 h: each means a webhook did not
	// arrive. Counted in memory since CountingSince (process start).
	FallbackProvisions24h int       `json:"fallbackProvisions24h"`
	CountingSince         time.Time `json:"countingSince"`
}

// Module is IAM as the app sees it.
type Module struct {
	realms   map[auth.Audience]*core.Realm
	sessions SessionContributors
	prov     *provision.Provisioner
	hooks    map[auth.Audience]*webhook.Handler
	db       store.TxDB
	// adminWrites are the admin-identity writes (8F-2), with the admin
	// realm's Backend API client for invitations, bans and deletions.
	adminWrites *identity.Writes
	caseload    ReviewerCaseload
	// merchantClerk is the merchant realm's Backend API client, for
	// VerifiedMerchantEmail (Merchant Management's invitation acceptance).
	merchantClerk *clerkapi.Client
	// customerClerk and customers are the customer realm's, for CustomerAtClerk.
	customerClerk *clerkapi.Client
	customers     customer.Principals
	outbox        *outbox.Outbox
	instances     []instance // for CheckClerkInstances
}

// New builds a realm for every configured realm in realmDefs, and the
// webhook endpoint of every realm whose principals IAM writes.
func New(realms map[auth.Audience]config.ClerkRealm, d Deps) *Module {
	writers := map[auth.Audience]provision.Realm{}
	for _, def := range webhookRealms() {
		if def.principals == nil {
			continue
		}
		writers[def.audience] = provision.Realm{
			Clerk:      &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: realms[def.audience].SecretKey, HTTP: d.HTTPClient},
			Principals: def.principals(d),
		}
	}
	m := &Module{
		realms: map[auth.Audience]*core.Realm{}, sessions: d.Sessions,
		prov: provision.New(d.DB, writers), hooks: map[auth.Audience]*webhook.Handler{}, db: d.DB,
		adminWrites: &identity.Writes{DB: d.DB, InviteURL: d.AdminInviteRedirectURL, Outbox: d.Outbox,
			Clerk: &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: realms[auth.Admin].SecretKey, HTTP: d.HTTPClient}},
		caseload:      d.Caseload,
		merchantClerk: &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: realms[auth.Merchant].SecretKey, HTTP: d.HTTPClient},
		customerClerk: &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: realms[auth.Customer].SecretKey, HTTP: d.HTTPClient},
		customers:     customer.Principals{Admission: d.CustomerAdmission, Closure: d.CustomerClosure},
		outbox:        d.Outbox,
	}
	if d.Outbox != nil {
		registerOutboxHandlers(d.Outbox, m.adminWrites, m.customerClerk)
	}
	for _, def := range webhookRealms() {
		a := def.audience
		h := &webhook.Handler{Realm: a, Secret: realms[a].WebhookSecret, DB: d.DB, Prov: m.prov, Forgetful: def.forgetful}
		if def.processor != nil {
			h.Proc = def.processor(m.adminWrites)
		}
		m.hooks[a] = h
	}
	m.logWebhookConfig(realms, d.Log)
	for _, def := range realmDefs {
		a := def.audience
		rc := realms[a]
		if !rc.Enabled() {
			if d.Log != nil {
				d.Log.Warn("IAM realm disabled: not configured; its routes answer 401", slog.String("realm", string(a)))
			}
			continue
		}
		var firstRequest *core.FirstRequest
		if def.principals != nil && rc.SecretKey != "" { // first-request provisioning reads Clerk's Backend API
			firstRequest = &core.FirstRequest{Realm: a, Prov: m.prov}
		}
		verifier := token.NewVerifier(token.Config{
			Issuer:            rc.Issuer,
			JWKSURL:           rc.JWKSURL,
			AuthorizedParties: rc.AuthorizedParties,
			RequireAZP:        true, // every resolvable realm is a browser realm
			RequireMFA:        rc.RequireMFA,
			HTTPClient:        d.HTTPClient,
		})
		if rc.SecretKey != "" {
			m.instances = append(m.instances, instance{a, verifier, &clerkapi.Client{BaseURL: d.ClerkAPIURL, SecretKey: rc.SecretKey, HTTP: d.HTTPClient}})
		}
		rl := core.NewRealm(a, verifier, def.resolver(d, firstRequest))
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

// RegisterRoutes implements app.Module: the three session endpoints (8D), the
// admin identity reads (8F-1) and the Clerk webhooks (8E).
func (m *Module) RegisterRoutes(r httpx.Routes) {
	groups := map[auth.Audience]*httpx.Group{
		auth.Admin: r.Admin, auth.Merchant: r.Merchant, auth.Customer: r.Customer, auth.Courier: r.Courier,
	}
	for _, def := range realmDefs {
		path, policy, h := def.session(m.sessions)
		groups[def.audience].Handle("GET "+path, policy, h)
	}
	for _, rt := range adminIdentityRoutes(m.adminWrites, m.caseload) {
		r.Admin.Handle(rt.pattern, rt.policy, rt.h)
	}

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
	for _, def := range webhookRealms() {
		a := def.audience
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
	for _, def := range webhookRealms() {
		a := def.audience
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

// Authenticators returns the Authenticator (also a Resolver) of every enabled
// realm. The app gives the other audiences auth.DenyAll.
func (m *Module) Authenticators() map[auth.Audience]auth.Authenticator {
	out := map[auth.Audience]auth.Authenticator{}
	for a, r := range m.realms {
		out[a] = r
	}
	return out
}

// IdentifyCaller is who a request is charged to by the rate limiter: the
// verified Clerk user of whichever realm issued its bearer token (each
// verifier refuses another realm's issuer before any key lookup). No
// database read: a refused or unknown principal is still charged as itself.
func (m *Module) IdentifyCaller(r *http.Request) (realm, userID string, ok bool) {
	if _, has := auth.BearerToken(r); !has {
		return "", "", false
	}
	for a, rl := range m.realms {
		if sub, ok := rl.Identify(r); ok {
			return string(a), sub, true
		}
	}
	return "", "", false
}
