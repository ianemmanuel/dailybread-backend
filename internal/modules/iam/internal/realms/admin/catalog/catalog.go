// Package catalog is the admin permission catalog (permissions, roles, role
// pools) as Go data, and the declarative sync that makes the database match
// it (8F plan §4, ADR-0002 §3.4). It replaces the DailyBread TS seed steps
// seedRoles, seedPermissions, seedRolePermissions, syncSuperAdminPermissions
// and seedSystemUser at the 8F-2 cutover.
package catalog

// Permission is one AdminPermission row's catalog fields.
type Permission struct {
	Key         string
	Module      string
	Description string
}

// Role is one AdminRole row's catalog fields.
type Role struct {
	Name        string
	DisplayName string
	Description string
}

// SuperAdmin is the role whose pool is every key.
const SuperAdmin = "super_admin"

// Keys are every permission key, in catalog order.
func Keys() []string {
	out := make([]string, len(Permissions))
	for i, p := range Permissions {
		out[i] = p.Key
	}
	return out
}

// Pools are every role's pool: super_admin's is every key (ALL_PERMISSION_KEYS).
func Pools() map[string][]string {
	out := make(map[string][]string, len(pools)+1)
	for r, keys := range pools {
		out[r] = append([]string(nil), keys...)
	}
	out[SuperAdmin] = Keys()
	return out
}

// Has reports whether key is in the catalog.
func Has(key string) bool {
	for _, p := range Permissions {
		if p.Key == key {
			return true
		}
	}
	return false
}

// SystemUser is the seeded system actor (system-user.seed.ts): never signs
// in, exists so automated writes have an AdminUser to point at.
var SystemUser = struct {
	ID, Email, FirstName, LastName string
}{
	ID:        "00000000-0000-0000-0000-000000000001",
	Email:     "system@internal.dailybread.co.ke",
	FirstName: "System",
	LastName:  "Automated",
}
