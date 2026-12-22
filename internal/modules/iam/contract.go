package iam

import (
	"context"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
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
	PermMerchantsComplianceRead      = admin.PermMerchantsComplianceRead
	PermMerchantsAppealsRead         = admin.PermMerchantsAppealsRead
	PermMerchantsProfilesModerate    = admin.PermMerchantsProfilesModerate
	PermMerchantsMealsModerate       = admin.PermMerchantsMealsModerate
	PermMerchantsAccountsRead        = admin.PermMerchantsAccountsRead
	PermMerchantsAccountsExport      = admin.PermMerchantsAccountsExport
	PermMerchantsAccountsSuspend     = admin.PermMerchantsAccountsSuspend
	PermMerchantsAccountsReinstate   = admin.PermMerchantsAccountsReinstate
	PermMerchantsAccountsBan         = admin.PermMerchantsAccountsBan
	PermMerchantsLegalEntitiesManage = admin.PermMerchantsLegalEntitiesManage
	PermMerchantsOutletsRead         = admin.PermMerchantsOutletsRead
	PermMerchantsOutletsModerate     = admin.PermMerchantsOutletsModerate
	PermSettingsGeographyRead        = admin.PermSettingsGeographyRead
	PermSettingsGeographyWrite       = admin.PermSettingsGeographyWrite
	PermSettingsZonesRead            = admin.PermSettingsZonesRead
	PermSettingsZonesWrite           = admin.PermSettingsZonesWrite
	PermSettingsZonesSetCapabilities = admin.PermSettingsZonesSetCapabilities
	PermSettingsRestrictionsRead     = admin.PermSettingsRestrictionsRead
	PermSettingsRestrictionsWrite    = admin.PermSettingsRestrictionsWrite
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
)

// ─── Clerk webhooks (slice 8E) ───────────────────────────────────────────────

// Provisioner creates a principal on first request (§2.8).
type Provisioner = core.Provisioner
