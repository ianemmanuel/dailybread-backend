package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// TestCatalogIsWellFormed: unique keys and role names, every pool key in the
// catalog, every role with a pool.
func TestCatalogIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Permissions {
		if seen[p.Key] || p.Key == "" || p.Module == "" {
			t.Errorf("permission %+v: duplicate or incomplete", p)
		}
		seen[p.Key] = true
	}
	pools := Pools()
	names := map[string]bool{}
	for _, r := range Roles {
		if names[r.Name] {
			t.Errorf("role %s twice", r.Name)
		}
		names[r.Name] = true
		if _, ok := pools[r.Name]; !ok {
			t.Errorf("role %s has no pool", r.Name)
		}
	}
	for role, keys := range pools {
		if !names[role] {
			t.Errorf("pool for unknown role %s", role)
		}
		for _, k := range keys {
			if !seen[k] {
				t.Errorf("pool %s holds %s, not in the catalog", role, k)
			}
		}
	}
	if len(pools[SuperAdmin]) != len(Permissions) {
		t.Errorf("super_admin pool has %d keys, want all %d", len(pools[SuperAdmin]), len(Permissions))
	}
}

// TestCatalogEqualsTheTSSeed keeps the Go catalog identical to the DailyBread
// TS seed data until the 8F-2 cutover deletes it (8F plan §4): it loads the
// three data files with the Express backend's tsx and compares everything,
// order included. Skipped (with the reason) where ../DailyBread is absent.
func TestCatalogEqualsTheTSSeed(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "..", "..", "..", "DailyBread"))
	if err != nil {
		t.Fatal(err)
	}
	tsx := filepath.Join(root, "apps", "backend", "node_modules", "tsx", "dist", "cli.mjs")
	data := filepath.Join(root, "packages", "database", "src", "seed", "admin", "data")
	if _, err := os.Stat(tsx); err != nil {
		t.Skipf("no DailyBread checkout with tsx at %s: the TS seed cannot be compared here", tsx)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "dump.mts")
	imp := func(f string) string { return "file:///" + filepath.ToSlash(filepath.Join(data, f)) }
	src := `import { PERMISSIONS } from "` + imp("permissions.data.ts") + `"
import { ROLES } from "` + imp("roles.data.ts") + `"
import { ROLE_POOLS } from "` + imp("role-permissions.data.ts") + `"
process.stdout.write(JSON.stringify({ permissions: PERMISSIONS, roles: ROLES, pools: ROLE_POOLS }))
`
	if err := os.WriteFile(script, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", tsx, script)
	cmd.Dir = filepath.Join(root, "packages", "database")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("dumping the TS seed: %v", err)
	}
	var ts struct {
		Permissions []struct{ Key, Module, Description string }
		Roles       []struct{ Name, DisplayName, Description string }
		Pools       map[string][]string
	}
	if err := json.Unmarshal(out, &ts); err != nil {
		t.Fatal(err)
	}
	if len(ts.Permissions) != len(Permissions) {
		t.Fatalf("TS has %d permissions, Go %d", len(ts.Permissions), len(Permissions))
	}
	for i, p := range ts.Permissions {
		if g := Permissions[i]; g != (Permission{Key: p.Key, Module: p.Module, Description: p.Description}) {
			t.Errorf("permission %d: TS %+v, Go %+v", i, p, g)
		}
	}
	if len(ts.Roles) != len(Roles) {
		t.Fatalf("TS has %d roles, Go %d", len(ts.Roles), len(Roles))
	}
	for i, r := range ts.Roles {
		if g := Roles[i]; g != (Role{Name: r.Name, DisplayName: r.DisplayName, Description: r.Description}) {
			t.Errorf("role %d: TS %+v, Go %+v", i, r, g)
		}
	}
	gp := Pools()
	if len(ts.Pools) != len(gp) {
		t.Errorf("TS has %d pools, Go %d", len(ts.Pools), len(gp))
	}
	for role, keys := range ts.Pools {
		if !slices.Equal(keys, gp[role]) {
			t.Errorf("pool %s differs: TS %d keys, Go %d", role, len(keys), len(gp[role]))
		}
	}
}

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

