package admin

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

func admin(change func(*Record)) Record {
	a := Record{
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

func keys(a Record) []PermissionKey { return EffectivePermissions(a).Keys() }

func TestEffectivePermissions(t *testing.T) {
	for _, c := range []struct {
		name string
		a    Record
		want []PermissionKey
	}{
		{"the active grants inside the current pool", admin(nil), []PermissionKey{mealsRead, mealsMod}},
		{"a stale grant outside the CURRENT pool is ignored", admin(func(a *Record) {
			a.RolePool = []PermissionRow{perm(mealsRead, true)}
		}), []PermissionKey{mealsRead}},
		{"an inactive definition is ignored", admin(func(a *Record) {
			a.Grants = []PermissionRow{perm(mealsRead, true), perm(mealsMod, false)}
		}), []PermissionKey{mealsRead}},
		{"an inactive pool entry is ignored", admin(func(a *Record) {
			a.RolePool = []PermissionRow{perm(mealsRead, true), perm(mealsMod, false)}
		}), []PermissionKey{mealsRead}},
		{"a grant left on a retired key (slice 12: settings:zones:set_level) is no authority", admin(func(a *Record) {
			a.Grants = []PermissionRow{perm(mealsRead, true), perm("settings:zones:set_level", false)}
			a.RolePool = []PermissionRow{perm(mealsRead, true)}
		}), []PermissionKey{mealsRead}},
		{"pool membership is never a grant", admin(func(a *Record) { a.Grants = nil }), nil},
		{"a role-less admin gets nothing", admin(func(a *Record) { a.RoleName, a.HasRole = "", false }), nil},
		{"suspended gets nothing", admin(func(a *Record) { a.Status = "suspended" }), nil},
		{"invited gets nothing", admin(func(a *Record) { a.Status = "invited" }), nil},
		{"no scope gets nothing", admin(func(a *Record) { a.Scopes = nil }), nil},
		{"two scopes get nothing", admin(func(a *Record) { a.Scopes = []ScopeRow{kenya, nairobi} }), nil},
		{"identity_admin at MARKET gets nothing", admin(func(a *Record) {
			a.RoleName = "identity_admin"
			a.Scopes = []ScopeRow{nairobi}
		}), nil},
		{"a retired market gets nothing", admin(func(a *Record) {
			r := nairobi
			r.AreaRetired = true
			a.Scopes = []ScopeRow{r}
		}), nil},
		{"a draft market gets nothing", admin(func(a *Record) {
			r := nairobi
			r.AreaAuthorized = false
			a.Scopes = []ScopeRow{r}
		}), nil},
		{"a market keeps its grants", admin(func(a *Record) { a.Scopes = []ScopeRow{nairobi} }), []PermissionKey{mealsRead, mealsMod}},
		{"duplicates are removed, grant order kept", admin(func(a *Record) {
			a.Grants = []PermissionRow{perm(mealsMod, true), perm(mealsRead, true), perm(mealsMod, true)}
		}), []PermissionKey{mealsMod, mealsRead}},
		{"super_admin keeps its grants at GLOBAL", admin(func(a *Record) {
			a.RoleName, a.Scopes = "super_admin", []ScopeRow{global}
		}), []PermissionKey{mealsRead, mealsMod}},
		{"super_admin at COUNTRY gets nothing", admin(func(a *Record) { a.RoleName = "super_admin" }), nil},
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
