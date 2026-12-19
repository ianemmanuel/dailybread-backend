// Package identity is admin identity management (slice 8F): the directory,
// the permission-assignment options and the pending-setup queue, ported from
// the Express backend's admin user module. 8F-1 serves the reads; the writes
// follow in 8F-2.
//
// policy.go is the delegation policy, a function-for-function port of
// Express's lib/delegation/delegation-policy.ts, lib/permissions/scope-rules.ts
// (validateScopeForRole) and lib/delegation/setup-audience.ts. Pure: every
// input is already loaded. Codes and messages are Express's, byte for byte:
// the ERP renders them (8F plan §1.3).
package identity

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// ResolvedScope is one well-formed scope; a MARKET scope's country is the
// area's own (slice 13). JSON in summaryOf's "scope" key order.
type ResolvedScope struct {
	Tier              admin.Tier `json:"tier"`
	CountryID         *string    `json:"countryId"`
	MarketplaceAreaID *string    `json:"marketplaceAreaId"`
}

// keySet is a set of permission keys.
type keySet map[admin.PermissionKey]bool

func setOf(keys []admin.PermissionKey) keySet {
	s := make(keySet, len(keys))
	for _, k := range keys {
		s[k] = true
	}
	return s
}

// Actor is ActorAuthority: an admin acting, as authority.
type Actor struct {
	ID    string
	Role  string         // "" = no role
	Scope *ResolvedScope // nil = no single valid scope: authorised for nothing
	Perms keySet         // EFFECTIVE keys
	Pool  keySet         // the actor's CURRENT role pool
}

// Target is TargetSubject: an existing admin acted upon.
type Target struct {
	ID    string
	Role  string         // "" = no role
	Scope *ResolvedScope // nil = no single well-formed scope
	Perms keySet         // EFFECTIVE keys
}

// Mode is AssignmentMode.
type Mode string

const (
	ModeDelegation Mode = "delegation"
	ModeRecovery   Mode = "recovery"
)

const (
	roleSuperAdmin = "super_admin"
	manageKey      = admin.PermAdminUsersPermissionsManage
	recoverKey     = admin.PermAdminUsersPermissionsRecover
)

// assignmentKey is the key each mode is gated on.
var assignmentKey = map[Mode]admin.PermissionKey{ModeDelegation: manageKey, ModeRecovery: recoverKey}

// notAssignable is NOT_ASSIGNABLE_ROLES.
func notAssignable(role string) bool { return role == roleSuperAdmin || role == "system" }

// scopeFrom is resolvedScopeFrom: an admin.Scope (valid or not) → ResolvedScope.
func scopeFrom(s admin.Scope, valid bool) *ResolvedScope {
	if !valid {
		return nil
	}
	if s.IsGlobal() {
		return &ResolvedScope{Tier: admin.TierGlobal}
	}
	countries, areas := s.CountryIDs(), s.MarketplaceAreaIDs()
	if s.Tier() == admin.TierCountry && len(countries) > 0 {
		return &ResolvedScope{Tier: admin.TierCountry, CountryID: ptr(countries[0])}
	}
	if country := s.MarketCountryID(); s.Tier() == admin.TierMarket && country != "" && len(areas) > 0 {
		return &ResolvedScope{Tier: admin.TierMarket, CountryID: ptr(country), MarketplaceAreaID: ptr(areas[0])}
	}
	return nil
}

// scopeContains: does outer cover inner (inclusive)? Every tier is named; an
// unknown tier, or a missing id, contains nothing (two nil ids never match).
func scopeContains(outer, inner ResolvedScope) bool {
	switch outer.Tier {
	case admin.TierGlobal:
		return true
	case admin.TierCountry:
		return (inner.Tier == admin.TierCountry || inner.Tier == admin.TierMarket) &&
			presentAndEqual(inner.CountryID, outer.CountryID)
	case admin.TierMarket:
		return inner.Tier == admin.TierMarket && presentAndEqual(inner.MarketplaceAreaID, outer.MarketplaceAreaID)
	}
	return false
}

// presentAndEqual: both ids set and equal.
func presentAndEqual(a, b *string) bool { return a != nil && b != nil && *a != "" && *a == *b }

