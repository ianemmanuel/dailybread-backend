package outlets

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/tradetest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

func (f *fixture) told(topic, id string, payload any) {
	f.t.Helper()
	b, _ := json.Marshal(payload)
	h := f.h.OnOutlet
	if topic == events.TopicMerchantChanged {
		h = f.h.OnMerchant
	}
	if err := h(context.Background(), f.db, outbox.Delivery{Topic: topic, Key: id, Payload: b}); err != nil {
		f.t.Fatalf("%s: %v", topic, err)
	}
}

func (f *fixture) activations(id string) string {
	return f.one(`SELECT (SELECT count(*) FROM "AuditLog" WHERE "action" = 'outlet.activated' AND "entityId" = $1)::text||'/'||
		(SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.outlet.changed' AND "key" = $1 AND "payload"->>'action' = 'activated')::text`, id)
}

// What needs nobody activates by itself, as the system; what needs a person's
// judgement waits for one, and what is blocked waits for the blocker.
func TestAutomaticActivation(t *testing.T) {
	expired := "INSPECTION_EXPIRED"
	for name, c := range map[string]struct {
		sql    string
		change func(*tradetest.Facts)
		want   string
	}{
		"ready":                   {want: "ACTIVE"},
		"flagged":                 {sql: `UPDATE "Outlet" SET "reviewStatus" = 'FLAGGED' WHERE "id" = $1`, want: "PENDING_ACTIVATION"},
		"rejected":                {sql: `UPDATE "Outlet" SET "reviewStatus" = 'MANUALLY_REJECTED' WHERE "id" = $1`, want: "PENDING_ACTIVATION"},
		"suspended while waiting": {sql: `INSERT INTO "OutletSuspension" ("outletId","merchantId","source","reason","startsAt") SELECT "id", "merchantId", 'PLATFORM', 'under review', now() FROM "Outlet" WHERE "id" = $1`, want: "PENDING_ACTIVATION"},
		"no schedule":             {sql: `DELETE FROM "OutletOperatingHours" WHERE "outletId" = $1`, want: "PENDING_ACTIVATION"},
		"merchant suspended":      {sql: `UPDATE "MerchantAccount" SET "status" = 'SUSPENDED' WHERE "id" = (SELECT "merchantId" FROM "Outlet" WHERE "id" = $1)`, want: "PENDING_ACTIVATION"},
		"decommissioned":          {sql: `UPDATE "Outlet" SET "status" = 'DECOMMISSIONED', "decommissionedAt" = now(), "decommissionReason" = 'x' WHERE "id" = $1`, want: "DECOMMISSIONED"},
		"documents missing":       {change: func(f *tradetest.Facts) { f.Verdict.Cleared = false }, want: "PENDING_ACTIVATION"},
		"no payout account":       {change: func(f *tradetest.Facts) { f.Money = ports.Prerequisites{AccountState: "NONE"} }, want: "ACTIVE"},
		"one, asked to be checked": {sql: `INSERT INTO "OutletReadinessPolicy" ("countryId","finance","reason") SELECT m."countryId", 'REVIEW', 'x' FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId" WHERE o."id" = $1`,
			change: func(f *tradetest.Facts) { f.Money.Met = false }, want: "PENDING_ACTIVATION"},
		"nothing to sell": {change: func(f *tradetest.Facts) { f.Listings = 0 }, want: "PENDING_ACTIVATION"},
		"a zone not open yet": {change: func(f *tradetest.Facts) {
			f.Place.Zone, f.Place.Ordering = nil, ports.Capability{Reasons: []string{"ORDERING_NOT_ACTIVATED"}}
		}, want: "PENDING_ACTIVATION"},
		"inspection expired": {change: func(f *tradetest.Facts) {
			f.Country.InspectionPolicy, f.Verdict.Inspection.Blocker = "ALL", &expired
		}, want: "PENDING_ACTIVATION"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			o := f.outlet("PENDING_ACTIVATION")
			if c.sql != "" {
				f.Exec(c.sql, o)
			}
			if c.change != nil {
				c.change(f.facts)
			}
			for range 2 { // told twice: the second time changes nothing
				f.told(events.TopicOutletChanged, o, events.OutletChanged{OutletID: o, MerchantID: f.Merchant, Action: "approved"})
			}
			records := "0/0"
			if c.want == "ACTIVE" {
				records = "1/1"
			}
			if s, n := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, o), f.activations(o); s != c.want || n != records {
				t.Fatalf("%s, on record %s; want %s, %s", s, n, c.want, records)
			}
		})
	}
}

