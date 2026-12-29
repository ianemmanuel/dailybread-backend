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
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/appeals"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/controls"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/custody"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/formats"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/members"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/merchants"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/notify"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/outlets"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/profiles"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/subjects"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/suspensions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/views"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Merchant Management's domain events (architecture §9; PLAN 1.4).
const (
	TopicMerchantChanged = events.TopicMerchantChanged
	TopicOutletChanged   = events.TopicOutletChanged
	TopicMemberChanged   = events.TopicMemberChanged
	// When an outlet trades was changed.
	TopicAvailabilityChanged = events.TopicAvailabilityChanged
)

// Event payloads.
type (
	MerchantChanged     = events.MerchantChanged
	OutletChanged       = events.OutletChanged
	MemberChanged       = events.MemberChanged
	AvailabilityChanged = events.AvailabilityChanged
)

// EmailVerifier answers a merchant user's verified email (IAM's
// VerifiedMerchantEmail), for invitation acceptance.
type EmailVerifier = members.EmailVerifier

// Deps are what the module is built from besides its database.
type Deps struct {
	// Outbox carries the module's events; nil in route tests.
	Outbox *outbox.Outbox
	// Mail sends invitation email (log-only without SMTP).
	Mail mail.Sender
	// MerchantAppURL is the merchant app's origin, for invitation links.
	MerchantAppURL string
	// LongestOverride bounds an availability override; 0 while no maximum has
	// been decided (package controls).
	LongestOverride time.Duration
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
	apps      *applications.Handlers
	appKind   *applications.Kind
	appReview *review.Engine
	outApps   *outlets.Applications
	outReview *review.Engine
	formats   *formats.Handlers
	appeals   *appeals.Handlers
	custody   *custody.Contract
	trading   *trading.Service
	readiness *readiness.Assessor
	policies  *readiness.Policies
	controls  *controls.Handlers
	views     *views.Handlers
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.TxDB, d Deps) *Module {
	var out store.Dispatcher
	if d.Outbox != nil {
		events.Register(d.Outbox)
		d.Outbox.Handle(events.TopicApplicationNotice, (&notify.Notices{Mail: d.Mail, AppURL: d.MerchantAppURL}).Handle)
		out = d.Outbox
	}
	st := store.New(db, out)
	trade := &trading.Service{}
	ready := &readiness.Assessor{Trading: trade}
	control := &controls.Handlers{Store: st, Trading: trade, Longest: d.LongestOverride}
	life := &outlets.Lifecycle{Store: st, Readiness: ready}
	if d.Outbox != nil {
		d.Outbox.Handle(events.TopicOutletChanged, life.OnOutlet)
		d.Outbox.Handle(events.TopicAvailabilityChanged, life.OnOutlet)
		d.Outbox.Handle(events.TopicMerchantChanged, life.OnMerchant)
	}
	sessions := session.New(db)
	sessions.Trading = trade
	appKind := &applications.Kind{Store: st}
	register := &outlets.Registration{Store: st}
	outKind := &outlets.Kind{Reg: register}
	appReview, outReview := &review.Engine{Store: st, Kind: appKind}, &review.Engine{Store: st, Kind: outKind}
	status := access.StoreStatus{Store: st}
	return &Module{
		store:     st,
		gate:      access.Gate{Merchants: status, Holds: status},
		tenants:   &access.Tenants{Store: st},
		sessions:  sessions,
		countries: store.NewCountries(db),
		outlets:   store.NewOutlets(db),
		members:   &members.Handlers{Store: st, Mail: d.Mail, AppURL: d.MerchantAppURL},
		merchants: &merchants.Handlers{Store: st, Sessions: sessions},
		lifecycle: life,
		profiles:  &profiles.Handlers{Store: st},
		profile:   &profiles.MerchantHandlers{Store: st},
		register:  register,
		apps:      &applications.Handlers{Store: st},
		appKind:   appKind,
		appReview: appReview,
		outApps:   &outlets.Applications{Kind: outKind},
		outReview: outReview,
		formats:   &formats.Handlers{Store: st},
		appeals:   &appeals.Handlers{Store: st},
		custody:   &custody.Contract{Merchants: appReview, Outlets: outReview},
		trading:   trade,
		readiness: ready,
		policies:  &readiness.Policies{Store: st},
		controls:  control,
		views:     &views.Handlers{Store: st, Trading: trade, Readiness: ready, Controls: control},
	}
}