// mayProvision: the tiers that provision and delegate (GLOBAL, COUNTRY).
func mayProvision(s *ResolvedScope) bool {
	return s != nil && (s.Tier == admin.TierGlobal || s.Tier == admin.TierCountry)
}

// poolCovers: the actor's pool holds every key of the target's non-empty pool.
func poolCovers(actorPool, targetPool keySet) bool {
	if len(targetPool) == 0 {
		return false
	}
	for k := range targetPool {
		if !actorPool[k] {
			return false
		}
	}
	return true
}

// targetInScope is THE geographic rule for reads and writes. A target with no
// valid scope is reachable only from GLOBAL, so it can still be repaired.
func targetInScope(actor, target *ResolvedScope) bool {
	if actor == nil {
		return false
	}
	if target == nil {
		return actor.Tier == admin.TierGlobal
	}
	return scopeContains(*actor, *target)
}

func forbid(message, code string) *httpx.Error {
	return httpx.NewError(http.StatusForbidden, code, message)
}

// assertActorHolds: the actor must effectively hold key.
func assertActorHolds(a Actor, key admin.PermissionKey) error {
	if !a.Perms[key] {
		return forbid("You do not have permission to perform this action", "FORBIDDEN")
	}
	return nil
}

// roleScopeDescription is ROLE_SCOPE_RULES[].description.
func roleScopeDescription(role string) string {
	switch role {
	case roleSuperAdmin:
		return "Super admin is always globally scoped."
	case "identity_admin":
		return "Identity administrators provision staff and are never market-scoped."
	}
	return "Any scope the provisioning administrator's own scope covers."
}

// validateScopeForRole (scope-rules.ts), for one tier.
func validateScopeForRole(role string, tier admin.Tier) error {
	if !admin.HasScopeRule(role) {
		return httpx.NewError(http.StatusBadRequest, "INVALID_ROLE", fmt.Sprintf("Role '%s' has no scope rule and cannot be assigned", role))
	}
	allowed := admin.AllowedTiers(role)
	if !slices.Contains(allowed, tier) {
		names := make([]string, len(allowed))
		for i, t := range allowed {
			names[i] = string(t)
		}
		return httpx.NewError(http.StatusBadRequest, "INVALID_SCOPE_FOR_ROLE", fmt.Sprintf(
			"Role '%s' does not support %s scope. Allowed: %s. %s", role, tier, strings.Join(names, ", "), roleScopeDescription(role)))
	}
	return nil
}

// assertAssignableRoleAndScope: the role/scope pair must be assignable.
func assertAssignableRoleAndScope(role string, scope ResolvedScope) error {
	if notAssignable(role) {
		return httpx.NewError(http.StatusBadRequest, "INVALID_ROLE", "This role cannot be assigned through admin user management")
	}
	return validateScopeForRole(role, scope.Tier)
}

// sameScope: the same tier and ids.
func sameScope(a, b ResolvedScope) bool {
	return a.Tier == b.Tier && sameID(a.CountryID, b.CountryID) && sameID(a.MarketplaceAreaID, b.MarketplaceAreaID)
}

// assertCanProvision: a provisioner holds key and is GLOBAL or COUNTRY
// scoped; a MARKET (or scope-less) admin never provisions. Returns the
// actor's scope.
func assertCanProvision(a Actor, key admin.PermissionKey) (ResolvedScope, error) {
	if err := assertActorHolds(a, key); err != nil {
		return ResolvedScope{}, err
	}
	if !mayProvision(a.Scope) {
		return ResolvedScope{}, forbid("Only globally- or country-scoped administrators can provision administrators", "PROVISIONER_SCOPE_REQUIRED")
	}
	return *a.Scope, nil
}

// assertProvisioningScope: the actor may place a target at target's scope —
// any tier inside the actor's own (inclusive), never broader.
func assertProvisioningScope(actor, target ResolvedScope) error {
	if !scopeContains(actor, target) {
		return forbid("You cannot assign a scope outside your own scope", "SCOPE_FORBIDDEN")
	}
	return nil
}

