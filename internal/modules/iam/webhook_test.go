package iam_test

// Slice 8E end to end: signed deliveries through IAM's real routes, the inbox
// and the principal writes, and first-request provisioning through the
// session endpoints. Against the dev database (DATABASE_URL, `task test`),
// inside one transaction that is always rolled back; Clerk's Backend API is
// a fake. Skipped without DATABASE_URL.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

const fakeSecretKey = "sk_test_fake_backend_key"

var hookSecrets = map[auth.Audience]string{
	auth.Merchant: "whsec_" + base64.StdEncoding.EncodeToString([]byte("merchant-signing-key-32-bytes!!!")),
	auth.Customer: "whsec_" + base64.StdEncoding.EncodeToString([]byte("customer-signing-key-32-bytes!!!")),
}

// ─── fake Clerk Backend API ─────────────────────────────────────────────────

type fakeClerk struct {
	mu     sync.Mutex
	users  map[string]map[string]any
	fail   bool              // answer 500
	broken map[string]string // per user id: "500", "404-ambiguous" or "hang"
	calls  int
	server *httptest.Server
}

func newFakeClerk(t *testing.T) *fakeClerk {
	f := &fakeClerk{users: map[string]map[string]any{}, broken: map[string]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		mode := f.broken[strings.TrimPrefix(r.URL.Path, "/users/")]
		f.mu.Unlock()
		switch mode {
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			return
		case "404-ambiguous": // a 404 that is not Clerk's (a proxy, a wrong URL)
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html>Not Found</html>"))
			return
		case "hang":
			time.Sleep(1500 * time.Millisecond) // past the test client's timeout
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+fakeSecretKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		u, ok := f.users[strings.TrimPrefix(r.URL.Path, "/users/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"code":"resource_not_found"}]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(u)
	}))
	t.Cleanup(f.server.Close)
	return f
}

// clerkUser is Clerk's user object (the Backend API's and the webhook's).
func clerkUser(id, email string, updatedMs int64, first string) map[string]any {
	u := map[string]any{
		"id": id, "object": "user", "primary_email_address_id": "idn_" + id,
		"email_addresses": []map[string]any{{"id": "idn_" + id, "email_address": email, "verification": map[string]any{"status": "verified"}}},
		"first_name":      nil, "last_name": nil, "phone_numbers": []any{}, "updated_at": updatedMs,
	}
	if first != "" {
		u["first_name"], u["last_name"] = first, "Tester"
		u["primary_phone_number_id"] = "idn_ph_" + id
		u["phone_numbers"] = []map[string]any{{"id": "idn_ph_" + id, "phone_number": "+254700000999"}}
	}
	return u
}

func (f *fakeClerk) put(u map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[u["id"].(string)] = u
}

func (f *fakeClerk) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.users, id)
}

func (f *fakeClerk) breakUser(id, mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken[id] = mode
}

func (f *fakeClerk) setFail(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = v
}

// ─── the world ───────────────────────────────────────────────────────────────

type hookWorld struct {
	t       *testing.T
	tx      pgx.Tx
	clerk   *fakeClerk
	m       *iam.Module
	handler http.Handler
	inst    map[auth.Audience]*iamtest.Instance
	logs    *bytes.Buffer
	tag     string
}

// openGeography is for a Customer module that is only asked to close accounts.
type openGeography struct{ customer.Geography }

// admitAll lets every customer in; Customer Management's own answer is tested in
// internal/app (customers_test.go).
type admitAll struct{}

func (admitAll) HoldCustomerEmails(context.Context, pgx.Tx, []string) error    { return nil }
func (admitAll) AdmitCustomer(context.Context, pgx.Tx, string, []string) error { return nil }

