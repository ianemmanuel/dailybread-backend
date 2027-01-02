package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// Customer Management Part 3 on the real server and a real database: closing an account,
// by whoever closes it, and what is left of it. Only Clerk's Backend API is a fake.

const custClose = custMe + "/close"

var understood = obj{"acknowledged": true}

// signedIn is the customer with a token that says this of when they last proved it is them.
func (s *shoppers) signedIn(w who, fva any) who {
	s.t.Helper()
	claims := s.customers.Claims(s.row(w, "externalAuthId"), origins[auth.Customer])
	if claims["fva"] = fva; fva == nil {
		delete(claims, "fva")
	}
	w.token = s.customers.Sign(claims, nil)
	return w
}

func (s *shoppers) clerkIs(how string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clerk = how
}

func (s *shoppers) atClerk(user string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.users[user]
	return ok
}

// worker is the outbox's worker, with everything that waits due now.
func (s *shoppers) worker() {
	s.t.Helper()
	s.exec(`UPDATE "OutboxMessage" SET "nextAttemptAt" = now() - interval '1 second' WHERE "processedAt" IS NULL AND "failedAt" IS NULL`)
	if _, err := s.m.outbox.RunOnce(context.Background()); err != nil {
		s.t.Fatal(err)
	}
}

// mentions are the tables with a row that says any of these, wherever in the database.
func (s *shoppers) mentions(any ...string) []string {
	s.t.Helper()
	ctx := context.Background()
	rows, err := s.db.Query(ctx, `SELECT "table_name" FROM information_schema.tables WHERE "table_schema"='public' AND "table_type"='BASE TABLE' ORDER BY 1`)
	if err != nil {
		s.t.Fatal(err)
	}
	tables := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			s.t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	if len(tables) < 50 {
		s.t.Fatalf("only %d tables: looked in the wrong place", len(tables))
	}
	found := []string{}
	for _, n := range tables {
		if s.count(`SELECT count(*) FROM "`+n+`" x WHERE x::text ~* $1`, strings.Join(any, "|")) > 0 {
			found = append(found, n)
		}
	}
	return found
}

// lived is a customer with something in every place that says who they are, all of it
// with "zelda" in it or "700555".
func (m *movers) lived(user string) who {
	m.t.Helper()
	w := m.joins(user, "Zelda", "Zeldason", user+"-zelda@example.test")
	m.exec(`UPDATE "ConsumerAccount" SET "phone"='+254700555000', "fullName"='Zelda Zeldason' WHERE "id"=$1`, w.id)
	m.save(w, home(36.5, obj{"label": "zelda's", "addressLine1": "Zelda Street", "deliveryInstructions": "Ask for Zelda"}))
	m.save(w, home(30.5, obj{"addressLine1": "Zelda Road"}))
	m.choose(w, "abroad", nil)
	// As the inbox kept events before Part 3.
	m.exec(`INSERT INTO "ClerkWebhookEvent" ("svixId","realm","type","clerkUserId","payload","status") VALUES ('msg_was_'||$1,'customer','user.created',$1,
		jsonb_build_object('data',jsonb_build_object('first_name','Zelda')),'processed')`, user)
	return w
}

var zelda = []string{"zelda", "700555"}

// erased checks that nothing anywhere says who it was, but what a suspension keeps.
func (m *movers) erased(w who, user string, but ...string) {
	m.t.Helper()
	if got := m.mentions(zelda...); !slices.Equal(got, but) {
		m.t.Fatalf("still says who it was: %v, want %v", got, but)
	}
	for _, c := range []string{"email", "firstName", "lastName", "fullName", "phone"} {
		if got := m.row(w, c); got != "-" {
			m.t.Fatalf("%s is %q", c, got)
		}
	}
	if m.row(w, "status") != "DELETED" || m.row(w, "deletedAt") == "-" || m.row(w, "externalAuthId") != user || m.row(w, "emailVerified") != "false" {
		m.t.Fatal("not closed as it should be")
	}
	if n := m.count(`SELECT (SELECT count(*) FROM "ConsumerAddress" WHERE "consumerAccountId"=$1)+(SELECT count(*) FROM "ConsumerMarket" WHERE "consumerAccountId"=$1)`, w.id); n != 0 {
		m.t.Fatalf("%d addresses and markets left", n)
	}
	if n := m.count(`SELECT count(*) FROM "ClerkWebhookEvent" WHERE "clerkUserId"=$1 AND "payload"<>'{}'`, user); n != 0 {
		m.t.Fatalf("%d events still say something", n)
	}
	if n := m.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.closed' AND "entityId"=$1`, w.id); n != 1 {
		m.t.Fatalf("%d closures on record, want 1", n)
	}
}