// assertCanManageTarget: provisioning/lifecycle authority over an existing target.
//
// A target outside the actor's scope is 404 USER_NOT_FOUND, identical to a
// missing one, and is decided before anything that describes the target
// (SUPER_ADMIN_PROTECTED), so a refusal never reveals that an account exists
// (8F plan §8 #18; Express answered 403 SCOPE_FORBIDDEN after the role check).
func assertCanManageTarget(a Actor, t Target) error {
	if a.ID == t.ID {
		return forbid("You cannot manage your own administrator account", "SELF_ACTION_FORBIDDEN")
	}
	if !mayProvision(a.Scope) {
		return forbid("Market-scoped administrators cannot manage other administrators", "PROVISIONER_SCOPE_REQUIRED")
	}
	if !targetInScope(a.Scope, t.Scope) {
		return errUserNotFound
	}
	if t.Role == roleSuperAdmin {
		return forbid("Super admin accounts cannot be managed here", "SUPER_ADMIN_PROTECTED")
	}
	return nil
}

// assertCanAssignTo: may the actor assign permissions to the target at all,
// under mode? Everything except the per-key rule.
func assertCanAssignTo(a Actor, t Target, targetPool keySet, mode Mode) error {
	if err := assertActorHolds(a, assignmentKey[mode]); err != nil {
		return err
	}
	if a.ID == t.ID {
		return forbid("You cannot change your own permissions", "SELF_ACTION_FORBIDDEN")
	}
	if !mayProvision(a.Scope) {
		return forbid("Market-scoped administrators cannot assign permissions", "GRANTOR_SCOPE_REQUIRED")
	}
	// Out of scope is 404, decided before any refusal that describes the
	// target (its role, its pool), as in assertCanManageTarget (§8 #18).
	if !targetInScope(a.Scope, t.Scope) {
		return errUserNotFound
	}
	if t.Role == roleSuperAdmin {
		return forbid("Super admin accounts cannot be managed here", "SUPER_ADMIN_PROTECTED")
	}
	if t.Role == "" {
		return httpx.NewError(http.StatusBadRequest, "NO_ROLE", "User has no role assigned")
	}
	if mode == ModeDelegation {
		if t.Role != a.Role && !poolCovers(a.Pool, targetPool) {
			return forbid("You cannot manage administrators of this role", "ROLE_NOT_MANAGEABLE")
		}
	} else {
		if notAssignable(t.Role) {
			return forbid("This role cannot be managed here", "ROLE_NOT_MANAGEABLE")
		}
		if targetPool[recoverKey] {
			return forbid("Recovery does not apply to this role — its permissions are managed by ordinary delegation", "RECOVERY_ROLE_PROTECTED")
		}
	}
	if t.Scope == nil { // a GLOBAL actor (above)
		return httpx.NewError(http.StatusBadRequest, "TARGET_SCOPE_INVALID", "This administrator has no valid scope — fix their scope before assigning permissions")
	}
	return assertAssignableRoleAndScope(t.Role, *t.Scope)
}

// canMoveKey is the per-key rule.
func canMoveKey(a Actor, key admin.PermissionKey, targetPool keySet, mode Mode) bool {
	if !targetPool[key] {
		return false
	}
	return mode == ModeRecovery || a.Perms[key]
}

// Option is AssignmentOption: what the ERP may offer under one mode.
type Option struct {
	Allowed bool                  `json:"allowed"`
	Code    *string               `json:"code"`
	Message *string               `json:"message"`
	Movable []admin.PermissionKey `json:"movable"`
}

// assignmentOptions runs the write's own rules (assertCanAssignTo + canMoveKey).
func assignmentOptions(a Actor, t Target, targetPool keySet, mode Mode) Option {
	if err := assertCanAssignTo(a, t, targetPool, mode); err != nil {
		var e *httpx.Error
		if !errors.As(err, &e) {
			e = &httpx.Error{Code: "INTERNAL", Message: err.Error()}
		}
		return Option{Code: ptr(e.Code), Message: ptr(e.Message), Movable: []admin.PermissionKey{}}
	}
	movable := []admin.PermissionKey{}
	for k := range targetPool {
		if canMoveKey(a, k, targetPool, mode) {
			movable = append(movable, k)
		}
	}
	// JS Array.prototype.sort(): UTF-16 code-unit order, which is byte order
	// for these ASCII keys.
	slices.Sort(movable)
	return Option{Allowed: true, Movable: movable}
}

// passes is the non-throwing form of a check.
func passes(errs ...error) bool {
	for _, e := range errs {
		if e != nil {
			return false
		}
	}
	return true
}

// ---- setup audience (setup-audience.ts) ------------------------------------