func newHookWorld(t *testing.T) *hookWorld {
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

	w := &hookWorld{t: t, tx: tx, clerk: newFakeClerk(t), inst: map[auth.Audience]*iamtest.Instance{}, logs: &bytes.Buffer{}}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	w.tag = hex.EncodeToString(b)

	realms := map[auth.Audience]config.ClerkRealm{}
	for a, o := range map[auth.Audience]string{auth.Merchant: dash, auth.Customer: shop} {
		i := iamtest.NewInstance(string(a))
		t.Cleanup(i.Close)
		w.inst[a] = i
		realms[a] = config.ClerkRealm{Issuer: i.Issuer, JWKSURL: i.JWKSURL(), AuthorizedParties: []string{o},
			SecretKey: fakeSecretKey, WebhookSecret: hookSecrets[a]}
	}
	nav := fakeNav{calls: &navCalls{}}
	customers := customer.New(tx, openGeography{}, "")
	w.m = iam.New(realms, iam.Deps{
		Directory: iam.NewPostgresDirectory(tx), DB: tx, ClerkAPIURL: w.clerk.server.URL, Tenants: fakeTenants{},
		HTTPClient:        &http.Client{Timeout: time.Second},
		CustomerAdmission: admitAll{}, CustomerClosure: customers.Closure(),
		Sessions: iam.SessionContributors{MerchantNav: nav, MealNav: nav, Markets: nav, Merchant: fakeLifecycle{}, Customer: fakeCustomer{}},
	})
	customers.UseSignIns(w.m)
	authns := w.m.Authenticators()
	rt := httpx.NewRouter()
	w.m.RegisterRoutes(httpx.Routes{
		Root:     rt.Root(),
		Admin:    rt.Group(auth.Admin, auth.DenyAll{}, "/api/admin/v1"),
		Merchant: rt.Group(auth.Merchant, authns[auth.Merchant], "/api/merchant/v1", "/api/meta/v1"),
		Customer: rt.Group(auth.Customer, authns[auth.Customer], "/api/customer/v1"),
		Courier:  rt.Group(auth.Courier, auth.DenyAll{}, "/api/courier/v1"),
	})
	// The request logger derives from slog.Default (httpx's correlation
	// middleware): capture it for the log assertions. Not parallel-safe, and
	// these tests are not parallel.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	w.handler = rt.Handler()
	return w
}

func (w *hookWorld) id(name string) string { return "user_zz8e_" + w.tag + "_" + name }
func (w *hookWorld) email(name string) string {
	return "zz8e-" + w.tag + "-" + name + "@example.invalid"
}

// deliver posts a Clerk event to path, signed with realm's secret.
func (w *hookWorld) deliver(realm auth.Audience, path, svixID, typ string, data map[string]any) *httptest.ResponseRecorder {
	w.t.Helper()
	body, _ := json.Marshal(map[string]any{"type": typ, "object": "event", "data": data, "timestamp": time.Now().UnixMilli()})
	return w.post(realm, path, svixID, body, time.Now())
}

func (w *hookWorld) post(realm auth.Audience, path, svixID string, body []byte, at time.Time) *httptest.ResponseRecorder {
	w.t.Helper()
	h, err := signFor(hookSecrets[realm], svixID, at, body)
	if err != nil {
		w.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header = h
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	return rec
}

func (w *hookWorld) get(realm auth.Audience, path, sub string) *httptest.ResponseRecorder {
	origin := map[auth.Audience]string{auth.Merchant: dash, auth.Customer: shop}[realm]
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+w.inst[realm].Token(sub, origin))
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	return rec
}

func (w *hookWorld) svix(name string) string { return "msg_zz8e_" + w.tag + "_" + name }

type inboxRow struct {
	Status   string
	Attempts int
	Error    *string
}

func (w *hookWorld) inbox(svixID string) *inboxRow {
	var r inboxRow
	err := w.tx.QueryRow(context.Background(),
		`SELECT "status"::text, "attempts", "lastError" FROM "ClerkWebhookEvent" WHERE "svixId" = $1`, svixID).
		Scan(&r.Status, &r.Attempts, &r.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return &r
}

func (w *hookWorld) count(sql string, args ...any) int {
	var n int
	if err := w.tx.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%v\n%s", err, sql)
	}
	return n
}

type merchantRow struct {
	ID, Email          string
	IsActive, IsDelete bool
}

func (w *hookWorld) merchant(clerkID string) *merchantRow {
	var r merchantRow
	err := w.tx.QueryRow(context.Background(),
		`SELECT "id", "email", "isActive", "isDeleted" FROM "MerchantUser" WHERE "externalAuthId" = $1`, clerkID).
		Scan(&r.ID, &r.Email, &r.IsActive, &r.IsDelete)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return &r
}