// ─── Every way an account is closed ──────────────────────────────────────────

func TestClosingErasesWhoeverItWas(t *testing.T) {
	for _, c := range []struct {
		cause, actor string
		asked        bool // for the sign-in to be deleted
		close        func(m *movers, w who)
	}{
		{"CUSTOMER", "CUSTOMER", true, func(m *movers, w who) {
			m.want(m.call(w, "POST", custClose, understood), 200, "")
		}},
		{"SUPPORT", "ADMIN", true, func(m *movers, w who) {
			d := m.want(m.call(m.boss(), "POST", custAdmin+"/accounts/"+w.id+"/close", obj{"reason": " Asked by phone "}), 200, "").data
			if d["status"] != "DELETED" || d["email"] != nil {
				m.t.Fatalf("%v", d)
			}
		}},
		{"CLERK", "SYSTEM", false, func(m *movers, _ who) { m.tell("u_z", "user.deleted") }},
		{"EMAIL_RELEASED", "SYSTEM", false, func(m *movers, _ who) {
			m.mu.Lock()
			delete(m.users, "u_z") // and nobody told us
			m.mu.Unlock()
			heir := m.joins("u_heir", "", "", "u_z-zelda@example.test")
			m.is(heir, "ACTIVE")
			m.exec(`DELETE FROM "ConsumerAccount" WHERE "id"=$1`, heir.id) // the email is now theirs, so out of the way
		}},
	} {
		t.Run(c.cause, func(t *testing.T) {
			m := newMovers(t)
			w, other := m.lived("u_z"), m.joins("u_other", "Other", "One", "other@example.test")
			m.save(other, home(36.5))
			m.exec(`INSERT INTO "ClerkWebhookEvent" ("svixId","realm","type","clerkUserId","payload") VALUES ('msg_o','customer','user.created','u_other','{"a":1}'), ('msg_m','merchant','user.created','u_z','{"a":1}')`)
			if got := m.mentions(zelda...); !slices.Equal(got, []string{"ClerkWebhookEvent", "ConsumerAccount", "ConsumerAddress"}) {
				t.Fatalf("the check looks in %v", got)
			}
			c.close(m, w)
			if m.one(`DELETE FROM "ClerkWebhookEvent" WHERE "svixId"='msg_m' RETURNING "payload"::text`) != `{"a": 1}` {
				t.Fatal("erased what another realm's Clerk sent")
			}
			m.erased(w, "u_z")
			// Nobody else's.
			if m.row(other, "email") != "other@example.test" || m.count(`SELECT count(*) FROM "ConsumerAddress"`) != 1 || m.count(`SELECT count(*) FROM "ClerkWebhookEvent" WHERE "payload"='{"a":1}'`) != 1 {
				t.Fatal("erased somebody else")
			}
			m.want(m.call(w, "GET", custMe, nil), 403, "CUSTOMER_DELETED")
			// On record: who, and why.
			boss := m.boss()
			d := m.get(boss, custAdmin+"/accounts/"+w.id)
			how := d["closure"].(obj)
			if how["cause"] != c.cause || how["signIn"] != "REMOVED" || d["capabilities"].(obj)["canClose"] != false || d["capabilities"].(obj)["canSuspend"] != false {
				t.Fatalf("%v", d)
			}
			e := list(m.get(boss, custAdmin+"/accounts/"+w.id+"/history"), "events")[0]
			if e["action"] != "customer_account.closed" || e["cause"] != c.cause || e["actor"].(obj)["type"] != c.actor {
				t.Fatalf("%v", e)
			}
			if c.cause == "SUPPORT" != (how["closedBy"] != nil && how["reason"] == "Asked by phone" && e["reason"] == "Asked by phone") {
				t.Fatalf("%v %v", how, e)
			}
			if n := m.count(`SELECT count(*) FROM "OutboxMessage" WHERE "topic"='iam.customer.clerk_delete'`); (n == 1) != c.asked || m.atClerk("u_z") {
				t.Fatalf("%d messages", n)
			}
			// Again is once.
			m.tell("u_z", "user.deleted")
			m.want(m.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/close", obj{"reason": "again"}), 409, "CUSTOMER_DELETED")
			m.want(m.call(w, "POST", custClose, understood), 403, "CUSTOMER_DELETED")
			m.erased(w, "u_z")

			// Their email is free, and the new account is nobody they were.
			back := m.joins("u_back", "New", "", "u_z-zelda@example.test")
			if back.id == w.id || m.row(back, "status") != "ACTIVE" || m.row(back, "lastName") != "-" || m.row(back, "phone") != "-" || m.row(back, "recreatedFromId") != "-" {
				t.Fatal("the new account has something of the old")
			}
		})
	}
}

// ─── The customer's own ──────────────────────────────────────────────────────

func TestClosingNeedsThemToProveItIsThem(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "Ada", "L", "ada@example.test")
	for _, fva := range []any{[]int{10, -1}, []int{11, 0}, []int{9999, -1}, []int{-1, -1}, []int{-1, 0}, nil, "0", []int{0}, []any{nil, 0}} {
		m.want(m.call(m.signedIn(ada, fva), "POST", custClose, understood), 403, "REAUTHENTICATION_REQUIRED")
	}
	fresh := m.signedIn(ada, []int{9, -1})
	for _, body := range []obj{{}, {"acknowledged": false}} {
		m.want(m.call(fresh, "POST", custClose, body), 400, "ACKNOWLEDGEMENT_REQUIRED")
	}
	if r := m.call(fresh, "POST", custClose, obj{"acknowledged": "true"}); r.status != 400 {
		t.Fatal(r.raw)
	}
	m.want(m.call(who{}, "POST", custClose, understood), 401, "MISSING_TOKEN")
	m.want(m.call(m.boss(), "POST", custClose, understood), 401, "INVALID_TOKEN")
	m.is(ada, "ACTIVE")
	// Reading and editing never ask for it.
	m.get(m.signedIn(ada, []int{9999, -1}), custMe)
	// Whose it is, is the token's to say.
	bob := m.joins("u_bob", "", "", "bob@example.test")
	m.want(m.call(fresh, "POST", custClose, obj{"acknowledged": true, "id": bob.id, "consumerAccountId": bob.id}), 200, "")
	m.is(ada, "DELETED")
	m.is(bob, "ACTIVE")
}

