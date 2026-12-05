package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// TestAuditFailureRollsBackTheWrite: every admin-identity write writes its
// audit row in the change's own transaction, so a failed audit insert leaves
// nothing behind. Each write runs twice against a fresh target: first with an
// audit insert that really fails in Postgres (a foreign-key violation: an
// actor id that does not exist), which must fail the write and leave every
// row as it was; then with the real audit, which must succeed and change the
// rows, proving the first run failed at the audit and nowhere earlier.
// Everything runs in one transaction that is rolled back.
//
// Inside that test transaction, a statement that escaped the write's own
// transaction would still be undone with it (same connection), so the
// writes get a guard instead of the bare transaction: any statement other
// than a SELECT sent to Writes.DB itself, outside a transaction the write
// opened, fails the test. In production such a statement would commit on
// its own.
func TestAuditFailureRollsBackTheWrite(t *testing.T) {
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

	country := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ Audit','ZZAU','KES','+99992','zz-audit-country') RETURNING "id"`)
	// The roles' NAMES decide their scope rules, so they are the real ones:
	// the seeded rows if present (their pools replaced, inside this
	// transaction only) or created.
	role := map[string]string{}
	for _, name := range []string{"identity_admin", "merchant_ops", "finance"} {
		role[name] = one(`INSERT INTO "AdminRole" ("name","displayName") VALUES ($1,$1)
			ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`, name)
		run(`DELETE FROM "AdminRolePermission" WHERE "roleId" = $1`, role[name])
	}
	perm := func(key string) string {
		return one(`INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz')
			ON CONFLICT ("key") DO UPDATE SET "isActive" = true RETURNING "id"`, key)
	}
	const poolKey = "zz_audit:things:read"
	actorKeys := []string{poolKey, "admin_users:accounts:create", "admin_users:invitations:send",
		"admin_users:permissions:manage", "admin_users:permissions:recover", "admin_users:roles:assign",
		"admin_users:profiles:update", "admin_users:accounts:suspend", "admin_users:accounts:reinstate",
		"admin_users:accounts:deactivate", "admin_users:accounts:manage_availability"}
	for _, k := range actorKeys {
		run(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role["identity_admin"], perm(k))
	}
	for _, r := range []string{"merchant_ops", "finance"} {
		run(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role[r], perm(poolKey))
	}

	n := 0
	mkAdmin := func(roleName, status, scopeType string, external bool) string {
		n++
		var ext any
		if external {
			ext = "user_zz_audit_" + string(rune('a'+n))
		}
		id := one(`INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive","roleId","externalAuthId")
			VALUES ($1,'ZZ','Audit',$2::"AdminUserStatus",$3,$4,$5) RETURNING "id"`,
			"zz-"+string(rune('a'+n))+"@audit-rollback.test", status, status == "active", role[roleName], ext)
		var c any
		if scopeType == "COUNTRY" {
			c = country
		}
		run(`INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId") VALUES ($1,$2::"AdminScopeType",$3)`, id, scopeType, c)
		return id
	}
	actor := mkAdmin("identity_admin", "active", "GLOBAL", false)
	run(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
		SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = ANY($2)`, actor, actorKeys)

	clerk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"inv_zz","email_address":"x"}`))
	}))
	defer clerk.Close()

	// state is every row a write could touch, as text.
	state := func(t *testing.T) string {
		t.Helper()
		var s string
		err := tx.QueryRow(ctx, `SELECT concat_ws(' # ',
			(SELECT string_agg(u::text, ' | ' ORDER BY u."id") FROM "AdminUser" u WHERE u."email" LIKE '%@audit-rollback.test'),
			(SELECT string_agg(x::text, ' | ' ORDER BY x."id") FROM "AdminUserScope" x JOIN "AdminUser" u ON u."id" = x."adminUserId" WHERE u."email" LIKE '%@audit-rollback.test'),
			(SELECT string_agg(x::text, ' | ' ORDER BY x."id") FROM "AdminUserPermission" x JOIN "AdminUser" u ON u."id" = x."adminUserId" WHERE u."email" LIKE '%@audit-rollback.test'),
			(SELECT string_agg(x::text, ' | ' ORDER BY x::text) FROM "AdminPermissionSetup" x JOIN "AdminUser" u ON u."id" = x."adminUserId" WHERE u."email" LIKE '%@audit-rollback.test'),
			(SELECT count(*) FROM "AuditLog")::text)`).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	countryScope := `[{"scopeType":"COUNTRY","countryId":"` + country + `"}]`
	global := `[{"scopeType":"GLOBAL","countryId":null}]`
	type call struct {
		name, method, target, body string
		handler                    func(*Writes) httpx.HandlerFunc
	}
	newTarget := func(status string, external bool) func() string {
		return func() string { return mkAdmin("merchant_ops", status, "COUNTRY", external) }
	}
	cases := []struct {
		call
		target func() string
	}{
		{call{"W1 create", "POST", "", `{"firstName":"N","lastName":"New","email":"zz-new@audit-rollback.test","roleId":"` + role["finance"] + `","scopes":` + countryScope + `}`,
			func(h *Writes) httpx.HandlerFunc { return h.Create }}, nil},
		{call{"W2 invite", "POST", "", ``, func(h *Writes) httpx.HandlerFunc { return h.Invite }}, newTarget("pending", false)},
		{call{"W3 permissions", "PUT", "", `{"permissionKeys":["` + poolKey + `"]}`,
			func(h *Writes) httpx.HandlerFunc { return h.UpdatePermissions(ModeDelegation) }}, newTarget("active", false)},
		{call{"W4 recovery", "PUT", "", `{"permissionKeys":["` + poolKey + `"]}`,
			func(h *Writes) httpx.HandlerFunc { return h.UpdatePermissions(ModeRecovery) }}, newTarget("active", false)},
		{call{"W5 role", "PATCH", "", `{"roleId":"` + role["finance"] + `"}`, func(h *Writes) httpx.HandlerFunc { return h.UpdateRole }}, newTarget("active", false)},
		{call{"W6 scopes", "PATCH", "", `{"scopes":` + global + `}`, func(h *Writes) httpx.HandlerFunc { return h.UpdateScopes }}, newTarget("active", false)},
		{call{"W7 assignment", "PUT", "", `{"roleId":"` + role["finance"] + `","scopes":` + global + `}`,
			func(h *Writes) httpx.HandlerFunc { return h.UpdateAssignment }}, newTarget("active", false)},
		{call{"W8 profile", "PATCH", "", `{"firstName":"Renamed"}`, func(h *Writes) httpx.HandlerFunc { return h.UpdateProfile }}, newTarget("active", false)},
		{call{"W9 suspend", "POST", "", `{"reason":"r"}`, func(h *Writes) httpx.HandlerFunc { return h.Suspend }}, newTarget("active", true)},
		{call{"W10 reinstate", "POST", "", ``, func(h *Writes) httpx.HandlerFunc { return h.Reinstate }}, newTarget("suspended", true)},
		{call{"W11 reactivate", "POST", "", ``, func(h *Writes) httpx.HandlerFunc { return h.Reactivate }}, newTarget("deactivated", false)},
		{call{"W12 deactivate", "POST", "", `{"reason":"r"}`, func(h *Writes) httpx.HandlerFunc { return h.Deactivate }}, newTarget("active", true)},
		{call{"W13 availability", "PATCH", "", `{"availability":"UNAVAILABLE"}`, func(h *Writes) httpx.HandlerFunc { return h.SetAvailability }}, newTarget("active", false)},
	}

	failing := func(ctx context.Context, db store.DB, _, action, entityID string, changes, metadata any) error {
		return auditInTx(ctx, db, "zz-no-such-admin", action, entityID, changes, metadata)
	}
	send := func(h *Writes, c call, target string) error {
		var body *strings.Reader
		if c.body != "" {
			body = strings.NewReader(c.body)
		} else {
			body = strings.NewReader("")
		}
		r := httptest.NewRequest(c.method, "/", body)
		if c.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.SetPathValue("id", target)
		r = r.WithContext(core.WithActor(ctx, &core.Actor{ID: actor}))
		return c.handler(h)(httptest.NewRecorder(), r)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := ""
			if c.target != nil {
				target = c.target()
			}
			g := &guardDB{TxDB: tx, t: t}
			base := Writes{DB: g, Clerk: &clerkapi.Client{BaseURL: clerk.URL + "/v1", SecretKey: "sk_test_zz"}, InviteURL: "https://erp.example.test/accept"}

			before := state(t)
			h := base
			h.audit = failing
			err := send(&h, c.call, target)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "23503" {
				t.Fatalf("with a failing audit insert: %v, want the audit's foreign-key violation (23503)", err)
			}
			if after := state(t); after != before {
				t.Fatalf("a failed audit insert left changes behind:\nbefore %s\nafter  %s", before, after)
			}

			h = base
			if err := send(&h, c.call, target); err != nil {
				t.Fatalf("with the real audit: %v", err)
			}
			if state(t) == before {
				t.Fatal("the write with the real audit changed nothing: the failing run proved nothing")
			}
		})
	}
}

// guardDB is Writes.DB for TestAuditFailureRollsBackTheWrite: reads may use
// it directly (Express authorises some writes outside their transaction);
// every other statement must go through a transaction from Begin.
type guardDB struct {
	store.TxDB
	t *testing.T
}

func (g *guardDB) check(sql string) {
	g.t.Helper()
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sql)), "SELECT") {
		g.t.Errorf("a statement escaped the write's transaction: %.60s", strings.TrimSpace(sql))
	}
}

func (g *guardDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	g.check(sql)
	return g.TxDB.Exec(ctx, sql, args...)
}

func (g *guardDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	g.check(sql)
	return g.TxDB.Query(ctx, sql, args...)
}

func (g *guardDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	g.check(sql)
	return g.TxDB.QueryRow(ctx, sql, args...)
}
