package admin

import "slices"

// PermissionKey is an admin permission ("module:submodule:action").
//
// The catalog is seed data in @repo/db until 8F (ADR-0004 §7, ADR-0002 §3.4).
// Go declares here only the keys its own code checks, and
// TestEveryGoPermissionKeyIsSeeded fails when one is missing from the
// database or inactive.
type PermissionKey string

// Keys Go checks. The admin session (8D) reads the first four for its nav
// flags; identity management (8F) gates on and computes with the rest.
const (
	PermMerchantsComplianceRead   PermissionKey = "merchants:compliance:read"
	PermMerchantsAppealsRead      PermissionKey = "merchants:appeals:read"
	PermMerchantsProfilesModerate PermissionKey = "merchants:profiles:moderate"
	PermMerchantsMealsModerate    PermissionKey = "merchants:meals:moderate"
	PermMerchantsMealsRead        PermissionKey = "merchants:meals:read"
	PermMerchantsMealsEnforce     PermissionKey = "merchants:meals:enforce"
	// Reviewer availability (8F-2d, A2/A3).
	PermMerchantsReviewersManageAvailability PermissionKey = "merchants:reviewers:manage_availability"
	// Merchant Management Part 1: the merchant and outlet lifecycle in Go.
	PermMerchantsAccountsRead        PermissionKey = "merchants:accounts:read"
	PermMerchantsAccountsExport      PermissionKey = "merchants:accounts:export"
	PermMerchantsAccountsSuspend     PermissionKey = "merchants:accounts:suspend"
	PermMerchantsAccountsReinstate   PermissionKey = "merchants:accounts:reinstate"
	PermMerchantsAccountsBan         PermissionKey = "merchants:accounts:ban"
	PermMerchantsLegalEntitiesManage PermissionKey = "merchants:legal_entities:manage"
	PermMerchantsOutletsRead         PermissionKey = "merchants:outlets:read"
	PermMerchantsOutletsModerate     PermissionKey = "merchants:outlets:moderate"
	// Merchant Management Part 2: applications, appeals and operating formats.
	PermMerchantsApplicationsRead                    PermissionKey = "merchants:applications:read"
	PermMerchantsApplicationsReview                  PermissionKey = "merchants:applications:review"
	PermMerchantsApplicationsApprove                 PermissionKey = "merchants:applications:approve"
	PermMerchantsApplicationsReject                  PermissionKey = "merchants:applications:reject"
	PermMerchantsApplicationsClaim                   PermissionKey = "merchants:applications:claim"
	PermMerchantsApplicationsReassign                PermissionKey = "merchants:applications:reassign"
	PermMerchantsApplicationsEscalate                PermissionKey = "merchants:applications:escalate"
	PermMerchantsApplicationsReceiveEscalation       PermissionKey = "merchants:applications:receive_escalation"
	PermMerchantsAppealsManage                       PermissionKey = "merchants:appeals:manage"
	PermMerchantsAppealsClaim                        PermissionKey = "merchants:appeals:claim"
	PermMerchantsAppealsEscalate                     PermissionKey = "merchants:appeals:escalate"
	PermMerchantsAppealsReassign                     PermissionKey = "merchants:appeals:reassign"
	PermMerchantsAppealsReceiveEscalation            PermissionKey = "merchants:appeals:receive_escalation"
	PermMerchantsDocumentsView                       PermissionKey = "merchants:documents:view"
	PermMerchantsApplicationsApproveHighRisk         PermissionKey = "merchants:applications:approve_high_risk"
	PermMerchantsApplicationsOverride                PermissionKey = "merchants:applications:override_requirements"
	PermMerchantsOutletApplicationsRead              PermissionKey = "merchants:outlet_applications:read"
	PermMerchantsOutletApplicationsReview            PermissionKey = "merchants:outlet_applications:review"
	PermMerchantsOutletApplicationsApprove           PermissionKey = "merchants:outlet_applications:approve"
	PermMerchantsOutletApplicationsReject            PermissionKey = "merchants:outlet_applications:reject"
	PermMerchantsOutletApplicationsClaim             PermissionKey = "merchants:outlet_applications:claim"
	PermMerchantsOutletApplicationsReassign          PermissionKey = "merchants:outlet_applications:reassign"
	PermMerchantsOutletApplicationsEscalate          PermissionKey = "merchants:outlet_applications:escalate"
	PermMerchantsOutletApplicationsReceiveEscalation PermissionKey = "merchants:outlet_applications:receive_escalation"
	PermMerchantsOutletApplicationsApproveHighRisk   PermissionKey = "merchants:outlet_applications:approve_high_risk"
	PermMerchantsOutletApplicationsOverride          PermissionKey = "merchants:outlet_applications:override_requirements"
	PermSettingsOperatingFormatsRead                 PermissionKey = "settings:operating_formats:read"
	PermSettingsOperatingFormatsManage               PermissionKey = "settings:operating_formats:manage"
	// Merchant Management Part 4: what an outlet needs before it may trade.
	PermSettingsOutletReadinessRead   PermissionKey = "settings:outlet_readiness:read"
	PermSettingsOutletReadinessManage PermissionKey = "settings:outlet_readiness:manage"
	// Merchant Management Part 3: documents and compliance.
	PermMerchantsDocumentsReview                    PermissionKey = "merchants:documents:review"
	PermMerchantsInspectionsWaive                   PermissionKey = "merchants:inspections:waive"
	PermMerchantsApplicationsReevaluateRequirements PermissionKey = "merchants:applications:reevaluate_requirements"
	PermMerchantsOutletsInspect                     PermissionKey = "merchants:outlets:inspect"
	PermMerchantsComplianceManage                   PermissionKey = "merchants:accounts:compliance_manage"
	PermMerchantsComplianceClaim                    PermissionKey = "merchants:compliance:claim"
	PermMerchantsComplianceEscalate                 PermissionKey = "merchants:compliance:escalate"
	PermMerchantsComplianceReceiveEscalation        PermissionKey = "merchants:compliance:receive_escalation"
	PermMerchantsComplianceReassign                 PermissionKey = "merchants:compliance:reassign"
	PermMerchantsComplianceReceiveStaleAlert        PermissionKey = "merchants:compliance:receive_stale_alert"
	PermSettingsDocumentsRead                       PermissionKey = "settings:documents:read"
	PermSettingsDocumentsWrite                      PermissionKey = "settings:documents:write"
	PermSettingsDocumentsLegalPolicy                PermissionKey = "settings:documents:legal_policy"

	PermAdminUsersProfilesRead               PermissionKey = "admin_users:profiles:read"
	PermAdminUsersProfilesUpdate             PermissionKey = "admin_users:profiles:update"
	PermAdminUsersAccountsCreate             PermissionKey = "admin_users:accounts:create"
	PermAdminUsersInvitationsSend            PermissionKey = "admin_users:invitations:send"
	PermAdminUsersPermissionsManage          PermissionKey = "admin_users:permissions:manage"
	PermAdminUsersPermissionsRecover         PermissionKey = "admin_users:permissions:recover"
	PermAdminUsersAccountsSuspend            PermissionKey = "admin_users:accounts:suspend"
	PermAdminUsersAccountsReinstate          PermissionKey = "admin_users:accounts:reinstate"
	PermAdminUsersAccountsDeactivate         PermissionKey = "admin_users:accounts:deactivate"
	PermAdminUsersRolesAssign                PermissionKey = "admin_users:roles:assign"
	PermAdminUsersAccountsManageAvailability PermissionKey = "admin_users:accounts:manage_availability"

	// Geography's country reads (geography slice 3) and writes (slice 4).
	PermSettingsGeographyRead  PermissionKey = "settings:geography:read"
	PermSettingsGeographyWrite PermissionKey = "settings:geography:write"

	// Operational zones (geography slice 6): read, edit, and the launch decision
	// (activation and the capability flags, ADR-0003 §7).
	PermSettingsZonesRead            PermissionKey = "settings:zones:read"
	PermSettingsZonesWrite           PermissionKey = "settings:zones:write"
	PermSettingsZonesSetCapabilities PermissionKey = "settings:zones:set_capabilities"

	// Geographic restrictions (geography slice 7; keys in the catalog since slice 5).
	PermSettingsRestrictionsRead  PermissionKey = "settings:restrictions:read"
	PermSettingsRestrictionsWrite PermissionKey = "settings:restrictions:write"

	// Catalogue's reference data: item types and allergens share the food tags'
	// keys; approving a country's allergen list is a legal statement, so its own.
	PermSettingsFoodTagsRead  PermissionKey = "settings:food_tags:read"
	PermSettingsFoodTagsWrite PermissionKey = "settings:food_tags:write"
	// Reasons: writing the library, and the customer actions some of its
	// entries were written for.
	PermSettingsActionReasonsWrite PermissionKey = "settings:action_reasons:write"
	PermCustomersOrdersRefund      PermissionKey = "customers:orders:refund"
	// Customers: read by whoever serves them where they are; suspending and
	// reinstating also need a GLOBAL scope (the Customer module's rule).
	PermCustomersProfilesRead      PermissionKey = "customers:profiles:read"
	PermCustomersAccountsSuspend   PermissionKey = "customers:accounts:suspend"
	PermCustomersAccountsReinstate PermissionKey = "customers:accounts:reinstate"
	PermCustomersAccountsClose     PermissionKey = "customers:accounts:close"
	PermSettingsAllergensApprove   PermissionKey = "settings:allergens:approve"
)

