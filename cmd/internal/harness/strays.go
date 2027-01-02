package harness

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestAddress matches every address a harness creates:
// <harness>-<marker>-<case>+clerk_test@example.com (sessiondiff, dualrun, livecheck).
const TestAddress = `^(dualrun|sessiondiff|livecheck)-[a-z0-9]+-[a-z0-9-]+\+clerk_test@example\.com$`

// StrayAge is how old a stray must be before a sweep removes it, so that a
// sweep never touches the live fixtures of a harness run still in progress
// (a run takes a few minutes).
const StrayAge = 15 * time.Minute

// strayQueries are a harness's late-webhook side effects. When the webhook
// tunnel (ngrok → gateway) is down during a run, Clerk (Svix) keeps retrying
// its deliveries for hours; when they finally arrive the run's rows are gone:
//   - admin user.created (Express): no row → security.unauthorized_admin_signup
//     (a SecurityEvent audit row; the Clerk user is deleted again);
//   - merchant/customer user.created (Go): the principal is provisioned anew
//     for a deleted Clerk user, and the delivery is kept in the inbox.
//
// Each statement touches only rows naming a TestAddress. A customer's delivery is
// kept without what it said, so it is found by the Clerk user of an account that has
// such an address, before that account goes. One whose account is gone, or closed and
// so erased, holds a Clerk id and nothing else, and stays.
var strayQueries = []struct{ what, sql string }{
	{"SecurityEvent audit", `DELETE FROM "AuditLog" WHERE "entityType" = 'SecurityEvent'
		AND "metadata"->>'email' ~ $1 AND "createdAt" < $2`},
	{"webhook inbox", `DELETE FROM "ClerkWebhookEvent" WHERE "payload"::text ~ $3 AND "createdAt" < $2`},
	{"customer webhook inbox", `DELETE FROM "ClerkWebhookEvent" e USING "ConsumerAccount" a WHERE e."realm" = 'customer'
		AND e."clerkUserId" = a."externalAuthId" AND a."email" ~ $1 AND a."createdAt" < $2 AND e."createdAt" < $2`},
	{"MerchantUser", `DELETE FROM "MerchantUser" m WHERE m."email" ~ $1 AND m."createdAt" < $2
		AND NOT EXISTS (SELECT 1 FROM "MerchantApplication" a WHERE a."userId" = m."id")
		AND NOT EXISTS (SELECT 1 FROM "MerchantAccount" a WHERE a."userId" = m."id")`},
	{"ConsumerAccount", `DELETE FROM "ConsumerAccount" WHERE "email" ~ $1 AND "createdAt" < $2`},
}

// DB is what a sweep needs: a pool, or a transaction in tests.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SweepStrays deletes the late-webhook side effects of earlier harness runs
// (older than StrayAge) and reports what it removed, e.g. "2 SecurityEvent
// audit, 1 MerchantUser"; "" when there was nothing.
func SweepStrays(ctx context.Context, db DB) (string, error) {
	before := time.Now().UTC().Add(-StrayAge)
	// The inbox payload is JSON text: the address appears inside quotes.
	inPayload := `"` + strings.TrimSuffix(strings.TrimPrefix(TestAddress, "^"), "$") + `"`
	var found []string
	for _, q := range strayQueries {
		args := []any{TestAddress, before}
		if strings.Contains(q.sql, "$3") {
			args = append(args, inPayload)
		}
		sql := q.sql
		if !strings.Contains(sql, "$1") { // keep the parameter list dense for Postgres
			sql = strings.ReplaceAll(strings.ReplaceAll(sql, "$2", "$1"), "$3", "$2")
			args = args[1:]
		}
		tag, err := db.Exec(ctx, sql, args...)
		if err != nil {
			return "", fmt.Errorf("sweep %s: %w", q.what, err)
		}
		if n := tag.RowsAffected(); n > 0 {
			found = append(found, fmt.Sprintf("%d %s", n, q.what))
		}
	}
	return strings.Join(found, ", "), nil
}

// StraysFor counts the SecurityEvent audit rows naming one run's addresses
// (a run's own cleanup must leave none).
func StraysFor(ctx context.Context, db DB, marker string) (int, error) {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM "AuditLog"
		WHERE "entityType" = 'SecurityEvent' AND "metadata"->>'email' LIKE $1`, "%-"+marker+"-%").Scan(&n)
	return n, err
}
