package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
)

// Customer Management Part 1 on the real server: Clerk's webhooks and first
// requests create the customers, who then use their own routes, and admins the
// ERP's. Only Clerk's Backend API is a fake.

const (
	custMe      = "/api/customer/v1/me"
	custAdmin   = "/api/admin/v1/customers"
	custSupport = "help@example.test"
	internalWhy = "ZZ chargebacks on three cards"
)

type shoppers struct {
	*cfx
	customers *iamtest.Instance
	secret    string

	mu    sync.Mutex
	users map[string]obj // Clerk's
	calls []string       // what was asked of Clerk, method and path
	// clerk is how it answers: "" as it should, "down" 503, "proxy" a 404 that is not
	// Clerk's to everything, "lost" the same but only to a deletion.
	clerk string
	clock int64
}

func newShoppers(t *testing.T, pool ...string) *shoppers {
	t.Helper()
	s := &shoppers{cfx: newCfx(t, pool...), customers: iamtest.NewInstance("customer"), users: map[string]obj{}, clock: 1000,
		secret: "whsec_" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("c", 32)))}
	t.Cleanup(s.customers.Close)
	clerk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, r.Method+" "+r.URL.Path)
		if s.clerk == "down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if s.clerk == "proxy" || s.clerk == "lost" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<html>Not Found</html>`))
			return
		}
		user := strings.TrimPrefix(r.URL.Path, "/v1/users/")
		u, ok := s.users[user]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"code":"resource_not_found"}]}`))
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.users, user)
			u = obj{"id": user, "deleted": true}
		}
		_ = json.NewEncoder(w).Encode(u)
	}))
	t.Cleanup(clerk.Close)
	realms := map[auth.Audience]config.ClerkRealm{
		auth.Admin: {Issuer: s.admins.Issuer, JWKSURL: s.admins.JWKSURL(), AuthorizedParties: []string{origins[auth.Admin]}},
		auth.Customer: {Issuer: s.customers.Issuer, JWKSURL: s.customers.JWKSURL(), AuthorizedParties: []string{origins[auth.Customer]},
			SecretKey: fakeSecret('s'), WebhookSecret: s.secret},
	}
	s.m = newModules(Deps{Config: config.Config{Clerk: realms, InternalAPISecret: s.internal, ClerkAPIURL: clerk.URL, SupportEmail: custSupport},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: s.db})
	s.h = buildRouter(health.New(nil), s.m.authenticators(), s.m.enabled()).Handler()
	return s
}

// clerkSays sets a user at Clerk, as of now. An email starting with "?" is one Clerk
// has not verified; the first is the primary one.
func (s *shoppers) clerkSays(user, first, last string, emails ...string) obj {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock += 1000
	u := obj{"id": user, "object": "user", "first_name": nil, "last_name": nil, "updated_at": s.clock, "phone_numbers": []any{}, "primary_email_address_id": "idn_0_" + user}
	if first != "" {
		u["first_name"] = first
	}
	if last != "" {
		u["last_name"] = last
	}
	list := []obj{}
	for i, e := range emails {
		status := "verified"
		if strings.HasPrefix(e, "?") {
			e, status = e[1:], "unverified"
		}
		list = append(list, obj{"id": "idn_" + string(rune('0'+i)) + "_" + user, "email_address": e, "verification": obj{"status": status}})
	}
	u["email_addresses"] = list
	s.users[user] = u
	return u
}

func (s *shoppers) hook(svix, typ string, data obj) int {
	s.t.Helper()
	body, _ := json.Marshal(obj{"type": typ, "object": "event", "data": data, "timestamp": time.Now().UnixMilli()})
	h, err := iamtest.SignWebhook(s.secret, svix, time.Now(), body)
	if err != nil {
		s.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/webhooks/clerk/customer", strings.NewReader(string(body)))
	req.Header = h
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec.Code
}

// tell delivers what Clerk has of a user now.
func (s *shoppers) tell(user, typ string) {
	s.t.Helper()
	s.mu.Lock()
	u := s.users[user]
	s.mu.Unlock()
	if typ == "user.deleted" {
		s.mu.Lock()
		delete(s.users, user)
		s.mu.Unlock()
		u = obj{"id": user, "object": "user", "deleted": true}
	}
	if got := s.hook("msg_"+user+"_"+string(rune('a'+s.seq()%26))+time.Now().Format("150405.000000000"), typ, u); got != 200 {
		s.t.Fatalf("%s of %s: %d", typ, user, got)
	}
}

// joins is a customer who signed up, with the account they got.
func (s *shoppers) joins(user, first, last string, emails ...string) who {
	s.t.Helper()
	s.clerkSays(user, first, last, emails...)
	s.tell(user, "user.created")
	return s.as(user)
}

func (s *shoppers) as(user string) who {
	s.t.Helper()
	return who{token: s.customers.Token(user, origins[auth.Customer]), id: s.one(`SELECT "id" FROM "ConsumerAccount" WHERE "externalAuthId"=$1`, user)}
}

func (s *shoppers) row(w who, column string) string {
	s.t.Helper()
	return s.one(`SELECT COALESCE("`+column+`"::text, '-') FROM "ConsumerAccount" WHERE "id"=$1`, w.id)
}

func (s *shoppers) is(w who, status string) {
	s.t.Helper()
	if got := s.row(w, "status"); got != status {
		s.t.Fatalf("%s, want %s", got, status)
	}
}

func (s *shoppers) get(w who, path string) obj {
	s.t.Helper()
	return s.want(s.call(w, "GET", path, nil), 200, "").data
}

func (s *shoppers) boss() who {
	s.t.Helper()
	return s.admin("", iam.PermCustomersProfilesRead, iam.PermCustomersAccountsSuspend, iam.PermCustomersAccountsReinstate, iam.PermCustomersAccountsClose)
}

func (s *shoppers) suspend(boss, w who) {
	s.t.Helper()
	s.want(s.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/suspend", obj{"reason": internalWhy}), 200, "")
}

func (s *shoppers) reinstate(boss, w who) obj {
	s.t.Helper()
	return s.want(s.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/reinstate", nil), 200, "").data
}

// ─── Provisioning and names ──────────────────────────────────────────────────

func TestCustomerNamesComeFromClerkOnce(t *testing.T) {
	s := newShoppers(t)
	ada := s.joins("u_ada", " Ada ", "Lovelace", "Ada@Example.test")
	if s.row(ada, "firstName") != "Ada" || s.row(ada, "lastName") != "Lovelace" || s.row(ada, "fullName") != "-" || s.row(ada, "emailVerified") != "true" {
		t.Fatal("not as Clerk has them")
	}
	// A social provider that gave one name, or none, still makes an account that works.
	one, none := s.joins("u_one", "Cher", "", "cher@example.test"), s.joins("u_none", "", "", "none@example.test")
	if s.row(one, "firstName") != "Cher" || s.row(one, "lastName") != "-" || s.row(none, "firstName") != "-" {
		t.Fatal("a missing name was made up")
	}
	if me := s.get(none, custMe); me["firstName"] != nil || me["status"] != "ACTIVE" {
		t.Fatalf("%v", me)
	}
	// Clerk's later names are not DailyBread's; its email is.
	s.clerkSays("u_ada", "Augusta", "King", "ada2@example.test")
	s.tell("u_ada", "user.updated")
	if s.row(ada, "firstName") != "Ada" || s.row(ada, "lastName") != "Lovelace" || s.row(ada, "email") != "ada2@example.test" {
		t.Fatal("user.updated changed the name, or not the email")
	}
	// The same event twice, and an old one late, change nothing.
	old := s.clerkSays("u_old", "Old", "Name", "v1@example.test")
	s.clerkSays("u_old", "New", "Name", "v2@example.test")
	s.tell("u_old", "user.created")
	for range 2 {
		if got := s.hook("msg_late", "user.updated", old); got != 200 {
			t.Fatal(got)
		}
	}
	if w := s.as("u_old"); s.row(w, "email") != "v2@example.test" || s.row(w, "firstName") != "New" {
		t.Fatal("a stale event won")
	}
	if n := s.count(`SELECT count(*) FROM "ConsumerAccount"`); n != 4 {
		t.Fatalf("%d accounts", n)
	}
}

func TestCustomerIsCreatedOnceByConcurrentFirstRequests(t *testing.T) {
	s := newShoppers(t)
	u := s.clerkSays("u_race", "Ray", "Ce", "race@example.test")
	token := who{token: s.customers.Token("u_race", origins[auth.Customer])}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			if i%2 == 0 {
				if r := s.call(token, "GET", custMe, nil); r.status != 200 {
					t.Errorf("%d %s", r.status, r.raw)
				}
			} else if got := s.hook("msg_race_"+string(rune('a'+i)), "user.created", u); got != 200 {
				t.Errorf("webhook: %d", got)
			}
		})
	}
	wg.Wait()
	if n := s.count(`SELECT count(*) FROM "ConsumerAccount"`); n != 1 {
		t.Fatalf("%d accounts", n)
	}
}

// ─── Their own profile ───────────────────────────────────────────────────────

func TestCustomerProfile(t *testing.T) {
	s := newShoppers(t)
	ada, bob := s.joins("u_ada", "", "", "ada@example.test"), s.joins("u_bob", "Bob", "Ross", "bob@example.test")
	me := s.get(ada, custMe)
	patch := func(w who, seen obj, body obj) res {
		return s.call(w, "PATCH", custMe, with(body, obj{"expectedUpdatedAt": seen["updatedAt"]}))
	}
	saved := s.want(patch(ada, me, obj{"firstName": "  Ada ", "lastName": "Lovelace", "phone": "+254 (700) 000-001"}), 200, "").data
	if saved["firstName"] != "Ada" || saved["lastName"] != "Lovelace" || saved["phone"] != "+254700000001" || saved["email"] != "ada@example.test" {
		t.Fatalf("%v", saved)
	}
	if _, says := saved["phoneVerified"]; says {
		t.Fatal("the phone is claimed to be verified")
	}
	// Nobody else's, whatever the body says.
	s.want(patch(ada, saved, obj{"id": bob.id, "email": "x@example.test", "status": "DELETED", "firstName": "Ada B"}), 200, "")
	if s.row(bob, "firstName") != "Bob" || s.row(ada, "email") != "ada@example.test" || s.row(ada, "status") != "ACTIVE" {
		t.Fatal("wrote more than the profile")
	}
	s.want(patch(ada, saved, obj{"firstName": "Stale"}), 409, "PROFILE_CHANGED")
	me = s.get(ada, custMe)
	for _, bad := range []obj{{"firstName": strings.Repeat("a", 61)}, {"firstName": "A\u0000b"}, {"lastName": "123"}, {"phone": "0700000001"}, {"phone": "+0700000001"}, {"phone": "+254 seven"}, {"firstName": 7}} {
		s.want(patch(ada, me, bad), 400, "VALIDATION_ERROR")
	}
	s.want(patch(ada, me, obj{}), 400, "NO_CHANGES")
	s.want(s.call(ada, "PATCH", custMe, obj{"firstName": "Ada"}), 400, "MISSING_FIELDS")
	s.want(s.call(who{}, "GET", custMe, nil), 401, "MISSING_TOKEN")
	// Names from any script, and clearing: neither name is ever required.
	me = s.want(patch(ada, me, obj{"firstName": "José María", "lastName": nil, "phone": ""}), 200, "").data
	if me["firstName"] != "José María" || me["lastName"] != nil || me["phone"] != nil {
		t.Fatalf("%v", me)
	}
	// A number from before there was a rule stays until it is changed.
	s.exec(`UPDATE "ConsumerAccount" SET "phone"='0700 1' WHERE "id"=$1`, ada.id)
	me = s.want(patch(ada, me, obj{"phone": "0700 1", "lastName": "L"}), 200, "").data
	if me["phone"] != "0700 1" {
		t.Fatalf("%v", me)
	}
	// The audit says who and which fields, and none of what they said.
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.profile_updated' AND "consumerAccountId"=$1 AND "entityId"=$1 AND "adminUserId" IS NULL`, ada.id); n != 4 {
		t.Fatalf("%d audit rows", n)
	}
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE concat("changes"::text,"metadata"::text) ~* '(ada|lovelace|254700|example)'`); n != 0 {
		t.Fatal("personal data in the audit log")
	}
}

// ─── Suspension ──────────────────────────────────────────────────────────────

func TestSuspendedCustomerIsRefusedEverywhere(t *testing.T) {
	s := newShoppers(t)
	boss, ada, gone := s.boss(), s.joins("u_ada", "Ada", "L", "ada@example.test"), s.joins("u_gone", "", "", "gone@example.test")
	path := custAdmin + "/accounts/" + ada.id
	s.want(s.call(boss, "POST", path+"/suspend", obj{"reason": "  "}), 400, "REASON_REQUIRED")
	s.want(s.call(boss, "POST", path+"/reinstate", nil), 400, "NOT_SUSPENDED")
	s.mu.Lock()
	s.calls = nil
	s.mu.Unlock()
	s.suspend(boss, ada)
	s.want(s.call(boss, "POST", path+"/suspend", obj{"reason": "again"}), 400, "ALREADY_SUSPENDED")

	for _, req := range [][2]string{{"GET", custMe}, {"PATCH", custMe}, {"GET", "/api/customer/v1/auth/session"}} {
		r := s.want(s.call(ada, req[0], req[1], obj{"firstName": "X"}), 403, "CUSTOMER_SUSPENDED")
		if !strings.Contains(r.raw, "suspended") || !strings.Contains(r.raw, custSupport) || strings.Contains(r.raw, "chargeback") {
			t.Fatalf("%s", r.raw)
		}
	}
	// Clerk goes on telling us of them, and does not let them back in.
	s.clerkSays("u_ada", "Ada", "L", "ada-new@example.test")
	s.tell("u_ada", "user.updated")
	s.is(ada, "SUSPENDED")
	if s.row(ada, "email") != "ada-new@example.test" || s.row(ada, "suspendedEmail") != "ada@example.test" {
		t.Fatal("the webhook was not processed, or the recorded email moved")
	}
	// Clerk was never told: no ban, no session revoked.
	s.mu.Lock()
	for _, c := range s.calls {
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("Clerk was asked to %s", c)
		}
	}
	s.mu.Unlock()
	// Deleted is not suspended.
	s.tell("u_gone", "user.deleted")
	if r := s.want(s.call(gone, "GET", custMe, nil), 403, "CUSTOMER_DELETED"); strings.Contains(r.raw, "suspend") {
		t.Fatalf("%s", r.raw)
	}
	s.want(s.call(boss, "POST", custAdmin+"/accounts/"+gone.id+"/suspend", obj{"reason": "x"}), 409, "CUSTOMER_DELETED")
	s.want(s.call(boss, "POST", custAdmin+"/accounts/"+gone.id+"/reinstate", nil), 400, "NOT_SUSPENDED")

	// Admins see why, who and when; reinstated, the customer is back.
	d := s.get(boss, path)
	if d["suspensionReason"] != internalWhy || d["holdsBackNewAccounts"] != true || d["capabilities"].(obj)["canReinstate"] != true || d["capabilities"].(obj)["canSuspend"] != false {
		t.Fatalf("%v", d)
	}
	d = s.reinstate(boss, ada)
	if d["status"] != "ACTIVE" || d["suspensionReason"] != nil || d["holdsBackNewAccounts"] != false {
		t.Fatalf("%v", d)
	}
	s.get(ada, custMe)
	events := list(s.get(boss, path+"/history"), "events")
	if len(events) != 2 || events[0]["action"] != "customer_account.reinstated" || events[1]["reason"] != internalWhy ||
		events[1]["actor"].(obj)["type"] != "ADMIN" || events[1]["actor"].(obj)["name"] == nil {
		t.Fatalf("%v", events)
	}
}

// ─── Coming back ─────────────────────────────────────────────────────────────

func TestSuspendedCustomerComingBack(t *testing.T) {
	s := newShoppers(t)
	boss := s.boss()
	leaves := func(user, email string) who { // suspended, then deletes themselves at Clerk
		s.t.Helper()
		w := s.joins(user, "Sam", "Smith", email)
		s.exec(`UPDATE "ConsumerAccount" SET "phone"='+254700000009' WHERE "id"=$1`, w.id)
		s.exec(`INSERT INTO "ConsumerAddress" ("consumerAccountId","addressLine1","city","countryId","latitude","longitude") VALUES ($1,'1 Way','X',$2,1,1)`, w.id, s.country)
		s.suspend(boss, w)
		s.tell(user, "user.deleted")
		return w
	}
	first := leaves("u_a", "a@example.test")
	s.is(first, "DELETED")

	// The same verified email: suspended from the start, and nothing brought along.
	back := s.joins("u_b", "", "", "A@example.test")
	s.is(back, "SUSPENDED")
	r := s.want(s.call(back, "GET", custMe, nil), 403, "CUSTOMER_SUSPENDED")
	if strings.Contains(r.raw, "verified email") || strings.Contains(r.raw, first.id) {
		t.Fatalf("%s", r.raw)
	}
	if s.row(back, "recreatedFromId") != first.id || s.row(back, "firstName") != "-" || s.row(back, "phone") != "-" ||
		s.count(`SELECT count(*) FROM "ConsumerAddress" WHERE "consumerAccountId"=$1`, back.id) != 0 {
		t.Fatal("not linked, or personal data was copied")
	}
	d := s.get(boss, custAdmin+"/accounts/"+back.id)
	if d["recreatedFrom"].(obj)["id"] != first.id || list(s.get(boss, custAdmin+"/accounts/"+first.id), "recreatedAs")[0]["id"] != back.id {
		t.Fatalf("%v", d)
	}
	// Told again, nothing more happens.
	s.clerkSays("u_b", "", "", "a@example.test")
	s.tell("u_b", "user.updated")
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.suspended_on_return' AND "entityId"=$1 AND "consumerAccountId" IS NULL`, back.id); n != 1 {
		t.Fatalf("%d audit rows", n)
	}
	// Round again: the account that was held back holds the next one back too.
	s.tell("u_b", "user.deleted")
	again := s.joins("u_c", "", "", "a@example.test")
	s.is(again, "SUSPENDED")
	// Reinstated, the whole line lets go: Clerk's next word does not suspend them, nor
	// anybody who comes after.
	s.reinstate(boss, again)
	s.clerkSays("u_c", "Sam", "S", "a@example.test")
	s.tell("u_c", "user.updated")
	s.is(again, "ACTIVE")
	s.is(first, "DELETED")
	s.tell("u_c", "user.deleted")
	s.is(s.joins("u_d", "", "", "a@example.test"), "ACTIVE")

	// An email nobody has verified matches nobody, until it is verified.
	leaves("u_e", "e@example.test")
	late := s.joins("u_f", "", "", "?e@example.test")
	s.is(late, "ACTIVE")
	s.clerkSays("u_f", "", "", "e@example.test")
	s.tell("u_f", "user.updated")
	s.is(late, "SUSPENDED")
	// Nor does an email that was not verified when the account was suspended.
	leaves("u_g", "?g@example.test")
	s.is(s.joins("u_h", "", "", "g@example.test"), "ACTIVE")

	// A second verified address counts, on a new account; an account that was there
	// before the suspension is somebody's own.
	before := s.joins("u_before", "", "", "before@example.test")
	time.Sleep(5 * time.Millisecond)
	leaves("u_i", "i@example.test")
	s.is(s.joins("u_j", "", "", "j@example.test", "i@example.test"), "SUSPENDED")
	s.clerkSays("u_before", "", "", "before@example.test", "i@example.test")
	s.tell("u_before", "user.updated")
	s.is(before, "ACTIVE")

	// Reinstating the original lifts what it held back, deleted as it is.
	k := leaves("u_k", "k@example.test")
	if d := s.reinstate(boss, k); d["status"] != "DELETED" || d["holdsBackNewAccounts"] != false {
		t.Fatalf("%v", d)
	}
	s.is(s.joins("u_l", "", "", "k@example.test"), "ACTIVE")
}

