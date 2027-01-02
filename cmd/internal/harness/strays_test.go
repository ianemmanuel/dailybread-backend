package harness

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// TestSweepStrays: a sweep removes exactly the late-webhook side effects
// naming a harness test address, only when older than StrayAge, and never a
// real user's row. Runs inside a transaction that is always rolled back.
func TestSweepStrays(t *testing.T) {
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
	// Real late deliveries (Clerk retries for hours) may already have left
	// strays in the dev database: sweep them inside this rolled-back
	// transaction first, so the counts below are this test's own.
	if _, err := SweepStrays(ctx, tx); err != nil {
		t.Fatal(err)
	}

	old := time.Now().UTC().Add(-2 * StrayAge)
	fresh := time.Now().UTC()
	stray := "dualrun-drsweep1-super+clerk_test@example.com"
	strayS := "sessiondiff-drsweep1-merchant-x+clerk_test@example.com"
	strayFresh := "dualrun-drsweep1-fresh+clerk_test@example.com"
	real := "someone+clerk_test@example.com" // a test address, but not a harness's
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct {
		email string
		at    time.Time
	}{{stray, old}, {strayS, old}, {real, old}, {strayFresh, fresh}} {
		exec(`INSERT INTO "AuditLog" ("action", "entityType", "metadata", "createdAt") VALUES ('security.unauthorized_admin_signup', 'SecurityEvent', jsonb_build_object('email', $1::text), $2)`, r.email, r.at)
		exec(`INSERT INTO "ClerkWebhookEvent" ("svixId", "realm", "type", "payload", "createdAt") VALUES (gen_random_uuid()::text, 'merchant', 'user.created', jsonb_build_object('data', jsonb_build_object('email_addresses', jsonb_build_array(jsonb_build_object('email_address', $1::text)))), $2)`, r.email, r.at)
		exec(`INSERT INTO "MerchantUser" ("externalAuthId", "email", "createdAt") VALUES (gen_random_uuid()::text, $1, $2)`, r.email+".m", r.at)
		exec(`INSERT INTO "ConsumerAccount" ("externalAuthId", "email", "createdAt") VALUES (gen_random_uuid()::text, $1, $2)`, r.email, r.at)
	}
	// MerchantUser addresses above end in ".m" (not a TestAddress); add matching ones.
	exec(`INSERT INTO "MerchantUser" ("externalAuthId", "email", "createdAt") VALUES (gen_random_uuid()::text, $1, $2)`, strayS, old)
	// A customer's delivery is kept without what it said: found by the account.
	for _, email := range []string{strayS, real} {
		exec(`INSERT INTO "ClerkWebhookEvent" ("svixId", "realm", "type", "clerkUserId", "payload", "createdAt")
			SELECT gen_random_uuid()::text, 'customer', 'user.created', "externalAuthId", '{}', $2 FROM "ConsumerAccount" WHERE "email" = $1`, email, old)
	}
	// A harness-address AdminUser activation audit (not a SecurityEvent) is never swept.
	exec(`INSERT INTO "AuditLog" ("action", "entityType", "metadata", "createdAt") VALUES ('admin_user.activated', 'AdminUser', jsonb_build_object('email', $1::text), $2)`, stray, old)

	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	got, err := SweepStrays(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	if want := "2 SecurityEvent audit, 2 webhook inbox, 1 customer webhook inbox, 1 MerchantUser, 2 ConsumerAccount"; got != want {
		t.Fatalf("swept %q, want %q", got, want)
	}
	for _, c := range []struct {
		name string
		sql  string
		want int
	}{
		{"real user's audit kept", `SELECT count(*) FROM "AuditLog" WHERE "metadata"->>'email' = 'someone+clerk_test@example.com'`, 1},
		{"fresh stray kept (a run in progress)", `SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'SecurityEvent' AND "metadata"->>'email' = '` + strayFresh + `'`, 1},
		{"non-SecurityEvent audit kept", `SELECT count(*) FROM "AuditLog" WHERE "action" = 'admin_user.activated' AND "metadata"->>'email' = '` + stray + `'`, 1},
		{"real consumer kept", `SELECT count(*) FROM "ConsumerAccount" WHERE "email" = 'someone+clerk_test@example.com'`, 1},
		{"non-matching merchants kept", `SELECT count(*) FROM "MerchantUser" WHERE "email" LIKE '%.m'`, 4},
		{"real inbox kept", `SELECT count(*) FROM "ClerkWebhookEvent" WHERE "payload"::text LIKE '%someone+clerk_test%'`, 1},
		{"real customer's inbox kept", `SELECT count(*) FROM "ClerkWebhookEvent" e JOIN "ConsumerAccount" a ON a."externalAuthId" = e."clerkUserId" WHERE a."email" = 'someone+clerk_test@example.com'`, 1},
	} {
		if n := count(c.sql); n != c.want {
			t.Errorf("%s: %d, want %d", c.name, n, c.want)
		}
	}
}