func TestActivationIsTheSystems(t *testing.T) {
	f := newFixture(t)
	o := f.outlet("PENDING_ACTIVATION")
	f.told(events.TopicMerchantChanged, f.Merchant, events.MerchantChanged{MerchantID: f.Merchant, Action: "reinstated"})
	if s := f.one(`SELECT "status"::text||'/'||("activatedAt" IS NOT NULL)::text||'/'||coalesce("activatedByAdminId", 'nobody') FROM "Outlet" WHERE "id" = $1`, o); s != "ACTIVE/true/nobody" {
		t.Fatal(s)
	}
	if s := f.one(`SELECT ("metadata"->>'automatic')||'/'||coalesce("adminUserId", 'nobody') FROM "AuditLog" WHERE "action" = 'outlet.activated' AND "entityId" = $1`, o); s != "true/nobody" {
		t.Fatal(s)
	}
}

// A policy asks for a person in one city: its outlets wait, and an admin's own
// activation is still possible.
func TestAPolicyMakesActivationManual(t *testing.T) {
	f := newFixture(t)
	o := f.outlet("PENDING_ACTIVATION")
	f.Exec(`INSERT INTO "OutletReadinessPolicy" ("countryId","cityId","activation","reason") VALUES ($1,$2,'MANUAL','a launch')`, f.Country, f.City)
	f.told(events.TopicOutletChanged, o, events.OutletChanged{OutletID: o})
	if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, o); s != "PENDING_ACTIVATION" {
		t.Fatal(s)
	}
	want(t, f.call(iam.GlobalScope, f.h.Activate, o, ""), 200, "")
}

// An event is only a reason to look: a module that cannot answer fails neither
// the delivery nor what else is in it, and the reconciler tries again.
func TestTheReconcilerMakesUpForALostEvent(t *testing.T) {
	pool := testdb.Throwaway(t)
	seed, facts := tradetest.New(t, pool, "62"), tradetest.Good()
	h := &Lifecycle{Store: store.New(pool, nil), Readiness: facts.Assessor()}
	ready, flagged := seed.Outlet("Ready", "PENDING_ACTIVATION"), seed.Outlet("Flagged", "PENDING_ACTIVATION")
	seed.Exec(`UPDATE "Outlet" SET "reviewStatus" = 'FLAGGED' WHERE "id" = $1`, flagged)

	facts.ComplianceErr = errors.New("down")
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(events.OutletChanged{OutletID: ready})
	if err := h.OnOutlet(t.Context(), tx, outbox.Delivery{Payload: b}); err != nil {
		t.Fatalf("the delivery failed: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, err := h.Reconcile(t.Context(), slog.Default()); n != 0 || err == nil {
		t.Fatalf("while Compliance is down: %d, %v", n, err)
	}

	facts.ComplianceErr = nil
	// Another process holds the job: this one leaves it alone.
	other, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(t.Context(), `SELECT pg_advisory_xact_lock(hashtext($1))`, ActivationJob); err != nil {
		t.Fatal(err)
	}
	held, heldErr := h.Reconcile(t.Context(), slog.Default())
	_ = other.Rollback(t.Context())
	if held != 0 || heldErr != nil {
		t.Fatalf("while another holds the job: %d, %v", held, heldErr)
	}
	for i, want := range []int{1, 0} {
		if n, err := h.Reconcile(t.Context(), slog.Default()); n != want || err != nil {
			t.Fatalf("run %d: %d, %v", i, n, err)
		}
	}
	if s := seed.One(`SELECT string_agg("name"||' '||"status"::text, ', ' ORDER BY "name") FROM "Outlet"`); s != "Flagged PENDING_ACTIVATION, Ready ACTIVE" {
		t.Fatal(s)
	}
}

// An admin and the reconciler at once: one activation, on record once.
func TestAnAdminAndTheReconcilerActivateOnce(t *testing.T) {
	pool := testdb.Throwaway(t)
	seed := tradetest.New(t, pool, "63")
	h := &Lifecycle{Store: store.New(pool, nil), Readiness: tradetest.Good().Assessor()}
	f := &fixture{t: t, Seed: seed, h: h, admin: seed.Admin}
	o := seed.Outlet("One", "PENDING_ACTIVATION")
	done := make(chan int)
	go func() { n, _ := h.Reconcile(context.Background(), slog.Default()); done <- n }()
	r := f.call(iam.GlobalScope, h.Activate, o, "")
	select {
	case n := <-done:
		if (r.Status == 200) == (n == 1) {
			t.Fatalf("admin %d %s, reconciler %d", r.Status, r.Code, n)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("they waited for each other")
	}
	if n := f.activations(o); n != "1/1" {
		t.Fatal(n)
	}
}
