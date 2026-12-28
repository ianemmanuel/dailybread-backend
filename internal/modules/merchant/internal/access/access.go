// Package access is who may do what inside a merchant (architecture §2.4;
// merchant PLAN 1.2, G.0, G-3): the three fixed roles, the permissions each
// holds, the merchants a person may act for (iam.TenantResolver over
// MerchantMember), and the route policies that enforce them.
//
// There are exactly three roles and no custom roles. A MERCHANT_ADMIN is
// the merchant-wide administrator over every outlet; an OUTLET_MANAGER runs
// the outlets in its scope; STAFF handles orders, and marks items sold out, at
// the outlets in its scope.
package access

import (
	"encoding/json"
	"sort"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Role is a member's role.
type Role = iam.MerchantRole

// The roles.
const (
	MerchantAdmin = iam.RoleMerchantAdmin
	OutletManager = iam.RoleOutletManager
	Staff         = iam.RoleStaff
)

// Roles lists them, most authority first.
var Roles = []Role{MerchantAdmin, OutletManager, Staff}

// ValidRole reports whether r is one of the three.
func ValidRole(r string) bool {
	for _, x := range Roles {
		if string(x) == r {
			return true
		}
	}
	return false
}

// Permission is one thing a member may do. Outlet-grained permissions are
// further limited to the member's outlet scope (OutletPermission).
type Permission string

// The permissions (G-3). The Express backend mirrors this table from
// testdata/permissions.json (TestFixtureIsTheExpressCopy).
const (
	MembersManage            Permission = "members.manage"
	MerchantProfileRead      Permission = "merchant.profile.read"
	MerchantProfileManage    Permission = "merchant.profile.manage"
	LegalEntityRead          Permission = "merchant.legal_entity.read"
	OutletsRead              Permission = "outlets.read"
	OutletsManage            Permission = "outlets.manage"
	OutletAvailabilityManage Permission = "outlets.availability.manage"
	OutletHoursManage        Permission = "outlets.hours.manage"
	OutletProfileManage      Permission = "outlets.profile.manage"
	MenuManage               Permission = "menu.manage"
	ListingAvailability      Permission = "listings.availability.manage"
	DiscountsManage          Permission = "discounts.manage"
	FinanceManage            Permission = "finance.manage"
	DocumentsManage          Permission = "documents.manage"
	OrdersManage             Permission = "orders.manage"
)

// table is the fixed role → permission table (G-3, restated for the three
// roles by G.0: everything rev 2 gave OWNER or ADMIN is MERCHANT_ADMIN's).
var table = map[Role][]Permission{
	MerchantAdmin: {
		MembersManage, MerchantProfileRead, MerchantProfileManage, LegalEntityRead,
		OutletsRead, OutletsManage, OutletAvailabilityManage, OutletHoursManage, OutletProfileManage,
		MenuManage, ListingAvailability, DiscountsManage, FinanceManage, DocumentsManage, OrdersManage,
	},
	OutletManager: {
		MerchantProfileRead, OutletsRead, OutletAvailabilityManage, OutletHoursManage,
		ListingAvailability, OrdersManage,
	},
	// Staff mark items sold out at the outlets they are assigned to (menu PLAN
	// §3.4). They pause no outlet, and never switch something off for all of them:
	// that is MenuManage's.
	Staff: {
		MerchantProfileRead, OutletsRead, ListingAvailability, OrdersManage,
	},
}

// Has reports whether role holds p.
func Has(role Role, p Permission) bool {
	for _, x := range table[role] {
		if x == p {
			return true
		}
	}
	return false
}

// PermissionsOf lists role's permissions, sorted (the session's answer).
func PermissionsOf(role Role) []string {
	out := make([]string, 0, len(table[role]))
	for _, p := range table[role] {
		out = append(out, string(p))
	}
	sort.Strings(out)
	return out
}

// TableJSON is the table as the shared fixture holds it: role → sorted
// permissions.
func TableJSON() ([]byte, error) {
	m := map[string][]string{}
	for _, r := range Roles {
		m[string(r)] = PermissionsOf(r)
	}
	return json.MarshalIndent(m, "", "  ")
}
