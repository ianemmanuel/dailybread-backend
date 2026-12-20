// Package merchant is Merchant Management (ADR-0005; docs/merchant/PLAN.md).
// Part 1 (the foundation): membership and invitations (IAM's
// TenantResolver over MerchantMember), the fixed roles and permissions, the
// merchant session, and the transactional write path with audit and
// domain events; plus the reads other modules need.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is under internal/.
package merchant

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/members"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/merchants"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/outlets"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/profiles"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Merchant Management's domain events (architecture §9; PLAN 1.4).
const (
	TopicMerchantChanged = events.TopicMerchantChanged
	TopicOutletChanged   = events.TopicOutletChanged
	TopicMemberChanged   = events.TopicMemberChanged
)

// Event payloads.
type (
	MerchantChanged = events.MerchantChanged
	OutletChanged   = events.OutletChanged
	MemberChanged   = events.MemberChanged
)

// EmailVerifier answers a merchant user's verified email (IAM's
// VerifiedMerchantEmail), for invitation acceptance.
type EmailVerifier = members.EmailVerifier

// OutletGeography answers whether ordering is permitted at an outlet's
// point (Geography's point policy), for manual activation.
type OutletGeography = outlets.Geography

// Deps are what the module is built from besides its database.
type Deps struct {
	// Outbox carries the module's events; nil in route tests.
	Outbox *outbox.Outbox
	// Mail sends invitation email (log-only without SMTP).
	Mail mail.Sender
	// MerchantAppURL is the merchant app's origin, for invitation links.
	MerchantAppURL string
}

// Module is Merchant Management as the app sees it.
type Module struct {
	store     *store.Store
	gate      access.Gate
	tenants   *access.Tenants
	sessions  *session.Contributor
	countries *store.Countries
	outlets   *store.Outlets
	members   *members.Handlers
	merchants *merchants.Handlers
	lifecycle *outlets.Lifecycle
	profiles  *profiles.Handlers
	profile   *profiles.MerchantHandlers
	register  *outlets.Registration
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.TxDB, d Deps) *Module {
	var out store.Dispatcher
	if d.Outbox != nil {
		events.Register(d.Outbox)
		out = d.Outbox
	}
	st := store.New(db, out)
	sessions := session.New(db)
	return &Module{
		store:     st,
		gate:      access.Gate{Merchants: access.StoreStatus{Store: st}},
		tenants:   &access.Tenants{Store: st},
		sessions:  sessions,
		countries: store.NewCountries(db),
		outlets:   store.NewOutlets(db),
		members:   &members.Handlers{Store: st, Mail: d.Mail, AppURL: d.MerchantAppURL},
		merchants: &merchants.Handlers{Store: st, Sessions: sessions},
		lifecycle: &outlets.Lifecycle{Store: st},
		profiles:  &profiles.Handlers{Store: st},
		profile:   &profiles.MerchantHandlers{Store: st, Live: sessions},
		register:  &outlets.Registration{Store: st},
	}
}

// UseEmailVerifier sets the verified-email source (IAM, which is built
// after this module because it needs the TenantResolver).
func (m *Module) UseEmailVerifier(v EmailVerifier) { m.members.Verifier = v }

// UseGeography sets the point-policy source (Geography, built after this
// module because it reads Merchant's outlets).
func (m *Module) UseGeography(g OutletGeography) { m.lifecycle.Geography = g }

// RegistrationGeography answers Geography's registration eligibility (§5.1)
// for an outlet's point.
type RegistrationGeography = outlets.RegistrationGeography

// OutletClearance is Compliance's outlet clearance: the live verdict, and the
// decision stored after an outlet's documents or creation change it.
type OutletClearance = outlets.Clearance

// UseRegistrationGeography sets the source of registration eligibility.
func (m *Module) UseRegistrationGeography(g RegistrationGeography) { m.register.Geography = g }

// UseClearance sets Compliance's clearance (activation reads it live).
func (m *Module) UseClearance(c OutletClearance) {
	m.register.Clearance = c
	m.lifecycle.Clearance = c
}

// ObjectStore is the platform object storage the profile's images use.
type ObjectStore = profiles.ObjectStore

