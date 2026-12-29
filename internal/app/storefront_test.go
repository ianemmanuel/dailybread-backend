package app

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront"
)

// Part 3: what customers read and are quoted, over the real modules.

const cust = "/api/customer/v1"

// newShop is a merchant whose two outlets trade, in a market customers browse.
func newShop(t *testing.T) *menu {
	t.Helper()
	m := newMenu(t)
	around := `{"type":"Polygon","coordinates":[[[36,-2],[37,-2],[37,-1],[36,-1],[36,-2]]]}`
	m.exec(`UPDATE "Country" SET "readyForCustomerOperations"=true WHERE "id"=$1`, m.country)
	area := m.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt") VALUES ($1,'ZZ Area','ZZ Area','zz-area','Africa/Nairobi',$2,now()) RETURNING "id"`, m.country, around)
	m.exec(`INSERT INTO "OperationalZone" ("marketplaceAreaId","name","publicName","boundaries","orderingEnabled","merchantDeliveryEnabled","activatedAt") VALUES ($1,'ZZ Zone','ZZ Zone',$2,true,true,now())`, area, around)
	m.exec(`INSERT INTO "MerchantProfile" ("merchantAccountId","displayName") VALUES ($1,'ZZ Brand')`, m.owner.merchant)
	m.exec(`UPDATE "Outlet" SET "deliveryRadius"=5, "deliveryFeeMinor"=10000, "clearanceStatus"='CLEARED'`)
	for _, o := range m.outlets {
		m.exec(`INSERT INTO "OutletOperatingHours" ("outletId","dayOfWeek","openTime","closeTime") SELECT $1, unnest(enum_range(NULL::"DayOfWeek")), '00:00', '23:59'`, o)
		// The minute before midnight has no hours: a test that runs then is not to fail.
		m.exec(`INSERT INTO "OutletAvailabilityOverride" ("outletId","merchantId","mode","startsAt","endsAt","untilBoundary") VALUES ($1,$2,'FORCE_OPEN',now() - interval '1 hour',now() + interval '40 days',false)`, o, m.owner.merchant)
	}
	return m
}

// trades fails the test with the reasons when an outlet of it does not trade.
func (m *menu) trades() *menu {
	m.t.Helper()
	for _, o := range m.outlets {
		if x := m.ok(m.owner, "GET", mer+"/outlets/"+o, nil)["trading"].(obj); x["operational"] != true {
			m.t.Fatalf("does not trade: %v", x["reasons"])
		}
	}
	return m
}

func (m *menu) browse(path string) res { m.t.Helper(); return m.call(who{}, "GET", cust+path, nil) }

// page is an outlet's page, and items the items on it by name.
func (m *menu) page(outlet, query string) (obj, map[string]obj) {
	m.t.Helper()
	p := m.want(m.browse("/outlets/"+outlet+query), 200, "").data
	items := map[string]obj{}
	for _, s := range list(p, "sections") {
		for _, i := range list(s, "items") {
			items[i["name"].(string)] = with(i, obj{"under": s["name"]})
		}
	}
	return p, items
}