// TestSync runs the sync inside a rolled-back transaction (its own
// transaction becomes a savepoint): an apply brings any database to the
// catalog, a second run finds nothing to do, and each kind of drift is
// repaired as §4 says: a stray key deactivated (never deleted, its grant
// kept), a changed description restored, an inactive key reactivated, a
// missing pool row inserted, a stray one deleted, a role not in code only
// reported, a super admin's missing grant added, the system user ensured.
// Removals are refused without ConfirmRemovals, and a dry run writes nothing.
func TestSync(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	if _, err := Sync(ctx, tx, Options{Apply: true, ConfirmRemovals: true}); err != nil {
		t.Fatal(err)
	}
	if rep, err := Sync(ctx, tx, Options{}); err != nil || rep.Changes() != 0 {
		t.Fatalf("a second run: %v\n%s", err, rep)
	}

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var super string
	exec(`INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive","roleId","updatedAt")
		SELECT 'sync-super@catalog.test','S','A','active',true,"id",CURRENT_TIMESTAMP FROM "AdminRole" WHERE "name" = 'super_admin'`)
	if err := tx.QueryRow(ctx, `SELECT "id" FROM "AdminUser" WHERE "email" = 'sync-super@catalog.test'`).Scan(&super); err != nil {
		t.Fatal(err)
	}
	// The super admin holds every pool key but two.
	exec(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
		SELECT $1, rp."permissionId", $1 FROM "AdminRolePermission" rp JOIN "AdminRole" r ON r."id" = rp."roleId"
		WHERE r."name" = 'super_admin' ORDER BY rp."permissionId" OFFSET 2`, super)
	stray, changed, inactive := "zz_sync:stray:key", Permissions[0].Key, Permissions[1].Key
	exec(`INSERT INTO "AdminPermission" ("key","module","description") VALUES ($1,'zz','stray')`, stray)
	exec(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById") SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = $2`, super, stray)
	exec(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") SELECT r."id", p."id" FROM "AdminRole" r, "AdminPermission" p WHERE r."name" = 'finance' AND p."key" = $1`, stray)
	exec(`UPDATE "AdminPermission" SET "description" = 'drifted' WHERE "key" = $1`, changed)
	exec(`UPDATE "AdminPermission" SET "isActive" = false WHERE "key" = $1`, inactive)
	missingRole, missingKey := "customer_care", Pools()["customer_care"][0]
	exec(`DELETE FROM "AdminRolePermission" rp USING "AdminRole" r, "AdminPermission" p
		WHERE rp."roleId" = r."id" AND rp."permissionId" = p."id" AND r."name" = $1 AND p."key" = $2`, missingRole, missingKey)
	exec(`INSERT INTO "AdminRole" ("name","displayName") VALUES ('zz_sync_role','Stray')`)
	exec(`UPDATE "AdminRole" SET "displayName" = 'Drifted' WHERE "name" = 'finance'`)
	var systemPresent bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "AdminUser" WHERE "id" = $1)`, SystemUser.ID).Scan(&systemPresent)

	// A dry run reports and writes nothing.
	dry, err := Sync(ctx, tx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var desc string
	_ = tx.QueryRow(ctx, `SELECT "description" FROM "AdminPermission" WHERE "key" = $1`, changed).Scan(&desc)
	if desc != "drifted" {
		t.Fatal("a dry run wrote")
	}
	// An apply that removes is refused without the confirmation, and rolls back.
	if _, err := Sync(ctx, tx, Options{Apply: true}); !errors.Is(err, ErrRemovalsNeedConfirm) {
		t.Fatalf("unconfirmed removals: %v", err)
	}
	_ = tx.QueryRow(ctx, `SELECT "description" FROM "AdminPermission" WHERE "key" = $1`, changed).Scan(&desc)
	if desc != "drifted" {
		t.Fatal("a refused apply wrote")
	}
	rep, err := Sync(ctx, tx, Options{Apply: true, ConfirmRemovals: true})
	if err != nil || !rep.Applied {
		t.Fatal(err)
	}
	if rep.String() != dry.String() {
		t.Errorf("the dry run reported\n%s\nthe apply\n%s", dry, rep)
	}
	want := Report{
		PermissionsUpdated:     []string{changed, inactive},
		PermissionsDeactivated: []string{stray},
		RolesUpdated:           []string{"finance"},
		RolesNotInCode:         []string{"zz_sync_role"},
		PoolInserted:           []string{missingRole + " " + missingKey},
		PoolDeleted:            []string{"finance " + stray},
		SuperAdminGrants:       2,
		SystemUserInserted:     !systemPresent,
		Applied:                true,
	}
	slices.Sort(want.PermissionsUpdated)
	slices.Sort(rep.PermissionsUpdated)
	if got, w := rep.String(), want.String(); got != w {
		t.Errorf("report\n%s\nwant\n%s", got, w)
	}
	var strayActive bool
	var strayGrants int
	_ = tx.QueryRow(ctx, `SELECT "isActive" FROM "AdminPermission" WHERE "key" = $1`, stray).Scan(&strayActive)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM "AdminUserPermission" g JOIN "AdminPermission" p ON p."id" = g."permissionId" WHERE p."key" = $1`, stray).Scan(&strayGrants)
	if strayActive || strayGrants != 1 {
		t.Errorf("stray key: active %v, grants %d; want deactivated with its grant kept", strayActive, strayGrants)
	}
	var display string
	_ = tx.QueryRow(ctx, `SELECT "displayName" FROM "AdminRole" WHERE "name" = 'zz_sync_role'`).Scan(&display)
	if display != "Stray" {
		t.Error("a role not in code was changed")
	}
	var sys struct{ email, status string }
	if err := tx.QueryRow(ctx, `SELECT "email", "status"::text FROM "AdminUser" WHERE "id" = $1`, SystemUser.ID).Scan(&sys.email, &sys.status); err != nil || sys.status != "deactivated" {
		t.Errorf("system user: %+v %v", sys, err)
	}
	if rep, err := Sync(ctx, tx, Options{}); err != nil || rep.Changes() != 0 {
		t.Fatalf("after the repair: %v\n%s", err, rep)
	}
	if !strings.Contains(rep.String(), "DEACTIVATED") {
		t.Error("the report does not name deactivations")
	}
}