// UseObjectStore sets the image storage (nil or disabled: uploads answer 503
// STORAGE_NOT_CONFIGURED; everything else keeps working).
func (m *Module) UseObjectStore(o ObjectStore) { m.profile.Objects = o }

// Name implements app.Module.
func (*Module) Name() string { return "merchant" }

// RegisterRoutes implements app.Module.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	g := m.gate
	manage := g.Permission(access.MembersManage)
	r.Merchant.Handle("GET /api/merchant/v1/members", manage, m.members.List)
	r.Merchant.Handle("POST /api/merchant/v1/members/invitations", manage, m.members.Invite)
	r.Merchant.Handle("POST /api/merchant/v1/members/{memberId}/invitation/resend", manage, m.members.Resend)
	r.Merchant.Handle("DELETE /api/merchant/v1/members/{memberId}/invitation", manage, m.members.Revoke)
	r.Merchant.Handle("PATCH /api/merchant/v1/members/{memberId}", manage, m.members.Change)
	r.Merchant.Handle("DELETE /api/merchant/v1/members/{memberId}", manage, m.members.Remove)
	r.Merchant.Handle("POST /api/merchant/v1/members/leave", g.Member(), m.members.Leave)
	// The invitee has no merchant yet: any signed-in, unbanned principal.
	r.Merchant.Handle("POST /api/merchant/v1/invitations/preview", iam.MerchantNotBanned(), m.members.Preview)
	r.Merchant.Handle("POST /api/merchant/v1/invitations/accept", iam.MerchantNotBanned(), m.members.Accept)

	// The merchant's public profile (PLAN 1.7), on Express's paths: reads need
	// merchant.profile.read, every change merchant.profile.manage.
	pr, pm := g.Permission(access.MerchantProfileRead), g.Permission(access.MerchantProfileManage)
	r.Merchant.Handle("GET /api/merchant/v1/profile", pr, m.profile.Get)
	r.Merchant.Handle("PUT /api/merchant/v1/profile", pm, m.profile.Put)
	r.Merchant.Handle("GET /api/merchant/v1/profile/go-live-status", pr, m.profile.GoLiveStatus)
	r.Merchant.Handle("GET /api/merchant/v1/profile/food-tags", pr, m.profile.FoodTags)
	r.Merchant.Handle("GET /api/merchant/v1/profile/business-categories", pr, m.profile.BusinessCategories)
	r.Merchant.Handle("POST /api/merchant/v1/profile/media/presign", pm, m.profile.PresignMedia)
	r.Merchant.Handle("DELETE /api/merchant/v1/profile/media", pm, m.profile.DiscardMedia)
	r.Merchant.Handle("POST /api/merchant/v1/profile/publish", pm, m.profile.Publish)
	r.Merchant.Handle("POST /api/merchant/v1/profile/unpublish", pm, m.profile.Unpublish)
	// The ERP's profile moderation: the decision is Merchant's (single writer
	// of reviewStatus); the list, detail and export reads stay Express's.
	pmod := iam.Permission(iam.PermMerchantsProfilesModerate)
	r.Admin.Handle("POST /api/admin/v1/merchants/profiles/{merchantId}/approve", pmod, m.profile.Approve)
	r.Admin.Handle("POST /api/admin/v1/merchants/profiles/{merchantId}/reject", pmod, m.profile.Reject)

	// An outlet's profile overrides (PLAN 1.9): new routes. Reading needs
	// outlets.read, writing outlets.profile.manage (MERCHANT_ADMIN); an outlet
	// outside the member's scope, or another merchant's, is 404.
	r.Merchant.Handle("GET /api/merchant/v1/outlets/{outletId}/profile", g.OutletPermission(access.OutletsRead, "outletId"), m.profiles.Get)
	r.Merchant.Handle("PUT /api/merchant/v1/outlets/{outletId}/profile", g.OutletPermission(access.OutletProfileManage, "outletId"), m.profiles.Put)
	r.Admin.Handle("GET /api/admin/v1/merchants/outlets/{outletId}/profile", iam.Permission(iam.PermMerchantsOutletsRead), m.profiles.AdminGet)

	// Outlet registration and editing (PLAN 1.8), on Express's paths. The
	// outlet reads, availability, hours and documents stay Express's.
	r.Merchant.Handle("POST /api/merchant/v1/outlets", g.Permission(access.OutletsManage), m.register.Create)
	r.Merchant.Handle("PATCH /api/merchant/v1/outlets/{id}", g.OutletPermission(access.OutletsManage, "id"), m.register.Update)
	r.Merchant.Handle("POST /api/merchant/v1/outlets/{id}/set-primary", g.OutletPermission(access.OutletsManage, "id"), m.register.SetPrimary)

	// The merchant lifecycle in the ERP (PLAN 1.6), on Express's paths.
	acc := "/api/admin/v1/merchants/accounts/{id}"
	// The directory (reads): list, export and one account. The export route is
	// registered with its literal path, which wins over {id}.
	r.Admin.Handle("GET /api/admin/v1/merchants/accounts", iam.Permission(iam.PermMerchantsAccountsRead), m.merchants.List)
	r.Admin.Handle("GET /api/admin/v1/merchants/accounts/export", iam.Permission(iam.PermMerchantsAccountsExport), m.merchants.Export)
	r.Admin.Handle("GET /api/admin/v1/merchants/accounts/{id}", iam.Permission(iam.PermMerchantsAccountsRead), m.merchants.Get)
	r.Admin.Handle("POST "+acc+"/suspend", iam.Permission(iam.PermMerchantsAccountsSuspend), m.merchants.Suspend)
	r.Admin.Handle("POST "+acc+"/reinstate", iam.Permission(iam.PermMerchantsAccountsReinstate), m.merchants.Reinstate)
	r.Admin.Handle("POST "+acc+"/ban", iam.Permission(iam.PermMerchantsAccountsBan), m.merchants.Ban)
	r.Admin.Handle("POST "+acc+"/unban", iam.Permission(iam.PermMerchantsAccountsBan), m.merchants.Unban)
	legal := iam.Permission(iam.PermMerchantsLegalEntitiesManage)
	r.Admin.Handle("POST "+acc+"/legal-entity", legal, m.merchants.CreateLegalEntity)
	r.Admin.Handle("PUT "+acc+"/legal-entity", legal, m.merchants.LinkLegalEntity)
	r.Admin.Handle("DELETE "+acc+"/legal-entity", legal, m.merchants.UnlinkLegalEntity)
	r.Admin.Handle("GET /api/admin/v1/merchants/legal-entities/{id}", iam.Permission(iam.PermMerchantsAccountsRead), m.merchants.GetLegalEntity)

	// The outlet lifecycle in the ERP (PLAN 1.8). A ban is now a
	// decommission; unban is refused (terminal).
	out := "/api/admin/v1/merchants/outlets/{outletId}"
	moderate := iam.Permission(iam.PermMerchantsOutletsModerate)
	r.Admin.Handle("POST "+out+"/suspend", moderate, m.lifecycle.Suspend)
	r.Admin.Handle("POST "+out+"/reinstate", moderate, m.lifecycle.Reinstate)
	r.Admin.Handle("POST "+out+"/ban", moderate, m.lifecycle.Decommission)
	r.Admin.Handle("POST "+out+"/decommission", moderate, m.lifecycle.Decommission)
	r.Admin.Handle("POST "+out+"/unban", moderate, m.lifecycle.Unban)
	r.Admin.Handle("POST "+out+"/activate", moderate, m.lifecycle.Activate)
	// The review decision on a flagged outlet: Merchant is the single writer of reviewStatus.
	r.Admin.Handle("POST "+out+"/approve", moderate, m.lifecycle.Approve)
	r.Admin.Handle("POST "+out+"/reject", moderate, m.lifecycle.Reject)
}