type customerRow struct {
	ID, Email, Status string
	FullName, Phone   *string
	Deleted           bool
}

func (w *hookWorld) customer(clerkID string) *customerRow {
	var r customerRow
	err := w.tx.QueryRow(context.Background(),
		`SELECT "id", COALESCE("email", ''), "status"::text, NULLIF(concat_ws(' ', "firstName", "lastName"), ''), "phone", "deletedAt" IS NOT NULL FROM "ConsumerAccount" WHERE "externalAuthId" = $1`, clerkID).
		Scan(&r.ID, &r.Email, &r.Status, &r.FullName, &r.Phone, &r.Deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return &r
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body.String())
	}
}

const (
	merchantPath = "/webhooks/clerk/merchant"
	customerPath = "/webhooks/clerk/customer"
)

// ─── signature and inbox ─────────────────────────────────────────────────────

func TestWebhookRefusesABadSignatureWith401AndStoresNothing(t *testing.T) {
	w := newHookWorld(t)
	body := []byte(`{"type":"user.created","data":{"id":"x"}}`)
	// The customer realm's secret on the merchant path: a valid Svix
	// signature, but not this realm's.
	h, _ := signFor(hookSecrets[auth.Customer], w.svix("cross"), time.Now(), body)
	req := httptest.NewRequest(http.MethodPost, merchantPath, bytes.NewReader(body))
	req.Header = h
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusUnauthorized)

	req = httptest.NewRequest(http.MethodPost, customerPath, bytes.NewReader(body)) // no headers at all
	rec = httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusUnauthorized)

	if w.inbox(w.svix("cross")) != nil {
		t.Fatal("an unverified delivery reached the inbox")
	}
}

func TestDuplicateDeliveryIsAcknowledgedAndIgnored(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("dup")
	w.clerk.put(clerkUser(id, w.email("dup"), 1000, ""))
	data := clerkUser(id, w.email("dup"), 1000, "")
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("dup"), "user.created", data), http.StatusOK)
	first := w.merchant(id)
	if first == nil || first.Email != w.email("dup") {
		t.Fatalf("not created: %+v", first)
	}

	// The same svix-id again, even with a different payload: ignored.
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("dup"), "user.updated", clerkUser(id, w.email("other"), 9000, "")), http.StatusOK)
	if got := w.merchant(id); got.Email != w.email("dup") {
		t.Fatal("a duplicate delivery was applied")
	}
	if r := w.inbox(w.svix("dup")); r == nil || r.Status != "processed" || r.Attempts != 1 {
		t.Fatalf("inbox row %+v, want processed after 1 attempt", r)
	}
	if n := w.count(`SELECT count(*) FROM "ClerkWebhookEvent" WHERE "svixId" = $1`, w.svix("dup")); n != 1 {
		t.Fatalf("%d inbox rows", n)
	}
}

func TestOutOfOrderEventsKeepTheNewest(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("ooo")
	w.clerk.put(clerkUser(id, w.email("v1"), 1000, ""))
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("ooo1"), "user.created", clerkUser(id, w.email("v1"), 1000, "")), http.StatusOK)
	// v3 arrives before v2.
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("ooo3"), "user.updated", clerkUser(id, w.email("v3"), 3000, "")), http.StatusOK)
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("ooo2"), "user.updated", clerkUser(id, w.email("v2"), 2000, "")), http.StatusOK)
	if got := w.customer(id); got.Email != w.email("v3") {
		t.Fatal("an older event overwrote a newer one")
	}
	if r := w.inbox(w.svix("ooo2")); r.Status != "processed" {
		t.Fatalf("the stale event is recorded as %s, want processed (skipped)", r.Status)
	}
	if !strings.Contains(w.logs.String(), "stale") {
		t.Error("the skip was not logged")
	}

	// A late user.created after the deletion does not revive the account.
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("ooo-del"), "user.deleted", map[string]any{"id": id, "deleted": true}), http.StatusOK)
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("ooo-late"), "user.created", clerkUser(id, w.email("v1"), 1000, "")), http.StatusOK)
	if got := w.customer(id); got.Status != "DELETED" || !got.Deleted {
		t.Fatalf("revived: %+v", got)
	}
}

// ─── creation, deletion and column ownership ─────────────────────────────────

