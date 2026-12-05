package identity

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Database test against a migrated database: skips without DATABASE_URL;
// every row is written inside one transaction that is always rolled back.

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

// TestSetupLifecycle walks admin.permissionSetup.lifecycle.ts: every
// transition is conditional on the state it moves from.
func TestSetupLifecycle(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var admin, actor, perm string
	for _, p := range []struct {
		dst   *string
		email string
	}{{&admin, "setup-target@lifecycle.test"}, {&actor, "setup-actor@lifecycle.test"}} {
		if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ($1, 'S', 'L') RETURNING "id"`, p.email).Scan(p.dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminPermission" ("key", "module") VALUES ('lifecycle_test:x:y', 'lifecycle_test') RETURNING "id"`).Scan(&perm); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		var s string
		err := tx.QueryRow(ctx, `SELECT "status"::text || CASE WHEN "resolvedById" IS NULL THEN '' ELSE '+by' END
			FROM "AdminPermissionSetup" WHERE "adminUserId" = $1`, admin).Scan(&s)
		if isNoRows(err) {
			return "none"
		}
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	step := func(name string, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := state(); got != want {
			t.Fatalf("after %s: %s, want %s", name, got, want)
		}
	}
	step("reopen of nothing", reopenSetup(ctx, tx, admin), "none")
	step("open", openSetup(ctx, tx, admin), "PENDING")
	step("open again (resend)", openSetup(ctx, tx, admin), "PENDING")
	step("reopen of PENDING", reopenSetup(ctx, tx, admin), "PENDING")
	step("complete", completeSetup(ctx, tx, admin, actor), "COMPLETED+by")
	step("cancel of COMPLETED", cancelSetup(ctx, tx, admin, actor), "COMPLETED+by")
	step("reopen", reopenSetup(ctx, tx, admin), "PENDING")
	step("cancel", cancelSetup(ctx, tx, admin, actor), "CANCELLED+by")
	step("complete of CANCELLED", completeSetup(ctx, tx, admin, actor), "CANCELLED+by")
	step("open reopens CANCELLED", openSetup(ctx, tx, admin), "PENDING")
	step("reset", resetSetup(ctx, tx, admin), "none")
	if _, err := tx.Exec(ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById") VALUES ($1, $2, $3)`, admin, perm, actor); err != nil {
		t.Fatal(err)
	}
	step("open with a grant held", openSetup(ctx, tx, admin), "none")
}