func names(items map[string]obj) string {
	out := []string{}
	for n := range items {
		out = append(out, strings.TrimPrefix(n, "ZZ "))
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func (m *menu) publish(name string, schedule obj, items []obj, outlets ...any) obj {
	m.t.Helper()
	x := m.ok(m.owner, "POST", catM+"/menus", menuBody(name, schedule, items, outlets...))
	return m.want(m.menuStatus(x, "PUBLISHED"), 200, "").data
}

func line(offering string, quantity int, choices ...string) obj {
	return obj{"offeringId": offering, "quantity": quantity, "choiceIds": append([]string{}, choices...)}
}

func (m *menu) quote(outlet string, more obj, lines ...obj) obj {
	m.t.Helper()
	return m.want(m.call(who{}, "POST", cust+"/selection-quotes", with(obj{"outletId": outlet, "lines": lines}, more)), 200, "").data
}

func wrong(q obj) string {
	out := []string{}
	for _, p := range list(q, "problems") {
		out = append(out, p["code"].(string))
	}
	return strings.Join(out, ",")
}

func query(t time.Time) string { return "?fulfilAt=" + url.QueryEscape(t.UTC().Format(time.RFC3339)) }

// §2.B: an outlet with no published menu sells its catalogue; the first one it
// publishes takes over, for good.
func TestMenusGovernWhatIsSold(t *testing.T) {
	m := newShop(t)
	a, b := m.outlets[0], m.outlets[1]
	stew, tea := m.item("ZZ Stew", 500), m.item("ZZ Tea", 100)
	m.trades()
	draft := m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)))
	if p, items := m.page(a, ""); names(items) != "Stew,Tea" || len(list(p, "menus")) != 0 || items["ZZ Tea"]["isAvailable"] != true {
		t.Fatalf("no menu published: %v", names(items))
	}

	// The first: what is on no menu of the outlet's is no longer sold there, and only there.
	impact := m.ok(m.owner, "POST", catM+"/menus/"+id(draft)+"/status/impact", obj{"status": "PUBLISHED"})
	if !strings.Contains(fmt.Sprint(impact), "ZZ Tea") {
		t.Errorf("the merchant is not told what stops: %v", impact)
	}
	lunch := m.want(m.menuStatus(draft, "PUBLISHED"), 200, "").data
	p, items := m.page(a, "")
	if names(items) != "Stew" || len(list(p, "menus")) != 1 || list(p, "menus")[0]["isServing"] != true {
		t.Fatalf("the first menu: %v, %v", names(items), p["menus"])
	}
	if _, items := m.page(b, ""); names(items) != "Stew,Tea" {
		t.Fatalf("the other outlet: %v", names(items))
	}
	gone := id(m.offering(tea, a))
	m.want(m.browse("/meals/"+gone), 404, "MEAL_NOT_FOUND")
	if q := m.quote(a, nil, line(gone, 1)); wrong(q) != "ITEM_NOT_SOLD_HERE" || q["orderable"] != false {
		t.Fatalf("quoted: %v", q)
	}

	// Another adds to it; one that serves at other times leaves its items visible.
	tomorrow := time.Now().Add(24 * time.Hour)
	day := strings.ToUpper(tomorrow.In(clock(t)).Weekday().String())
	drinks := m.publish("ZZ Drinks", windows(window(day, "00:00", "23:59")), []obj{tea}, serves(a, nil))
	_, items = m.page(a, "")
	if x := items["ZZ Tea"]; names(items) != "Stew,Tea" || x["isAvailable"] != false || x["unavailableReason"] != "OUTSIDE_SERVING_HOURS" || x["nextServedAt"] == nil || x["priceMinor"] != 100.0 {
		t.Fatalf("outside its hours: %v", x)
	}
	noon := time.Date(tomorrow.In(clock(t)).Year(), tomorrow.In(clock(t)).Month(), tomorrow.In(clock(t)).Day(), 12, 0, 0, 0, clock(t))
	if p, items := m.page(a, query(noon)); items["ZZ Tea"]["isAvailable"] != true || p["fulfilAt"] == nil {
		t.Fatalf("for tomorrow: %v", items["ZZ Tea"])
	}
	if q := m.quote(a, nil, line(gone, 1)); wrong(q) != "ITEM_OUTSIDE_SERVING_HOURS" || list(q, "problems")[0]["nextAt"] == nil {
		t.Fatalf("quoted now: %v", q["problems"])
	}
	if q := m.quote(a, obj{"fulfilAt": noon}, line(gone, 1)); q["orderable"] != true {
		t.Fatalf("quoted for tomorrow: %v", q["problems"])
	}
	for _, bad := range []string{"?fulfilAt=tomorrow", query(time.Now().Add(-time.Hour)), query(time.Now().Add(60 * 24 * time.Hour))} {
		m.want(m.browse("/outlets/"+a+bad), 400, "INVALID_FULFILMENT_TIME")
	}

	// An outlet's own schedule of a menu, and a date of its own: closed all today.
	today := nairobi(time.Now())[:10]
	m.publish("ZZ Specials", always(), []obj{stew}, serves(b, with(always(), obj{"dates": []any{obj{"date": today, "hours": []any{}}}})))
	if _, items := m.page(b, ""); names(items) != "Stew" || items["ZZ Stew"]["unavailableReason"] != "OUTSIDE_SERVING_HOURS" {
		t.Fatalf("a day off: %v", items)
	}

	// Archived since: off every menu it is on. The menu that is left empty is not shown.
	tea = m.get("/items/" + id(tea))
	m.status(tea, "ARCHIVED")
	if p, items := m.page(a, ""); names(items) != "Stew" || len(list(p, "menus")) != 1 {
		t.Fatalf("an archived item: %v, %v", names(items), p["menus"])
	}
	// The last menu retired: nothing is sold, rather than everything again.
	m.want(m.menuStatus(drinks, "RETIRED"), 200, "")
	m.want(m.menuStatus(lunch, "RETIRED"), 200, "")
	m.want(m.browse("/outlets/"+a), 404, "OUTLET_NOT_FOUND")
	if n, err := m.m.catalogue.SellableListings(context.Background(), m.db, m.outlets); err != nil || n[a] != 0 || n[b] != 1 {
		t.Fatalf("%v, %v", n, err)
	}
}