// Lane is SetupLane.
type Lane string

const (
	LaneDepartment Lane = "department"
	LaneRecovery   Lane = "recovery"
	LaneOversight  Lane = "oversight"
)

var lanes = []Lane{LaneDepartment, LaneRecovery, LaneOversight}

// classification is SetupClassification, in Express's key order.
type classification struct {
	Lane      Lane `json:"lane"`
	Mode      Mode `json:"mode"`
	Attention bool `json:"attention"`
}

// candidate is DelegateCandidate.
type candidate struct {
	ID    string
	Role  string
	Scope *ResolvedScope
}

// isDepartmentPlacement: a GLOBAL target's GLOBAL leads; a COUNTRY or MARKET
// target's COUNTRY leads in that (the area's) country. MARKET delegates never
// qualify.
func isDepartmentPlacement(delegate, target ResolvedScope) bool {
	if target.Tier == admin.TierGlobal {
		return delegate.Tier == admin.TierGlobal
	}
	return (target.Tier == admin.TierCountry || target.Tier == admin.TierMarket) &&
		delegate.Tier == admin.TierCountry && presentAndEqual(delegate.CountryID, target.CountryID)
}

func isDepartmentDelegate(c candidate, t Target) bool {
	return c.ID != t.ID && c.Role != "" && c.Role == t.Role &&
		c.Scope != nil && t.Scope != nil && isDepartmentPlacement(*c.Scope, *t.Scope)
}

func departmentStaffed(cs []candidate, t Target) bool {
	return slices.ContainsFunc(cs, func(c candidate) bool { return isDepartmentDelegate(c, t) })
}

// classifySetup is the viewer's lane for one pending setup; nil when the
// viewer may not complete it.
func classifySetup(a Actor, t Target, targetPool keySet, staffed bool) *classification {
	delegation := assignmentOptions(a, t, targetPool, ModeDelegation).Allowed
	recovery := assignmentOptions(a, t, targetPool, ModeRecovery).Allowed
	if delegation && a.Perms[manageKey] && isDepartmentDelegate(candidate{ID: a.ID, Role: a.Role, Scope: a.Scope}, t) {
		return &classification{Lane: LaneDepartment, Mode: ModeDelegation, Attention: true}
	}
	if recovery {
		return &classification{Lane: LaneRecovery, Mode: ModeRecovery, Attention: !staffed}
	}
	if delegation {
		return &classification{Lane: LaneOversight, Mode: ModeDelegation, Attention: !staffed && a.Role != t.Role}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

// sameID is JavaScript's === on two nullable ids (null === null).
func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// assertCanAssignPermissions is the write's check (8F-2): the request
// REPLACES the target's grants. assertCanAssignTo, then every requested key is
// in the target pool, then every key added or removed passes canMoveKey.
func assertCanAssignPermissions(a Actor, t Target, targetPool keySet, requested, current []admin.PermissionKey, mode Mode) (added, removed []admin.PermissionKey, err error) {
	if err := assertCanAssignTo(a, t, targetPool, mode); err != nil {
		return nil, nil, err
	}
	var outOfPool []string
	for _, k := range requested {
		if !targetPool[k] {
			outOfPool = append(outOfPool, string(k))
		}
	}
	if len(outOfPool) > 0 {
		return nil, nil, httpx.NewError(http.StatusBadRequest, "PERMISSIONS_OUT_OF_POOL",
			"These permissions are not in this role's pool: "+strings.Join(outOfPool, ", "))
	}
	cur, req := setOf(current), setOf(requested)
	for _, k := range requested {
		if !cur[k] {
			added = append(added, k)
		}
	}
	for _, k := range current {
		if !req[k] {
			removed = append(removed, k)
		}
	}
	var blocked []string
	for _, k := range added {
		if !canMoveKey(a, k, targetPool, mode) {
			blocked = append(blocked, string(k))
		}
	}
	for _, k := range removed {
		if targetPool[k] && !canMoveKey(a, k, targetPool, mode) {
			blocked = append(blocked, string(k))
		}
	}
	if len(blocked) > 0 {
		return nil, nil, forbid("You can only grant or remove permissions you hold yourself: "+strings.Join(blocked, ", "), "PERMISSION_NOT_HELD")
	}
	return added, removed, nil
}
