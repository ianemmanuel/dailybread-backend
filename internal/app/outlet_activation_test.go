package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// ready is a country that requires inspections everywhere, a zone that takes
// orders around the test outlets, a requirement they meet, and n outlets that
// wait only for an admin (they have no payout account, and the country's policy
// asks for a look at that): activation asks Geography, Compliance, Finance and
// Meals.
func ready(f *cfx, n int) (admin who, outlets []string) {
	f.t.Helper()
	f.exec(`UPDATE "Country" SET "outletInspectionPolicy"='ALL', "readyForCustomerOperations"=true WHERE "id"=$1`, f.country)
	around := `{"type":"Polygon","coordinates":[[[36,-2],[37,-2],[37,-1],[36,-1],[36,-2]]]}`
	area := f.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
		VALUES ($1,'ZZ Area','ZZ Area','zz-area','Africa/Nairobi',$2,now()) RETURNING "id"`, f.country, around)
	f.exec(`INSERT INTO "OperationalZone" ("marketplaceAreaId","name","publicName","boundaries","orderingEnabled","merchantDeliveryEnabled","activatedAt") VALUES ($1,'ZZ Zone','ZZ Zone',$2,true,true,now())`, area, around)
	f.exec(`INSERT INTO "Currency" ("code","name","symbol","minorUnitDigits") VALUES ('KES','ZZ Shilling','KSh',2) ON CONFLICT DO NOTHING`)
	permit := f.rule("OUTLET", "SUSPEND_OUTLET", nil)
	f.exec(`INSERT INTO "OutletReadinessPolicy" ("countryId","finance","reason") VALUES ($1,'REVIEW','ZZ')`, f.country)
	for range n {
		m := f.merchant().merchant
		o := f.outlet(m, "PENDING_ACTIVATION")
		f.exec(`INSERT INTO "MerchantProfile" ("merchantAccountId","displayName") VALUES ($1,'ZZ Brand')`, m)
		f.exec(`INSERT INTO "OutletOperatingHours" ("outletId","dayOfWeek","openTime","closeTime") SELECT $1, unnest(enum_range(NULL::"DayOfWeek")), '00:00', '23:59'`, o)
		f.exec(`UPDATE "Outlet" SET "deliveryRadius" = 5 WHERE "id" = $1`, o)
		f.listing(m, o)
		f.exec(`INSERT INTO "OutletDocument" ("outletId","documentTypeId","storageKey","status","approvedAt") VALUES ($1,$2,$1,'APPROVED',now())`, o, permit)
		f.exec(`INSERT INTO "OutletInspection" ("outletId","status","completedAt") VALUES ($1,'PASSED',now() - interval '1 hour')`, o)
		outlets = append(outlets, o)
	}
	return f.admin(f.country, iam.PermMerchantsOutletsRead, iam.PermMerchantsOutletsModerate), outlets
}

// listing is a dish the outlet sells.
func (f *cfx) listing(merchant, outlet string) string {
	dish := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","status") VALUES ($1,'ZZ Dish '||($2::int)::text,500,'ACTIVE') RETURNING "id"`, merchant, f.seq())
	return f.one(`INSERT INTO "Meal" ("outletId","menuItemId","merchantId") VALUES ($1,$2,$3) RETURNING "id"`, outlet, dish, merchant)
}

// activate gives up with ctx: requests that starve each other never answer.
func (f *cfx) activate(ctx context.Context, by who, outlet string) (int, string) {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, erp+"/outlets/"+outlet+"/activate", nil)
	req.Header.Set("Authorization", "Bearer "+by.token)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (f *cfx) activateAll(by who, outlets []string) []int {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start, codes := make(chan struct{}), make([]int, len(outlets))
	var wg sync.WaitGroup
	for i, o := range outlets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var body string
			if codes[i], body = f.activate(ctx, by, o); codes[i] >= 500 {
				f.t.Errorf("%d %.200s", codes[i], body)
			}
		}()
	}
	close(start)
	wg.Wait()
	return codes
}