func clock(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// Whatever keeps an item from customers is what the merchant is told, and the
// reads, the count that opens an outlet and the quote all agree.
func TestBlockersExplainListable(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	sauce := m.group("ZZ Sauce", "MODIFIER", 1, 1, own("Hot", 0), own("Mild", 0))
	section := m.ok(m.owner, "POST", catM+"/sections", obj{"name": "ZZ Mains"})
	m.item("ZZ Anchor", 100) // so that the outlet trades whatever becomes of the other
	stew := m.item("ZZ Stew", 500, id(sauce))
	inSection := m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(with(m.itemBody("ZZ Stew", 500, id(sauce)), obj{"sectionId": id(section)}), obj{"expectedUpdatedAt": m.get("/items/" + id(stew))["updatedAt"]}))
	offering := id(m.offering(inSection, a))
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	for name, c := range map[string][2]string{
		"listed":              {`SELECT $1::text`, ``},
		"sold out":            {`UPDATE "Meal" SET "isAvailable"=false WHERE "id"=$1`, `UPDATE "Meal" SET "isAvailable"=true WHERE "id"=$1`},
		"hidden":              {`UPDATE "Meal" SET "adminHiddenAt"=now() WHERE "id"=$1`, `UPDATE "Meal" SET "adminHiddenAt"=NULL WHERE "id"=$1`},
		"suspended here":      {`UPDATE "Meal" SET "adminStatus"='SUSPENDED' WHERE "id"=$1`, `UPDATE "Meal" SET "adminStatus"='ACTIVE' WHERE "id"=$1`},
		"archived":            {`UPDATE "MenuItem" SET "status"='ARCHIVED' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`, `UPDATE "MenuItem" SET "status"='ACTIVE' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`},
		"item held":           {`UPDATE "MenuItem" SET "reviewStatus"='FLAGGED' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`, `UPDATE "MenuItem" SET "reviewStatus"='AUTO_APPROVED' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`},
		"banned":              {`UPDATE "MenuItem" SET "adminStatus"='BANNED' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`, `UPDATE "MenuItem" SET "adminStatus"='ACTIVE' WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`},
		"its group held":      {`UPDATE "ModifierGroup" SET "reviewStatus"='FLAGGED' WHERE $1<>''`, `UPDATE "ModifierGroup" SET "reviewStatus"='AUTO_APPROVED' WHERE $1<>''`},
		"its section held":    {`UPDATE "MenuSection" SET "reviewStatus"='FLAGGED' WHERE $1<>''`, `UPDATE "MenuSection" SET "reviewStatus"='AUTO_APPROVED' WHERE $1<>''`},
		"its section hidden":  {`INSERT INTO "OutletSection" ("merchantId","outletId","sectionId","position","isHidden") SELECT "merchantId","outletId",(SELECT "id" FROM "MenuSection" LIMIT 1),0,true FROM "Meal" WHERE "id"=$1`, `DELETE FROM "OutletSection" WHERE $1<>''`},
		"every choice is out": {`UPDATE "ModifierOption" SET "isAvailable"=false WHERE $1<>''`, `UPDATE "ModifierOption" SET "isAvailable"=true WHERE $1<>''`},
		"on no menu":          {`INSERT INTO "OutletCatalogue" ("outletId","merchantId","menusSince") SELECT "outletId","merchantId",now() FROM "Meal" WHERE "id"=$1`, `DELETE FROM "OutletCatalogue" WHERE $1<>''`},
	} {
		m.exec(c[0], offering)
		d := m.ok(boss, "GET", catA+"/offerings/"+offering, nil)
		n, err := m.m.catalogue.SellableListings(context.Background(), m.db, []string{a})
		if err != nil {
			t.Fatal(err)
		}
		// The item is one of two that sell, unless the outlet sells nothing at all.
		counted := n[a] == 2
		page := m.browse("/meals/" + offering)
		if d["listable"] != counted || (len(d["blockers"].([]any)) == 0) != counted || (page.status == 200) != counted {
			t.Errorf("%s: listable %v, blockers %v, counted %v, its page %d", name, d["listable"], d["blockers"], n[a], page.status)
		}
		sold := wrong(m.quoteOrGone(a, line(offering, 1))) != "ITEM_NOT_SOLD_HERE"
		if sold != counted {
			t.Errorf("%s: quoted %v, counted %v", name, sold, counted)
		}
		if name == "its section held" && !counted {
			t.Error("a held section took its items off sale")
		}
		if c[1] != "" {
			m.exec(c[1], offering)
		}
	}
}

// quoteOrGone is a quote; an outlet that sells nothing sells not this either.
func (m *menu) quoteOrGone(outlet string, lines ...obj) obj {
	m.t.Helper()
	r := m.call(who{}, "POST", cust+"/selection-quotes", obj{"outletId": outlet, "lines": lines})
	if r.status == 404 {
		return obj{"problems": []any{obj{"code": "ITEM_NOT_SOLD_HERE"}}}
	}
	return m.want(r, 200, "").data
}