// UseEmailVerifier sets the verified-email source (IAM, which is built
// after this module because it needs the TenantResolver).
func (m *Module) UseEmailVerifier(v EmailVerifier) { m.members.Verifier = v }

// RegistrationGeography answers Geography's registration eligibility (§5.1)
// for an outlet's point.
type RegistrationGeography = outlets.RegistrationGeography

// UseRegistrationGeography sets the source of registration eligibility.
func (m *Module) UseRegistrationGeography(g RegistrationGeography) { m.register.Geography = g }

// ObjectStore is the platform object storage the profile's images use.
type ObjectStore = profiles.ObjectStore

// UseObjectStore sets the image storage (nil or disabled: uploads answer 503
// STORAGE_NOT_CONFIGURED; everything else keeps working).
func (m *Module) UseObjectStore(o ObjectStore) {
	m.profile.Objects, m.profiles.Objects = o, o
	m.apps.Objects = o
}

// Onboarding answers whether a country takes new merchants (Geography).
type Onboarding = applications.Onboarding

// UseOnboarding sets the source of the country gate for applications.
func (m *Module) UseOnboarding(o Onboarding) { m.apps.Geography = o }

// ReviewAdmins answers who can be handed review work (IAM's AdminsHolding,
// AdminStandingFor and AdminNames).
type ReviewAdmins = review.Admins

// UseReviewAdmins sets the reviewer directory (IAM, built after this module).
func (m *Module) UseReviewAdmins(a ReviewAdmins) {
	m.apps.Admins, m.outApps.Admins = a, a
	m.appReview.Admins, m.outReview.Admins = a, a
	m.appeals.Admins = a
}

// Reasons is the one rule of what an admin may give for a decision (the reasons
// module).
type Reasons = review.Reasons

// UseReasons sets the source of the reasons an application is refused or sent
// back with.
func (m *Module) UseReasons(x Reasons) { m.appReview.Reasons, m.outReview.Reasons = x, x }

// What Compliance answers about application documents; internal/app adapts it.
type (
	DB                     = store.DB
	Tx                     = store.PgTx
	Application            = review.Subject
	ApplicationDocuments   = review.Documents
	ApplicationRequirement = review.Requirement
	ApplicationDocument    = review.Document
)

// The kinds of application, and of subject a compliance suspension is about.
const (
	KindMerchant = review.KindMerchant
	KindOutlet   = review.KindOutlet
)

// UseApplicationDocuments sets the source of application documents.
func (m *Module) UseApplicationDocuments(d ApplicationDocuments) {
	m.apps.Documents = d
	m.appKind.Documents = d
	m.outApps.Kind.Documents = d
	m.appReview.Documents, m.outReview.Documents = d, d
}

// ─── What Compliance asks (internal/app adapts it to Compliance's ports) ─────

// Actor is who caused a change: an admin, a merchant user, or the system.
type Actor = store.Actor

// ApplicationOf is the login's current merchant application.
func (m *Module) ApplicationOf(ctx context.Context, db DB, merchantUserID string, lock bool) (Application, error) {
	return m.custody.Applicant(ctx, db, merchantUserID, lock)
}

// OutletApplicationOf is one of a merchant's outlet applications.
func (m *Module) OutletApplicationOf(ctx context.Context, db DB, merchantID, id string, lock bool) (Application, error) {
	return m.custody.OutletApplication(ctx, db, merchantID, id, lock)
}