// RunJobs runs the module's scheduled work until ctx ends: the expiry of
// timed suspensions, every minute.
func (m *Module) RunJobs(ctx context.Context, log *slog.Logger) {
	merchants.RunExpiry(ctx, m.store, time.Now, time.Minute, log, outlets.ExpireDue)
}

// MerchantsFor implements iam.TenantResolver.
func (m *Module) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	return m.tenants.MerchantsFor(ctx, merchantUserID)
}

// MerchantLifecycle implements iam.MerchantSessions.
func (m *Module) MerchantLifecycle(ctx context.Context, merchantUserID string) (iam.MerchantLifecycle, error) {
	return m.sessions.MerchantLifecycle(ctx, merchantUserID)
}

// HasOpenComplianceIssues implements iam.MerchantNavFlags.
func (m *Module) HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasOpenComplianceIssues(ctx, countryIDs)
}

// HasOpenAppealIssues implements iam.MerchantNavFlags.
func (m *Module) HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasOpenAppealIssues(ctx, countryIDs)
}

// HasFlaggedProfiles implements iam.MerchantNavFlags.
func (m *Module) HasFlaggedProfiles(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasFlaggedProfiles(ctx, countryIDs)
}

// OpenApplicationCounts implements iam.ReviewerCaseload.
func (m *Module) OpenApplicationCounts(ctx context.Context, reviewerIDs []string) (map[string]int, error) {
	return m.sessions.OpenApplicationCounts(ctx, reviewerIDs)
}

