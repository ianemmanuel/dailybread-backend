package identity

import (
	"errors"
	"slices"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The cases of the Express backend's delegation-policy.test.ts and
// setup-audience.test.ts, ported: the Go policy must refuse with the same
// code for every one of them.

var (
	gGLOBAL = ResolvedScope{Tier: admin.TierGlobal}
	gKE     = ResolvedScope{Tier: admin.TierCountry, CountryID: ptr("ke")}
	gUG     = ResolvedScope{Tier: admin.TierCountry, CountryID: ptr("ug")}
	gNBO    = ResolvedScope{Tier: admin.TierMarket, CountryID: ptr("ke"), MarketplaceAreaID: ptr("nbo")}
	gMSA    = ResolvedScope{Tier: admin.TierMarket, CountryID: ptr("ke"), MarketplaceAreaID: ptr("msa")}
	gKLA    = ResolvedScope{Tier: admin.TierMarket, CountryID: ptr("ug"), MarketplaceAreaID: ptr("kla")}
)

func keys(ks ...string) []admin.PermissionKey {
	out := make([]admin.PermissionKey, len(ks))
	for i, k := range ks {
		out[i] = admin.PermissionKey(k)
	}
	return out
}

func sc(s ResolvedScope) *ResolvedScope { return &s }

// actor's pool defaults to exactly the keys it holds.
func tActor(role string, scope *ResolvedScope, held []admin.PermissionKey, id string, pool []admin.PermissionKey) Actor {
	if id == "" {
		id = "actor"
	}
	if pool == nil {
		pool = held
	}
	return Actor{ID: id, Role: role, Scope: scope, Perms: setOf(held), Pool: setOf(pool)}
}

func tTarget(role string, scope *ResolvedScope, id string, held ...admin.PermissionKey) Target {
	if id == "" {
		id = "target"
	}
	return Target{ID: id, Role: role, Scope: scope, Perms: setOf(held)}
}

func code(err error) string {
	if err == nil {
		return "NO_ERROR"
	}
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return err.Error()
}

func TestScopeContains(t *testing.T) {
	for _, s := range []ResolvedScope{gGLOBAL, gKE, gUG, gNBO, gKLA} {
		if !scopeContains(gGLOBAL, s) {
			t.Errorf("GLOBAL should contain %v", s)
		}
	}
	cases := []struct {
		outer, inner ResolvedScope
		want         bool
	}{
		{gKE, gKE, true}, {gKE, gNBO, true}, {gKE, gUG, false}, {gKE, gKLA, false}, {gKE, gGLOBAL, false},
		{gNBO, gNBO, true}, {gNBO, gMSA, false}, {gNBO, gKE, false}, {gNBO, gKLA, false}, {gNBO, gGLOBAL, false},
		// Missing ids never match (fail closed), and an unknown tier contains nothing.
		{ResolvedScope{Tier: admin.TierMarket, CountryID: ptr("ke")}, ResolvedScope{Tier: admin.TierMarket, CountryID: ptr("ke")}, false},
		{ResolvedScope{Tier: admin.TierCountry}, ResolvedScope{Tier: admin.TierCountry}, false},
		{ResolvedScope{Tier: admin.TierNone}, gNBO, false},
		{ResolvedScope{Tier: "CITY", CountryID: ptr("ke")}, gNBO, false},
	}
	for _, c := range cases {
		if got := scopeContains(c.outer, c.inner); got != c.want {
			t.Errorf("scopeContains(%v, %v) = %v", c.outer, c.inner, got)
		}
	}
}

func TestAssertCanManageTarget(t *testing.T) {
	idG := tActor("identity_admin", sc(gGLOBAL), nil, "", nil)
	idKE := tActor("identity_admin", sc(gKE), nil, "", nil)
	cases := []struct {
		a    Actor
		t    Target
		want string
	}{
		{idG, tTarget("merchant_ops", sc(gKE), "actor"), "SELF_ACTION_FORBIDDEN"},
		{idG, tTarget("super_admin", sc(gGLOBAL), ""), "SUPER_ADMIN_PROTECTED"},
		{idKE, tTarget("merchant_ops", sc(gKE), ""), "NO_ERROR"},
		{idKE, tTarget("merchant_ops", sc(gNBO), ""), "NO_ERROR"},
		{idKE, tTarget("merchant_ops", sc(gUG), ""), "USER_NOT_FOUND"},
		{idKE, tTarget("finance", sc(gGLOBAL), ""), "USER_NOT_FOUND"},
		{idKE, tTarget("identity_admin", sc(gKE), ""), "NO_ERROR"},
		{idG, tTarget("identity_admin", sc(gGLOBAL), ""), "NO_ERROR"},
		{idG, tTarget("identity_admin", sc(gKE), ""), "NO_ERROR"},
		{idKE, tTarget("identity_admin", sc(gGLOBAL), ""), "USER_NOT_FOUND"},
		{idKE, tTarget("identity_admin", sc(gUG), ""), "USER_NOT_FOUND"},
		{tActor("merchant_ops", sc(gNBO), nil, "", nil), tTarget("merchant_ops", sc(gNBO), ""), "PROVISIONER_SCOPE_REQUIRED"},
		{idG, tTarget("merchant_ops", nil, ""), "NO_ERROR"},
		{idKE, tTarget("merchant_ops", nil, ""), "USER_NOT_FOUND"},
		// Out of scope is decided before the target's role is described
		// (§8 #18): a COUNTRY admin cannot learn that a super admin exists.
		{idKE, tTarget("super_admin", sc(gGLOBAL), ""), "USER_NOT_FOUND"},
	}
	for i, c := range cases {
		if got := code(assertCanManageTarget(c.a, c.t)); got != c.want {
			t.Errorf("case %d: got %s, want %s", i, got, c.want)
		}
	}
}

const (
	kManage  = string(admin.PermAdminUsersPermissionsManage)
	kRecover = string(admin.PermAdminUsersPermissionsRecover)
)

var voPool = keys("merchants:outlets:read", "merchants:outlets:moderate", "merchants:accounts:ban", kManage)

func assign(a Actor, tg Target, requested, current []admin.PermissionKey, pool []admin.PermissionKey, mode Mode) string {
	if pool == nil {
		pool = voPool
	}
	_, _, err := assertCanAssignPermissions(a, tg, setOf(pool), requested, current, mode)
	return code(err)
}

func TestOrdinaryDelegation(t *testing.T) {
	voLead := tActor("merchant_ops", sc(gKE), keys(kManage, "merchants:outlets:read", "merchants:outlets:moderate"), "", voPool)
	d := func(a Actor, tg Target, req, cur []admin.PermissionKey, pool []admin.PermissionKey) string {
		return assign(a, tg, req, cur, pool, ModeDelegation)
	}
	read := keys("merchants:outlets:read")
	cases := []struct {
		got, want string
	}{
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), read, nil, nil), "NO_ERROR"},
		{d(voLead, tTarget("merchant_ops", sc(gKE), ""), read, nil, nil), "NO_ERROR"},
		{d(voLead, tTarget("merchant_ops", sc(gKE), ""), keys(kManage), nil, nil), "NO_ERROR"},
		{d(voLead, tTarget("merchant_ops", sc(gKE), "", admin.PermissionKey(kManage)), nil, keys(kManage), nil), "NO_ERROR"},
		{d(tActor("merchant_ops", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", voPool), tTarget("merchant_ops", sc(gGLOBAL), ""), keys(kManage, "merchants:outlets:read"), nil, nil), "NO_ERROR"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), keys("merchants:accounts:ban"), nil, nil), "PERMISSION_NOT_HELD"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), nil, keys("merchants:accounts:ban"), nil), "PERMISSION_NOT_HELD"},
		{d(voLead, tTarget("merchant_ops", sc(gKE), ""), nil, keys("merchants:accounts:ban"), nil), "PERMISSION_NOT_HELD"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), read, keys("customers:accounts:suspend"), nil), "NO_ERROR"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), keys("merchants:outlets:read", "customers:accounts:suspend"), keys("customers:accounts:suspend"), nil), "PERMISSIONS_OUT_OF_POOL"},
		{d(tActor("merchant_ops", sc(gNBO), keys(kManage, "merchants:outlets:read"), "", voPool), tTarget("merchant_ops", sc(gNBO), ""), read, nil, nil), "GRANTOR_SCOPE_REQUIRED"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), ""), keys(kManage), nil, keys("merchants:outlets:read")), "PERMISSIONS_OUT_OF_POOL"},
		{d(tActor("merchant_ops", sc(gKE), read, "", voPool), tTarget("merchant_ops", sc(gNBO), ""), read, nil, nil), "FORBIDDEN"},
		{d(tActor("identity_admin", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", nil), tTarget("merchant_ops", sc(gKE), ""), read, nil, nil), "ROLE_NOT_MANAGEABLE"},
		{d(voLead, tTarget("merchant_ops", sc(gGLOBAL), ""), read, nil, nil), "USER_NOT_FOUND"},
		{d(voLead, tTarget("merchant_ops", sc(gUG), ""), read, nil, nil), "USER_NOT_FOUND"},
		{d(voLead, tTarget("merchant_ops", sc(gKLA), ""), read, nil, nil), "USER_NOT_FOUND"},
		{d(voLead, tTarget("merchant_ops", sc(gNBO), "actor"), read, nil, nil), "SELF_ACTION_FORBIDDEN"},
		{d(tActor("super_admin", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", append(slices.Clone(voPool), "anything:else:here")), tTarget("merchant_ops", sc(gGLOBAL), ""), read, nil, nil), "NO_ERROR"},
		{d(tActor("super_admin", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", append(slices.Clone(voPool), "anything:else:here")), tTarget("merchant_ops", sc(gGLOBAL), ""), keys("merchants:accounts:ban"), nil, nil), "PERMISSION_NOT_HELD"},
		{d(tActor("super_admin", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", nil), tTarget("merchant_ops", sc(gGLOBAL), ""), read, nil, nil), "ROLE_NOT_MANAGEABLE"},
		{d(tActor("operations_admin", sc(gGLOBAL), keys(kManage, "merchants:outlets:read"), "", voPool), tTarget("merchant_ops", sc(gKE), ""), read, nil, nil), "NO_ERROR"},
		{d(tActor("super_admin", sc(gGLOBAL), keys(kManage), "", nil), tTarget("super_admin", sc(gGLOBAL), ""), nil, nil, keys(kManage)), "SUPER_ADMIN_PROTECTED"},
		{d(tActor("identity_admin", sc(gGLOBAL), keys(kManage), "", nil), tTarget("identity_admin", sc(gNBO), ""), nil, nil, keys(kManage)), "INVALID_SCOPE_FOR_ROLE"},
		{d(voLead, tTarget("", sc(gNBO), ""), nil, nil, nil), "NO_ROLE"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %s, want %s", i, c.got, c.want)
		}
	}
}

func TestRecovery(t *testing.T) {
	idPool := keys("admin_users:profiles:read", kManage, kRecover)
	idKE := tActor("identity_admin", sc(gKE), keys(kRecover), "", idPool)
	idG := tActor("identity_admin", sc(gGLOBAL), keys(kRecover), "", idPool)
	r := func(a Actor, tg Target, req, cur []admin.PermissionKey, pool []admin.PermissionKey) string {
		return assign(a, tg, req, cur, pool, ModeRecovery)
	}
	read := keys("merchants:outlets:read")
	withRecover := append(slices.Clone(voPool), admin.PermissionKey(kRecover))
	cases := []struct{ got, want string }{
		{r(idKE, tTarget("merchant_ops", sc(gKE), ""), voPool, nil, nil), "NO_ERROR"},
		{r(idKE, tTarget("merchant_ops", sc(gNBO), ""), voPool, nil, nil), "NO_ERROR"},
		{r(idG, tTarget("merchant_ops", sc(gUG), ""), voPool, nil, nil), "NO_ERROR"},
		{r(idKE, tTarget("merchant_ops", sc(gKE), "", admin.PermissionKey(kManage)), nil, voPool, nil), "NO_ERROR"},
		{r(idKE, tTarget("merchant_ops", sc(gKE), ""), read, keys("merchants:accounts:ban"), nil), "NO_ERROR"},
		{r(idKE, tTarget("merchant_ops", sc(gKE), ""), keys(kManage), nil, nil), "NO_ERROR"},
		{r(idKE, tTarget("merchant_ops", sc(gKE), ""), keys("customers:accounts:suspend"), nil, nil), "PERMISSIONS_OUT_OF_POOL"},
		{r(idKE, tTarget("merchant_ops", sc(gUG), ""), read, nil, nil), "USER_NOT_FOUND"},
		{r(idKE, tTarget("merchant_ops", sc(gKLA), ""), read, nil, nil), "USER_NOT_FOUND"},
		{r(idKE, tTarget("merchant_ops", sc(gGLOBAL), ""), read, nil, nil), "USER_NOT_FOUND"},
		{r(idKE, tTarget("identity_admin", sc(gKE), "actor"), nil, nil, idPool), "SELF_ACTION_FORBIDDEN"},
		{r(idG, tTarget("super_admin", sc(gGLOBAL), ""), nil, nil, withRecover), "SUPER_ADMIN_PROTECTED"},
		{r(idKE, tTarget("super_admin", sc(gGLOBAL), ""), nil, nil, withRecover), "USER_NOT_FOUND"}, // §8 #18
		{r(idG, tTarget("identity_admin", sc(gKE), ""), keys(kRecover), nil, idPool), "RECOVERY_ROLE_PROTECTED"},
		{r(idG, tTarget("merchant_ops", sc(gKE), ""), nil, nil, withRecover), "RECOVERY_ROLE_PROTECTED"},
		{r(tActor("identity_admin", sc(gKE), keys(kManage), "", idPool), tTarget("merchant_ops", sc(gKE), ""), read, nil, nil), "FORBIDDEN"},
		{assign(idKE, tTarget("merchant_ops", sc(gKE), ""), read, nil, nil, ModeDelegation), "FORBIDDEN"},
		{r(tActor("identity_admin", sc(gNBO), keys(kRecover), "", nil), tTarget("merchant_ops", sc(gNBO), ""), nil, nil, nil), "GRANTOR_SCOPE_REQUIRED"},
		{r(tActor("identity_admin", nil, keys(kRecover), "", nil), tTarget("merchant_ops", sc(gNBO), ""), nil, nil, nil), "GRANTOR_SCOPE_REQUIRED"},
		{r(idG, tTarget("merchant_ops", nil, ""), read, nil, nil), "TARGET_SCOPE_INVALID"},
		{r(idKE, tTarget("", sc(gKE), ""), nil, nil, nil), "NO_ROLE"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %s, want %s", i, c.got, c.want)
		}
	}
}

// What the ERP may offer is exactly what the write accepts, key by key.
func TestAssignmentOptionsAgreeWithTheWrite(t *testing.T) {
	actors := []Actor{
		tActor("merchant_ops", sc(gKE), keys(kManage, "merchants:outlets:read"), "a1", voPool),
		tActor("merchant_ops", sc(gNBO), keys(kManage, "merchants:outlets:read"), "a2", voPool),
		tActor("identity_admin", sc(gKE), keys(kRecover, kManage), "a3", keys("admin_users:profiles:read", kManage, kRecover)),
		tActor("identity_admin", sc(gGLOBAL), keys(kRecover), "a4", keys("admin_users:profiles:read", kManage, kRecover)),
		tActor("super_admin", sc(gGLOBAL), keys(kManage, kRecover, "merchants:outlets:read"), "a5", append(slices.Clone(voPool), admin.PermissionKey(kRecover), "x:y:z")),
	}
	targets := []Target{tTarget("merchant_ops", sc(gKE), ""), tTarget("merchant_ops", sc(gNBO), ""), tTarget("merchant_ops", sc(gUG), ""),
		tTarget("merchant_ops", sc(gGLOBAL), ""), tTarget("super_admin", sc(gGLOBAL), "")}
	pool := setOf(voPool)
	for _, a := range actors {
		for _, tg := range targets {
			for _, mode := range []Mode{ModeDelegation, ModeRecovery} {
				opts := assignmentOptions(a, tg, pool, mode)
				for _, k := range voPool {
					_, _, addErr := assertCanAssignPermissions(a, tg, pool, []admin.PermissionKey{k}, nil, mode)
					_, _, rmErr := assertCanAssignPermissions(a, tg, pool, nil, []admin.PermissionKey{k}, mode)
					offered := opts.Allowed && slices.Contains(opts.Movable, k)
					if (addErr == nil) != offered || (rmErr == nil) != offered {
						t.Errorf("%s → %v %s key %s: offered %v, add %v, remove %v", a.ID, tg.Scope, mode, k, offered, addErr, rmErr)
					}
				}
			}
		}
	}
	o := assignmentOptions(actors[0], tTarget("merchant_ops", sc(gUG), ""), pool, ModeDelegation)
	if o.Allowed || deref(o.Code) != "USER_NOT_FOUND" || len(o.Movable) != 0 {
		t.Errorf("refusal not named: %+v", o)
	}
	o = assignmentOptions(actors[3], tTarget("merchant_ops", sc(gKE), ""), pool, ModeRecovery)
	want := slices.Clone(voPool)
	slices.Sort(want)
	if !o.Allowed || !slices.Equal(o.Movable, want) {
		t.Errorf("recovery options: %+v", o)
	}
}

// ---- setup audience -----------------------------------------------------------

// Pools shaped like the seed's where it matters: identity holds MANAGE and
// RECOVER; merchant_ops and finance hold MANAGE (a designated lead); the
// other departments hold neither; super_admin holds everything.
var testPools = map[string][]admin.PermissionKey{
	"identity_admin":   keys("admin_users:profiles:read", kManage, kRecover),
	"merchant_ops":     keys("merchants:outlets:read", kManage),
	"finance":          keys("finance:payouts:read", kManage),
	"customer_care":    keys("customers:accounts:read"),
	"operations_admin": keys("operations:dashboard:read"),
	"courier_ops":      keys("couriers:accounts:read"),
}

func poolKeys(role string) []admin.PermissionKey {
	if role == "super_admin" {
		var all []admin.PermissionKey
		for _, ks := range testPools {
			all = append(all, ks...)
		}
		return all
	}
	return testPools[role]
}

func aud(role string, scope *ResolvedScope, held []admin.PermissionKey, id string) Actor {
	if held == nil {
		held = poolKeys(role)
	}
	return tActor(role, scope, held, id, poolKeys(role))
}

func laneOf(a Actor, tg Target, staffed bool) *classification {
	return classifySetup(a, tg, setOf(poolKeys(tg.Role)), staffed)
}

func eqLane(got *classification, lane Lane, mode Mode, attention bool) bool {
	return got != nil && got.Lane == lane && got.Mode == mode && got.Attention == attention
}

func without(ks []admin.PermissionKey, k string) []admin.PermissionKey {
	return slices.DeleteFunc(slices.Clone(ks), func(x admin.PermissionKey) bool { return string(x) == k })
}

func TestSetupAudience(t *testing.T) {
	for _, c := range []struct {
		d, tg ResolvedScope
		want  bool
	}{{gGLOBAL, gGLOBAL, true}, {gKE, gGLOBAL, false}, {gKE, gKE, true}, {gKE, gNBO, true}, {gGLOBAL, gKE, false}, {gGLOBAL, gNBO, false}, {gUG, gNBO, false}, {gNBO, gNBO, false}} {
		if got := isDepartmentPlacement(c.d, c.tg); got != c.want {
			t.Errorf("placement(%v, %v) = %v", c.d, c.tg, got)
		}
	}

	lead := aud("merchant_ops", sc(gGLOBAL), nil, "")
	check := func(name string, ok bool) {
		t.Helper()
		if !ok {
			t.Error(name)
		}
	}
	check("global lead, global target", eqLane(laneOf(lead, tTarget("merchant_ops", sc(gGLOBAL), ""), true), LaneDepartment, ModeDelegation, true))
	check("global lead oversees KE", eqLane(laneOf(lead, tTarget("merchant_ops", sc(gKE), ""), true), LaneOversight, ModeDelegation, false))
	check("global lead oversees KLA unstaffed", eqLane(laneOf(lead, tTarget("merchant_ops", sc(gKLA), ""), false), LaneOversight, ModeDelegation, false))

	ke := aud("merchant_ops", sc(gKE), nil, "")
	check("KE lead, KE", laneOf(ke, tTarget("merchant_ops", sc(gKE), ""), true).Lane == LaneDepartment)
	check("KE lead, NBO", laneOf(ke, tTarget("merchant_ops", sc(gNBO), ""), true).Lane == LaneDepartment)
	for _, tg := range []Target{tTarget("merchant_ops", sc(gUG), ""), tTarget("merchant_ops", sc(gKLA), ""), tTarget("merchant_ops", sc(gGLOBAL), ""), tTarget("finance", sc(gKE), "")} {
		check("KE lead sees nothing elsewhere", laneOf(ke, tg, true) == nil)
	}
	check("MARKET never delegates", laneOf(aud("merchant_ops", sc(gNBO), nil, ""), tTarget("merchant_ops", sc(gNBO), ""), true) == nil)
	check("no management key", laneOf(aud("merchant_ops", sc(gKE), without(poolKeys("merchant_ops"), kManage), ""), tTarget("merchant_ops", sc(gKE), ""), true) == nil)
	check("never your own", laneOf(aud("merchant_ops", sc(gKE), nil, "same"), tTarget("merchant_ops", sc(gKE), "same"), true) == nil)
	check("invalid actor scope", laneOf(aud("merchant_ops", nil, nil, ""), tTarget("merchant_ops", sc(gKE), ""), true) == nil)

	idG := aud("identity_admin", sc(gGLOBAL), nil, "")
	for _, tg := range []Target{tTarget("finance", sc(gKE), ""), tTarget("customer_care", sc(gNBO), ""), tTarget("operations_admin", sc(gGLOBAL), ""), tTarget("courier_ops", sc(gKLA), "")} {
		check("global identity recovers, staffed", eqLane(laneOf(idG, tg, true), LaneRecovery, ModeRecovery, false))
		check("global identity recovers, unstaffed", eqLane(laneOf(idG, tg, false), LaneRecovery, ModeRecovery, true))
	}
	idKE := aud("identity_admin", sc(gKE), nil, "")
	check("KE identity recovers KE", laneOf(idKE, tTarget("finance", sc(gKE), ""), true).Lane == LaneRecovery)
	check("KE identity recovers NBO", laneOf(idKE, tTarget("customer_care", sc(gNBO), ""), true).Lane == LaneRecovery)
	for _, tg := range []Target{tTarget("operations_admin", sc(gGLOBAL), ""), tTarget("finance", sc(gUG), ""), tTarget("courier_ops", sc(gKLA), "")} {
		check("KE identity recovers nothing elsewhere", laneOf(idKE, tg, true) == nil)
	}
	check("identity without recover", laneOf(aud("identity_admin", sc(gKE), without(poolKeys("identity_admin"), kRecover), ""), tTarget("finance", sc(gKE), ""), true) == nil)
	check("market identity", laneOf(aud("identity_admin", sc(gNBO), nil, ""), tTarget("customer_care", sc(gNBO), ""), true) == nil)
	check("identity peer is department", eqLane(laneOf(idKE, tTarget("identity_admin", sc(gKE), ""), true), LaneDepartment, ModeDelegation, true))
	check("global identity oversees KE identity", eqLane(laneOf(idG, tTarget("identity_admin", sc(gKE), ""), true), LaneOversight, ModeDelegation, false))

	sa := aud("super_admin", sc(gGLOBAL), nil, "")
	check("super admin recovers finance", eqLane(laneOf(sa, tTarget("finance", sc(gKE), ""), true), LaneRecovery, ModeRecovery, false))
	check("super admin oversees identity", eqLane(laneOf(sa, tTarget("identity_admin", sc(gUG), ""), true), LaneOversight, ModeDelegation, false))
	check("super admin nudged when unstaffed", eqLane(laneOf(sa, tTarget("identity_admin", sc(gUG), ""), false), LaneOversight, ModeDelegation, true))
	check("super admin target is never a task", laneOf(sa, tTarget("super_admin", sc(gGLOBAL), "other"), true) == nil)

	tg := tTarget("finance", sc(gNBO), "t")
	for _, c := range []struct {
		c    candidate
		want bool
	}{
		{candidate{"a", "finance", sc(gKE)}, true}, {candidate{"a", "finance", sc(gGLOBAL)}, false},
		{candidate{"a", "finance", sc(gUG)}, false}, {candidate{"a", "merchant_ops", sc(gKE)}, false},
		{candidate{"a", "finance", nil}, false},
	} {
		if got := departmentStaffed([]candidate{c.c}, tg); got != c.want {
			t.Errorf("staffed(%+v) = %v", c.c, got)
		}
	}
	if departmentStaffed([]candidate{{"t", "finance", sc(gKE)}}, tTarget("finance", sc(gKE), "t")) {
		t.Error("the target staffs its own department")
	}
}

// delegation-policy.test.ts "assertCanProvision".
func TestAssertCanProvision(t *testing.T) {
	create := admin.PermissionKey("admin_users:accounts:create")
	for _, s := range []ResolvedScope{gGLOBAL, gKE} {
		if got, err := assertCanProvision(tActor("identity_admin", sc(s), keys(string(create)), "", nil), create); code(err) != "NO_ERROR" || !sameScope(got, s) {
			t.Errorf("%v: %s", s.Tier, code(err))
		}
	}
	for _, s := range []*ResolvedScope{sc(gNBO), nil} {
		if _, err := assertCanProvision(tActor("identity_admin", s, keys(string(create)), "", nil), create); code(err) != "PROVISIONER_SCOPE_REQUIRED" {
			t.Errorf("MARKET/none: %s", code(err))
		}
	}
	if _, err := assertCanProvision(tActor("identity_admin", sc(gGLOBAL), nil, "", nil), create); code(err) != "FORBIDDEN" {
		t.Errorf("without the key: %s", code(err))
	}
}

// delegation-policy.test.ts "assertProvisioningScope — never broader than the creator".
func TestAssertProvisioningScope(t *testing.T) {
	for _, s := range []ResolvedScope{gGLOBAL, gKE, gUG, gNBO, gKLA} {
		if c := code(assertProvisioningScope(gGLOBAL, s)); c != "NO_ERROR" {
			t.Errorf("GLOBAL → %v: %s", s, c)
		}
	}
	for s, want := range map[*ResolvedScope]string{&gKE: "NO_ERROR", &gNBO: "NO_ERROR", &gGLOBAL: "SCOPE_FORBIDDEN", &gUG: "SCOPE_FORBIDDEN", &gKLA: "SCOPE_FORBIDDEN"} {
		if c := code(assertProvisioningScope(gKE, *s)); c != want {
			t.Errorf("KE → %v: %s, want %s", *s, c, want)
		}
	}
}

func TestSameScope(t *testing.T) {
	if !sameScope(gKE, ResolvedScope{Tier: admin.TierCountry, CountryID: ptr("ke")}) || sameScope(gKE, gUG) || sameScope(gNBO, gMSA) || sameScope(gGLOBAL, gKE) {
		t.Fatal("sameScope compares tier and both ids")
	}
}