// A suspension does not end by leaving and coming back.
func TestSuspendedCustomersCloseThroughSupport(t *testing.T) {
	m := newMovers(t)
	boss, w := m.boss(), m.lived("u_z")
	m.suspend(boss, w)
	if r := m.want(m.call(w, "POST", custClose, understood), 403, "CUSTOMER_SUSPENDED"); !strings.Contains(r.raw, custSupport) {
		t.Fatal(r.raw)
	}
	m.is(w, "SUSPENDED")
	path := custAdmin + "/accounts/" + w.id
	m.want(m.call(boss, "POST", path+"/close", obj{"reason": " "}), 400, "REASON_REQUIRED")
	m.want(m.call(boss, "POST", path+"/close", obj{"reason": strings.Repeat("é", 1001)}), 400, "VALIDATION_ERROR")
	m.want(m.call(boss, "POST", path+"/close", obj{"reason": "asked"}), 200, "")
	m.erased(w, "u_z", "ConsumerAccount") // the recorded email, and nothing else
	if m.row(w, "suspendedEmail") != "u_z-zelda@example.test" || m.row(w, "suspendedEmailVerified") != "true" || m.row(w, "suspensionReason") != internalWhy || m.row(w, "suspendedAt") == "-" {
		t.Fatal("the suspension is not on record")
	}
	back := m.joins("u_back", "", "", "u_z-zelda@example.test")
	m.is(back, "SUSPENDED")
	if m.row(back, "recreatedFromId") != w.id {
		t.Fatal("not linked")
	}
	// Lifting it still works on the closed account, and takes the last of the email.
	if d := m.reinstate(boss, w); d["status"] != "DELETED" || d["holdsBackNewAccounts"] != false {
		t.Fatalf("%v", d)
	}
	m.want(m.call(boss, "POST", custAdmin+"/accounts/"+back.id+"/close", obj{"reason": "asked"}), 200, "")
	m.is(m.joins("u_again", "", "", "u_z-zelda@example.test"), "ACTIVE") // lifted wherever the email was held
}

