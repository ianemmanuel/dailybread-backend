package domain

import (
	"reflect"
	"testing"
)

// Ported from the Express backend's effective.test.ts and authChain.test.ts.

const (
	mealsRead PermissionKey = "merchants:meals:read"
	mealsMod  PermissionKey = "merchants:meals:moderate"
)

func perm(k PermissionKey, active bool) PermissionRow { return PermissionRow{Key: k, IsActive: active} }

func admin(change func(*AdminRecord)) AdminRecord {
	a := AdminRecord{
		ID: "a1", Status: "active", RoleName: "merchant_ops", HasRole: true,
		RolePool: []PermissionRow{perm(mealsRead, true), perm(mealsMod, true)},
		Grants:   []PermissionRow{perm(mealsRead, true), perm(mealsMod, true)},
		Scopes:   []ScopeRow{kenya},
	}
	if change != nil {
		change(&a)
	}
	return a
}

func keys(a AdminRecord) []PermissionKey { return EffectivePermissions(a).Keys() }

func TestEffectivePermissions(t *testing.T) {
	for _, c := range []struct {
		name string
		a    AdminRecord
		want []PermissionKey
	}{
		{"the active grants inside the current pool", admin(nil), []PermissionKey{mealsRead, mealsMod}},
		{"a stale grant outside the CURRENT pool is ignored", admin(func(a *AdminRecord) {
			a.RolePool = []PermissionRow{perm(mealsRead, true)}
		}), []PermissionKey{mealsRead}},
		{"an inactive definition is ignored", admin(func(a *AdminRecord) {
			a.Grants = []PermissionRow{perm(mealsRead, true), perm(mealsMod, false)}
		}), []PermissionKey{mealsRead}},
		{"an inactive pool entry is ignored", admin(func(a *AdminRecord) {
			a.RolePool = []PermissionRow{perm(mealsRead, true), perm(mealsMod, false)}
		}), []PermissionKey{mealsRead}},
		{"pool membership is never a grant", admin(func(a *AdminRecord) { a.Grants = nil }), nil},
		{"a role-less admin gets nothing", admin(func(a *AdminRecord) { a.RoleName, a.HasRole = "", false }), nil},
		{"suspended gets nothing", admin(func(a *AdminRecord) { a.Status = "suspended" }), nil},
		{"invited gets nothing", admin(func(a *AdminRecord) { a.Status = "invited" }), nil},
		{"no scope gets nothing", admin(func(a *AdminRecord) { a.Scopes = nil }), nil},
		{"two scopes get nothing", admin(func(a *AdminRecord) { a.Scopes = []ScopeRow{kenya, nairobi} }), nil},
		{"identity_admin at CITY gets nothing", admin(func(a *AdminRecord) {
			a.RoleName = "identity_admin"
			a.Scopes = []ScopeRow{nairobi}
		}), nil},
		{"a city switched off gets nothing", admin(func(a *AdminRecord) {
			r := nairobi
			r.CityStatus = "INACTIVE"
			a.Scopes = []ScopeRow{r}
		}), nil},
		{"duplicates are removed, grant order kept", admin(func(a *AdminRecord) {
			a.Grants = []PermissionRow{perm(mealsMod, true), perm(mealsRead, true), perm(mealsMod, true)}
		}), []PermissionKey{mealsMod, mealsRead}},
		{"super_admin keeps its grants at GLOBAL", admin(func(a *AdminRecord) {
			a.RoleName, a.Scopes = "super_admin", []ScopeRow{global}
		}), []PermissionKey{mealsRead, mealsMod}},
		{"super_admin at COUNTRY gets nothing", admin(func(a *AdminRecord) { a.RoleName = "super_admin" }), nil},
	} {
		if got := keys(c.a); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPermissionSet(t *testing.T) {
	p := EffectivePermissions(admin(nil))
	if !p.Has(mealsMod) || p.Has("x:y:z") || !p.HasAny("x:y:z", mealsRead) || p.HasAny() {
		t.Fatalf("set %v", p.Keys())
	}
}