// MerchantTypeLinkCounts are a country's merchant-type links: all, and ACTIVE.
type MerchantTypeLinkCounts = store.TypeLinkCounts

// MerchantAccountCounts counts every MerchantAccount row (deleted ones
// included) per country; a country with none is absent from the map.
func (m *Module) MerchantAccountCounts(ctx context.Context, countryIDs []string) (map[string]int, error) {
	return m.countries.AccountCounts(ctx, countryIDs)
}

// ActiveMerchantAccountCount counts a country's ACTIVE, undeleted merchant
// accounts (what a country's deactivation reports).
func (m *Module) ActiveMerchantAccountCount(ctx context.Context, countryID string) (int, error) {
	return m.countries.ActiveAccountCount(ctx, countryID)
}

// MerchantTypeLinkCounts counts each country's MerchantTypeCountry links.
func (m *Module) MerchantTypeLinkCounts(ctx context.Context, countryIDs []string) (map[string]MerchantTypeLinkCounts, error) {
	return m.countries.TypeLinkCounts(ctx, countryIDs)
}

// CountriesOfferingMerchantTypes lists the countries a merchant can apply
// under: at least one ACTIVE link to an ACTIVE, undeleted merchant type.
func (m *Module) CountriesOfferingMerchantTypes(ctx context.Context) ([]string, error) {
	return m.countries.OfferingMerchantTypes(ctx)
}

// OutletLocation is an outlet that is not deleted, with its point (geography
// slice 9).
type OutletLocation = store.OutletLocation

// MerchantCountry is the merchant's registration country; database.ErrNotFound
// when the merchant has no account. Geography reads it to answer a merchant
// about its own country's geography.
func (m *Module) MerchantCountry(ctx context.Context, merchantID string) (string, error) {
	return m.outlets.MerchantCountry(ctx, merchantID)
}

// OutletLocations lists the outlets of merchants registered in the countries.
// Geography reads them to find outlets a marketplace area change leaves
// outside (Go ADR-0003 decision 7); it never reads Outlet itself.
func (m *Module) OutletLocations(ctx context.Context, countryIDs []string) ([]OutletLocation, error) {
	return m.outlets.Locations(ctx, countryIDs)
}

// OutletCountsByCity counts the non-deleted outlets of each city (geography
// slice 11: Geography shows them beside a city and ranks cities by them; the
// outlets stay Merchant Management's).
func (m *Module) OutletCountsByCity(ctx context.Context, cityIDs []string) (map[string]int, error) {
	return m.outlets.OutletCountsByCity(ctx, cityIDs)
}

// OutletStatusCountsForCity counts a city's non-deleted outlets by admin
// status (geography slice 11: the city snapshot).
func (m *Module) OutletStatusCountsForCity(ctx context.Context, cityID string) (map[string]int, error) {
	return m.outlets.OutletStatusCountsForCity(ctx, cityID)
}

var (
	_ iam.ReviewerCaseload = (*Module)(nil)
	_ iam.TenantResolver   = (*Module)(nil)
	_ iam.MerchantSessions = (*Module)(nil)
	_ iam.MerchantNavFlags = (*Module)(nil)
)
