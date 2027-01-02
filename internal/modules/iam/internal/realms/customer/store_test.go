package customer

// Database test against the dev database; skipped when DATABASE_URL is unset.
// Its fixture is written in one transaction that is always rolled back.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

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

func TestPostgresDirectory(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `INSERT INTO "ConsumerAccount" ("externalAuthId","email","status","suspensionReason")
		VALUES ('user_zz_iam_c','zz-iam-c@example.test','SUSPENDED','Chargebacks')`); err != nil {
		t.Fatal(err)
	}
	dir := NewDirectory(tx)
	c, err := dir.Customer(ctx, "user_zz_iam_c")
	if err != nil || c == nil || c.Status != "SUSPENDED" || c.Deleted {
		t.Fatalf("customer %+v %v", c, err)
	}
	if c, err := dir.Customer(ctx, "nobody"); c != nil || err != nil {
		t.Fatalf("unknown customer: %v %v", c, err)
	}
}

// Without Customer Management's answer no account is written: a suspended customer
// must not come back for want of one.
func TestPrincipalsNeedAnAdmission(t *testing.T) {
	if _, err := (Principals{}).Insert(context.Background(), nil, &clerkapi.User{ID: "u"}); !errors.Is(err, errNoAdmission) {
		t.Fatalf("insert: %v", err)
	}
	if _, err := (Principals{}).close(context.Background(), nil, "a", CauseClerk, nil); !errors.Is(err, errNoClosure) {
		t.Fatalf("close: %v", err)
	}
	if _, err := (Principals{}).UpdateFromClerk(context.Background(), nil, &clerkapi.User{ID: "u"}); !errors.Is(err, errNoAdmission) {
		t.Fatalf("update: %v", err)
	}
}