// GoPermissionKeys lists every key above.
var GoPermissionKeys = []PermissionKey{
	PermSettingsGeographyRead,
	PermSettingsGeographyWrite,
	PermSettingsZonesRead,
	PermSettingsZonesWrite,
	PermSettingsZonesSetCapabilities,
	PermSettingsRestrictionsRead,
	PermSettingsRestrictionsWrite,
	PermMerchantsComplianceRead,
	PermMerchantsAppealsRead,
	PermMerchantsProfilesModerate,
	PermMerchantsMealsModerate,
	PermMerchantsMealsRead,
	PermMerchantsMealsEnforce,
	PermSettingsFoodTagsRead,
	PermSettingsFoodTagsWrite,
	PermSettingsActionReasonsWrite,
	PermCustomersOrdersRefund,
	PermCustomersProfilesRead,
	PermCustomersAccountsSuspend,
	PermCustomersAccountsReinstate,
	PermCustomersAccountsClose,
	PermSettingsAllergensApprove,
	PermMerchantsReviewersManageAvailability,
	PermMerchantsAccountsRead,
	PermMerchantsAccountsExport,
	PermMerchantsAccountsSuspend,
	PermMerchantsAccountsReinstate,
	PermMerchantsAccountsBan,
	PermMerchantsLegalEntitiesManage,
	PermMerchantsOutletsRead,
	PermMerchantsOutletsModerate,
	PermMerchantsApplicationsRead,
	PermMerchantsApplicationsReview,
	PermMerchantsApplicationsApprove,
	PermMerchantsApplicationsReject,
	PermMerchantsApplicationsClaim,
	PermMerchantsApplicationsReassign,
	PermMerchantsApplicationsEscalate,
	PermMerchantsApplicationsReceiveEscalation,
	PermMerchantsAppealsManage,
	PermMerchantsAppealsClaim,
	PermMerchantsAppealsEscalate,
	PermMerchantsAppealsReassign,
	PermMerchantsAppealsReceiveEscalation,
	PermMerchantsDocumentsView,
	PermMerchantsApplicationsApproveHighRisk,
	PermMerchantsApplicationsOverride,
	PermMerchantsOutletApplicationsRead,
	PermMerchantsOutletApplicationsReview,
	PermMerchantsOutletApplicationsApprove,
	PermMerchantsOutletApplicationsReject,
	PermMerchantsOutletApplicationsClaim,
	PermMerchantsOutletApplicationsReassign,
	PermMerchantsOutletApplicationsEscalate,
	PermMerchantsOutletApplicationsReceiveEscalation,
	PermMerchantsOutletApplicationsApproveHighRisk,
	PermMerchantsOutletApplicationsOverride,
	PermSettingsOperatingFormatsRead,
	PermSettingsOperatingFormatsManage,
	PermSettingsOutletReadinessRead,
	PermSettingsOutletReadinessManage,
	PermMerchantsDocumentsReview,
	PermMerchantsInspectionsWaive,
	PermMerchantsApplicationsReevaluateRequirements,
	PermMerchantsOutletsInspect,
	PermMerchantsComplianceManage,
	PermMerchantsComplianceClaim,
	PermMerchantsComplianceEscalate,
	PermMerchantsComplianceReceiveEscalation,
	PermMerchantsComplianceReassign,
	PermMerchantsComplianceReceiveStaleAlert,
	PermSettingsDocumentsRead,
	PermSettingsDocumentsWrite,
	PermSettingsDocumentsLegalPolicy,
	PermAdminUsersProfilesRead,
	PermAdminUsersProfilesUpdate,
	PermAdminUsersAccountsCreate,
	PermAdminUsersInvitationsSend,
	PermAdminUsersPermissionsManage,
	PermAdminUsersPermissionsRecover,
	PermAdminUsersAccountsSuspend,
	PermAdminUsersAccountsReinstate,
	PermAdminUsersAccountsDeactivate,
	PermAdminUsersRolesAssign,
	PermAdminUsersAccountsManageAvailability,
}