func TestCustomerNameAndPhoneOnlyAtCreationAndBansNotMirrored(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("cust")
	w.clerk.put(clerkUser(id, w.email("cust"), 1000, "Ada"))
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("c1"), "user.created", clerkUser(id, w.email("cust"), 1000, "Ada")), http.StatusOK)
	got := w.customer(id)
	if got == nil || got.FullName == nil || *got.FullName != "Ada Tester" || got.Phone == nil || got.Status != "ACTIVE" {
		t.Fatalf("created %+v", got)
	}

	// Later: a Clerk rename, a new phone, a new email, and a Clerk ban.
	upd := clerkUser(id, w.email("cust2"), 2000, "Grace")
	upd["banned"] = true
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("c2"), "user.updated", upd), http.StatusOK)
	got = w.customer(id)
	if *got.FullName != "Ada Tester" {
		t.Error("user.updated overwrote the name (the Customer module owns it after creation)")
	}
	if got.Status != "ACTIVE" {
		t.Error("a Clerk ban was mirrored into status")
	}
	if got.Email != w.email("cust2") {
		t.Error("the email was not updated")
	}
}

func TestMerchantUserDeletedSetsIsDeletedNotIsActive(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("mdel")
	w.clerk.put(clerkUser(id, w.email("mdel"), 1000, ""))
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("m1"), "user.created", clerkUser(id, w.email("mdel"), 1000, "")), http.StatusOK)
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("m2"), "user.deleted", map[string]any{"id": id, "deleted": true, "object": "user"}), http.StatusOK)
	got := w.merchant(id)
	if !got.IsDelete || !got.IsActive {
		t.Fatalf("got isDeleted=%v isActive=%v, want true/true (isActive is Express's)", got.IsDelete, got.IsActive)
	}
}

// S-5: a re-sign-up after deletion is a NEW principal. A merchant's old data stays
// attached to the deleted row; a customer's is erased from it.
func TestReSignUpAfterDeletionGetsANewPrincipal(t *testing.T) {
	w := newHookWorld(t)
	for _, c := range []struct {
		realm auth.Audience
		path  string
	}{{auth.Merchant, merchantPath}, {auth.Customer, customerPath}} {
		t.Run(string(c.realm), func(t *testing.T) {
			old, fresh, email := w.id(string(c.realm)+"-old"), w.id(string(c.realm)+"-new"), w.email(string(c.realm)+"-same")
			w.clerk.put(clerkUser(old, email, 1000, "Old"))
			wantStatus(t, w.deliver(c.realm, c.path, w.svix(string(c.realm)+"-a"), "user.created", clerkUser(old, email, 1000, "Old")), http.StatusOK)
			w.clerk.remove(old)
			wantStatus(t, w.deliver(c.realm, c.path, w.svix(string(c.realm)+"-b"), "user.deleted", map[string]any{"id": old, "deleted": true}), http.StatusOK)

			w.clerk.put(clerkUser(fresh, email, 5000, "New"))
			wantStatus(t, w.deliver(c.realm, c.path, w.svix(string(c.realm)+"-c"), "user.created", clerkUser(fresh, email, 5000, "New")), http.StatusOK)

			if c.realm == auth.Merchant {
				o, n := w.merchant(old), w.merchant(fresh)
				if n == nil || n.ID == o.ID || n.IsDelete || !o.IsDelete || o.Email != email {
					t.Fatalf("old %+v new %+v", o, n)
				}
				return
			}
			o, n := w.customer(old), w.customer(fresh)
			if n == nil || n.ID == o.ID || n.Status != "ACTIVE" {
				t.Fatalf("new principal %+v (old %+v)", n, o)
			}
			if o.Status != "DELETED" || !o.Deleted || o.FullName != nil || o.Phone != nil || o.Email != "" {
				t.Fatalf("the deleted account was not erased: %+v", o)
			}
			if *n.FullName != "New Tester" {
				t.Fatalf("the new account inherited data: %+v", n)
			}
		})
	}
}