// Clerk's events may come in any order, and more than once at the same time.
func TestSuspendedCustomerComingBackOutOfOrder(t *testing.T) {
	s := newShoppers(t)
	boss := s.boss()
	old := s.joins("u_old", "", "", "o@example.test")
	s.suspend(boss, old)
	// Gone at Clerk, whose user.deleted has not arrived when the new one does.
	s.mu.Lock()
	delete(s.users, "u_old")
	s.mu.Unlock()
	u := s.clerkSays("u_new", "", "", "o@example.test")
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			if i%2 == 0 {
				s.call(who{token: s.customers.Token("u_new", origins[auth.Customer])}, "GET", custMe, nil)
			} else {
				s.hook("msg_ooo_"+string(rune('a'+i)), "user.created", u)
			}
		})
	}
	wg.Wait()
	s.tell("u_new", "user.created")
	fresh := s.as("u_new")
	s.is(fresh, "SUSPENDED")
	s.is(old, "DELETED")
	s.tell("u_old", "user.deleted")
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.suspended_on_return'`); n != 1 {
		t.Fatalf("%d audit rows", n)
	}
}

// Suspending, reinstating and Clerk's updates at once: each waits for the other,
// none is lost and nothing deadlocks.
func TestStandingUnderConcurrency(t *testing.T) {
	s := newShoppers(t)
	boss := s.boss()
	a := s.joins("u_a", "", "", "a@example.test")
	s.suspend(boss, a)
	s.tell("u_a", "user.deleted")
	b := s.joins("u_b", "", "", "a@example.test")
	var wg sync.WaitGroup
	for i := range 12 {
		u := s.clerkSays("u_b", "", "", "a@example.test")
		wg.Go(func() {
			switch i % 3 {
			case 0:
				if got := s.hook("msg_x_"+string(rune('a'+i)), "user.updated", u); got != 200 {
					t.Errorf("webhook: %d", got)
				}
			case 1:
				if r := s.call(boss, "POST", custAdmin+"/accounts/"+b.id+"/reinstate", nil); r.status >= 500 {
					t.Errorf("reinstate: %d %s", r.status, r.raw)
				}
			default:
				if r := s.call(boss, "POST", custAdmin+"/accounts/"+b.id+"/suspend", obj{"reason": "x"}); r.status >= 500 {
					t.Errorf("suspend: %d %s", r.status, r.raw)
				}
			}
		})
	}
	wg.Wait()
	// The row and its audit trail agree on how it ended.
	last := s.one(`SELECT "changes"->'after'->>'status' FROM "AuditLog" WHERE "entityId"=$1 AND "changes"->'after' ? 'status' ORDER BY "createdAt" DESC, "id" LIMIT 1`, b.id)
	ups := s.count(`SELECT count(*) FILTER (WHERE "changes"->'after'->>'status'='SUSPENDED') - count(*) FILTER (WHERE "changes"->'after'->>'status'='ACTIVE') FROM "AuditLog" WHERE "entityId"=$1`, b.id)
	if status := s.row(b, "status"); (status == "SUSPENDED") != (ups == 1) {
		t.Fatalf("%s, but the audit ends %s with %d more suspensions than reinstatements", status, last, ups)
	}
}

