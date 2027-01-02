package iam

import (
	"context"
	"net/http"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/merchant"
)

// IAM's public contract. The model lives in internal/core (realm-agnostic)
// and internal/realms/<realm> (each realm's own); these aliases are the same
// types, documented there.

// The resolved caller.
type Actor = core.Actor

// ActorFrom returns the request's resolved caller, if any.
func ActorFrom(ctx context.Context) (*Actor, bool) { return core.ActorFrom(ctx) }

// ─── Admin realm ─────────────────────────────────────────────────────────────

type (
	AdminAuthority = admin.Authority
	AdminProfile   = admin.Profile
)

// AdminAuthorityOf returns an admin actor's role, scope and permissions;
// false for any other realm's actor.
func AdminAuthorityOf(a *Actor) (*AdminAuthority, bool) { return admin.Of(a) }

// Admin scope: one row per admin, GLOBAL, COUNTRY or MARKET (slice 13).
type (
	Scope              = admin.Scope
	ScopeArgs          = admin.ScopeArgs
	ScopeRow           = admin.ScopeRow
	ScopeInvalidReason = admin.ScopeInvalidReason
	Tier               = admin.Tier
)

const (
	TierGlobal  = admin.TierGlobal
	TierCountry = admin.TierCountry
	TierMarket  = admin.TierMarket
	TierNone    = admin.TierNone

	ScopeNoRole            = admin.ScopeNoRole
	ScopeMalformed         = admin.ScopeMalformed
	ScopeNotAllowedForRole = admin.ScopeNotAllowedForRole
	ScopeMarketInactive    = admin.ScopeMarketInactive
)

// NoScope covers nothing; GlobalScope covers everything.
var (
	NoScope     = admin.NoScope
	GlobalScope = admin.GlobalScope
)

// CountryScope covers one country.
func CountryScope(countryID string) Scope { return admin.CountryScope(countryID) }

// MarketScope covers one marketplace area; countryID is the area's own.
func MarketScope(areaID, countryID string) Scope { return admin.MarketScope(areaID, countryID) }

// Permissions.
type (
	PermissionKey = admin.PermissionKey
	PermissionRow = admin.PermissionRow
	PermissionSet = admin.PermissionSet
)

