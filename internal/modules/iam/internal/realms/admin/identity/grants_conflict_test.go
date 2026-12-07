package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// TestStaleGrantsConflict pins admin.user.service.ts's assertGrantsUnchanged,
// which the 8F-2 live check exercises (staleGrantCases): a stale save is
// PERMISSIONS_CHANGED, except an empty baseline on a COMPLETED setup, which
// means another delegate finished it first (PERMISSION_SETUP_COMPLETED). The
// live check's first rehearsal expected PERMISSIONS_CHANGED for both.
func TestStaleGrantsConflict(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ('stale@grants.test','S','G') RETURNING "id"`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	current := []string{"a:b:c", "a:b:d"}
	code := func(expected []string) string {
		err := assertGrantsUnchanged(ctx, tx, id, expected, current)
		var he *httpx.Error
		if errors.As(err, &he) {
			return he.Code
		}
		if err != nil {
			t.Fatal(err)
		}
		return ""
	}
	for _, setup := range []string{"", "PENDING", "COMPLETED"} {
		if setup != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO "AdminPermissionSetup" ("adminUserId","status") VALUES ($1,$2::"AdminPermissionSetupStatus")
				ON CONFLICT ("adminUserId") DO UPDATE SET "status" = EXCLUDED."status"`, id, setup); err != nil {
				t.Fatal(err)
			}
		}
		emptyWant := "PERMISSIONS_CHANGED"
		if setup == "COMPLETED" {
			emptyWant = "PERMISSION_SETUP_COMPLETED"
		}
		for _, c := range []struct {
			expected []string
			want     string
		}{
			{[]string{"a:b:d", "a:b:c"}, ""}, // same set, any order
			{[]string{"a:b:d"}, "PERMISSIONS_CHANGED"},
			{[]string{}, emptyWant},
		} {
			if got := code(c.expected); got != c.want {
				t.Errorf("setup %q, expected %v: %q, want %q", setup, c.expected, got, c.want)
			}
		}
	}
}