// What a suspension keeps of a closed account is an email that can hold a new one back: one
// that was verified. Whoever closes it.
func TestClosingASuspendedAccountKeepsOnlyAVerifiedEmail(t *testing.T) {
	support := func(m *movers, boss, w who) {
		m.want(m.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/close", obj{"reason": "asked"}), 200, "")
	}
	clerk := func(m *movers, _, _ who) { m.tell("u_z", "user.deleted") }
	for name, close := range map[string]func(*movers, who, who){"support": support, "user.deleted": clerk} {
		for _, verified := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", verified", false: ", not verified"}[verified], func(t *testing.T) {
				m := newMovers(t)
				boss, w := m.boss(), m.lived("u_z")
				if !verified {
					m.exec(`UPDATE "ConsumerAccount" SET "emailVerified"=false WHERE "id"=$1`, w.id)
				}
				m.suspend(boss, w)
				close(m, boss, w)
				if verified {
					m.erased(w, "u_z", "ConsumerAccount")
				} else {
					m.erased(w, "u_z") // nothing, anywhere
				}
				kept := map[bool]string{true: "u_z-zelda@example.test", false: "-"}[verified]
				if m.row(w, "suspendedEmail") != kept || m.row(w, "suspendedEmailVerified") != strconv.FormatBool(verified) || m.row(w, "suspensionReason") != internalWhy || m.row(w, "suspendedAt") == "-" {
					t.Fatalf("kept %s", m.row(w, "suspendedEmail"))
				}
				d := m.get(boss, custAdmin+"/accounts/"+w.id)
				if d["holdsBackNewAccounts"] != verified || d["capabilities"].(obj)["canReinstate"] != verified {
					t.Fatalf("%v", d)
				}
				m.is(m.joins("u_back", "", "", "u_z-zelda@example.test"), map[bool]string{true: "SUSPENDED", false: "ACTIVE"}[verified])
			})
		}
	}
}

// ─── Clerk ───────────────────────────────────────────────────────────────────

// The account is closed whatever Clerk answers, and the sign-in goes as soon as it can.
func TestClosingWhileClerkIsDown(t *testing.T) {
	for _, how := range []string{"down", "proxy", "lost"} {
		t.Run(how, func(t *testing.T) {
			m := newMovers(t)
			boss, w := m.boss(), m.lived("u_z")
			m.clerkIs(how)
			m.want(m.call(w, "POST", custClose, understood), 200, "")
			m.erased(w, "u_z")
			stands := func(signIn string, pending float64) {
				t.Helper()
				if got := m.get(boss, custAdmin+"/accounts/"+w.id)["closure"].(obj)["signIn"]; got != signIn {
					t.Fatalf("%v, want %s", got, signIn)
				}
				failed := map[bool]float64{true: 1}[signIn == "FAILED"]
				if got := m.get(boss, custAdmin+"/summary"); got["signInRemovalsPending"] != pending || got["signInRemovalsFailed"] != failed {
					t.Fatalf("%v, want %v pending and %v failed", got, pending, failed)
				}
			}
			stands("PENDING", 1)
			if !m.atClerk("u_z") {
				t.Fatal("deleted after all")
			}
			// They can still sign in there, and get nowhere, and no new account.
			m.want(m.call(m.as("u_z"), "GET", "/api/customer/v1/auth/session", nil), 403, "CUSTOMER_DELETED")
			// Never given up on.
			m.exec(`UPDATE "OutboxMessage" SET "attempts"=500`)
			m.worker()
			stands("PENDING", 1)
			// Given up on is not waiting, and says so, until somebody has it tried again.
			m.exec(`UPDATE "OutboxMessage" SET "failedAt"=now()`)
			stands("FAILED", 0)
			m.exec(`UPDATE "OutboxMessage" SET "failedAt"=NULL`)
			m.clerkIs("")
			m.worker()
			stands("REMOVED", 0)
			if m.atClerk("u_z") || m.count(`SELECT count(*) FROM "ConsumerAccount"`) != 1 {
				t.Fatal("still at Clerk, or made again")
			}
			// Nothing of the customer in what was left waiting.
			m.erased(w, "u_z")
		})
	}
}