// The permission keys Go checks (each must be an active row of the catalog).
const (
	PermMerchantsComplianceRead                      = admin.PermMerchantsComplianceRead
	PermMerchantsAppealsRead                         = admin.PermMerchantsAppealsRead
	PermMerchantsProfilesModerate                    = admin.PermMerchantsProfilesModerate
	PermMerchantsMealsRead                           = admin.PermMerchantsMealsRead
	PermMerchantsMealsModerate                       = admin.PermMerchantsMealsModerate
	PermMerchantsMealsEnforce                        = admin.PermMerchantsMealsEnforce
	PermSettingsFoodTagsRead                         = admin.PermSettingsFoodTagsRead
	PermSettingsFoodTagsWrite                        = admin.PermSettingsFoodTagsWrite
	PermSettingsActionReasonsWrite                   = admin.PermSettingsActionReasonsWrite
	PermCustomersOrdersRefund                        = admin.PermCustomersOrdersRefund
	PermCustomersProfilesRead                        = admin.PermCustomersProfilesRead
	PermCustomersAccountsSuspend                     = admin.PermCustomersAccountsSuspend
	PermCustomersAccountsReinstate                   = admin.PermCustomersAccountsReinstate
	PermCustomersAccountsClose                       = admin.PermCustomersAccountsClose
	PermAdminUsersAccountsSuspend                    = admin.PermAdminUsersAccountsSuspend
	PermAdminUsersAccountsDeactivate                 = admin.PermAdminUsersAccountsDeactivate
	PermSettingsAllergensApprove                     = admin.PermSettingsAllergensApprove
	PermMerchantsAccountsRead                        = admin.PermMerchantsAccountsRead
	PermMerchantsAccountsExport                      = admin.PermMerchantsAccountsExport
	PermMerchantsAccountsSuspend                     = admin.PermMerchantsAccountsSuspend
	PermMerchantsAccountsReinstate                   = admin.PermMerchantsAccountsReinstate
	PermMerchantsAccountsBan                         = admin.PermMerchantsAccountsBan
	PermMerchantsLegalEntitiesManage                 = admin.PermMerchantsLegalEntitiesManage
	PermMerchantsOutletsRead                         = admin.PermMerchantsOutletsRead
	PermMerchantsOutletsModerate                     = admin.PermMerchantsOutletsModerate
	PermMerchantsApplicationsRead                    = admin.PermMerchantsApplicationsRead
	PermMerchantsApplicationsReview                  = admin.PermMerchantsApplicationsReview
	PermMerchantsApplicationsApprove                 = admin.PermMerchantsApplicationsApprove
	PermMerchantsApplicationsReject                  = admin.PermMerchantsApplicationsReject
	PermMerchantsApplicationsClaim                   = admin.PermMerchantsApplicationsClaim
	PermMerchantsApplicationsReassign                = admin.PermMerchantsApplicationsReassign
	PermMerchantsApplicationsEscalate                = admin.PermMerchantsApplicationsEscalate
	PermMerchantsApplicationsReceiveEscalation       = admin.PermMerchantsApplicationsReceiveEscalation
	PermMerchantsAppealsManage                       = admin.PermMerchantsAppealsManage
	PermMerchantsAppealsClaim                        = admin.PermMerchantsAppealsClaim
	PermMerchantsAppealsEscalate                     = admin.PermMerchantsAppealsEscalate
	PermMerchantsAppealsReassign                     = admin.PermMerchantsAppealsReassign
	PermMerchantsAppealsReceiveEscalation            = admin.PermMerchantsAppealsReceiveEscalation
	PermMerchantsDocumentsView                       = admin.PermMerchantsDocumentsView
	PermMerchantsApplicationsApproveHighRisk         = admin.PermMerchantsApplicationsApproveHighRisk
	PermMerchantsApplicationsOverride                = admin.PermMerchantsApplicationsOverride
	PermMerchantsOutletApplicationsRead              = admin.PermMerchantsOutletApplicationsRead
	PermMerchantsOutletApplicationsReview            = admin.PermMerchantsOutletApplicationsReview
	PermMerchantsOutletApplicationsApprove           = admin.PermMerchantsOutletApplicationsApprove
	PermMerchantsOutletApplicationsReject            = admin.PermMerchantsOutletApplicationsReject
	PermMerchantsOutletApplicationsClaim             = admin.PermMerchantsOutletApplicationsClaim
	PermMerchantsOutletApplicationsReassign          = admin.PermMerchantsOutletApplicationsReassign
	PermMerchantsOutletApplicationsEscalate          = admin.PermMerchantsOutletApplicationsEscalate
	PermMerchantsOutletApplicationsReceiveEscalation = admin.PermMerchantsOutletApplicationsReceiveEscalation
	PermMerchantsOutletApplicationsApproveHighRisk   = admin.PermMerchantsOutletApplicationsApproveHighRisk
	PermMerchantsOutletApplicationsOverride          = admin.PermMerchantsOutletApplicationsOverride
	PermSettingsOperatingFormatsRead                 = admin.PermSettingsOperatingFormatsRead
	PermSettingsOperatingFormatsManage               = admin.PermSettingsOperatingFormatsManage
	PermSettingsOutletReadinessRead                  = admin.PermSettingsOutletReadinessRead
	PermSettingsOutletReadinessManage                = admin.PermSettingsOutletReadinessManage
	PermMerchantsDocumentsReview                     = admin.PermMerchantsDocumentsReview
	PermMerchantsInspectionsWaive                    = admin.PermMerchantsInspectionsWaive
	PermMerchantsApplicationsReevaluateRequirements  = admin.PermMerchantsApplicationsReevaluateRequirements
	PermMerchantsOutletsInspect                      = admin.PermMerchantsOutletsInspect
	PermMerchantsComplianceManage                    = admin.PermMerchantsComplianceManage
	PermMerchantsComplianceClaim                     = admin.PermMerchantsComplianceClaim
	PermMerchantsComplianceEscalate                  = admin.PermMerchantsComplianceEscalate
	PermMerchantsComplianceReceiveEscalation         = admin.PermMerchantsComplianceReceiveEscalation
	PermMerchantsComplianceReassign                  = admin.PermMerchantsComplianceReassign
	PermMerchantsComplianceReceiveStaleAlert         = admin.PermMerchantsComplianceReceiveStaleAlert
	PermSettingsDocumentsRead                        = admin.PermSettingsDocumentsRead
	PermSettingsDocumentsWrite                       = admin.PermSettingsDocumentsWrite
	PermSettingsDocumentsLegalPolicy                 = admin.PermSettingsDocumentsLegalPolicy
	PermSettingsGeographyRead                        = admin.PermSettingsGeographyRead
	PermSettingsGeographyWrite                       = admin.PermSettingsGeographyWrite
	PermSettingsZonesRead                            = admin.PermSettingsZonesRead
	PermSettingsZonesWrite                           = admin.PermSettingsZonesWrite
	PermSettingsZonesSetCapabilities                 = admin.PermSettingsZonesSetCapabilities
	PermSettingsRestrictionsRead                     = admin.PermSettingsRestrictionsRead
	PermSettingsRestrictionsWrite                    = admin.PermSettingsRestrictionsWrite
)

// GoPermissionKeys lists every key Go checks.
var GoPermissionKeys = admin.GoPermissionKeys

// ─── Merchant realm ──────────────────────────────────────────────────────────

type (
	MerchantIdentity = merchant.Identity
	MerchantAccess   = merchant.Access
	MerchantRole     = merchant.Role
	OutletScope      = merchant.OutletScope
)

// The three fixed merchant roles (Merchant Management PLAN G.0).
const (
	RoleMerchantAdmin = merchant.RoleMerchantAdmin
	RoleOutletManager = merchant.RoleOutletManager
	RoleStaff         = merchant.RoleStaff
)

// MerchantIdentityOf returns a merchant actor's ban state and the merchants
// it may act for; false for any other realm's actor.
func MerchantIdentityOf(a *Actor) (*MerchantIdentity, bool) { return merchant.Of(a) }

