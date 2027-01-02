package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// fakeClerk records the Backend API calls; down makes every call 503.
type fakeClerk struct {
	mu    sync.Mutex
	down  bool
	calls []string
	srv   *httptest.Server
}

func newFakeClerk(t *testing.T) *fakeClerk {
	f := &fakeClerk{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/v1"))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet { // the pending invitations of the address
			_, _ = w.Write([]byte(`{"data":[{"id":"inv_old","email_address":"` + r.URL.Query().Get("query") + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeClerk) set(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *fakeClerk) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

// A deactivated admin's Clerk user counts as deleted only when Clerk says so itself: a 404
// of something in between leaves the message to be tried again.
func TestRevocationNeedsClerksOwnWord(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	const gone = `{"errors":[{"code":"resource_not_found"}]}`
	for name, c := range map[string]struct {
		get  int
		body string
		want outbox.Outcome
	}{
		"gone":              {404, gone, outbox.Delivered},
		"a proxy's 404":     {404, "<html>", outbox.Retrying},
		"the user is there": {200, `{"id":"user_zz"}`, outbox.Retrying},
		"no answer":         {503, "", outbox.Retrying},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte("<html>"))
					return
				}
				w.WriteHeader(c.get)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			ob := outbox.New(tx, nil)
			RegisterRevocation(ob, &clerkapi.Client{BaseURL: srv.URL, SecretKey: "k"})
			id, err := outbox.Enqueue(ctx, tx, outbox.Message{Topic: TopicClerkDelete, Payload: clerkUserMessage{"zz", "user_zz"}})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := ob.Dispatch(ctx, id); got != c.want {
				t.Fatalf("%v (%v), want %v", got, err, c.want)
			}
		})
	}
}

