package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// TestHardeningPRA pins the recon 05 PR A fixes, each a deliberate change
// from the Express behaviour that 8F ported (8F plan §8): every case runs a
// real handler against the database, inside one transaction that is rolled
// back.
func TestHardeningPRA(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	one := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := tx.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	ke := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ Harden A','ZZHA','KES','+99981','zz-harden-a') RETURNING "id"`)
	ug := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ Harden B','ZZHB','UGX','+99982','zz-harden-b') RETURNING "id"`)
	role := map[string]string{}
	for _, name := range []string{"identity_admin", "merchant_ops", "finance", "super_admin"} {
		role[name] = one(`INSERT INTO "AdminRole" ("name","displayName") VALUES ($1,$1)
			ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`, name)
		run(`DELETE FROM "AdminRolePermission" WHERE "roleId" = $1`, role[name])
	}
	perm := func(key string) string {
		return one(`INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz')
			ON CONFLICT ("key") DO UPDATE SET "isActive" = true RETURNING "id"`, key)
	}
	const poolKey = "zz_harden:things:read"
	actorKeys := []string{poolKey, "admin_users:permissions:manage", "admin_users:roles:assign",
		"admin_users:accounts:suspend", "admin_users:accounts:manage_availability",
		"merchants:reviewers:manage_availability"}
	for _, k := range actorKeys {
		run(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role["identity_admin"], perm(k))
	}
	for _, r := range []string{"merchant_ops", "finance", "super_admin"} {
		run(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role[r], perm(poolKey))
	}

	n := 0
	mk := func(roleName, status, scopeType, country string, external bool) string {
		n++
		var ext, roleID, c any
		if external {
			ext = "user_zz_harden_" + string(rune('a'+n))
		}
		if roleName != "" {
			roleID = role[roleName]
		}
		id := one(`INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive","roleId","externalAuthId")
			VALUES ($1,'ZZ','Harden',$2::"AdminUserStatus",$3,$4,$5) RETURNING "id"`,
			"zz-"+string(rune('a'+n))+"@harden-a.test", status, status == "active", roleID, ext)
		if scopeType == "COUNTRY" {
			c = country
		}
		run(`INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId") VALUES ($1,$2::"AdminScopeType",$3)`, id, scopeType, c)
		return id
	}
	grantAll := func(id string) {
		run(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
			SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = ANY($2)`, id, actorKeys)
	}
	global := mk("identity_admin", "active", "GLOBAL", "", false)
	grantAll(global)
	kenyan := mk("identity_admin", "active", "COUNTRY", ke, false)
	grantAll(kenyan)

	h := &Writes{DB: tx, Clerk: &clerkapi.Client{BaseURL: "http://127.0.0.1:1/v1", SecretKey: "sk_test_zz"}}
	type req struct {
		actor   string
		scope   admin.Scope
		pathKey string
		target  string
		body    string // "-" = no body at all
	}
	send := func(fn httpx.HandlerFunc, q req) (string, int) {
		t.Helper()
		var r *http.Request
		if q.body == "-" {
			r = httptest.NewRequest(http.MethodPost, "/", nil)
		} else {
			r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(q.body))
			r.Header.Set("Content-Type", "application/json")
		}
		key := q.pathKey
		if key == "" {
			key = "id"
		}
		r.SetPathValue(key, q.target)
		r = r.WithContext(core.WithActor(ctx, &core.Actor{ID: q.actor, Authority: &admin.Authority{Scope: q.scope}}))
		err := fn(httptest.NewRecorder(), r)
		if err == nil {
			return "", http.StatusOK
		}
		var he *httpx.Error
		if !errors.As(err, &he) {
			t.Fatalf("not an API error: %v", err)
		}
		return he.Code, he.Status
	}
	expect := func(name string, fn httpx.HandlerFunc, q req, wantCode string, wantStatus int) {
		t.Helper()
		if code, status := send(fn, q); code != wantCode || status != wantStatus {
			t.Errorf("%s: %d %s, want %d %s", name, status, code, wantStatus, wantCode)
		}
	}

	// #18: out of scope is 404, identical to missing, and decided before the
	// target is described (a super admin's protection).
	superAdmin := mk("super_admin", "active", "GLOBAL", "", true)
	ugandan := mk("merchant_ops", "active", "COUNTRY", ug, true)
	expect("#18 suspend out of scope", h.Suspend, req{actor: kenyan, target: ugandan, body: `{"reason":"r"}`}, "USER_NOT_FOUND", 404)
	expect("#18 suspend a super admin out of scope", h.Suspend, req{actor: kenyan, target: superAdmin, body: `{"reason":"r"}`}, "USER_NOT_FOUND", 404)
	expect("#18 missing target", h.Suspend, req{actor: kenyan, target: "zz-no-such-admin", body: `{"reason":"r"}`}, "USER_NOT_FOUND", 404)
	expect("#18 a super admin in scope stays protected", h.Suspend, req{actor: global, target: superAdmin, body: `{"reason":"r"}`}, "SUPER_ADMIN_PROTECTED", 403)
	expect("#18 grants out of scope", h.UpdatePermissions(ModeDelegation),
		req{actor: kenyan, target: ugandan, body: `{"permissionKeys":["` + poolKey + `"]}`}, "USER_NOT_FOUND", 404)

	// #2: reviewer availability answers an out-of-scope admin exactly as a
	// missing one, and refuses a target W13 would refuse.
	ke2 := admin.CountryScope(ke)
	avail := `{"availability":"UNAVAILABLE"}`
	expect("#2 reviewer out of scope", h.ReviewerAvailability, req{actor: kenyan, scope: ke2, pathKey: "adminUserId", target: ugandan, body: avail}, "NOT_FOUND", 404)
	expect("#2 reviewer missing", h.ReviewerAvailability, req{actor: global, scope: admin.GlobalScope, pathKey: "adminUserId", target: "zz-no-such-admin", body: avail}, "NOT_FOUND", 404)
	deactivatedKE := mk("merchant_ops", "deactivated", "COUNTRY", ke, false)
	expect("#2 reviewer deactivated", h.ReviewerAvailability, req{actor: kenyan, scope: ke2, pathKey: "adminUserId", target: deactivatedKE, body: avail}, "INVALID_STATUS", 400)
	activeKE := mk("merchant_ops", "active", "COUNTRY", ke, true)
	expect("#2 reviewer in scope", h.ReviewerAvailability, req{actor: kenyan, scope: ke2, pathKey: "adminUserId", target: activeKE, body: avail}, "", 200)

	// #30: a window may not end before it starts, on every availability route.
	inverted := `{"availability":"UNAVAILABLE","unavailableFrom":"2030-01-10T00:00:00.000Z","unavailableUntil":"2030-01-09T00:00:00.000Z"}`
	expect("#30 W13", h.SetAvailability, req{actor: global, target: activeKE, body: inverted}, "INVALID_DATE_RANGE", 400)
	expect("#30 A1", h.OwnAvailability, req{actor: global, scope: admin.GlobalScope, body: inverted}, "INVALID_DATE_RANGE", 400)
	expect("#30 A2", h.ReviewerAvailability, req{actor: global, scope: admin.GlobalScope, pathKey: "adminUserId", target: activeKE, body: inverted}, "INVALID_DATE_RANGE", 400)
	ordered := `{"availability":"UNAVAILABLE","unavailableFrom":"2030-01-09T00:00:00.000Z","unavailableUntil":"2030-01-10T00:00:00.000Z"}`
	expect("#30 a valid window", h.SetAvailability, req{actor: global, target: activeKE, body: ordered}, "", 200)

	// #7: a suspended account's grants are frozen.
	suspendedKE := mk("merchant_ops", "suspended", "COUNTRY", ke, true)
	expect("#7 grants on a suspended target", h.UpdatePermissions(ModeDelegation),
		req{actor: global, target: suspendedKE, body: `{"permissionKeys":["` + poolKey + `"]}`}, "INVALID_STATUS", 400)

	// #8: a deactivated account's role cannot change.
	expect("#8 role of a deactivated target", h.UpdateRole,
		req{actor: global, target: deactivatedKE, body: `{"roleId":"` + role["finance"] + `"}`}, "INVALID_STATUS", 400)

	// #9: a role-less account gets its scope only with a role (assignment).
	roleless := mk("", "pending", "COUNTRY", ke, false)
	expect("#9 scope of a role-less target", h.UpdateScopes,
		req{actor: global, target: roleless, body: `{"scopes":[{"scopeType":"GLOBAL","countryId":null}]}`}, "NO_ROLE", 400)

	// #3: an absent, malformed or scalar body is a client error, never a 500.
	expect("#3 no body", h.Suspend, req{actor: global, target: activeKE, body: "-"}, "MISSING_BODY", 400)
	expect("#3 malformed body", h.Suspend, req{actor: global, target: activeKE, body: `{"reason":`}, "INVALID_JSON", 400)
	expect("#3 scalar body", h.Suspend, req{actor: global, target: activeKE, body: `"r"`}, "INVALID_JSON", 400)
	expect("#3 no body on availability", h.SetAvailability, req{actor: global, target: activeKE, body: "-"}, "MISSING_BODY", 400)
}

// TestDetailNeverServesTheClerkID: §8 #12. The row keeps the Clerk id for
// the server's own use; its JSON (detail, availability answers) omits it.
func TestDetailNeverServesTheClerkID(t *testing.T) {
	id := "user_zz_secret"
	b, err := json.Marshal(detail{userRow: &userRow{ID: "a", ExternalAuthID: &id}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "externalAuthId") || strings.Contains(string(b), id) {
		t.Fatalf("the detail serves the Clerk id: %s", b)
	}
}