// The merchant realm's refusals other modules' merchant gates reuse, with
// the Express backend's codes.
var (
	// ErrMerchantNotFound is 404 MERCHANT_NOT_FOUND: no merchant to act for.
	ErrMerchantNotFound = merchant.ErrNoMerchant
	// ErrMissingMerchantContext is 401 MISSING_MERCHANT_CONTEXT.
	ErrMissingMerchantContext = merchant.ErrMissingContext
)

// ActingMerchant is the merchant a merchant-realm request acts for, chosen by
// the server from the principal's access, never from a client-supplied id
// (404 MERCHANT_NOT_FOUND when there is none).
func ActingMerchant(r *http.Request) (MerchantAccess, error) { return merchant.ActingMerchant(r) }

// TenantResolver answers which merchants a merchant principal may act for.
// IAM declares it, the Merchant module implements it, internal/app wires it.
type TenantResolver = merchant.TenantResolver

// ─── Principals ──────────────────────────────────────────────────────────────

// Directory is where IAM reads principals: one lookup per realm, by the Clerk
// user id; a missing principal is (nil, nil). NewPostgresDirectory is the
// real one; tests and the isolation matrix pass a fake.
type Directory interface {
	admin.Directory
	merchant.Directory
	customer.Directory
}

type (
	AdminRecord        = admin.Record
	MerchantUserRecord = merchant.Record
	CustomerRecord     = customer.Record
)

// ─── Sessions ────────────────────────────────────────────────────────────────

// SessionContributors are what the owning modules answer for the session
// endpoints (Go ADR-0002 §3.1): IAM decides who is asking and what they may
// see; the merchant, meals and customer modules answer about their own data.
type SessionContributors struct {
	MerchantNav MerchantNavFlags
	MealNav     MealNavFlags
	Markets     MarketNames
	Merchant    MerchantSessions
	Customer    CustomerSessions
}

type (
	MerchantNavFlags  = admin.MerchantNavFlags
	MealNavFlags      = admin.MealNavFlags
	MarketNames       = admin.MarketNames
	ReviewerCaseload  = admin.ReviewerCaseload
	MerchantSessions  = merchant.Sessions
	MerchantLifecycle = merchant.Lifecycle
	CustomerSessions  = customer.Sessions
	// CustomerAdmission is asked about every customer account IAM writes.
	CustomerAdmission = customer.Admission
	// CustomerClosure closes the account of a customer whose Clerk user is gone.
	CustomerClosure      = customer.Closure
	CustomerClosureCause = customer.ClosureCause
	// ClerkName is a first and a last name as Clerk has or had them.
	ClerkName = customer.Name
)

// ─── Clerk webhooks (slice 8E) ───────────────────────────────────────────────

// Provisioner creates a principal on first request (§2.8).
type Provisioner = core.Provisioner

// ─── Review work (merchant PLAN 2.2) ─────────────────────────────────────────

// AdminRef is an admin as a reviewer picker shows it; AdminStanding is why
// one can or cannot be handed work.
type (
	AdminRef      = admin.Ref
	AdminStanding = admin.Standing
)

// The standings.
const (
	AdminEligible    = admin.Eligible
	AdminNotFound    = admin.NotFound
	AdminInactive    = admin.Inactive
	AdminUnavailable = admin.Unavailable
	AdminNotCapable  = admin.NotCapable
	AdminOutOfScope  = admin.OutOfScope
)

// AdminsHolding lists the active, available admins who effectively hold key
// and whose scope covers the country (GLOBAL included), by name.
func (m *Module) AdminsHolding(ctx context.Context, key PermissionKey, countryID string) ([]AdminRef, error) {
	return admin.EligibleFor(ctx, m.db, key, countryID)
}

// AdminsHoldingIn is AdminsHolding read on the caller's transaction. A caller
// that holds one must use it: asking the pool for a second connection while
// holding the first is how concurrent transactions exhaust it and wait on each
// other for ever.
func (m *Module) AdminsHoldingIn(ctx context.Context, tx store.PgTx, key PermissionKey, countryID string) ([]AdminRef, error) {
	return admin.EligibleFor(ctx, tx, key, countryID)
}

// CountryAdminsHoldingIn is AdminsHoldingIn without the GLOBAL admins: those
// whose scope is this country.
func (m *Module) CountryAdminsHoldingIn(ctx context.Context, db store.DB, key PermissionKey, countryID string) ([]AdminRef, error) {
	all, err := admin.EligibleFor(ctx, db, key, countryID)
	return slices.DeleteFunc(all, func(a AdminRef) bool { return a.Global }), err
}

// AdminStandingFor judges one admin for key in the country.
func (m *Module) AdminStandingFor(ctx context.Context, adminID string, key PermissionKey, countryID string) (AdminRef, AdminStanding, error) {
	return admin.StandingOf(ctx, m.db, adminID, key, countryID)
}

// AdminNames are the display names of the given admins.
func (m *Module) AdminNames(ctx context.Context, ids []string) (map[string]string, error) {
	return admin.Names(ctx, m.db, ids)
}