// Clerk's events arrive late, twice and in any order, and bring nothing back.
func TestNothingBringsAClosedAccountBack(t *testing.T) {
	m := newMovers(t)
	w := m.lived("u_z")
	old := m.clerkSays("u_z", "Zelda", "Zeldason", "u_z-zelda@example.test")
	m.clerkIs("down") // so that Clerk goes on having the user
	m.want(m.call(w, "POST", custClose, understood), 200, "")
	m.clerkIs("")
	later := m.clerkSays("u_z", "Zelda", "Zeldason", "zelda2@example.test")
	for i, e := range []struct {
		typ  string
		user obj
	}{{"user.updated", old}, {"user.updated", later}, {"user.created", old}, {"user.created", later}, {"user.updated", later},
		{"user.deleted", obj{"id": "u_z", "deleted": true}}, {"user.deleted", obj{"id": "u_z", "deleted": true}}, {"user.updated", later}, {"session.created", obj{"id": "zelda"}}} {
		for range 2 { // each delivered twice
			if got := m.hook("msg_late_"+itoa(i), e.typ, e.user); got != 200 {
				t.Fatalf("%s: %d", e.typ, got)
			}
		}
	}
	// On their first request, too.
	m.want(m.call(w, "GET", custMe, nil), 403, "CUSTOMER_DELETED")
	m.exec(`DELETE FROM "ClerkWebhookEvent" WHERE "clerkUserId"='zelda'`) // that event's own id
	m.erased(w, "u_z")
	// The inbox keeps that an event came, of whom and when, and not what it said.
	bob := m.clerkSays("u_bob", "Zelda", "", "zelda3@example.test")
	m.clerkIs("down")
	if got := m.hook("msg_bob", "user.created", bob); got != 503 {
		t.Fatal(got)
	}
	m.clerkIs("")
	if got := m.hook("msg_bob", "user.created", bob); got != 200 { // the retry brings it all again
		t.Fatal(got)
	}
	if m.row(m.as("u_bob"), "firstName") != "Zelda" {
		t.Fatal("the retry lost what Clerk sent")
	}
	if got := m.one(`SELECT "type"||' '||"clerkUserId"||' '||"status"::text||' '||("eventAt" IS NOT NULL)::text||' '||"payload"::text FROM "ClerkWebhookEvent" WHERE "svixId"='msg_bob'`); got != "user.created u_bob processed true {}" {
		t.Fatal(got)
	}
}

// ─── Together ────────────────────────────────────────────────────────────────

const holdsAccount = `UPDATE "ConsumerAccount" SET "updatedAt"="updatedAt" WHERE "id"=$1`

// Whatever else is being done to an account when it is closed, nothing is left behind.
func TestClosingAlongsideEverythingElse(t *testing.T) {
	m := newMovers(t, "pool_max_conns=20")
	boss := m.boss()
	for i := range 4 {
		user := "u_z" + itoa(i)
		w := m.lived(user)
		seen := m.get(w, custMe)
		told := m.clerkSays(user, "Zelda", "Zeldason", user+"-zelda-new@example.test")
		close := func() res { return m.call(w, "POST", custClose, understood) }
		got := m.queued(w, holdsAccount,
			func() res {
				return m.call(w, "PATCH", custMe, obj{"firstName": "Zelda II", "expectedUpdatedAt": seen["updatedAt"]})
			},
			func() res {
				return m.call(w, "POST", custAddresses, home(36.7, obj{"addressLine1": "Zelda Lane"}))
			},
			close, close,
			func() res { return m.call(w, "PUT", custMarkets+"mba", nil) },
			func() res {
				return m.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/close", obj{"reason": "asked"})
			},
			func() res { return res{status: m.hook("msg_with_"+user, "user.updated", told)} })
		if got[200] == 0 {
			t.Fatalf("%v", got)
		}
		m.erased(w, user)
		if n := m.count(`SELECT count(*) FROM "OutboxMessage" WHERE "key"=$1`, w.id); n != 1 || m.atClerk(user) {
			t.Fatalf("%d messages", n)
		}
	}
}