// ReviewingApplication locks an application for a decision on one of its
// documents, and refuses unless the admin is the one reviewing it.
func (m *Module) ReviewingApplication(ctx context.Context, tx Tx, admin *iam.Actor, kind, id string) (Application, error) {
	return m.custody.Reviewing(ctx, tx, admin, kind, id)
}

// VisibleApplication is an application the admin can see (404 otherwise).
func (m *Module) VisibleApplication(ctx context.Context, db DB, admin *iam.Actor, kind, id string, lock bool) (Application, error) {
	return m.custody.Visible(ctx, db, admin, kind, id, lock)
}

// OpenApplications pages the applications under way, by id.
func (m *Module) OpenApplications(ctx context.Context, db DB, kind, afterID string, limit int) ([]Application, error) {
	return m.custody.Open(ctx, db, kind, afterID, limit)
}

// The facts of merchants and outlets, for Compliance (package subjects).
type (
	MerchantFacts = subjects.Merchant
	OutletFacts   = subjects.Outlet
	SubjectQuery  = subjects.Query
	SubjectKind   = subjects.Facts
	BusinessType  = subjects.BusinessType
)

// Not found, or deleted.
var (
	ErrMerchantNotFound = subjects.ErrMerchantNotFound
	ErrOutletNotFound   = subjects.ErrOutletNotFound
)

// MerchantForSettlement and OutletForSettlement lock a subject in the caller's
// transaction, then read its facts. An outlet's merchant is held first: the
// lock order is application, merchant, outlets by id, documents, cases.
func (*Module) MerchantForSettlement(ctx context.Context, tx Tx, id string) (MerchantFacts, error) {
	return subjects.MerchantForSettlement(ctx, tx, id)
}

// OutletForSettlement: see MerchantForSettlement.
func (*Module) OutletForSettlement(ctx context.Context, tx Tx, id string) (OutletFacts, error) {
	return subjects.OutletForSettlement(ctx, tx, id)
}

// MerchantFactsOf reads a merchant's facts, OutletFactsOf an outlet's; neither
// locks.
func (*Module) MerchantFactsOf(ctx context.Context, db DB, id string) (MerchantFacts, error) {
	return subjects.MerchantByID(ctx, db, id)
}

// OutletFactsOf: see MerchantFactsOf.
func (*Module) OutletFactsOf(ctx context.Context, db DB, id string) (OutletFacts, error) {
	return subjects.OutletByID(ctx, db, id)
}

// LookupSubjects answers which of the merchants and outlets asked about are in
// the query's scope, with their names and facts.
func (*Module) LookupSubjects(ctx context.Context, db DB, q SubjectQuery) ([]MerchantFacts, []OutletFacts, error) {
	return subjects.Lookup(ctx, db, q)
}

// OutletIDsOf are a merchant's outlets, by id.
func (*Module) OutletIDsOf(ctx context.Context, db DB, merchantID string) ([]string, error) {
	return subjects.OutletIDs(ctx, db, merchantID)
}

// ListedOutlet is one of a merchant's outlets: its name, address and lifecycle status.
type ListedOutlet = subjects.Listed

// OutletsOf are a merchant's outlets, the main one first.
func (*Module) OutletsOf(ctx context.Context, db DB, merchantID string) ([]ListedOutlet, error) {
	return subjects.Outlets(ctx, db, merchantID)
}

// MerchantIDPage pages every live merchant by id, OutletIDPage every live
// outlet.
func (*Module) MerchantIDPage(ctx context.Context, db DB, afterID string, limit int) ([]string, error) {
	return subjects.MerchantPage(ctx, db, afterID, limit)
}

// OutletIDPage: see MerchantIDPage.
func (*Module) OutletIDPage(ctx context.Context, db DB, afterID string, limit int) ([]string, error) {
	return subjects.OutletPage(ctx, db, afterID, limit)
}

// BusinessTypes and OperatingFormats name what a merchant is and how an outlet
// trades; one that does not exist is absent.
func (*Module) BusinessTypes(ctx context.Context, db DB, ids []string) (map[string]BusinessType, error) {
	return subjects.BusinessTypes(ctx, db, ids)
}