// ─── The ERP ─────────────────────────────────────────────────────────────────

func TestAdminsSeeCustomersWhereTheyAre(t *testing.T) {
	s := newShoppers(t)
	read := iam.PermCustomersProfilesRead
	area := func(country string, lng int) string {
		return s.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
			VALUES ($1,'ZZ '||$2,'ZZ '||$2,'zz-'||$2,'Africa/Nairobi',$3,now()) RETURNING "id"`, country, itoa(s.seq()),
			strings.NewReplacer("W", itoa(lng), "E", itoa(lng+1)).Replace(`{"type":"Polygon","coordinates":[[[W,-2],[E,-2],[E,-1],[W,-1],[W,-2]]]}`))
	}
	here, there, abroad := area(s.country, 36), area(s.country, 30), area(s.elsewhere, 10)
	market := func(areaID string, keys ...iam.PermissionKey) who {
		a := s.admin(s.country, keys...)
		s.exec(`UPDATE "AdminUserScope" SET "scopeType"='MARKET', "marketplaceAreaId"=$2 WHERE "adminUserId"=$1`, a.id, areaID)
		return a
	}
	address := func(w who, country string, lng float64) {
		s.exec(`INSERT INTO "ConsumerAddress" ("consumerAccountId","addressLine1","city","countryId","latitude","longitude") VALUES ($1,'1 Way','X',$2,-1.5,$3)`, w.id, country, lng)
	}
	chose := func(w who, areaID string) {
		s.exec(`INSERT INTO "ConsumerMarket" ("consumerAccountId","marketplaceAreaId","chosenAt") VALUES ($1,$2,now())`, w.id, areaID)
	}
	nobody := s.joins("u_nobody", "No", "Body", "nobody@example.test") // no address, no market
	s.exec(`UPDATE "ConsumerAccount" SET "phone"='+254700000111' WHERE "id"=$1`, nobody.id)
	// A market they only looked at, kept from when that was recorded, shows them to nobody.
	s.exec(`INSERT INTO "ConsumerMarket" ("consumerAccountId","marketplaceAreaId") VALUES ($1,$2)`, nobody.id, here)
	pinned := s.joins("u_pinned", "Pin", "Ned", "pinned@example.test") // an address in here, not chosen
	address(pinned, s.country, 36.5)
	chooser := s.joins("u_chooser", "", "", "chooser@example.test") // chose there, no address
	chose(chooser, there)
	far := s.joins("u_far", "Far", "Away", "far@example.test")
	address(far, s.elsewhere, 10.5)
	chose(far, abroad)
	both := s.joins("u_both", "Bo", "Th", "both@example.test")
	address(both, s.elsewhere, 10.5)
	chose(both, here)

	global, country, mine := s.admin("", read), s.admin(s.country, read), market(here, read)
	sees := func(w who, query string, want ...who) {
		t.Helper()
		p := s.get(w, custAdmin+"/accounts"+query)
		got, ids := []string{}, []string{}
		for _, c := range list(p, "customers") {
			got = append(got, id(c))
		}
		for _, x := range want {
			ids = append(ids, x.id)
		}
		slices.Sort(got)
		slices.Sort(ids)
		if !slices.Equal(got, ids) || p["total"] != float64(len(ids)) {
			t.Fatalf("%s: %v of %v, want %v", query, got, p["total"], ids)
		}
	}
	sees(global, "", nobody, pinned, chooser, far, both)
	sees(country, "", pinned, chooser, both)
	sees(mine, "", pinned, both)
	// A search looks nowhere else, for a whole email as for a part; and a wildcard is a character.
	for _, q := range []string{"far@example.test", "nobody@example.test", "+254700000111", "Away", "%25", "_"} {
		sees(country, "?search="+strings.ReplaceAll(q, "+", "%2B"))
		sees(mine, "?search="+strings.ReplaceAll(q, "+", "%2B"))
	}
	sees(country, "?search=PIN+ned", pinned)
	sees(country, "?name=incomplete", chooser)
	if n := s.get(mine, custAdmin+"/summary"); n["active"] != 2.0 || s.get(global, custAdmin+"/summary")["nameIncomplete"] != 1.0 {
		t.Fatalf("%v", n)
	}
	s.want(s.call(global, "GET", custAdmin+"/accounts?status=x", nil), 400, "VALIDATION_ERROR")

	open := func(w who, c who, status int) {
		t.Helper()
		for _, p := range []string{"", "/history"} {
			s.want(s.call(w, "GET", custAdmin+"/accounts/"+c.id+p, nil), status, map[int]string{404: "NOT_FOUND"}[status])
		}
	}
	open(global, nobody, 200)
	open(country, nobody, 404)
	open(country, far, 404)
	open(country, chooser, 200)
	open(mine, chooser, 404)
	open(mine, pinned, 200)
	// Only the markets the admin has are named.
	chose(both, abroad)
	// So is how many addresses there are: those elsewhere are not hinted at.
	address(both, s.country, 30.5)
	address(both, s.country, 36.5)
	address(both, s.country, 50) // in a market that closed, or none
	in := func(w who, addresses float64, markets ...string) {
		t.Helper()
		d, got := s.get(w, custAdmin+"/accounts/"+both.id), []string{}
		for _, m := range list(d, "markets") {
			got = append(got, id(m))
		}
		slices.Sort(got)
		slices.Sort(markets)
		if d["savedAddressCount"] != addresses || !slices.Equal(got, markets) {
			t.Fatalf("%v addresses in %v, want %v in %v", d["savedAddressCount"], got, addresses, markets)
		}
		if raw, _ := json.Marshal(d); strings.Contains(string(raw), "1 Way") || strings.Contains(string(raw), "latitude") {
			t.Fatalf("an address is shown: %s", raw)
		}
	}
	in(mine, 1, here)
	in(country, 3, here, there)
	in(global, 4, here, there, abroad)
	s.want(s.call(s.admin("", iam.PermMerchantsAccountsRead), "GET", custAdmin+"/accounts", nil), 403, "FORBIDDEN")

	// Somebody got in touch: exactly them, whoever they are, and it is on record.
	find := func(w who, body obj) []obj {
		t.Helper()
		return list(s.want(s.call(w, "POST", custAdmin+"/lookup", body), 200, "").data, "customers")
	}
	if f := find(mine, obj{"email": " Far@example.test "}); len(f) != 1 || id(f[0]) != far.id || f[0]["inReach"] != false || f[0]["suspensionReason"] != nil {
		t.Fatalf("%v", f)
	}
	if f := find(mine, obj{"phone": "+254 700 000 111"}); len(f) != 1 || id(f[0]) != nobody.id {
		t.Fatalf("%v", f)
	}
	if f := find(mine, obj{"email": "pinned@example.test"}); f[0]["inReach"] != true {
		t.Fatalf("%v", f)
	}
	if len(find(mine, obj{"email": "far@example.tes"})) != 0 || len(find(mine, obj{"phone": "+25470000011"})) != 0 {
		t.Fatal("a part of an email or a number found somebody")
	}
	for _, bad := range []obj{{}, {"email": "far"}, {"email": "@example.test"}, {"phone": "700000111"}, {"email": "far@example.test", "phone": "+254700000111"}} {
		s.want(s.call(mine, "POST", custAdmin+"/lookup", bad), 400, "VALIDATION_ERROR")
	}
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.looked_up' AND "adminUserId"=$1`, mine.id); n != 5 {
		t.Fatalf("%d lookups on record, want 5", n)
	}
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.looked_up' AND "metadata"::text ~ '(example|254)'`); n != 0 {
		t.Fatal("what was asked is in the audit log")
	}
	open(mine, far, 404) // looking somebody up opens nothing

	// Suspending is a global decision, whatever the keys.
	keys := []iam.PermissionKey{read, iam.PermCustomersAccountsSuspend, iam.PermCustomersAccountsReinstate, iam.PermCustomersAccountsClose}
	for _, w := range []who{s.admin(s.country, keys...), market(here, keys...)} {
		for _, act := range []string{"/suspend", "/reinstate", "/close"} {
			s.want(s.call(w, "POST", custAdmin+"/accounts/"+pinned.id+act, obj{"reason": "x"}), 403, "CUSTOMER_SCOPE_FORBIDDEN")
			s.want(s.call(w, "POST", custAdmin+"/accounts/"+far.id+act, obj{"reason": "x"}), 404, "NOT_FOUND")
		}
		if c := s.get(w, custAdmin+"/accounts/"+pinned.id)["capabilities"].(obj); c["canSuspend"] != false || c["canReinstate"] != false || c["canClose"] != false {
			t.Fatalf("%v", c)
		}
	}
	s.want(s.call(global, "POST", custAdmin+"/accounts/"+pinned.id+"/suspend", obj{"reason": "x"}), 403, "FORBIDDEN")
	s.want(s.call(global, "POST", custAdmin+"/accounts/"+pinned.id+"/close", obj{"reason": "x"}), 403, "FORBIDDEN")
	s.is(pinned, "ACTIVE")

	// A deleted account is a global admin's to see.
	s.tell("u_pinned", "user.deleted")
	open(country, pinned, 404)
	sees(country, "?status=all", chooser, both)
	sees(global, "?status=DELETED", pinned)
	sees(global, "?status=all&name=incomplete", chooser) // there is nobody to complete a closed one
	if _, told := s.get(country, custAdmin+"/summary")["signInRemovalsPending"]; told {
		t.Fatal("a country's admin is told of closed accounts")
	}
	sees(global, "", nobody, chooser, far, both)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// ─── Names kept as one string ────────────────────────────────────────────────