// §2.D: a held name is never shown; what is under it stays on sale.
func TestHeldNamesAreNeutral(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	bad := "ZZ shit" // on the platform's word list
	stew := m.item("ZZ Stew", 500)
	section := m.ok(m.owner, "POST", catM+"/sections", obj{"name": bad + " mains"})
	stew = m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(with(m.itemBody("ZZ Stew", 500), obj{"sectionId": id(section)}), obj{"expectedUpdatedAt": stew["updatedAt"]}))
	menu := m.publish(bad+" lunch", always(), []obj{stew}, serves(a, nil))

	r := m.want(m.browse("/outlets/"+a), 200, "")
	if strings.Contains(r.raw, bad) {
		t.Fatalf("shown: %s", r.raw)
	}
	p, items := m.page(a, "")
	if x := items["ZZ Stew"]; x["under"] != "Other items" || x["isAvailable"] != true || list(p, "menus")[0]["name"] != "Menu" {
		t.Fatalf("under %v on %v", x["under"], p["menus"])
	}
	if q := m.quote(a, nil, line(id(m.offering(stew, a)), 1)); q["orderable"] != true {
		t.Fatalf("not sold: %v", q["problems"])
	}
	if r := m.want(m.browse("/meals/"+id(m.offering(stew, a))), 200, ""); strings.Contains(r.raw, bad) {
		t.Fatalf("shown on the item: %s", r.raw)
	}

	// The queue: who may read it, who may decide, and only in their country.
	reader, away := m.admin(m.country, iam.PermMerchantsMealsRead), m.admin(m.elsewhere, iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate)
	boss := m.admin(m.country, iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate)
	queue := func(w who) []obj { return list(m.ok(w, "GET", catA+"/labels", nil), "labels") }
	if len(queue(boss)) != 2 || len(queue(reader)) != 2 || len(queue(away)) != 0 {
		t.Fatalf("queued: %v", queue(boss))
	}
	held := queue(boss)
	of := func(kind string) obj { return find(held, "kind", kind) }
	kinds := []string{held[0]["kind"].(string), held[1]["kind"].(string)}
	slices.Sort(kinds)
	menuKind, sectionKind := kinds[0], kinds[1]
	path := func(kind string) string { return catA + "/labels/" + kind + "/" + id(of(kind)) }
	seenAt := func(kind string) obj { return obj{"expectedUpdatedAt": of(kind)["updatedAt"]} }
	if r := m.call(reader, "POST", path(menuKind)+"/approve", seenAt(menuKind)); r.status != 403 {
		t.Errorf("a reader decided: %d", r.status)
	}
	m.want(m.call(away, "POST", path(menuKind)+"/approve", seenAt(menuKind)), 404, "NOT_FOUND")
	m.logged(func() { m.ok(boss, "POST", path(menuKind)+"/approve", seenAt(menuKind)) }, "catalogue_menu.name_approved")
	if p, _ := m.page(a, ""); list(p, "menus")[0]["name"] != bad+" lunch" {
		t.Fatalf("approved, and still %v", p["menus"])
	}
	// Sent back it stays hidden, and the merchant hears why; another name is screened again.
	m.ok(boss, "POST", path(sectionKind)+"/send-back", with(seenAt(sectionKind), obj{"reasonCode": "ZZ_GROUP_SEND_BACK"}))
	if r := m.want(m.browse("/outlets/"+a), 200, ""); strings.Contains(r.raw, bad+" mains") {
		t.Fatal("shown after it was sent back")
	}
	x := m.get("/menus/" + id(menu))
	m.want(m.call(m.owner, "PUT", catM+"/menus/"+id(menu), with(menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)), obj{"expectedUpdatedAt": x["updatedAt"]})), 200, "")
	if p, _ := m.page(a, ""); list(p, "menus")[0]["name"] != "ZZ Lunch" {
		t.Fatalf("renamed: %v", p["menus"])
	}
}

// §3.E: every kind of price, on the page and in the quote alike; and nothing a
// client says about a price is read.
func TestQuotePrices(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	cheese := m.addOn("ZZ Cheese", 150)
	extras := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 300))
	stew := m.item("ZZ Stew", 1000, id(size), id(extras))
	tea := m.item("ZZ Tea", 101)
	o, tea1 := id(m.offering(stew, a)), id(m.offering(tea, a))
	large := id(list(size, "choices")[1])
	extra := id(list(extras, "choices")[0])

	for name, c := range map[string]struct {
		rule any
		unit float64
	}{"the item's": {nil, 1000}, "of its own": {700, 700}, "less": {fixed(-250), 750}, "more": {fixed(99), 1099}, "a percentage": {percent(1050), 1105}} {
		was := m.offering(stew, a)
		expected := obj{"offered": true, "price": was["price"]}
		m.want(m.price(stew, with(at(a, c.rule), obj{"expected": expected})), 200, "")
		_, items := m.page(a, "")
		q := m.quote(a, nil, line(o, 2, large, extra, extra))
		l := list(q, "lines")[0]
		if items["ZZ Stew"]["priceMinor"] != c.unit || l["listMinor"] != c.unit || l["unitMinor"] != c.unit+450 || l["subtotalMinor"] != 2*(c.unit+450) || q["orderable"] != true {
			t.Errorf("%s: the page %v, the quote %v, %v", name, items["ZZ Stew"]["priceMinor"], l, q["problems"])
		}
		if got := q["totals"].(obj); got["totalMinor"] != 2*(c.unit+450)+10000 || got["taxMinor"] != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	now := m.offering(stew, a)["price"]
	m.want(m.price(stew, with(at(a, nil), obj{"expected": obj{"offered": true, "price": now}})), 200, "")

	// A client's own figures change nothing.
	plain := m.quote(a, nil, line(o, 1, large))
	forged := m.quote(a, obj{"totals": obj{"totalMinor": 1}}, with(line(o, 1, large), obj{"unitMinor": 1, "priceMinor": 1, "discountMinor": 999}))
	if plain["key"] != forged["key"] || fmt.Sprint(plain["totals"]) != fmt.Sprint(forged["totals"]) {
		t.Fatalf("tampered: %v", forged["totals"])
	}

	// Tax on top, 16%; 20% off the stew beats 100 off an order, and 100 off a tea.
	cat := m.one(`INSERT INTO "TaxCategory" ("code","slug","name") VALUES ('ZZ','zz','ZZ Food') RETURNING "id"`)
	m.exec(`INSERT INTO "CountryTaxConfig" ("countryId","pricesIncludeTax","taxName") VALUES ($1,false,'VAT')`, m.country)
	m.exec(`INSERT INTO "CountryTaxRate" ("countryId","taxCategoryId","rateBps","isStandard") VALUES ($1,$2,1600,true)`, m.country, cat)
	m.exec(`INSERT INTO "Discount" ("merchantId","name","type","percentBps","startsAt") VALUES ($1,'ZZ private name','PERCENTAGE_OFF_ITEMS',2000,now() - interval '1 day')`, m.owner.merchant)
	m.exec(`INSERT INTO "Discount" ("merchantId","name","type","amountMinor","startsAt") VALUES ($1,'ZZ order','AMOUNT_OFF_ORDER',100,now() - interval '1 day')`, m.owner.merchant)
	r := m.want(m.browse("/outlets/"+a), 200, "")
	if strings.Contains(r.raw, "ZZ private name") {
		t.Error("the merchant's own name for its offer is shown")
	}
	q := m.quote(a, nil, line(o, 1, large))
	if x := q["totals"].(obj); x["subtotalMinor"] != 1300.0 || x["discountMinor"] != 260.0 || x["taxMinor"] != 166.0 || x["foodMinor"] != 1206.0 || x["taxLabel"] != "VAT" {
		t.Errorf("20%% off: %v", x)
	}
	q = m.quote(a, nil, line(tea1, 1))
	if x := q["totals"].(obj); x["discountMinor"] != 100.0 || x["foodMinor"] != 1.0 {
		t.Errorf("100 off the order: %v", x)
	}
	// What the merchant is shown is what customers pay.
	mine := m.ok(m.owner, "GET", "/api/merchant/v1/menu-pricing?menuItemIds="+id(stew), nil)
	here := find(list(list(mine, "items")[0], "outlets"), "outletId", a)["pricing"].(obj)
	_, items := m.page(a, "")
	if here["priceMinor"] != 800.0 || items["ZZ Stew"]["priceMinor"] != 800.0 || items["ZZ Stew"]["wasPriceMinor"] != 1000.0 {
		t.Errorf("the merchant sees %v, a customer %v", here, items["ZZ Stew"]["priceMinor"])
	}
	other := m.merchant()
	if x := m.ok(other, "GET", "/api/merchant/v1/menu-pricing?menuItemIds="+id(stew), nil); len(list(x, "items")) != 0 {
		t.Errorf("another merchant's: %v", x)
	}

	m.exec(`UPDATE "Outlet" SET "minimumOrderMinor"=5000 WHERE "id"=$1`, a)
	if q := m.quote(a, nil, line(tea1, 1)); wrong(q) != "BELOW_MINIMUM_ORDER" {
		t.Errorf("below the minimum: %v", q["problems"])
	}
}