// OperatingFormats: see BusinessTypes.
func (*Module) OperatingFormats(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	return subjects.OperatingFormats(ctx, db, ids)
}

// OutletApproval is an outlet's latest approved application and when it was
// approved; "" for an outlet older than applications.
func (*Module) OutletApproval(ctx context.Context, db DB, outletID string) (applicationID string, at time.Time, err error) {
	return subjects.OutletApproval(ctx, db, outletID)
}

// CountReached counts the live merchants and outlets of a kind (an empty fact
// is any): merchants and all their outlets, or with ofOutlets the outlets and
// their merchants.
func (*Module) CountReached(ctx context.Context, db DB, ofOutlets bool, k SubjectKind) (merchants, outlets int, err error) {
	return subjects.CountReached(ctx, db, ofOutlets, k)
}

// ApplyComplianceSuspension opens the COMPLIANCE suspension of a merchant or
// outlet in the caller's transaction; false when nothing changed.
func (*Module) ApplyComplianceSuspension(ctx context.Context, tx Tx, kind, id, reason string, by Actor, now time.Time) (bool, error) {
	return suspensions.Apply(ctx, tx, kind, id, reason, by, now)
}

// LiftComplianceSuspension lifts it, and never a PLATFORM one.
func (*Module) LiftComplianceSuspension(ctx context.Context, tx Tx, kind, id, reason string, by Actor, now time.Time) (bool, error) {
	return suspensions.Lift(ctx, tx, kind, id, reason, by, now)
}

// ApplicantPolicy, DocumentsPolicy, OutletDocumentsPolicy, OutletsPolicy and
// OutletApplicationsPolicy gate Compliance's merchant routes by this module's
// roles. The three middle ones admit a merchant that only Compliance suspended.
func (*Module) ApplicantPolicy() auth.Policy { return iam.MerchantNotBanned() }

// DocumentsPolicy admits who manages the merchant's documents.
func (m *Module) DocumentsPolicy() auth.Policy { return m.gate.Documents(access.DocumentsManage, "") }

// OutletDocumentsPolicy admits who manages the documents of the outlet named in the path.
func (m *Module) OutletDocumentsPolicy(pathKey string) auth.Policy {
	return m.gate.Documents(access.DocumentsManage, pathKey)
}

// OutletsPolicy admits who may read the outlet named in the path.
func (m *Module) OutletsPolicy(pathKey string) auth.Policy {
	return m.gate.Documents(access.OutletsRead, pathKey)
}

// OutletApplicationsPolicy admits who applies for outlets.
func (m *Module) OutletApplicationsPolicy() auth.Policy {
	return m.gate.Permission(access.OutletsManage)
}

// Member is who a gated merchant request acts as.
type Member = access.Caller

// MemberOf is the member of a request one of this module's policies admitted.
func (*Module) MemberOf(r *http.Request) Member { return access.From(r) }

// CatalogueRights is what the policies below admit the member to, for an app to
// show or hide its controls. The policies decide.
func (*Module) CatalogueRights(m Member) (author, soldOut bool) {
	return m.Can(access.MenuManage), m.Can(access.ListingAvailability)
}

// UserEmails are the emails of merchant users, by id; an unknown one is absent.
func (*Module) UserEmails(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	return subjects.UserEmails(ctx, db, ids)
}

// CatalogueReadPolicy, OutletCatalogueReadPolicy, CatalogueAuthorPolicy and
// OutletSoldOutPolicy gate Catalogue's merchant routes by this module's
// roles. The merchant must be ACTIVE.
func (m *Module) CatalogueReadPolicy() auth.Policy { return m.gate.Permission(access.OutletsRead) }

// OutletCatalogueReadPolicy admits who reads the catalogue of the outlet named in the path.
func (m *Module) OutletCatalogueReadPolicy(pathKey string) auth.Policy {
	return m.gate.OutletPermission(access.OutletsRead, pathKey)
}

