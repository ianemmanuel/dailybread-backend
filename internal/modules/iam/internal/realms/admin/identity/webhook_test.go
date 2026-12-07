package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
)

// TestAdminWebhook walks admin.clerk.webhook.service.ts's branches through
// the Go processor, in a rolled-back transaction: each refusal writes its
// security audit and deletes the Clerk user; activation links the invited
// row and audits it; user.deleted deactivates an active row and, by the
// declared fix (§8 #20), its audit row names the system user (NULL where
// unseeded) and the deactivated row, so it is actually stored.
func TestAdminWebhook(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var mu sync.Mutex
	var deleted []string
	clerk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deleted = append(deleted, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deleted":true}`))
	}))
	defer clerk.Close()
	hook := &Webhook{W: &Writes{DB: tx, Clerk: &clerkapi.Client{BaseURL: clerk.URL + "/v1", SecretKey: "sk_test_zz"}}}

	mk := func(email, status string, expires *time.Time, ext any) string {
		var id string
		if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive","invitationExpiresAt","externalAuthId")
			VALUES ($1,'W','H',$2::"AdminUserStatus",$3,$4,$5) RETURNING "id"`, email, status, status == "active", expires, ext).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	invited := mk("wh-invited@webhook.test", "invited", &future, nil)
	mk("wh-pending@webhook.test", "pending", nil, nil)
	mk("wh-expired@webhook.test", "invited", &past, nil)
	unverified := mk("wh-unverified@webhook.test", "invited", &future, nil)
	active := mk("wh-active@webhook.test", "active", nil, "user_wh_active")

	user := func(id, email string, verified bool) *clerkapi.User {
		status := "unverified"
		if verified {
			status = "verified"
		}
		var u clerkapi.User
		b, _ := json.Marshal(map[string]any{"id": id, "primary_email_address_id": "e1",
			"email_addresses": []any{map[string]any{"id": "e1", "email_address": email, "verification": map[string]any{"status": status}}}})
		if err := json.Unmarshal(b, &u); err != nil {
			t.Fatal(err)
		}
		return &u
	}
	// Every row in this transaction has the same createdAt (CURRENT_TIMESTAMP
	// is the transaction's start), so "the latest" is the one row not seen
	// before the case ran, not an ORDER BY.
	auditIDs := func() []string {
		ids := []string{} // never nil: "<> ALL(NULL)" matches nothing
		rows, err := tx.Query(ctx, `SELECT "id" FROM "AuditLog"`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		return ids
	}
	lastAudit := func(seen []string) (action, entityType string, entityID, adminUserID *string) {
		if err := tx.QueryRow(ctx, `SELECT "action", "entityType", "entityId", "adminUserId" FROM "AuditLog" WHERE "id" <> ALL($1)`, seen).
			Scan(&action, &entityType, &entityID, &adminUserID); err != nil {
			t.Fatal(err)
		}
		return
	}
	var systemUser *string
	_ = tx.QueryRow(ctx, `SELECT "id" FROM "AdminUser" WHERE "id" = $1`, systemUserID).Scan(&systemUser)

	for _, c := range []struct {
		name, typ   string
		u           *clerkapi.User
		wantOutcome string
		wantAction  string
		wantDelete  bool
	}{
		{"no row", "user.created", user("user_wh_1", "WH-Nobody@Webhook.test ", true), "refused: security.unauthorized_admin_signup", "security.unauthorized_admin_signup", true},
		{"pending", "user.created", user("user_wh_2", "wh-pending@webhook.test", true), "refused: security.ineligible_activation_attempt", "security.ineligible_activation_attempt", true},
		{"expired", "user.created", user("user_wh_3", "wh-expired@webhook.test", true), "refused: security.expired_invitation_activation_attempt", "security.expired_invitation_activation_attempt", true},
		{"unverified", "user.created", user("user_wh_4", "wh-unverified@webhook.test", false), "refused: security.unverified_email_activation_attempt", "security.unverified_email_activation_attempt", true},
		{"already active", "user.created", user("user_wh_5", "wh-active@webhook.test", true), "ignored: already active", "", false},
		{"activated", "user.created", user("user_wh_6", "wh-invited@webhook.test", true), "activated", "admin_user.activated", false},
		{"deleted, active", "user.deleted", &clerkapi.User{ID: "user_wh_active"}, "deactivated", "admin_user.deactivated", false},
		{"deleted, unknown", "user.deleted", &clerkapi.User{ID: "user_wh_none"}, "ignored: no eligible row", "", false},
		{"other event", "user.updated", user("user_wh_6", "wh-invited@webhook.test", true), "ignored: event type not handled", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mu.Lock()
			deleted = nil
			mu.Unlock()
			seen := auditIDs()
			before := len(seen)
			out, err := hook.Process(ctx, tx, c.typ, c.u)
			if err != nil || string(out) != c.wantOutcome {
				t.Fatalf("outcome %q, %v; want %q", out, err, c.wantOutcome)
			}
			var after int
			_ = tx.QueryRow(ctx, `SELECT count(*) FROM "AuditLog"`).Scan(&after)
			if c.wantAction == "" {
				if after != before {
					t.Fatalf("%d audit rows written, want none", after-before)
				}
			} else {
				action, entityType, entityID, adminUserID := lastAudit(seen)
				if after != before+1 || action != c.wantAction {
					t.Fatalf("audit %q (+%d), want %q", action, after-before, c.wantAction)
				}
				switch {
				case entityType == "SecurityEvent":
					if entityID != nil || !sameOptional(adminUserID, systemUser) {
						t.Fatalf("security entry: entityId %v, adminUserId %v", entityID, adminUserID)
					}
				case action == "admin_user.activated":
					if entityID == nil || *entityID != invited || adminUserID == nil || *adminUserID != invited {
						t.Fatalf("activation entry: entityId %v, adminUserId %v", entityID, adminUserID)
					}
				case action == "admin_user.deactivated": // §8 #20, fixed
					if entityID == nil || *entityID != active || !sameOptional(adminUserID, systemUser) {
						t.Fatalf("deletion entry: entityId %v, adminUserId %v; want %s and the system user", entityID, adminUserID, active)
					}
				}
			}
			mu.Lock()
			got := deleted
			mu.Unlock()
			if want := c.wantDelete; (len(got) == 1 && got[0] == "DELETE /v1/users/"+c.u.ID) != want || (!want && len(got) != 0) {
				t.Fatalf("Clerk calls %v, want delete %v", got, want)
			}
		})
	}

	var status, ext string
	if err := tx.QueryRow(ctx, `SELECT "status"::text, coalesce("externalAuthId", '') FROM "AdminUser" WHERE "id" = $1`, invited).Scan(&status, &ext); err != nil || status != "active" || ext != "user_wh_6" {
		t.Fatalf("invited row after activation: %s %s %v", status, ext, err)
	}
	if err := tx.QueryRow(ctx, `SELECT "status"::text, coalesce("externalAuthId", '') FROM "AdminUser" WHERE "id" = $1`, active).Scan(&status, &ext); err != nil || status != "deactivated" || ext != "" {
		t.Fatalf("active row after user.deleted: %s %q %v", status, ext, err)
	}
	if err := tx.QueryRow(ctx, `SELECT "status"::text FROM "AdminUser" WHERE "id" = $1`, unverified).Scan(&status); err != nil || status != "invited" {
		t.Fatalf("a refused row changed: %s %v", status, err)
	}
	// A second activation of the same row is the concurrent-activation no-op.
	if out, err := hook.Process(ctx, tx, "user.created", user("user_wh_7", "wh-invited@webhook.test", true)); err != nil || out != "ignored: already active" {
		t.Fatalf("re-activation: %q %v", out, err)
	}
}

func sameOptional(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