// §2.G: a price that changed is said to have, and is agreed to again.
func TestQuotePriceChanged(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	stew := m.item("ZZ Stew", 1000)
	l := line(id(m.offering(stew, a)), 1)
	q := m.quote(a, nil, l)
	agreed := obj{"reviewedKey": q["key"]}
	if q["review"] != "NONE" || m.quote(a, agreed, l)["review"] != "SAME" {
		t.Fatalf("%v", q)
	}
	if x := m.quote(a, agreed, with(l, obj{"quantity": 2})); x["review"] != "DIFFERENT_SELECTION" {
		t.Errorf("two of them: %v", x["review"])
	}
	// Its name is no part of its price.
	stew = m.get("/items/" + id(stew))
	stew = m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(m.itemBody("ZZ Beef stew", 1000), obj{"expectedUpdatedAt": stew["updatedAt"]}))
	if x := m.quote(a, agreed, l); x["review"] != "SAME" {
		t.Errorf("renamed: %v", x["review"])
	}
	m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(m.itemBody("ZZ Beef stew", 1200), obj{"expectedUpdatedAt": stew["updatedAt"]}))
	x := m.quote(a, agreed, l)
	if x["review"] != "PRICE_CHANGED" || x["orderable"] != true || list(x, "lines")[0]["unitMinor"] != 1200.0 {
		t.Fatalf("dearer: %v", x)
	}
	if y := m.quote(a, obj{"reviewedKey": x["key"]}, l); y["review"] != "SAME" {
		t.Errorf("agreed to again: %v", y["review"])
	}
	if y := m.quote(a, obj{"reviewedKey": "made up"}, l); y["review"] != "DIFFERENT_SELECTION" {
		t.Errorf("made up: %v", y["review"])
	}
	// The outlet's fee is part of what is paid; a new minimum is not.
	m.exec(`UPDATE "Outlet" SET "minimumOrderMinor"=10 WHERE "id"=$1`, a)
	if y := m.quote(a, obj{"reviewedKey": x["key"]}, l); y["review"] != "SAME" {
		t.Errorf("a minimum: %v", y["review"])
	}
	m.exec(`UPDATE "Outlet" SET "deliveryFeeMinor"=20000 WHERE "id"=$1`, a)
	if y := m.quote(a, obj{"reviewedKey": x["key"]}, l); y["review"] != "PRICE_CHANGED" {
		t.Errorf("a dearer delivery: %v", y["review"])
	}
}

