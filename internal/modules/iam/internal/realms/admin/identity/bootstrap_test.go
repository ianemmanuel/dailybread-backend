package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
)

// TestSuperAdminBootstrap walks create-super-admin.ts's rows and Clerk call
// through SuperAdmins, in a rolled-back transaction, with the declared fixes:
// #25 the stored and invited address is normalised; #26 the invitation
// expires in 30 days (expires_in_days, invitationExpiresAt) and the
// address's other pending invitations are revoked; #27 only pending and
// invited accounts may be re-invited. A Clerk failure removes the account and
// its bootstrap audit row, as the script does.
func TestSuperAdminBootstrap(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var mu sync.Mutex
	var calls []string
	var bodies []map[string]any
	fail := false
	clerk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			bodies = append(bodies, m)
		}
		failing := fail
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case failing:
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"errors":[{"code":"form_identifier_exists","message":"taken","long_message":"That email address is taken."}]}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":[{"id":"inv_new","email_address":"boot@superadmin.test","status":"pending"},{"id":"inv_old","email_address":"boot@superadmin.test","status":"pending"}]}`))
		default:
			_, _ = w.Write([]byte(`{"id":"inv_new","email_address":"boot@superadmin.test","status":"pending"}`))
		}
	}))
	defer clerk.Close()
	sa := &SuperAdmins{DB: tx, InviteURL: "http://erp.test/sign-up", Clerk: &clerkapi.Client{BaseURL: clerk.URL + "/v1", SecretKey: "sk_test_zz"}}
	take := func() ([]string, []map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		c, b := calls, bodies
		calls, bodies = nil, nil
		return c, b
	}

	n, err := sa.PoolSize(ctx)
	if errors.Is(err, ErrNoSuperAdminRole) {
		t.Skip("no super_admin role: sync the catalog")
	}
	if err != nil || n == 0 {
		t.Fatalf("pool %d, %v", n, err)
	}

	email := NormalizeEmail("  Boot@SuperAdmin.TEST ")
	if email != "boot@superadmin.test" {
		t.Fatalf("#25: %q", email)
	}
	if c, err := sa.Existing(ctx, email); c != nil || err != nil {
		t.Fatalf("existing before create: %+v %v", c, err)
	}
	middle := "M"
	before := time.Now().UTC()
	id, granted, inv, err := sa.Create(ctx, email, "Boot", &middle, "Strap")
	if err != nil || inv != "inv_new" || granted != n {
		t.Fatalf("create: %s %d %s %v (pool %d)", id, granted, inv, err, n)
	}
	got, bs := take()
	want := []string{"POST /v1/invitations", "GET /v1/invitations", "POST /v1/invitations/inv_old/revoke"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("#26 Clerk calls %v, want %v", got, want)
	}
	body := bs[0]
	meta, _ := body["public_metadata"].(map[string]any)
	if body["email_address"] != email || body["expires_in_days"] != float64(30) || body["notify"] != true ||
		meta["adminUserId"] != id || meta["role"] != "super_admin" || meta["displayName"] != "Boot M Strap" ||
		meta["inviteMessage"] != "You've been invited to join the DailyBread ERP as Super Admin." {
		t.Fatalf("invitation body %v", body)
	}
	var status, scope string
	var count int
	var expires *time.Time
	var createdBy *string
	if err := tx.QueryRow(ctx, `SELECT u."status"::text, u."invitationSentCount", u."invitationExpiresAt", u."createdById",
			(SELECT string_agg(s."scopeType"::text, ',') FROM "AdminUserScope" s WHERE s."adminUserId" = u."id")
		FROM "AdminUser" u WHERE u."id" = $1`, id).Scan(&status, &count, &expires, &createdBy, &scope); err != nil {
		t.Fatal(err)
	}
	if status != "invited" || count != 1 || scope != "GLOBAL" || createdBy != nil || expires == nil ||
		expires.Sub(before) < 30*24*time.Hour-time.Minute || expires.Sub(before) > 30*24*time.Hour+time.Minute {
		t.Fatalf("row: %s %d %s %v %v", status, count, scope, createdBy, expires)
	}
	var auditActor *string
	var auditMeta map[string]any
	if err := tx.QueryRow(ctx, `SELECT "adminUserId", "metadata" FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'admin_user.bootstrap_created'`, id).
		Scan(&auditActor, &auditMeta); err != nil || auditActor != nil || auditMeta["via"] != "create-super-admin script" || auditMeta["createdEmail"] != email {
		t.Fatalf("audit: %v %v %v", auditActor, auditMeta, err)
	}

	// Resend: invited → allowed; the count and expiry move.
	c, err := sa.Existing(ctx, email)
	if err != nil || c == nil || !ResendAllowed(c.Status) || c.DisplayName() != "Boot M Strap" {
		t.Fatalf("existing: %+v %v", c, err)
	}
	if _, err := sa.Resend(ctx, c); err != nil {
		t.Fatal(err)
	}
	_ = tx.QueryRow(ctx, `SELECT "invitationSentCount" FROM "AdminUser" WHERE "id" = $1`, id).Scan(&count)
	if got, _ := take(); count != 2 || len(got) != 3 {
		t.Fatalf("resend: count %d, calls %v", count, got)
	}
	// #27.
	for _, s := range []string{"suspended", "deactivated", "active"} {
		if ResendAllowed(s) {
			t.Errorf("#27: a %s account may be re-invited", s)
		}
	}

	// A Clerk failure rolls the account back.
	mu.Lock()
	fail = true
	mu.Unlock()
	_, _, _, err = sa.Create(ctx, "boot2@superadmin.test", "Boot", nil, "Two")
	var cf *ClerkFailure
	if !errors.As(err, &cf) || cf.Reason != "That email address is taken." {
		t.Fatalf("clerk failure: %v", err)
	}
	var left int
	_ = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM "AdminUser" WHERE "email" = 'boot2@superadmin.test')
		+ (SELECT count(*) FROM "AuditLog" WHERE "metadata"->>'createdEmail' = 'boot2@superadmin.test')`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left after the rollback", left)
	}
}