func TestNamesAreToldApartOnlyWhenClerkSaysSo(t *testing.T) {
	s := newShoppers(t)
	kept := func(user, full string) who { // as accounts were written before
		id := s.one(`INSERT INTO "ConsumerAccount" ("externalAuthId","email","fullName") VALUES ($1,$1||'@example.test',$2) RETURNING "id"`, user, full)
		return who{id: id}
	}
	same, three, renamed, hooked := kept("u_same", "Ada Lovelace"), kept("u_three", "Mary Ann Lee"), kept("u_renamed", "Old Name"), kept("u_hooked", "Hook Ed")
	odd, gone, given := kept("u_odd", "Mary Ann Lee"), kept("u_gone", "Who Knows"), kept("u_given", "Their Old")
	s.exec(`UPDATE "ConsumerAccount" SET "firstName"='Their', "lastName"='Own' WHERE "id"=$1`, given.id)
	s.clerkSays("u_same", "Ada", "Lovelace", "u_same@example.test")
	s.clerkSays("u_three", "Mary Ann", "Lee", "?u_three@example.test")
	s.clerkSays("u_renamed", "New", "Name", "u_renamed@example.test")
	s.clerkSays("u_odd", "Mary Ann", "Lee", "u_odd@example.test")
	s.clerkSays("u_given", "Their", "Old", "u_given@example.test")
	// What Clerk sent when they signed up counts too, but two answers are none.
	hook := func(user, first, last string) {
		s.exec(`INSERT INTO "ClerkWebhookEvent" ("svixId","realm","type","clerkUserId","payload","status") VALUES ('msg_'||$1,'customer','user.created',$1,
			jsonb_build_object('data',jsonb_build_object('first_name',$2::text,'last_name',$3::text)),'processed')`, user, first, last)
	}
	hook("u_hooked", "Hook", "Ed")
	hook("u_odd", "Mary", "Ann Lee")

	ctx := context.Background()
	dry, err := s.m.customer.ImportNames(ctx, s.m.iam.CustomerNamesFromClerk, false)
	if err != nil || dry.Accounts != 7 || dry.Split != 3 || dry.Already != 1 || dry.Incomplete != 3 || dry.Unasked != 0 {
		t.Fatalf("%+v %v", dry, err)
	}
	if s.count(`SELECT count(*) FROM "ConsumerAccount" WHERE "firstName" IS NOT NULL OR "emailVerified"`) != 1 {
		t.Fatal("a dry run wrote")
	}
	for run := range 2 {
		got, err := s.m.customer.ImportNames(ctx, s.m.iam.CustomerNamesFromClerk, true)
		if err != nil || got.Split != []int{3, 0}[run] {
			t.Fatalf("%+v %v", got, err)
		}
	}
	for w, want := range map[who]string{same: "Ada|Lovelace|Ada Lovelace|true", three: "Mary Ann|Lee|Mary Ann Lee|false", hooked: "Hook|Ed|Hook Ed|false",
		renamed: "-|-|Old Name|true", odd: "-|-|Mary Ann Lee|true", gone: "-|-|Who Knows|false", given: "Their|Own|Their Old|true"} {
		if got := s.row(w, "firstName") + "|" + s.row(w, "lastName") + "|" + s.row(w, "fullName") + "|" + s.row(w, "emailVerified"); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	if n := s.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.names_imported'`); n != 3 {
		t.Fatalf("%d audit rows", n)
	}
}