// Everything that is wrong with a selection is said at once, each by its code.
func TestQuoteProblems(t *testing.T) {
	m := newShop(t)
	a, b := m.outlets[0], m.outlets[1]
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	heat := m.group("ZZ Heat", "MODIFIER", 1, 1, own("Hot", 0), own("Mild", 0))
	stew, cola, juice := m.item("ZZ Stew", 500, id(size)), m.item("ZZ Cola", 100), m.item("ZZ Juice", 120, id(heat))
	small, large := id(list(size, "choices")[0]), id(list(size, "choices")[1])
	hot := id(list(heat, "choices")[0])
	combo := m.ok(m.owner, "POST", catM+"/items", with(m.comboBody("ZZ Lunch", 550, part("Main", true, pick(stew, 0)), part("Drink", false, pick(cola, 0), pick(juice, 50))),
		obj{"offerings": []any{at(a, nil), at(b, nil)}}))
	m.status(combo, "ACTIVE")
	o, lunch := id(m.offering(stew, a)), id(m.offering(combo, a))
	_, items := m.page(a, "")
	parts := list(items["ZZ Lunch"], "parts")
	main, drink := id(parts[0]), id(parts[1])
	if items["ZZ Lunch"]["isCombo"] != true || len(list(parts[1], "items")) != 2 {
		t.Fatalf("the combo: %v", items["ZZ Lunch"])
	}
	picked := func(slot string, item obj, choices ...string) obj {
		return obj{"slotId": slot, "itemId": id(item), "choiceIds": append([]string{}, choices...)}
	}
	meal := func(parts ...any) obj { return with(line(lunch, 1), obj{"parts": parts}) }
	for name, c := range map[string]struct {
		line  obj
		codes string
		unit  float64
	}{
		"as it should be":            {line(o, 1, large), "", 600},
		"nothing chosen":             {line(o, 1), "REQUIRED_CHOICE_MISSING", 0},
		"both sizes":                 {line(o, 1, small, large), "TOO_MANY_CHOICES", 0},
		"a choice of another item's": {line(o, 1, small, hot), "CHOICE_NOT_ON_ITEM", 0},
		"the other outlet's":         {line(id(m.offering(stew, b)), 1, small), "ITEM_NOT_SOLD_HERE", 0},
		"nobody's":                   {line("nope", 1), "ITEM_NOT_SOLD_HERE", 0},
		"a combo":                    {meal(picked(main, stew, large), picked(drink, juice, hot)), "", 700},
		"without its drink":          {meal(picked(main, stew, small)), "", 550},
		"without its main":           {meal(picked(drink, cola)), "REQUIRED_PART_MISSING", 0},
		"a part it does not have":    {meal(picked(main, stew, small), picked("nope", cola)), "PART_NOT_OFFERED", 0},
		"an item not of that part":   {meal(picked(main, cola)), "PART_NOT_OFFERED", 0},
		"two mains":                  {meal(picked(main, stew, small), picked(main, stew, small)), "PART_NOT_OFFERED", 0},
		"a part unfinished":          {meal(picked(main, stew)), "REQUIRED_CHOICE_MISSING", 0},
	} {
		q := m.quote(a, nil, c.line)
		if wrong(q) != c.codes || q["orderable"] != (c.codes == "") || (c.codes == "" && list(q, "lines")[0]["unitMinor"] != c.unit) {
			t.Errorf("%s: %s, %v", name, wrong(q), q["lines"])
		}
	}
	if q := m.quote(a, nil); wrong(q) != "EMPTY_SELECTION" {
		t.Errorf("nothing: %v", wrong(q))
	}
	for _, bad := range []obj{line(o, 0), line(o, 51)} {
		m.want(m.call(who{}, "POST", cust+"/selection-quotes", obj{"outletId": a, "lines": []any{bad}}), 400, "INVALID_QUANTITY")
	}
	many := make([]any, 51)
	for i := range many {
		many[i] = line(o, 1, small)
	}
	m.want(m.call(who{}, "POST", cust+"/selection-quotes", obj{"outletId": a, "lines": many}), 400, "SELECTION_TOO_LARGE")
	m.want(m.call(who{}, "POST", cust+"/selection-quotes", obj{"outletId": "nope", "lines": []any{}}), 404, "OUTLET_NOT_FOUND")
	m.want(m.call(who{}, "POST", cust+"/selection-quotes", obj{"lines": []any{}}), 400, "VALIDATION_ERROR")

	// Out, and back by itself; a choice, a part, the item.
	back := m.one(`SELECT to_char(now() + interval '1 hour', 'YYYY-MM-DD"T"HH24:MI:SS')`)
	m.exec(`INSERT INTO "OutletChoiceSoldOut" ("merchantId","outletId","optionId","until") SELECT "merchantId",$1,$2,$3::timestamp FROM "Outlet" WHERE "id"=$1`, a, large, back)
	if q := m.quote(a, nil, line(o, 1, large)); wrong(q) != "CHOICE_UNAVAILABLE" || list(q, "problems")[0]["nextAt"] == nil {
		t.Errorf("a size out: %v", q["problems"])
	}
	m.exec(`UPDATE "Meal" SET "isAvailable"=false, "soldOutUntil"=$2::timestamp WHERE "id"=$1`, o, back)
	q := m.quote(a, nil, line(o, 1, small), meal(picked(main, stew, small)))
	if wrong(q) != "ITEM_SOLD_OUT,ITEM_SOLD_OUT" {
		t.Errorf("the stew out: %v", wrong(q))
	}
	if q := m.quote(a, obj{"fulfilAt": time.Now().Add(2 * time.Hour)}, line(o, 1, large)); q["orderable"] != true {
		t.Errorf("in two hours: %v", q["problems"])
	}
	m.exec(`UPDATE "Meal" SET "soldOutUntil"=now() - interval '1 second' WHERE "id"=$1`, o)
	if q := m.quote(a, nil, line(o, 1, small)); q["orderable"] != true {
		t.Errorf("its time came: %v", q["problems"])
	}

	// How far it delivers, and an outlet that is closed.
	if q := m.quote(a, obj{"latitude": -1.281, "longitude": 36.821}, line(o, 1, small)); q["orderable"] != true || q["delivery"].(obj)["deliversHere"] != true {
		t.Errorf("near: %v %v", q["delivery"], q["problems"])
	}
	if q := m.quote(a, obj{"latitude": -1.5, "longitude": 36.5}, line(o, 1, small)); wrong(q) != "OUTLET_DOES_NOT_DELIVER" {
		t.Errorf("far: %v", wrong(q))
	}
	if r := m.call(who{}, "POST", cust+"/selection-quotes", obj{"outletId": a, "addressId": "somebody's", "lines": []any{}}); r.status != 401 && r.status != 404 {
		t.Errorf("an address of nobody's: %d %s", r.status, r.raw)
	}
	m.want(m.call(m.owner, "PUT", mer+"/outlets/"+a+"/availability", obj{"mode": "FORCE_CLOSED", "reason": "x"}), 200, "")
	if q := m.quote(a, nil, line(o, 1, small)); wrong(q) != "OUTLET_CLOSED" {
		t.Errorf("closed: %v", wrong(q))
	}
	if _, items := m.page(a, ""); items["ZZ Stew"]["unavailableReason"] != "OUTLET_CLOSED" {
		t.Errorf("closed: %v", items["ZZ Stew"])
	}
	m.want(m.call(m.owner, "PUT", mer+"/outlets/"+a+"/availability", obj{"mode": "FORCE_OPEN"}), 200, "")
	if q := m.quote(a, nil, line(o, 1, small)); q["orderable"] != true {
		t.Errorf("open again: %v", wrong(q))
	}
}