// The 2026-12-04 02:07 (EAT) 400: Clerk retried a user.created for a user
// deleted since, whose email a NEW Clerk user (re-sign-up) already held. It
// must be acknowledged and create nothing, not fail and retry forever.
func TestStaleUserCreatedForADeletedClerkUserIsSkipped(t *testing.T) {
	w := newHookWorld(t)
	gone, live, email := w.id("gone"), w.id("live"), w.email("resignup")
	w.clerk.put(clerkUser(live, email, 2000, ""))
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("live"), "user.created", clerkUser(live, email, 2000, "")), http.StatusOK)

	// The retry for the deleted user (unknown to Clerk now).
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("gone"), "user.created", clerkUser(gone, email, 1000, "")), http.StatusOK)
	if w.merchant(gone) != nil {
		t.Fatal("a principal was created for a deleted Clerk user")
	}
	if m := w.merchant(live); m == nil || m.IsDelete || m.Email != email {
		t.Fatalf("the live principal was touched: %+v", m)
	}
	if r := w.inbox(w.svix("gone")); r.Status != "processed" {
		t.Fatalf("inbox %+v", r)
	}
}

// Its old-path half: the first deliveries went to /webhooks/clerk/vendor.
func TestOldPathAliasDeliversAndWarns(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("alias")
	w.clerk.put(clerkUser(id, w.email("alias"), 1000, ""))
	wantStatus(t, w.deliver(auth.Merchant, "/webhooks/clerk/vendor", w.svix("alias"), "user.created", clerkUser(id, w.email("alias"), 1000, "")), http.StatusOK)
	if w.merchant(id) == nil {
		t.Fatal("the alias did not deliver")
	}
	if !strings.Contains(w.logs.String(), `"level":"WARN","msg":"Clerk webhook delivered to an OLD path`) {
		t.Errorf("no warn log:\n%s", w.logs.String())
	}
}

func TestUnmatchedWebhookPathIsAnError(t *testing.T) {
	w := newHookWorld(t)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/clerk/merchnat", strings.NewReader(`{}`))
	req.Header.Set("svix-id", "msg_typo")
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusNotFound)
	if !strings.Contains(w.logs.String(), `"level":"ERROR","msg":"Webhook delivered to an unmatched path"`) ||
		!strings.Contains(w.logs.String(), `"svixId":"msg_typo"`) {
		t.Errorf("no error log with the path and svix-id:\n%s", w.logs.String())
	}
}

func TestTestEventsForUnknownUsersCreateNothing(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("dashboard-example") // never put at the fake Clerk
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("example"), "user.created", clerkUser(id, w.email("example"), 1000, "")), http.StatusOK)
	if w.customer(id) != nil {
		t.Fatal("a test event created a principal")
	}
	if r := w.inbox(w.svix("example")); r == nil || r.Status != "processed" {
		t.Fatalf("inbox %+v", r)
	}
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("session"), "session.created", map[string]any{"id": "sess_1"}), http.StatusOK)
	if r := w.inbox(w.svix("session")); r == nil || r.Status != "processed" {
		t.Fatalf("an unhandled type is %+v, want processed", r)
	}
}

// ─── failures ────────────────────────────────────────────────────────────────

func TestTransientFailureIsRetriedAndThenProcessed(t *testing.T) {
	w := newHookWorld(t)
	id := w.id("flaky")
	w.clerk.put(clerkUser(id, w.email("flaky"), 1000, ""))
	w.clerk.setFail(true)
	data := clerkUser(id, w.email("flaky"), 1000, "")
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("flaky"), "user.created", data), http.StatusServiceUnavailable)
	if r := w.inbox(w.svix("flaky")); r == nil || r.Status != "received" || r.Attempts != 1 || r.Error == nil {
		t.Fatalf("after a transient failure: %+v", r)
	}
	if w.merchant(id) != nil {
		t.Fatal("a failed attempt left a principal")
	}
	w.clerk.setFail(false)
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("flaky"), "user.created", data), http.StatusOK) // Svix's retry
	if r := w.inbox(w.svix("flaky")); r.Status != "processed" || r.Attempts != 2 || r.Error != nil {
		t.Fatalf("after the retry: %+v", r)
	}
	if w.merchant(id) == nil {
		t.Fatal("the retry did not create the principal")
	}
}