// CatalogueAuthorPolicy admits who writes the menu.
func (m *Module) CatalogueAuthorPolicy() auth.Policy { return m.gate.Permission(access.MenuManage) }

// OutletSoldOutPolicy admits who marks things sold out at the outlet named in the path.
func (m *Module) OutletSoldOutPolicy(pathKey string) auth.Policy {
	return m.gate.OutletPermission(access.ListingAvailability, pathKey)
}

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

	// The merchant application (PLAN 2.3): the applicant has no merchant yet.
	mine := iam.MerchantNotBanned()
	r.Merchant.Handle("GET /api/merchant/v1/application", mine, m.apps.Get)
	r.Merchant.Handle("POST /api/merchant/v1/application", mine, m.apps.Create)
	r.Merchant.Handle("PATCH /api/merchant/v1/application", mine, m.apps.Update)
	r.Merchant.Handle("PATCH /api/merchant/v1/application/change-scope", mine, m.apps.ChangeScope)
	r.Merchant.Handle("GET /api/merchant/v1/application/preview", mine, m.apps.Preview)
	r.Merchant.Handle("POST /api/merchant/v1/application/submit", mine, m.apps.Submit)
	r.Merchant.Handle("POST /api/merchant/v1/application/withdraw", mine, m.apps.Withdraw)
	// Its review (PLAN 2.2, 2.4), on Express's paths.
	r.Admin.Handle("GET /api/admin/v1/merchants/applications", iam.Permission(iam.PermMerchantsApplicationsRead), m.apps.List)
	r.Admin.Handle("GET /api/admin/v1/merchants/applications/export", iam.Permission(iam.PermMerchantsApplicationsRead), m.apps.Export)
	reviewRoutes(r, "/api/admin/v1/merchants/applications/{id}", m.appReview)

	// The merchant's public profile (PLAN 1.7), on Express's paths: reads need
	// merchant.profile.read, every change merchant.profile.manage.
	pr, pm := g.Permission(access.MerchantProfileRead), g.Permission(access.MerchantProfileManage)
	r.Merchant.Handle("GET /api/merchant/v1/profile", pr, m.profile.Get)
	r.Merchant.Handle("PUT /api/merchant/v1/profile", pm, m.profile.Put)
	r.Merchant.Handle("GET /api/merchant/v1/profile/food-tags", pr, m.profile.FoodTags)
	r.Merchant.Handle("GET /api/merchant/v1/profile/business-categories", pr, m.profile.BusinessCategories)
	r.Merchant.Handle("POST /api/merchant/v1/profile/media/presign", pm, m.profile.PresignMedia)
	r.Merchant.Handle("DELETE /api/merchant/v1/profile/media", pm, m.profile.DiscardMedia)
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

	// The outlets themselves (PLAN 4.9), on Express's paths. The list and its
	// cities hold a restricted member's outlets only.
	read := g.Permission(access.OutletsRead)
	r.Merchant.Handle("GET /api/merchant/v1/outlets", read, m.views.List)
	r.Merchant.Handle("GET /api/merchant/v1/outlets/cities", read, m.views.Cities)
	r.Merchant.Handle("GET /api/merchant/v1/outlets/{id}", g.OutletPermission(access.OutletsRead, "id"), m.views.Get)
	// When they trade (PLAN 4.6, 4.7). The default week is the whole
	// merchant's: no restricted member's to change.
	r.Merchant.Handle("GET /api/merchant/v1/operating-hours", read, m.controls.GetDefault)
	r.Merchant.Handle("PUT /api/merchant/v1/operating-hours", pm, m.controls.PutDefault)
	r.Merchant.Handle("GET /api/merchant/v1/outlets/{id}/operating-hours", g.OutletPermission(access.OutletsRead, "id"), m.controls.GetHours)
	r.Merchant.Handle("PUT /api/merchant/v1/outlets/{id}/operating-hours", g.OutletPermission(access.OutletHoursManage, "id"), m.controls.PutHours)
	r.Merchant.Handle("GET /api/merchant/v1/outlets/{id}/availability", g.OutletPermission(access.OutletsRead, "id"), m.controls.GetAvailability)
	r.Merchant.Handle("PUT /api/merchant/v1/outlets/{id}/availability", g.OutletPermission(access.OutletAvailabilityManage, "id"), m.controls.PutAvailability)

	// Outlet editing (PLAN 1.8), on Express's paths.
	r.Merchant.Handle("PATCH /api/merchant/v1/outlets/{id}", g.OutletPermission(access.OutletsManage, "id"), m.register.Update)
	r.Merchant.Handle("POST /api/merchant/v1/outlets/{id}/set-primary", g.OutletPermission(access.OutletsManage, "id"), m.register.SetPrimary)

	// Appeals (PLAN 2.6), on Express's paths.
	ap := "/api/admin/v1/merchants/appeals"
	r.Admin.Handle("GET "+ap, iam.Permission(iam.PermMerchantsAppealsRead), m.appeals.List)
	r.Admin.Handle("GET "+ap+"/export", iam.Permission(iam.PermMerchantsAppealsRead), m.appeals.Export)
	r.Admin.Handle("GET "+ap+"/eligible-targets", iam.Permission(iam.PermMerchantsAppealsRead), m.appeals.Targets)
	r.Admin.Handle("GET "+ap+"/{id}", iam.Permission(iam.PermMerchantsAppealsRead), m.appeals.Get)
	r.Admin.Handle("POST "+ap, iam.Permission(iam.PermMerchantsAppealsManage), m.appeals.Log)
	r.Admin.Handle("POST "+ap+"/{id}/claim", iam.Permission(iam.PermMerchantsAppealsClaim), m.appeals.Claim)
	r.Admin.Handle("POST "+ap+"/{id}/escalate", iam.Permission(iam.PermMerchantsAppealsEscalate), m.appeals.Escalate)
	r.Admin.Handle("POST "+ap+"/{id}/reassign", iam.Permission(iam.PermMerchantsAppealsReassign), m.appeals.Reassign)
	r.Admin.Handle("PATCH "+ap+"/{id}/resolve", iam.Permission(iam.PermMerchantsAppealsManage), m.appeals.Resolve)

	// Outlet applications (PLAN 2.5): the only way to a new outlet, or back
	// from a decommissioned one.
	outlet := g.Permission(access.OutletsManage)
	r.Merchant.Handle("GET /api/merchant/v1/operating-formats", outlet, m.outApps.Formats)
	r.Merchant.Handle("GET /api/merchant/v1/outlet-applications", outlet, m.outApps.List)
	r.Merchant.Handle("POST /api/merchant/v1/outlet-applications", outlet, m.outApps.Create)
	r.Merchant.Handle("GET /api/merchant/v1/outlet-applications/{id}", outlet, m.outApps.Get)
	r.Merchant.Handle("PATCH /api/merchant/v1/outlet-applications/{id}", outlet, m.outApps.Update)
	r.Merchant.Handle("POST /api/merchant/v1/outlet-applications/{id}/submit", outlet, m.outApps.Submit)
	r.Merchant.Handle("POST /api/merchant/v1/outlet-applications/{id}/withdraw", outlet, m.outApps.Withdraw)
	r.Admin.Handle("GET /api/admin/v1/merchants/outlet-applications", iam.Permission(iam.PermMerchantsOutletApplicationsRead), m.outApps.Queue)
	r.Admin.Handle("GET /api/admin/v1/merchants/outlet-applications/export", iam.Permission(iam.PermMerchantsOutletApplicationsRead), m.outApps.Export)
	reviewRoutes(r, "/api/admin/v1/merchants/outlet-applications/{id}", m.outReview)
	// The operating formats an application chooses from.
	formatsManage := iam.Permission(iam.PermSettingsOperatingFormatsManage)
	r.Admin.Handle("GET /api/admin/v1/merchants/operating-formats", iam.Permission(iam.PermSettingsOperatingFormatsRead), m.formats.List)
	r.Admin.Handle("POST /api/admin/v1/merchants/operating-formats", formatsManage, m.formats.Create)
	r.Admin.Handle("PATCH /api/admin/v1/merchants/operating-formats/{id}", formatsManage, m.formats.Update)
	r.Admin.Handle("PUT /api/admin/v1/merchants/operating-formats/{id}/countries/{countryId}", formatsManage, m.formats.SetCountry)

	// What an outlet needs before it is activated (PLAN 4.1).
	policies := "/api/admin/v1/merchants/readiness-policies"
	managePolicies := iam.Permission(iam.PermSettingsOutletReadinessManage)
	r.Admin.Handle("GET "+policies, iam.Permission(iam.PermSettingsOutletReadinessRead), m.policies.List)
	r.Admin.Handle("POST "+policies, managePolicies, m.policies.Create)
	r.Admin.Handle("PUT "+policies+"/{id}", managePolicies, m.policies.Replace)
	r.Admin.Handle("POST "+policies+"/{id}/end", managePolicies, m.policies.End)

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

	// The ERP's outlets (PLAN 4.9), on Express's paths.
	r.Admin.Handle("GET /api/admin/v1/merchants/outlets", iam.Permission(iam.PermMerchantsOutletsRead), m.views.AdminList)
	r.Admin.Handle("GET /api/admin/v1/merchants/outlets/export", iam.Permission(iam.PermMerchantsOutletsRead), m.views.AdminExport)
	r.Admin.Handle("GET /api/admin/v1/merchants/outlets/{outletId}", iam.Permission(iam.PermMerchantsOutletsRead), m.views.AdminGet)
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