// What customers read says what was declared, and nothing of the merchant's or
// the platform's own.
func TestCustomerAnswersArePublic(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	told := with(m.itemBody("ZZ Satay", 400), obj{"allergens": []any{obj{"allergenId": m.allergens[0], "presence": "CONTAINS"}}, "offerings": []any{at(a, 450)}})
	none := with(m.itemBody("ZZ Water", 50), obj{"allergens": []any{}, "offerings": []any{at(a, nil)}})
	satay := m.status(m.ok(m.owner, "POST", catM+"/items", told), "ACTIVE")
	m.status(m.ok(m.owner, "POST", catM+"/items", none), "ACTIVE")
	m.item("ZZ Bread", 60) // nobody said
	m.exec(`UPDATE "MenuItem" SET "rejectionReason"='ZZ secret', "flagReasons"='{ZZ secret}'`)
	_, items := m.page(a, "")
	if x := list(items["ZZ Satay"], "allergens"); len(x) != 1 || x[0]["presence"] != "CONTAINS" {
		t.Errorf("declared: %v", items["ZZ Satay"]["allergens"])
	}
	if x, ok := items["ZZ Water"]["allergens"].([]any); !ok || len(x) != 0 {
		t.Errorf("declared none: %v", items["ZZ Water"]["allergens"])
	}
	if items["ZZ Bread"]["allergens"] != nil {
		t.Errorf("not declared: %v", items["ZZ Bread"]["allergens"])
	}
	for _, path := range []string{"/outlets/" + a, "/meals/" + id(m.offering(satay, a)), "/discovery/cities/zz-area/outlets", "/discovery/cities/zz-area/meals", "/discovery/outlets?latitude=-1.281&longitude=36.821", "/discovery/meals?latitude=-1.281&longitude=36.821"} {
		r := m.want(m.browse(path), 200, "")
		for _, word := range []string{"ZZ secret", "priceMinorOverride", "basePriceMinor", "reviewStatus", "adminStatus", "flagReasons", "updatedAt", "blockers", "storageKey", "commission", "legalBusinessName"} {
			if strings.Contains(r.raw, word) {
				t.Errorf("%s shows %q", path, word)
			}
		}
	}
	// The feeds: found by name, and gone with the outlet's merchant.
	meals := func(q string) int {
		return len(list(m.want(m.browse("/discovery/cities/zz-area/meals"+q), 200, "").data, "meals"))
	}
	if meals("?search=satay") != 1 || meals("?pageSize=2") != 2 || meals("") != 4 {
		t.Errorf("found %d, a page of %d, of %d", meals("?search=satay"), meals("?pageSize=2"), meals(""))
	}
	itsPage := "/meals/" + id(m.offering(satay, a))
	m.exec(`UPDATE "MerchantAccount" SET "status"='SUSPENDED'`)
	if meals("") != 0 {
		t.Error("a suspended merchant's food is offered")
	}
	m.want(m.browse("/outlets/"+a), 404, "OUTLET_NOT_FOUND")
	m.want(m.browse(itsPage), 404, "MEAL_NOT_FOUND")
}