func TestPermanentFailuresAre200AndFailed(t *testing.T) {
	w := newHookWorld(t)
	// Not JSON, though correctly signed.
	wantStatus(t, w.post(auth.Customer, customerPath, w.svix("junk"), []byte("not json"), time.Now()), http.StatusOK)
	if r := w.inbox(w.svix("junk")); r == nil || r.Status != "failed" {
		t.Fatalf("junk: %+v", r)
	}

	// Two LIVE Clerk users with one email (impossible at Clerk, so permanent).
	a, b, email := w.id("twinA"), w.id("twinB"), w.email("twin")
	w.clerk.put(clerkUser(a, email, 1000, ""))
	w.clerk.put(clerkUser(b, email, 1000, ""))
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("twinA"), "user.created", clerkUser(a, email, 1000, "")), http.StatusOK)
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("twinB"), "user.created", clerkUser(b, email, 1000, "")), http.StatusOK)
	if r := w.inbox(w.svix("twinB")); r == nil || r.Status != "failed" || r.Error == nil {
		t.Fatalf("twin: %+v", r)
	}
	if w.customer(b) != nil || w.customer(a).Status != "ACTIVE" {
		t.Fatal("the conflict changed a principal")
	}
	if !strings.Contains(w.logs.String(), "failed permanently") {
		t.Error("no error log")
	}
}

// An email held by a principal whose Clerk user is gone (its user.deleted
// lost, e.g. delivered to Express before the cutover) is released.
func TestEmailHeldByAnOrphanedPrincipalIsReleased(t *testing.T) {
	w := newHookWorld(t)
	orphan, fresh, email := w.id("orphan"), w.id("heir"), w.email("orphaned")
	w.clerk.put(clerkUser(orphan, email, 1000, ""))
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("o1"), "user.created", clerkUser(orphan, email, 1000, "")), http.StatusOK)
	w.clerk.remove(orphan) // deleted at Clerk; we never heard

	w.clerk.put(clerkUser(fresh, email, 5000, ""))
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("o2"), "user.created", clerkUser(fresh, email, 5000, "")), http.StatusOK)
	o, n := w.merchant(orphan), w.merchant(fresh)
	if !o.IsDelete || n == nil || n.IsDelete {
		t.Fatalf("orphan %+v new %+v", o, n)
	}
	// Audited: one system entry naming the released principal.
	var action, meta string
	var admin *string
	if err := w.tx.QueryRow(context.Background(),
		`SELECT "action", "adminUserId", "metadata"::text FROM "AuditLog" WHERE "entityType" = 'MerchantUser' AND "entityId" = $1`, o.ID).
		Scan(&action, &admin, &meta); err != nil {
		t.Fatalf("no AuditLog entry: %v", err)
	}
	systemUser := "00000000-0000-0000-0000-000000000001" // SYSTEM_USER_ID; NULL where unseeded
	if action != "merchant_user.orphan_released" || (admin != nil && *admin != systemUser) ||
		!strings.Contains(meta, orphan) || !strings.Contains(meta, fresh) {
		t.Fatalf("audit entry %s admin=%v %s", action, admin, meta)
	}
}

// Only a DEFINITIVE Clerk 404 releases an email. An outage, a timeout or a
// 404 that is not Clerk's leaves the holder untouched, writes no audit entry,
// and fails the event for Svix to retry.
func TestClerkOutageNeverReleasesAnEmail(t *testing.T) {
	w := newHookWorld(t)
	for _, mode := range []string{"500", "404-ambiguous", "hang"} {
		t.Run(mode, func(t *testing.T) {
			holder, fresh, email := w.id("holder-"+mode), w.id("newcomer-"+mode), w.email("contested-"+mode)
			w.clerk.put(clerkUser(holder, email, 1000, ""))
			wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("h-"+mode), "user.created", clerkUser(holder, email, 1000, "")), http.StatusOK)
			w.clerk.remove(holder)
			w.clerk.breakUser(holder, mode) // Clerk cannot say whether the holder exists

			w.clerk.put(clerkUser(fresh, email, 5000, ""))
			wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("n-"+mode), "user.created", clerkUser(fresh, email, 5000, "")), http.StatusServiceUnavailable)

			if h := w.merchant(holder); h == nil || h.IsDelete {
				t.Fatalf("the holder was touched: %+v", h)
			}
			if w.merchant(fresh) != nil {
				t.Fatal("the newcomer was created")
			}
			if r := w.inbox(w.svix("n-" + mode)); r == nil || r.Status != "received" || r.Error == nil {
				t.Fatalf("inbox %+v, want received (retryable) with the error", r)
			}
			if n := w.count(`SELECT count(*) FROM "AuditLog" WHERE "metadata"->>'clerkUserId' = $1`, holder); n != 0 {
				t.Fatalf("%d audit entries", n)
			}
		})
	}
}

