package app

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// payout gives a merchant a payout account in a state, and returns it.
func (f *cfx) payout(merchant, state string, more string) string {
	method := f.one(`INSERT INTO "PaymentMethod" ("code","name","type","direction") VALUES ('zz-'||($1::int)::text,'ZZ','MOBILE_MONEY','{OUTBOUND}') RETURNING "id"`, f.seq())
	in := f.one(`INSERT INTO "CountryPaymentMethod" ("countryId","paymentMethodId","direction") VALUES ($1,$2,'OUTBOUND') RETURNING "id"`, f.country, method)
	id := f.one(`INSERT INTO "MerchantPayoutAccount" ("merchantId","countryPaymentMethodId","verificationStatus") VALUES ($1,$2,$3) RETURNING "id"`, merchant, in, state)
	if more != "" {
		f.exec(`UPDATE "MerchantPayoutAccount" SET `+more+` WHERE "id" = $1`, id)
	}
	return id
}

// Finance's answer: met by any usable verified account, whatever a payout's own
// eligibility; the state told is the current account's.
func TestFinancialPrerequisites(t *testing.T) {
	f := newCfx(t)
	for name, c := range map[string]struct {
		accounts [][2]string
		met      bool
		state    string
	}{
		"no account":            {nil, false, "NONE"},
		"waiting":               {[][2]string{{"PENDING", ""}}, false, "PENDING"},
		"verified":              {[][2]string{{"VERIFIED", ""}}, true, "VERIFIED"},
		"a new one is waiting":  {[][2]string{{"VERIFIED", ""}, {"PENDING", `"isDefault" = true`}}, true, "PENDING"},
		"the verified was shut": {[][2]string{{"VERIFIED", `"isActive" = false`}}, false, "NONE"},
		"the verified is gone":  {[][2]string{{"VERIFIED", `"deletedAt" = now()`}}, false, "NONE"},
	} {
		m := f.merchant().merchant
		for _, a := range c.accounts {
			f.payout(m, a[0], a[1])
		}
		got, err := outletFinance{f.m.finance}.Prerequisites(t.Context(), f.db, []string{m})
		if p := got[m]; err != nil || p.Met != c.met || p.AccountState != c.state {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
}

// Meals' answer: what a customer could be shown. Sold out for today is still
// sold here.
func TestSellableListings(t *testing.T) {
	f := newCfx(t)
	m := f.merchant().merchant
	group := f.one(`INSERT INTO "ModifierGroup" ("merchantId","name","reviewStatus") VALUES ($1,'ZZ Sauce','FLAGGED') RETURNING "id"`, m)
	for name, c := range map[string]struct {
		sql  string
		want int
	}{
		"listed":                  {"", 1},
		"sold out today":          {`UPDATE "Meal" SET "isAvailable" = false WHERE "id" = $1`, 1},
		"taken off":               {`UPDATE "Meal" SET "deletedAt" = now() WHERE "id" = $1`, 0},
		"hidden by an admin":      {`UPDATE "Meal" SET "adminHiddenAt" = now() WHERE "id" = $1`, 0},
		"suspended by an admin":   {`UPDATE "Meal" SET "adminStatus" = 'SUSPENDED' WHERE "id" = $1`, 0},
		"dish archived":           {`UPDATE "MenuItem" SET "status" = 'ARCHIVED' WHERE "id" = (SELECT "menuItemId" FROM "Meal" WHERE "id" = $1)`, 0},
		"dish still a draft":      {`UPDATE "MenuItem" SET "status" = 'DRAFT' WHERE "id" = (SELECT "menuItemId" FROM "Meal" WHERE "id" = $1)`, 0},
		"dish flagged":            {`UPDATE "MenuItem" SET "reviewStatus" = 'FLAGGED' WHERE "id" = (SELECT "menuItemId" FROM "Meal" WHERE "id" = $1)`, 0},
		"dish banned":             {`UPDATE "MenuItem" SET "adminStatus" = 'BANNED' WHERE "id" = (SELECT "menuItemId" FROM "Meal" WHERE "id" = $1)`, 0},
		"an option of it flagged": {`INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId","merchantId") SELECT "menuItemId", '` + group + `', '` + m + `' FROM "Meal" WHERE "id" = $1`, 0},
	} {
		o := f.outlet(m, "ACTIVE")
		l := f.listing(m, o)
		if c.sql != "" {
			f.exec(c.sql, l)
		}
		got, err := outletCatalogue{f.m.catalogue}.SellableListings(t.Context(), f.db, []string{o})
		if err != nil || got[o] != c.want {
			t.Errorf("%s: %d, %v; want %d", name, got[o], err, c.want)
		}
	}
}

// offered is what the customer pages are told about an outlet; nil when it is
// not to be shown.
func (f *cfx) offered(ask map[string]any, outlet string) map[string]any {
	f.t.Helper()
	r := f.want(f.call(who{}, "POST", "/internal/v1/customer/outlets/trading", ask), 200, "")
	for _, x := range r.data["outlets"].([]any) {
		if o := x.(map[string]any); o["id"] == outlet {
			return o
		}
	}
	return nil
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for range 200 {
		if done() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// An outlet through the whole of Part 4, over the real modules: not ready,
// ready and activated by nobody, sold, closed by hand, restricted by Compliance,
// and its zone shut.
func TestAnOutletFromWaitingToTrading(t *testing.T) {
	f := newCfx(t)
	admin, outlets := ready(f, 1)
	o := outlets[0]
	f.settle(o, time.Now().UTC()) // Compliance records what it decides; the fixture wrote a document behind its back
	m := f.one(`SELECT "merchantId" FROM "Outlet" WHERE "id" = $1`, o)
	owner := who{merchant: m, id: f.one(`SELECT "userId" FROM "MerchantAccount" WHERE "id" = $1`, m)}
	owner.token = f.merchants.Token(f.one(`SELECT "externalAuthId" FROM "MerchantUser" WHERE "id" = $1`, owner.id), origins["merchant"])
	byID := map[string]any{"outletIds": []string{o}, "hours": true}

	// Waiting: an admin could activate it, nobody else will, no customer sees it.
	d := f.want(f.call(admin, "GET", erp+"/outlets/"+o, nil), 200, "").data["readiness"].(map[string]any)
	if d["ready"] != true || d["automatic"] != false || f.offered(byID, o) != nil {
		t.Fatalf("waiting: %+v", d)
	}
	if s := f.want(f.call(owner, "GET", "/api/merchant/v1/auth/session", nil), 200, ""); !strings.Contains(s.raw, `"operational":false`) {
		t.Fatalf("the session before: %s", s.raw)
	}

	// The payout account is verified (no event says so): the reconciler does it.
	f.payout(m, "VERIFIED", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.m.merchant.RunJobs(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)))
	until(t, "activated by itself", func() bool { return f.one(`SELECT "status"::text FROM "Outlet" WHERE "id" = $1`, o) == "ACTIVE" })
	cancel()

	sold := f.offered(byID, o)
	if sold == nil || sold["acceptingOrders"] != true || len(sold["hours"].([]any)) != 7 || sold["profile"].(map[string]any)["displayName"] != "ZZ Brand" {
		t.Fatalf("sold: %+v", sold)
	}
	area := f.one(`SELECT "id" FROM "MarketplaceArea"`)
	for name, ask := range map[string]map[string]any{
		"market": {"market": map[string]any{"id": area, "countryId": f.country}},
		"box":    {"box": map[string]any{"minLatitude": -1.3, "maxLatitude": -1.2, "minLongitude": 36.8, "maxLongitude": 36.9}},
	} {
		if f.offered(ask, o) == nil {
			t.Errorf("not in the %s", name)
		}
	}
	if f.offered(map[string]any{"market": map[string]any{"id": "another", "countryId": f.country}}, o) != nil {
		t.Error("offered in a market it is not in")
	}
	if s := f.want(f.call(owner, "GET", "/api/merchant/v1/auth/session", nil), 200, ""); !strings.Contains(s.raw, `"operational":true`) {
		t.Fatalf("the session after: %s", s.raw)
	}

	// Closed by hand: still shown, taking no orders; its lifecycle is untouched.
	f.want(f.call(owner, "PUT", mer+"/outlets/"+o+"/availability", map[string]any{"mode": "FORCE_CLOSED", "reason": "No gas"}), 200, "")
	if x := f.offered(byID, o); x == nil || x["acceptingOrders"] != false {
		t.Fatalf("closed by hand: %+v", x)
	}
	f.want(f.call(owner, "PUT", mer+"/outlets/"+o+"/availability", map[string]any{"mode": "AUTO"}), 200, "")

	// Each thing that stops it, stops it now, and the reasons say which.
	stopped := func(what, reason, stop, resume string) {
		t.Helper()
		f.exec(stop)
		r := f.want(f.call(owner, "GET", mer+"/outlets/"+o, nil), 200, "").data["trading"].(map[string]any)
		if r["operational"] != false || !slices.Contains(r["reasons"].([]any), any(reason)) || f.offered(byID, o) != nil {
			t.Errorf("%s: %+v", what, r)
		}
		f.exec(resume)
		if f.offered(byID, o) == nil {
			t.Errorf("%s: not back", what)
		}
	}
	stopped("the zone shut", "ARRANGEMENT_NOT_AVAILABLE", `UPDATE "OperationalZone" SET "orderingEnabled" = false`, `UPDATE "OperationalZone" SET "orderingEnabled" = true`)
	// Its owner is locked out too, so only the customers' answer is asked.
	f.exec(`UPDATE "MerchantAccount" SET "status" = 'SUSPENDED'`)
	if f.offered(byID, o) != nil {
		t.Error("offered while its merchant is suspended")
	}
	f.exec(`UPDATE "MerchantAccount" SET "status" = 'ACTIVE'`)
	stopped("nothing listed", "NOTHING_TO_SELL", `UPDATE "Meal" SET "deletedAt" = now()`, `UPDATE "Meal" SET "deletedAt" = NULL`)
	stopped("the profile flagged", "PROFILE_UNDER_REVIEW", `UPDATE "MerchantProfile" SET "reviewStatus" = 'FLAGGED'`, `UPDATE "MerchantProfile" SET "reviewStatus" = 'AUTO_APPROVED'`)

	// A payout account that goes bad stops nothing.
	f.exec(`UPDATE "MerchantPayoutAccount" SET "verificationStatus" = 'FAILED'`)
	if f.offered(byID, o) == nil {
		t.Error("a payout account stopped a trading outlet")
	}

	// Compliance suspends it: it cannot be opened by hand, and is not offered.
	f.exec(`UPDATE "OutletDocument" SET "status" = 'REJECTED'`)
	f.settle(o, time.Now().UTC())
	if f.offered(byID, o) != nil {
		t.Error("offered while Compliance suspends it")
	}
	f.want(f.call(owner, "PUT", mer+"/outlets/"+o+"/availability", map[string]any{"mode": "FORCE_OPEN"}), 409, "OUTLET_NOT_ACTIVE")
	list := f.want(f.call(admin, "GET", erp+"/outlets?status=SUSPENDED_COMPLIANCE", nil), 200, "")
	if list.data["total"] != float64(1) || list.data["counts"].(map[string]any)["suspendedByCompliance"] != float64(1) {
		t.Errorf("the ERP: %s", list.raw)
	}
}

// Being paid and being allowed to trade are separate (architecture §6). In every
// state a payout account can be in: by default it holds nothing back; REVIEW
// leaves an unverified one to an admin; REQUIRED stops one that waits, and never
// one that is already trading.
func TestPayoutAccountsAndActivation(t *testing.T) {
	states := []string{"NONE", "PENDING", "REQUIRES_REVIEW", "FAILED", "VERIFIED", "HELD"}
	f := newCfx(t)
	admin, outlets := ready(f, len(states))
	for i, o := range outlets {
		f.settle(o, time.Now().UTC())
		m := f.one(`SELECT "merchantId" FROM "Outlet" WHERE "id" = $1`, o)
		switch states[i] {
		case "NONE":
		case "HELD": // verified, and its payouts are on hold
			f.payout(m, "VERIFIED", "")
			f.exec(`UPDATE "MerchantAccount" SET "payoutHoldStatus" = 'HELD', "payoutHoldReason" = 'x', "payoutHoldPlacedAt" = now() WHERE "id" = $1`, m)
		default:
			f.payout(m, states[i], "")
		}
	}
	type want struct {
		ready, automatic bool
		severity         string
	}
	for _, c := range []struct {
		level, basis string
		unverified   want
	}{
		{"REVIEW", "", want{true, false, "REVIEW"}},
		{"REQUIRED", "ZZ Payments Act 2020, s. 4", want{false, false, "BLOCKER"}},
		{"ADVISORY", "", want{true, true, "INFO"}},
		{"", "", want{true, true, "INFO"}},
	} {
		f.exec(`DELETE FROM "OutletReadinessPolicy"`)
		if c.level != "" {
			f.exec(`INSERT INTO "OutletReadinessPolicy" ("countryId","finance","financeLegalBasis","reason") VALUES ($1,$2,NULLIF($3,''),'ZZ')`, f.country, c.level, c.basis)
		}
		for i, o := range outlets {
			w := c.unverified
			if states[i] == "VERIFIED" || states[i] == "HELD" {
				w = want{true, true, ""}
			}
			d := f.want(f.call(admin, "GET", erp+"/outlets/"+o, nil), 200, "").data["readiness"].(map[string]any)
			got := want{ready: d["ready"] == true, automatic: d["automatic"] == true}
			for _, x := range d["items"].([]any) {
				if x := x.(map[string]any); x["code"] == "PAYOUT_ACCOUNT_UNVERIFIED" {
					got.severity = x["severity"].(string)
				}
			}
			if got != w {
				t.Errorf("%q, %s: %+v, want %+v", c.level, states[i], got, w)
			}
		}
		if c.level == "REQUIRED" {
			f.want(f.call(admin, "POST", erp+"/outlets/"+outlets[0]+"/activate", map[string]any{"reason": "x"}), 409, "OUTLET_NOT_READY")
		}
	}

	// No policy is left: every one of them starts by itself, and sells.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.m.merchant.RunJobs(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)))
	until(t, "all activated by themselves", func() bool {
		return f.count(`SELECT count(*)::int FROM "Outlet" WHERE "status" = 'ACTIVE' AND "id" = ANY($1)`, outlets) == len(outlets)
	})
	cancel()
	// And goes on trading when the strictest policy arrives afterwards.
	f.exec(`INSERT INTO "OutletReadinessPolicy" ("countryId","finance","financeLegalBasis","reason") VALUES ($1,'REQUIRED','ZZ Payments Act 2020, s. 4','ZZ')`, f.country)
	for i, o := range outlets {
		if x := f.offered(map[string]any{"outletIds": []string{o}}, o); x == nil || x["acceptingOrders"] != true {
			t.Errorf("%s does not trade: %+v", states[i], x)
		}
	}
}

// Who sees which outlets: a merchant its own, a restricted member those it
// covers, an admin its country's.
func TestOutletReadsAreScoped(t *testing.T) {
	f := newCfx(t)
	owner, other := f.merchant(), f.merchant()
	a, b := f.outlet(owner.merchant, "ACTIVE"), f.outlet(owner.merchant, "PENDING_ACTIVATION")
	staff := f.user()
	staff.merchant = owner.merchant
	member := f.one(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,'OUTLET_MANAGER','ACTIVE','RESTRICTED',now()) RETURNING "id"`, owner.merchant, staff.id)
	f.exec(`INSERT INTO "MerchantMemberOutlet" ("memberId","outletId","merchantId") VALUES ($1,$2,$3)`, member, a, owner.merchant)
	total := func(w who, path string) any {
		t.Helper()
		return f.want(f.call(w, "GET", path, nil), 200, "").data["total"]
	}
	if n := total(owner, mer+"/outlets"); n != 2.0 {
		t.Errorf("the owner sees %v", n)
	}
	if n := total(owner, mer+"/outlets?status=ACTIVE"); n != 1.0 {
		t.Errorf("active: %v", n)
	}
	if n := total(staff, mer+"/outlets"); n != 1.0 {
		t.Errorf("the member sees %v", n)
	}
	for _, p := range []string{"", "/operating-hours", "/availability"} {
		f.want(f.call(staff, "GET", mer+"/outlets/"+a+p, nil), 200, "")
		if r := f.call(staff, "GET", mer+"/outlets/"+b+p, nil); r.status != 404 {
			t.Errorf("another outlet%s: %d", p, r.status)
		}
		if r := f.call(other, "GET", mer+"/outlets/"+a+p, nil); r.status != 404 {
			t.Errorf("another merchant's%s: %d", p, r.status)
		}
	}
	hours := map[string]any{"hours": []any{map[string]any{"dayOfWeek": "MONDAY", "openTime": "09:00", "closeTime": "17:00"}}}
	f.want(f.call(staff, "PUT", mer+"/outlets/"+a+"/operating-hours", hours), 200, "")
	if r := f.call(staff, "PUT", mer+"/operating-hours", hours); r.status != 403 {
		t.Errorf("a member set the business hours: %d", r.status)
	}
	f.want(f.call(owner, "PUT", mer+"/operating-hours", hours), 200, "")

	in, out := f.admin(f.country, iam.PermMerchantsOutletsRead), f.admin(f.elsewhere, iam.PermMerchantsOutletsRead)
	if x, y := total(in, erp+"/outlets"), total(out, erp+"/outlets"); x != 2.0 || y != 0.0 {
		t.Errorf("admins see %v and %v", x, y)
	}
	f.want(f.call(in, "GET", erp+"/outlets/"+a, nil), 200, "")
	f.want(f.call(out, "GET", erp+"/outlets/"+a, nil), 404, "NOT_FOUND")
	f.want(f.call(out, "GET", erp+"/outlets?country="+f.country, nil), 404, "COUNTRY_NOT_FOUND")
	csv := f.call(in, "GET", erp+"/outlets/export?status=ACTIVE", nil)
	if csv.status != 200 || strings.Count(strings.TrimSpace(csv.raw), "\n") != 1 || !strings.HasPrefix(strings.TrimPrefix(csv.raw, "\ufeff"), "Outlet,Merchant,") {
		t.Errorf("export: %d %q", csv.status, csv.raw)
	}
	if r := f.call(f.admin(f.country, iam.PermMerchantsAccountsRead), "GET", erp+"/outlets", nil); r.status != 403 {
		t.Errorf("without the permission: %d", r.status)
	}
	policies := f.admin(f.country, iam.PermSettingsOutletReadinessRead, iam.PermSettingsOutletReadinessManage)
	f.want(f.call(policies, "POST", erp+"/readiness-policies", map[string]any{"countryId": f.country, "cityId": f.city, "activation": "MANUAL", "reason": "a launch"}), 201, "")
	f.want(f.call(policies, "POST", erp+"/readiness-policies", map[string]any{"countryId": f.elsewhere, "activation": "MANUAL", "reason": "x"}), 404, "COUNTRY_NOT_FOUND")
	if r := f.call(in, "GET", erp+"/readiness-policies", nil); r.status != 403 {
		t.Errorf("policies without the permission: %d", r.status)
	}
}

// The retired addresses are gone, and the internal route needs its secret.
func TestRetiredOutletRoutes(t *testing.T) {
	f := newCfx(t)
	m := f.merchant()
	o := f.outlet(m.merchant, "ACTIVE")
	for _, p := range [][2]string{{"POST", mer + "/profile/publish"}, {"POST", mer + "/profile/unpublish"}, {"GET", mer + "/profile/go-live-status"},
		{"PATCH", mer + "/outlets/" + o + "/close"}, {"PATCH", mer + "/outlets/" + o + "/deactivate"}, {"GET", "/internal/v1/compliance/outlets/" + o + "/clearance"}} {
		if r := f.call(m, p[0], p[1], nil); r.status != 404 && r.status != 405 {
			t.Errorf("%s %s: %d", p[0], p[1], r.status)
		}
	}
	good := f.internal
	f.internal = fakeSecret('x')
	if r := f.call(who{}, "POST", "/internal/v1/customer/outlets/trading", map[string]any{"outletIds": []string{o}}); r.status != 401 && r.status != 403 {
		t.Errorf("without the secret: %d", r.status)
	}
	f.internal = good
}