// PermissionRow is a permission as loaded with its definition's isActive.
type PermissionRow struct {
	Key      PermissionKey
	IsActive bool
}

// PermissionSet is an admin's effective permissions, in grant order.
type PermissionSet struct{ keys []PermissionKey }

// Has reports whether key is held.
func (p PermissionSet) Has(key PermissionKey) bool { return slices.Contains(p.keys, key) }

// HasAny reports whether any of keys is held.
func (p PermissionSet) HasAny(keys ...PermissionKey) bool {
	return slices.ContainsFunc(keys, p.Has)
}

// PermissionSetOf is a set holding exactly keys, for handler tests of other
// modules (admintest.WithAdminPermissions). Production authority always comes
// from EffectivePermissions.
func PermissionSetOf(keys ...PermissionKey) PermissionSet {
	return PermissionSet{keys: slices.Clone(keys)}
}

// Keys returns the keys in grant order.
func (p PermissionSet) Keys() []PermissionKey { return slices.Clone(p.keys) }

const StatusActive = "active"

// ActivePool is a role's CURRENT pool: the keys of its active definitions
// (Express rolePoolKeys). A set; its order never reaches a response.
func ActivePool(pool []PermissionRow) []PermissionKey {
	var keys []PermissionKey
	for _, p := range pool {
		if p.IsActive && !slices.Contains(keys, p.Key) {
			keys = append(keys, p.Key)
		}
	}
	return keys
}

// EffectivePermissions is THE definition of what an admin may do (Express
// lib/permissions/effective.ts): active grants ∩ the role's CURRENT pool of
// active keys, in grant order without duplicates — and nothing unless the
// account is active with a valid scope. A grant outside the current pool is
// not authority; pool membership is not a grant.
func EffectivePermissions(a Record) PermissionSet {
	if a.Status != StatusActive {
		return PermissionSet{}
	}
	if _, invalid := ResolveScope(a.RoleName, a.HasRole, a.Scopes); invalid != "" {
		return PermissionSet{}
	}
	pool := map[PermissionKey]bool{}
	for _, p := range a.RolePool {
		if p.IsActive {
			pool[p.Key] = true
		}
	}
	var keys []PermissionKey
	for _, g := range a.Grants {
		if g.IsActive && pool[g.Key] && !slices.Contains(keys, g.Key) {
			keys = append(keys, g.Key)
		}
	}
	return PermissionSet{keys: keys}
}