// What reaches a point, and what a market has whoever asks: an outlet that does
// not deliver there is not found from it, and a country closed to customers has none.
func TestBrowsingFromAnAddress(t *testing.T) {
	m := newShop(t)
	a, b := m.outlets[0], m.outlets[1]
	m.item("ZZ Stew", 500)
	m.exec(`UPDATE "Outlet" SET "latitude"=-1.9, "longitude"=36.1 WHERE "id"=$1`, b)
	found := func(path, key string) string {
		out := []string{}
		for _, x := range list(m.want(m.browse(path), 200, "").data, key) {
			out = append(out, x["outletId"].(string))
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	both := []string{a, b}
	slices.Sort(both)
	near := "?latitude=-1.281&longitude=36.821"
	if got := found("/discovery/outlets"+near, "outlets"); got != a {
		t.Errorf("places near: %q", got)
	}
	if got := found("/discovery/meals"+near, "meals"); got != a {
		t.Errorf("dishes near: %q", got)
	}
	if got := found("/discovery/outlets?latitude=-1.5&longitude=36.5", "outlets"); got != "" {
		t.Errorf("where nobody delivers: %q", got)
	}
	if got := found("/discovery/cities/zz-area/outlets", "outlets"); got != strings.Join(both, ",") {
		t.Errorf("the market: %q", got)
	}
	m.want(m.browse("/discovery/outlets"), 400, "LOCATION_REQUIRED")
	m.exec(`UPDATE "Country" SET "readyForCustomerOperations"=false WHERE "id"=$1`, m.country)
	if got := found("/discovery/outlets"+near, "outlets"); got != "" {
		t.Errorf("a country closed to customers: %q", got)
	}
}

// The contract in process: a quote is read on the caller's transaction, and what
// commits meanwhile is not in it.
func TestQuoteInATransaction(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	stew := m.item("ZZ Stew", 1000)
	want := storefront.Selection{OutletID: a, Lines: []storefront.SelectionLine{{OfferingID: id(m.offering(stew, a)), Quantity: 1}}}
	ctx := context.Background()
	tx, err := m.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	first, err := m.m.storefront.Quote(ctx, tx, want, time.Now())
	if err != nil || !first.Orderable {
		t.Fatalf("%+v, %v", first.Problems, err)
	}
	m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(m.itemBody("ZZ Stew", 1500), obj{"expectedUpdatedAt": stew["updatedAt"]}))
	want.ReviewedKey = first.Key
	if again, err := m.m.storefront.Quote(ctx, tx, want, time.Now()); err != nil || again.Review != storefront.ReviewSame {
		t.Fatalf("in the same transaction: %s, %v", again.Review, err)
	}
	if later, err := m.m.storefront.Quote(ctx, m.db, want, time.Now()); err != nil || later.Review != storefront.ReviewPrice || later.Lines[0].UnitMinor != 1500 {
		t.Fatalf("after it: %+v, %v", later, err)
	}
}

// Publishing and retiring at once: one of each wins or waits, and the outlet is
// marked once.
func TestPublishAtOnce(t *testing.T) {
	m := newShop(t)
	a := m.outlets[0]
	stew := m.item("ZZ Stew", 500)
	var drafts []obj
	for i := range 4 {
		drafts = append(drafts, m.ok(m.owner, "POST", catM+"/menus", menuBody(fmt.Sprintf("ZZ Menu %d", i), always(), []obj{stew}, serves(a, nil))))
	}
	var wg sync.WaitGroup
	got := make([]int, 8)
	for i := range got {
		x := drafts[i%4]
		wg.Go(func() {
			got[i] = m.call(m.owner, "POST", catM+"/menus/"+id(x)+"/status", obj{"status": "PUBLISHED", "expectedUpdatedAt": x["updatedAt"]}).status
		})
	}
	wg.Wait()
	if n := m.count(`SELECT count(*)::int FROM "CatalogueMenu" WHERE "status"='PUBLISHED'`); n != 4 || m.count(`SELECT count(*)::int FROM "OutletCatalogue"`) != 1 {
		t.Fatalf("%d published, answered %v", n, got)
	}
	if n := m.count(`SELECT count(*)::int FROM "AuditLog" WHERE "action"='outlet_catalogue.menus_adopted'`); n != 1 {
		t.Errorf("adopted %d times", n)
	}
}

// §2.H: no country is opened to customers before its allergen list is approved.
func TestAllergenApprovalGate(t *testing.T) {
	m := newMenu(t)
	hold := func() (ok bool) {
		tx, err := m.db.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if ok, err = (countryAllergens{m.m.catalogue}).HoldAllergenApproval(context.Background(), tx, m.country); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	m.exec(`UPDATE "Country" SET "readyForMerchantOnboarding"=true WHERE "id"=$1`, m.country)
	if hold() {
		t.Fatal("approved by nobody")
	}
	admin := m.one(`SELECT "id" FROM "AdminUser" LIMIT 1`)
	m.exec(`INSERT INTO "CountryAllergenReview" ("countryId","source","approvedByAdminId","approvedAt") VALUES ($1,'ZZ Food Act 2020',$2,now())`, m.country, admin)
	if !hold() {
		t.Fatal("approved, and refused")
	}
	m.exec(`UPDATE "CountryAllergenReview" SET "endedAt"=now()`)
	if hold() {
		t.Fatal("an approval that ended still counts")
	}
}

// Which merchants sell, for the pages where Express writes offers: only with the
// internal secret.
func TestSellingMerchants(t *testing.T) {
	m := newShop(t)
	m.item("ZZ Stew", 500)
	idle := m.merchant()
	m.outlet(idle.merchant, "PENDING_ACTIVATION")
	ask := obj{"merchantIds": []string{idle.merchant, m.owner.merchant, m.owner.merchant, "nobody"}}
	path := "/internal/v1/merchants/selling"
	r := m.want(m.call(who{}, "POST", path, ask), 200, "")
	if got := r.data["merchantIds"].([]any); len(got) != 1 || got[0] != m.owner.merchant {
		t.Fatalf("sell: %v", got)
	}
	m.want(m.call(who{}, "POST", path, obj{"merchantIds": []string{}}), 400, "VALIDATION_ERROR")
	m.internal = fakeSecret('x')
	if r := m.call(m.owner, "POST", path, ask); r.status != 401 && r.status != 403 {
		t.Errorf("without the secret: %d", r.status)
	}
}