const activations = `SELECT count(*)::int FROM "AuditLog" WHERE "action"='outlet.activated'`

// Activation holds the outlet's lock while it asks Compliance and Geography.
// They answer on its connection: with a second one each, more activations than
// connections wait on each other for ever.
func TestActivationsNeedOneConnectionEach(t *testing.T) {
	for _, c := range []struct {
		name, pool string
		n          int
	}{{"one connection", "pool_max_conns=1", 1}, {"four times the pool", "pool_max_conns=3", 12}} {
		t.Run(c.name, func(t *testing.T) {
			f := newCfx(t, c.pool)
			admin, outlets := ready(f, c.n)
			for i, code := range f.activateAll(admin, outlets) {
				if code != 200 {
					t.Errorf("activation %d: %d", i, code)
				}
			}
			if n := f.count(`SELECT count(*)::int FROM "Outlet" WHERE "status"='ACTIVE'`); n != c.n || f.count(activations) != c.n {
				t.Errorf("%d active, %d on record, want %d", n, f.count(activations), c.n)
			}
		})
	}
}

// Of several at once for one outlet, one activates it.
func TestOneActivationOfAnOutletWins(t *testing.T) {
	f := newCfx(t, "pool_max_conns=3")
	admin, o := ready(f, 1)
	won := 0
	for _, code := range f.activateAll(admin, []string{o[0], o[0], o[0], o[0], o[0], o[0], o[0], o[0]}) {
		if code == 200 {
			won++
		} else if code != 400 && code != 409 {
			t.Errorf("a loser got %d", code)
		}
	}
	if won != 1 || f.count(activations) != 1 {
		t.Fatalf("%d activated it, %d on record", won, f.count(activations))
	}
}

// Whatever fails, before the activation is written or after, nothing of it
// stays, and the next attempt does it.
func TestAFailedActivationLeavesNothing(t *testing.T) {
	f := newCfx(t)
	admin, o := ready(f, 1)
	written := func() int {
		return f.count(`SELECT ((SELECT count(*) FROM "AuditLog") + (SELECT count(*) FROM "OutboxMessage") + (SELECT count(*) FROM "MerchantNotification"))::int`)
	}
	before := written()
	refused := func(what string, status int) {
		t.Helper()
		code, body := f.activate(context.Background(), admin, o[0])
		if s := f.one(`SELECT "status"::text FROM "Outlet" WHERE "id"=$1`, o[0]); code != status || s != "PENDING_ACTIVATION" || written() != before {
			t.Fatalf("%s: %d %.200s; the outlet is %s, %d rows written", what, code, body, s, written()-before)
		}
	}
	for table, what := range map[string]string{"GeographicRestriction": "geography cannot answer", "MerchantComplianceWaiver": "compliance cannot answer",
		"MerchantPayoutAccount": "finance cannot answer", "Meal": "meals cannot answer"} {
		f.exec(`ALTER TABLE "` + table + `" RENAME TO zz_away`)
		refused(what, 503)
		f.exec(`ALTER TABLE zz_away RENAME TO "` + table + `"`)
	}
	f.exec(`CREATE FUNCTION fail_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no events today'; END $$`)
	f.exec(`CREATE TRIGGER fail_event BEFORE INSERT ON "OutboxMessage" FOR EACH ROW EXECUTE FUNCTION fail_event()`)
	refused("the last write fails", 500)
	f.exec(`DROP TRIGGER fail_event ON "OutboxMessage"`)
	f.exec(`UPDATE "OutletDocument" SET "status"='REJECTED'`)
	refused("not ready", 409)
	f.exec(`UPDATE "OutletDocument" SET "status"='APPROVED'`)
	if code, body := f.activate(context.Background(), admin, o[0]); code != 200 || f.count(activations) != 1 {
		t.Fatalf("then: %d %s", code, body)
	}
}
