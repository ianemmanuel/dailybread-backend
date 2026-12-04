package iam

import (
	"context"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
)

// IAM's public contract. The model lives in internal/domain so that IAM's
// implementation packages can use it without importing this package (which
// wires them); these aliases are the same types, documented there.

// The resolved caller and what it may act for.
type (
	Actor            = domain.Actor
	AdminAuthority   = domain.AdminAuthority
	AdminProfile     = domain.AdminProfile
	MerchantIdentity = domain.MerchantIdentity
	MerchantAccess   = domain.MerchantAccess
	MerchantRole     = domain.MerchantRole
	OutletScope      = domain.OutletScope
)

// RoleOwner is today's only merchant role: one login owns one merchant (ADR-0005).
const RoleOwner = domain.RoleOwner

// ActorFrom returns the request's resolved caller, if any.
func ActorFrom(ctx context.Context) (*Actor, bool) { return domain.ActorFrom(ctx) }

// ActingMerchant is the merchant a merchant-realm request acts for, chosen by
// the server from the principal's access, never from a client-supplied id
// (404 MERCHANT_NOT_FOUND when there is none).
func ActingMerchant(r *http.Request) (MerchantAccess, error) { return domain.ActingMerchant(r) }

// Admin scope: one row per admin, GLOBAL, COUNTRY or CITY.
type (
	Scope              = domain.Scope
	ScopeArgs          = domain.ScopeArgs
	ScopeRow           = domain.ScopeRow
	ScopeInvalidReason = domain.ScopeInvalidReason
	Tier               = domain.Tier
)

const (
	TierGlobal  = domain.TierGlobal
	TierCountry = domain.TierCountry
	TierCity    = domain.TierCity

	ScopeNoRole            = domain.ScopeNoRole
	ScopeMalformed         = domain.ScopeMalformed
	ScopeNotAllowedForRole = domain.ScopeNotAllowedForRole
	ScopeCityInactive      = domain.ScopeCityInactive
)

// NoScope covers nothing; GlobalScope covers everything.
var (
	NoScope     = domain.NoScope
	GlobalScope = domain.GlobalScope
)

// CountryScope covers one country.
func CountryScope(countryID string) Scope { return domain.CountryScope(countryID) }

// CityScope covers one city of one country.
func CityScope(cityID, countryID string) Scope { return domain.CityScope(cityID, countryID) }

// Permissions.
type (
	PermissionKey = domain.PermissionKey
	PermissionRow = domain.PermissionRow
	PermissionSet = domain.PermissionSet
)

// The permission keys Go checks (each must be an active row of the catalog).
const (
	PermMerchantsComplianceRead   = domain.PermMerchantsComplianceRead
	PermMerchantsAppealsRead      = domain.PermMerchantsAppealsRead
	PermMerchantsProfilesModerate = domain.PermMerchantsProfilesModerate
	PermMerchantsMealsModerate    = domain.PermMerchantsMealsModerate
)

// GoPermissionKeys lists every key Go checks.
var GoPermissionKeys = domain.GoPermissionKeys

// Principals: where IAM reads them (Directory) and what it reads.
type (
	Directory          = domain.Directory
	AdminRecord        = domain.AdminRecord
	MerchantUserRecord = domain.MerchantUserRecord
	CustomerRecord     = domain.CustomerRecord
)

// TenantResolver answers which merchants a merchant principal may act for.
// IAM declares it, the Merchant module implements it, internal/app wires it.
type TenantResolver = domain.TenantResolver

// The session contributors: what the owning modules answer for the session
// endpoints (Go ADR-0002 §3.1).
type (
	SessionContributors = domain.SessionContributors
	MerchantNavFlags    = domain.MerchantNavFlags
	MealNavFlags        = domain.MealNavFlags
	MerchantSessions    = domain.MerchantSessions
	MerchantLifecycle   = domain.MerchantLifecycle
	CustomerSessions    = domain.CustomerSessions
)

// Clerk webhooks (slice 8E).
type (
	WebhookRealmHealth = domain.WebhookRealmHealth
	Provisioner        = domain.Provisioner
)