// reviewRoutes are the review actions of one kind of application. Each needs
// its own permission; the engine then checks scope, assignment and state.
func reviewRoutes(r httpx.Routes, p string, e *review.Engine) {
	k := e.Kind.Names().Perms
	r.Admin.Handle("GET "+p, iam.Permission(k.Read), e.Get)
	r.Admin.Handle("GET "+p+"/eligible-reviewers", iam.AnyPermission(k.Reassign, k.Escalate), e.Reviewers)
	r.Admin.Handle("POST "+p+"/claim", iam.Permission(k.Claim), e.Claim)
	r.Admin.Handle("POST "+p+"/review", iam.Permission(k.Review), e.Start)
	r.Admin.Handle("POST "+p+"/reassign", iam.Permission(k.Reassign), e.Reassign)
	r.Admin.Handle("POST "+p+"/escalate", iam.Permission(k.Escalate), e.Escalate)
	r.Admin.Handle("POST "+p+"/flag-risk", iam.Permission(k.Review), e.FlagRisk)
	r.Admin.Handle("POST "+p+"/approve", iam.Permission(k.Approve), e.Approve)
	r.Admin.Handle("POST "+p+"/reject", iam.Permission(k.Reject), e.Reject)
	r.Admin.Handle("POST "+p+"/needs-revision", iam.Permission(k.Review), e.RequestRevision)
}

// RunJobs runs the module's scheduled work until ctx ends: the expiry of
// timed suspensions and the activation of outlets that became ready, every
// minute, and the sweep of unclaimed appeals, every fifteen.
func (m *Module) RunJobs(ctx context.Context, log *slog.Logger) {
	go appeals.RunStale(ctx, m.store, time.Now, 15*time.Minute, log)
	go m.lifecycle.RunActivation(ctx, time.Minute, log)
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

// HasOpenAppealIssues answers one of iam.MerchantNavFlags.
func (m *Module) HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasOpenAppealIssues(ctx, countryIDs)
}

// HasFlaggedProfiles answers another; the compliance dot is Compliance's.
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

// MerchantActive is whether a merchant may trade at a time: its account is active,
// or its suspension has ended.
func (*Module) MerchantActive(ctx context.Context, db DB, merchantID string, at time.Time) (bool, error) {
	return access.Active(ctx, db, merchantID, at)
}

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
)