func TestClosingTwiceAtOnce(t *testing.T) {
	m := newMovers(t, "pool_max_conns=20")
	w := m.lived("u_z")
	close := func() res { return m.call(w, "POST", custClose, understood) }
	got := m.queued(w, holdsAccount, close, close, close)
	if got[200] != 1 || got[403] != 2 {
		t.Fatalf("%v", got)
	}
	m.erased(w, "u_z")
}

// An event from before payloads were left out, still unprocessed, comes again while its
// customer closes the account. The closure holds the account and the delivery its event, and
// neither may wait for the other.
func TestClosingWhileAnOldEventComesAgain(t *testing.T) {
	m := newMovers(t, "pool_max_conns=20")
	waiting := func(n int) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); m.count(`SELECT count(*) FROM pg_stat_activity WHERE "datname"=current_database() AND "wait_event_type"='Lock'`) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%d never waited", n)
			}
		}
	}
	for i := range 4 {
		user := "u_z" + itoa(i)
		w := m.lived(user)
		m.exec(`INSERT INTO "ClerkWebhookEvent" ("svixId","realm","type","clerkUserId","payload","status") VALUES ('msg_old_'||$1,'customer','user.updated',$1,'{"data":{"first_name":"Zelda"}}','received')`, user)
		told := m.clerkSays(user, "Zelda", "Zeldason", user+"-zelda-new@example.test")
		reqs := []func() res{
			func() res { return m.call(w, "POST", custClose, understood) },
			func() res { return res{status: m.hook("msg_old_"+user, "user.updated", told)} },
		}
		if i%2 == 1 {
			slices.Reverse(reqs)
		}
		// Both wait for the account, in this order.
		tx, err := m.db.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(context.Background(), holdsAccount, w.id); err != nil {
			t.Fatal(err)
		}
		got := make(chan int, 2)
		for n, r := range reqs {
			go func() { got <- r().status }()
			waiting(n + 1)
		}
		if err = tx.Commit(context.Background()); err != nil {
			t.Fatal(err)
		}
		if a, b := <-got, <-got; a != 200 || b != 200 {
			t.Fatalf("%d and %d", a, b)
		}
		m.erased(w, user)
	}
}

// Whichever comes first wins: suspended first, it stays; closed first, it is closed.
func TestClosingAgainstASuspension(t *testing.T) {
	m := newMovers(t, "pool_max_conns=20")
	boss := m.boss()
	for i := range 6 {
		user := "u_z" + itoa(i)
		w := m.lived(user)
		m.queued(w, holdsAccount,
			func() res { return m.call(w, "POST", custClose, understood) },
			func() res {
				return m.call(boss, "POST", custAdmin+"/accounts/"+w.id+"/suspend", obj{"reason": "zz"})
			})
		switch m.row(w, "status") {
		case "DELETED":
			if m.row(w, "suspendedEmail") != "-" {
				t.Fatal("suspended after it was closed")
			}
		case "SUSPENDED":
			if m.row(w, "email") == "-" || m.count(`SELECT count(*) FROM "AuditLog" WHERE "action"='customer_account.closed' AND "entityId"=$1`, w.id) != 0 {
				t.Fatal("half closed")
			}
		default:
			t.Fatal("neither")
		}
	}
	// In each order, for certain.
	w := m.lived("u_s")
	m.queued(w, `UPDATE "ConsumerAccount" SET "status"='SUSPENDED' WHERE "id"=$1`, func() res {
		r := m.call(w, "POST", custClose, understood)
		if r.status != 403 || !strings.Contains(r.raw, "CUSTOMER_SUSPENDED") {
			t.Errorf("%d %s", r.status, r.raw)
		}
		return r
	})
	m.is(w, "SUSPENDED")
}

