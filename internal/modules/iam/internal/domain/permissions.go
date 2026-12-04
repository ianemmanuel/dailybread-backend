package domain

import "slices"

// PermissionKey is an admin permission ("module:submodule:action").
//
// The catalog is seed data in @repo/db until 8F (ADR-0004 §7, ADR-0002 §3.4).
// Go declares here only the keys its own code checks, and
// TestEveryGoPermissionKeyIsSeeded fails when one is missing from the
// database or inactive.
type PermissionKey string

// Keys Go checks. The admin session (8D) reads the first four for its nav flags.
const (
	PermMerchantsComplianceRead   PermissionKey = "merchants:compliance:read"
	PermMerchantsAppealsRead      PermissionKey = "merchants:appeals:read"
	PermMerchantsProfilesModerate PermissionKey = "merchants:profiles:moderate"
	PermMerchantsMealsModerate    PermissionKey = "merchants:meals:moderate"
)

// GoPermissionKeys lists every key above.
var GoPermissionKeys = []PermissionKey{
	PermMerchantsComplianceRead,
	PermMerchantsAppealsRead,
	PermMerchantsProfilesModerate,
	PermMerchantsMealsModerate,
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

// Keys returns the keys in grant order.
func (p PermissionSet) Keys() []PermissionKey { return slices.Clone(p.keys) }

const AdminStatusActive = "active"

// EffectivePermissions is THE definition of what an admin may do (Express
// lib/permissions/effective.ts): active grants ∩ the role's CURRENT pool of
// active keys, in grant order without duplicates — and nothing unless the
// account is active with a valid scope. A grant outside the current pool is
// not authority; pool membership is not a grant.
func EffectivePermissions(a AdminRecord) PermissionSet {
	if a.Status != AdminStatusActive {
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