// TestRevocationSurvivesClerkDown pins recon 05 PR B: suspend and deactivate
// take effect in the database even when Clerk is down, record the Clerk side
// durably, audit the gap, and the outbox finishes the job when Clerk is back.
// Reinstate still fails closed, and a late ban never re-bans a reinstated
// admin. The emergency lock reaches a super admin.
func TestRevocationSurvivesClerkDown(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `DELETE FROM "OutboxMessage"`); err != nil { // hermetic worker
		t.Fatal(err)
	}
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
	role := map[string]string{}
	for _, name := range []string{"identity_admin", "merchant_ops", "super_admin"} {
		role[name] = one(`INSERT INTO "AdminRole" ("name","displayName") VALUES ($1,$1)
			ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`, name)
		run(`DELETE FROM "AdminRolePermission" WHERE "roleId" = $1`, role[name])
	}
	keys := []string{"admin_users:accounts:suspend", "admin_users:accounts:reinstate", "admin_users:accounts:deactivate"}
	for _, k := range keys {
		p := one(`INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz') ON CONFLICT ("key") DO UPDATE SET "isActive" = true RETURNING "id"`, k)
		run(`INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, role["identity_admin"], p)
	}
	n := 0
	mk := func(roleName, status, clerkID string) string {
		n++
		var ext any
		if clerkID != "" {
			ext = clerkID
		}
		id := one(`INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive","roleId","externalAuthId")
			VALUES ($1,'ZZ','Revoke',$2::"AdminUserStatus",$3,$4,$5) RETURNING "id"`,
			"zz-"+string(rune('a'+n))+"@revoke-b.test", status, status == "active", role[roleName], ext)
		run(`INSERT INTO "AdminUserScope" ("adminUserId","scopeType") VALUES ($1,'GLOBAL')`, id)
		return id
	}
	actor := mk("identity_admin", "active", "")
	run(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
		SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = ANY($2)`, actor, keys)

	clerk := newFakeClerk(t)
	client := &clerkapi.Client{BaseURL: clerk.srv.URL + "/v1", SecretKey: "sk_test_zz"}
	ob := outbox.New(tx, nil)
	RegisterRevocation(ob, client)
	h := &Writes{DB: tx, Clerk: client, Outbox: ob}

	send := func(fn httpx.HandlerFunc, target, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.SetPathValue("id", target)
		r = r.WithContext(core.WithActor(ctx, &core.Actor{ID: actor}))
		err := fn(httptest.NewRecorder(), r)
		if err == nil {
			return 200, ""
		}
		var he *httpx.Error
		if !errors.As(err, &he) {
			t.Fatalf("not an API error: %v", err)
		}
		return he.Status, he.Code
	}
	status := func(id string) string {
		var s string
		if err := tx.QueryRow(ctx, `SELECT "status"::text FROM "AdminUser" WHERE "id" = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	pending := func(id string) int {
		var c int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM "OutboxMessage" WHERE "key" = $1 AND "processedAt" IS NULL AND "failedAt" IS NULL`, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	audits := func(id, action string) int {
		var c int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1 AND "action" = $2`, id, action).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	drain := func() {
		t.Helper()
		// Everything retried is due "later": make it due now.
		run(`UPDATE "OutboxMessage" SET "nextAttemptAt" = now() - interval '1 second' WHERE "processedAt" IS NULL AND "failedAt" IS NULL`)
		if _, err := ob.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Suspend while Clerk is down: 200, suspended at once, ban pending, audited.
	target := mk("merchant_ops", "active", "user_zz_b1")
	clerk.set(true)
	if st, code := send(h.Suspend, target, `{"reason":"r"}`); st != 200 {
		t.Fatalf("suspend with Clerk down: %d %s (Express and Go before PR B: 502, still active)", st, code)
	}
	if status(target) != "suspended" || pending(target) != 1 || audits(target, "security.clerk_revocation_pending") != 1 {
		t.Fatalf("after suspend with Clerk down: %s, %d pending, %d pending-audits", status(target), pending(target), audits(target, "security.clerk_revocation_pending"))
	}
	// Clerk back: the worker bans.
	clerk.set(false)
	drain()
	if c := clerk.take(); len(c) != 1 || c[0] != "POST /users/user_zz_b1/ban" || pending(target) != 0 {
		t.Fatalf("worker after recovery: %v, %d pending", c, pending(target))
	}

	// Reinstate fails closed when Clerk is down: 502, still suspended.
	clerk.set(true)
	if st, code := send(h.Reinstate, target, ""); st != 502 || code != "CLERK_ERROR" || status(target) != "suspended" {
		t.Fatalf("reinstate with Clerk down: %d %s, %s", st, code, status(target))
	}
	clerk.set(false)

	// A ban still pending when the admin is reinstated is never delivered.
	late := mk("merchant_ops", "active", "user_zz_b2")
	clerk.set(true)
	send(h.Suspend, late, `{"reason":"r"}`)
	clerk.set(false)
	if st, _ := send(h.Reinstate, late, ""); st != 200 || status(late) != "active" {
		t.Fatalf("reinstate: %d %s", st, status(late))
	}
	clerk.take()
	drain()
	if c := clerk.take(); len(c) != 0 || pending(late) != 0 {
		t.Fatalf("a late ban reached a reinstated admin: %v, %d pending", c, pending(late))
	}

	// Deactivate while Clerk is down: deactivated, delete + revoke pending;
	// when Clerk is back the user is deleted and the invitations revoked.
	gone := mk("merchant_ops", "active", "user_zz_b3")
	clerk.set(true)
	if st, _ := send(h.Deactivate, gone, `{"reason":"left"}`); st != 200 || status(gone) != "deactivated" || pending(gone) != 2 {
		t.Fatalf("deactivate with Clerk down: %d, %s, %d pending", st, status(gone), pending(gone))
	}
	clerk.set(false)
	drain()
	got := strings.Join(clerk.take(), "; ")
	for _, want := range []string{"DELETE /users/user_zz_b3", "GET /invitations", "POST /invitations/inv_old/revoke"} {
		if !strings.Contains(got, want) {
			t.Errorf("deactivate's Clerk side after recovery: %s, missing %s", got, want)
		}
	}
	if pending(gone) != 0 {
		t.Fatalf("%d still pending", pending(gone))
	}

	// Deactivating a never-signed-in (invited) admin revokes its invitation.
	invited := mk("merchant_ops", "invited", "")
	if st, _ := send(h.Deactivate, invited, `{"reason":"r"}`); st != 200 {
		t.Fatal("deactivate invited")
	}
	if got := strings.Join(clerk.take(), "; "); !strings.Contains(got, "POST /invitations/inv_old/revoke") || strings.Contains(got, "DELETE") {
		t.Fatalf("deactivate an invited admin: %s", got)
	}

	// The emergency lock reaches a super admin (the API cannot).
	sa := mk("super_admin", "active", "user_zz_sa")
	cli := &SuperAdmins{DB: tx, Clerk: client, Outbox: ob}
	res, err := cli.Lock(ctx, "ZZ-"+strings.ToUpper(string(rune('a'+n)))+"@REVOKE-B.test", "stolen laptop")
	if err != nil || res.AdminUserID != sa || res.Status != "suspended" || len(res.Pending) != 0 {
		t.Fatalf("lock: %+v %v", res, err)
	}
	if got := strings.Join(clerk.take(), "; "); !strings.Contains(got, "POST /users/user_zz_sa/ban") || !strings.Contains(got, "/revoke") {
		t.Fatalf("lock's Clerk side: %s", got)
	}
	if status(sa) != "suspended" || audits(sa, "admin_user.emergency_locked") != 1 {
		t.Fatalf("lock: %s, %d audits", status(sa), audits(sa, "admin_user.emergency_locked"))
	}
	saEmail := "zz-" + string(rune('a'+n)) + "@revoke-b.test"
	if _, err := cli.Lock(ctx, "zz-nobody@revoke-b.test", "x"); !errors.Is(err, ErrNoSuchAdmin) {
		t.Fatalf("lock unknown: %v", err)
	}
	if _, err := cli.Lock(ctx, "zz-"+string(rune('a'+n-1))+"@revoke-b.test", "x"); !errors.Is(err, ErrLockDeactivated) {
		t.Fatalf("lock deactivated: %v", err)
	}
	// Unlock fails closed while Clerk is down, then restores the account.
	clerk.set(true)
	if _, err := cli.Unlock(ctx, saEmail, "found"); err == nil || status(sa) != "suspended" {
		t.Fatalf("unlock with Clerk down: %v, %s", err, status(sa))
	}
	clerk.set(false)
	res, err = cli.Unlock(ctx, saEmail, "found")
	if err != nil || res.Status != "active" || status(sa) != "active" || audits(sa, "admin_user.emergency_unlocked") != 1 {
		t.Fatalf("unlock: %+v %v", res, err)
	}
	if c := clerk.take(); len(c) != 1 || c[0] != "POST /users/user_zz_sa/unban" {
		t.Fatalf("unlock's Clerk side: %v", c)
	}
	if _, err := cli.Unlock(ctx, saEmail, "again"); !errors.Is(err, ErrUnlockNotSuspended) {
		t.Fatalf("unlock active: %v", err)
	}
	// A never-linked account unlocks to pending (its invitations are gone).
	inv2 := mk("merchant_ops", "invited", "")
	e2 := "zz-" + string(rune('a'+n)) + "@revoke-b.test"
	if _, err := cli.Lock(ctx, e2, "x"); err != nil {
		t.Fatal(err)
	}
	if res, err := cli.Unlock(ctx, e2, "x"); err != nil || res.Status != "pending" || status(inv2) != "pending" {
		t.Fatalf("unlock never-linked: %+v %v", res, err)
	}
}