// ─── first-request provisioning ──────────────────────────────────────────────

func TestFirstRequestProvisioning(t *testing.T) {
	w := newHookWorld(t)
	mID, cID := w.id("fb-m"), w.id("fb-c")
	w.clerk.put(clerkUser(mID, w.email("fb-m"), 1000, ""))
	w.clerk.put(clerkUser(cID, w.email("fb-c"), 1000, "Fay"))

	wantStatus(t, w.get(auth.Merchant, "/api/merchant/v1/auth/session", mID), http.StatusOK)
	wantStatus(t, w.get(auth.Customer, "/api/customer/v1/auth/session", cID), http.StatusOK)
	if m := w.merchant(mID); m == nil || m.Email != w.email("fb-m") {
		t.Fatalf("merchant not provisioned: %+v", m)
	}
	if c := w.customer(cID); c == nil || c.FullName == nil || *c.FullName != "Fay Tester" {
		t.Fatalf("customer not provisioned from the Backend API profile: %+v", c)
	}
	if !strings.Contains(w.logs.String(), `"metric":"iam_provisioned_without_webhook"`) {
		t.Error("no warning with the counter")
	}

	// Again: nothing new is created or counted.
	wantStatus(t, w.get(auth.Merchant, "/api/merchant/v1/auth/session", mID), http.StatusOK)
	health, err := w.m.WebhookHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, h := range health {
		got[h.Realm] = h.FallbackProvisions24h
		if h.Realm == "admin" { // served since 8F-2d; not configured in this test
			if h.SecretSet || h.Path != "/webhooks/clerk/admin" {
				t.Errorf("admin health %+v", h)
			}
			continue
		}
		if !h.SecretSet || h.CountingSince.IsZero() {
			t.Errorf("health %+v", h)
		}
	}
	if got["merchant"] != 1 || got["customer"] != 1 {
		t.Fatalf("fallback counts %v, want 1 each", got)
	}

	// The webhook arriving afterwards finds the principal: no second row.
	wantStatus(t, w.deliver(auth.Merchant, merchantPath, w.svix("late"), "user.created", clerkUser(mID, w.email("fb-m"), 1000, "")), http.StatusOK)
	if n := w.count(`SELECT count(*) FROM "MerchantUser" WHERE "email" = $1`, w.email("fb-m")); n != 1 {
		t.Fatalf("%d rows", n)
	}

	// A token whose Clerk user does not exist (deleted): Express's answers.
	if rec := w.get(auth.Merchant, "/api/merchant/v1/auth/session", w.id("ghost")); rec.Code != http.StatusUnauthorized ||
		!strings.Contains(rec.Body.String(), "MERCHANT_USER_NOT_FOUND") {
		t.Fatalf("ghost merchant: %d %s", rec.Code, rec.Body.String())
	}
	if rec := w.get(auth.Customer, "/api/customer/v1/auth/session", w.id("ghost")); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "CUSTOMER_ACCOUNT_PENDING") {
		t.Fatalf("ghost customer: %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookHealthReportsTheInbox(t *testing.T) {
	w := newHookWorld(t)
	w.clerk.setFail(true)
	id := w.id("h")
	wantStatus(t, w.deliver(auth.Customer, customerPath, w.svix("h1"), "user.created", clerkUser(id, w.email("h"), 1000, "")), http.StatusServiceUnavailable)
	wantStatus(t, w.post(auth.Customer, customerPath, w.svix("h2"), []byte("junk"), time.Now()), http.StatusOK)
	health, err := w.m.WebhookHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range health {
		if h.Realm != "customer" {
			continue
		}
		if h.LastReceived == nil || h.OldestUnprocessed == nil || h.Failures24h < 1 {
			t.Fatalf("customer health %+v", h)
		}
		return
	}
	t.Fatal("no customer row")
}