// Emails are held before accounts, by everybody: signing up with the email of an account
// whose Clerk user is gone, while support suspends, reinstates or closes that one.
func TestReleasingAnEmailNeverDeadlocks(t *testing.T) {
	m := newMovers(t, "pool_max_conns=20")
	boss := m.boss()
	for i := range 25 {
		old, fresh, email := "u_old"+itoa(i), "u_new"+itoa(i), "shared"+itoa(i)+"@example.test"
		w := m.joins(old, "", "", email)
		m.mu.Lock()
		delete(m.users, old)
		m.mu.Unlock()
		u := m.clerkSays(fresh, "", "", email, "second"+itoa(i)+"@example.test")
		token := who{token: m.customers.Token(fresh, origins[auth.Customer])}
		act := func(what string) func() res {
			return func() res { return m.call(boss, "POST", custAdmin+"/accounts/"+w.id+what, obj{"reason": "x"}) }
		}
		m.together(
			func() res { return res{status: m.hook("msg_rel_"+itoa(i), "user.created", u)} },
			func() res { return m.call(token, "GET", custMe, nil) },
			act("/suspend"), act("/reinstate"), act("/suspend"), act("/close"),
			func() res {
				return res{status: m.hook("msg_gone_"+itoa(i), "user.deleted", obj{"id": old, "deleted": true})}
			})
		m.is(w, "DELETED")
		// Suspended at any moment before it was closed, and not reinstated, it holds the
		// new account back, however the two waited for each other.
		if got := m.row(m.as(fresh), "status"); got != "SUSPENDED" && m.row(w, "suspendedEmail") != "-" {
			t.Fatalf("%s, though the old one is held as %s", got, m.row(w, "suspendedEmail"))
		}
	}
}

// ─── The ERP ─────────────────────────────────────────────────────────────────

func TestWhoMayCloseForACustomer(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	m.choose(ada, "nbo", nil)
	path := custAdmin + "/accounts/" + ada.id
	keys := []iam.PermissionKey{iam.PermCustomersProfilesRead, iam.PermCustomersAccountsClose}
	suspends := m.admin("", iam.PermCustomersProfilesRead, iam.PermCustomersAccountsSuspend, iam.PermCustomersAccountsReinstate)
	country, closer := m.admin(m.country, keys...), m.admin("", keys...)
	m.want(m.call(suspends, "POST", path+"/close", obj{"reason": "x"}), 403, "FORBIDDEN")
	m.want(m.call(country, "POST", path+"/close", obj{"reason": "x"}), 403, "CUSTOMER_SCOPE_FORBIDDEN")
	m.want(m.call(ada, "POST", path+"/close", obj{"reason": "x"}), 401, "INVALID_TOKEN")
	m.want(m.call(closer, "POST", custAdmin+"/accounts/nobody/close", obj{"reason": "x"}), 404, "NOT_FOUND")
	for w, may := range map[who]bool{suspends: false, country: false, closer: true} {
		if got := m.get(w, path); got["capabilities"].(obj)["canClose"] != may || got["closure"] != nil {
			t.Fatalf("%v", got)
		}
	}
	m.is(ada, "ACTIVE")
	m.want(m.call(closer, "POST", path+"/close", obj{"reason": "x"}), 200, "")
	m.want(m.call(country, "GET", path, nil), 404, "NOT_FOUND") // closed, it is only a global admin's to see
	m.want(m.call(m.boss(), "POST", path+"/suspend", obj{"reason": "x"}), 409, "CUSTOMER_DELETED")

	// Closed before closures were on record.
	before := m.one(`INSERT INTO "ConsumerAccount" ("externalAuthId","status","deletedAt") VALUES ('u_before','DELETED',now()) RETURNING "id"`)
	if c := m.get(closer, custAdmin+"/accounts/"+before)["closure"].(obj); c["cause"] != nil || c["signIn"] != "UNKNOWN" {
		t.Fatalf("%v", c)
	}
}

// The database refuses a closed account that says who it was, and an open one with no email.
func TestTheDatabaseHoldsTheErasure(t *testing.T) {
	m := newMovers(t)
	w := m.joins("u_ada", "Ada", "", "ada@example.test")
	refused := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.db.Exec(context.Background(), sql, args...); err == nil || !strings.Contains(err.Error(), "ConsumerAccount_erased_when_deleted_check") {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	refused(`UPDATE "ConsumerAccount" SET "status"='DELETED' WHERE "id"=$1`, w.id)
	refused(`UPDATE "ConsumerAccount" SET "email"=NULL WHERE "id"=$1`, w.id)
	m.want(m.call(w, "POST", custClose, understood), 200, "")
	for _, c := range []string{"email", "firstName", "lastName", "fullName", "phone"} {
		refused(`UPDATE "ConsumerAccount" SET "`+c+`"='x' WHERE "id"=$1`, w.id)
	}
	refused(`UPDATE "ConsumerAccount" SET "status"='ACTIVE' WHERE "id"=$1`, w.id)
}
