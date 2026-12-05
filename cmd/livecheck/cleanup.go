package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

// cleanup removes everything a run created, by manifest and by marker:
// pending invitations, the run's rows (AuditLog entries naming them first,
// then grants, then the admins, whose scope and setup cascade), the inbox
// rows, then the Clerk users; it waits for their user.deleted deliveries,
// sweeps again and verifies by count. It never stops at the first failure.
func cleanup(ctx context.Context, db *pgxpool.Pool, clerk *harness.Clerk, m *manifest, logf func(string, ...any)) error {
	var failures []string
	fail := func(format string, a ...any) {
		failures = append(failures, fmt.Sprintf(format, a...))
		logf("  cleanup: "+format, a...)
	}
	like := "%livecheck-" + m.Marker + "-%"
	query := "livecheck-" + m.Marker + "-"

	revoke := func() {
		invs, err := clerk.Invitations(query)
		if err != nil {
			fail("list invitations: %v", err)
			return
		}
		for _, inv := range invs {
			if inv.Status == "pending" {
				if err := clerk.RevokeInvitation(inv.ID); err != nil {
					fail("revoke invitation: %v", err)
				}
			}
		}
	}
	adminIDs := func() []string {
		ids := append([]string{}, m.Admins...)
		rows, err := db.Query(ctx, `SELECT "id" FROM "AdminUser" WHERE "email" LIKE $1`, like)
		if err != nil {
			fail("list admins: %v", err)
			return ids
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		return ids
	}
	exec := func(what, sql string, args ...any) {
		tag, err := db.Exec(ctx, sql, args...)
		if err != nil {
			fail("%s: %v", what, err)
		} else if n := tag.RowsAffected(); n > 0 {
			logf("  cleanup: %d %s", n, what)
		}
	}
	sweep := func(ids []string) {
		exec("AuditLog row(s)", `DELETE FROM "AuditLog" WHERE "adminUserId" = ANY($1) OR "entityId" = ANY($1)
			OR "metadata"::text LIKE $2 OR "changes"::text LIKE $2`, ids, like)
		exec("inbox row(s)", `DELETE FROM "ClerkWebhookEvent" WHERE "clerkUserId" = ANY($1) OR "payload"::text LIKE $2`,
			m.Clerk, like)
	}

	revoke()
	ids := adminIDs()
	sweep(ids)
	exec("grant(s)", `DELETE FROM "AdminUserPermission" WHERE "adminUserId" = ANY($1)`, ids)
	exec("admin(s)", `DELETE FROM "AdminUser" WHERE "id" = ANY($1)`, ids)
	clerkIDs := append([]string{}, m.Clerk...)
	if extra, err := clerk.UsersMatching(query); err != nil {
		fail("list Clerk users: %v", err)
	} else {
		clerkIDs = append(clerkIDs, extra...)
	}
	for _, id := range clerkIDs {
		if err := clerk.DeleteUser(id); err != nil {
			fail("delete Clerk user: %v", err)
		}
	}
	logf("  cleanup: %d Clerk user(s) deleted; waiting for their webhooks to settle", len(clerkIDs))
	time.Sleep(15 * time.Second)
	revoke()
	sweep(ids)

	// Verify by count.
	var rowsLeft, auditLeft, inboxLeft int
	if err := db.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM "AdminUser" WHERE "id" = ANY($1) OR "email" LIKE $2),
			(SELECT count(*) FROM "AuditLog" WHERE "adminUserId" = ANY($1) OR "entityId" = ANY($1) OR "metadata"::text LIKE $2 OR "changes"::text LIKE $2),
			(SELECT count(*) FROM "ClerkWebhookEvent" WHERE "clerkUserId" = ANY($3) OR "payload"::text LIKE $2)`,
		ids, like, m.Clerk).Scan(&rowsLeft, &auditLeft, &inboxLeft); err != nil {
		fail("count: %v", err)
	}
	usersLeft, err := clerk.UsersMatching(query)
	if err != nil {
		fail("count Clerk users: %v", err)
	}
	invs, err := clerk.Invitations(query)
	if err != nil {
		fail("count invitations: %v", err)
	}
	pendingLeft := 0
	for _, inv := range invs {
		if inv.Status == "pending" {
			pendingLeft++
		}
	}
	logf("  verify: %d row(s) (%d admin, %d audit, %d inbox), %d Clerk user(s), %d pending invitation(s)",
		rowsLeft+auditLeft+inboxLeft, rowsLeft, auditLeft, inboxLeft, len(usersLeft), pendingLeft)
	if rowsLeft+auditLeft+inboxLeft+len(usersLeft)+pendingLeft > 0 {
		failures = append(failures, "fixtures remain")
	}
	if len(failures) > 0 {
		return fmt.Errorf("cleanup incomplete (%d problem(s)); rerun: livecheck cleanup -manifest %s", len(failures), m.path)
	}
	m.Cleaned = true
	return m.save()
}
