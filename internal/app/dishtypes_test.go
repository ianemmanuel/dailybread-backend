package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Dish types: one list for every country, up to three on an item, all of it optional.
func TestDishTypes(t *testing.T) {
	m := newShop(t)
	m.exec(`DELETE FROM "DishType"`)
	path := catA + "/dish-types"
	keys := []iam.PermissionKey{iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite}
	global, here, reader := m.admin("", keys...), m.admin(m.country, keys...), m.admin("", iam.PermSettingsFoodTagsRead)
	m.want(m.call(here, "POST", path, obj{"code": "ZZ_A", "name": "ZZ A"}), 403, "GLOBAL_SCOPE_REQUIRED")
	m.want(m.call(reader, "POST", path, obj{"code": "ZZ_A", "name": "ZZ A"}), 403, "FORBIDDEN")
	add := func(code, name string) obj { return m.ok(global, "POST", path, obj{"code": code, "name": name}) }
	var a obj
	m.logged(func() { a = add("ZZ_A", "ZZ A") }, "dish_type.created")
	b, c, d := add("ZZ_B", "ZZ B"), add("ZZ_C", "ZZ C"), add("ZZ_D", "ZZ D")
	m.want(m.call(global, "POST", path, obj{"code": "ZZ_A", "name": "ZZ Other"}), 409, "DUPLICATE_RECORD")
	m.want(m.call(global, "POST", path, obj{"code": "ZZ_E", "name": "zz a"}), 409, "DUPLICATE_RECORD")
	m.want(m.call(global, "PATCH", path+"/"+id(b), obj{"name": "ZZ A", "expectedUpdatedAt": b["updatedAt"]}), 409, "DUPLICATE_RECORD")
	m.logged(func() {
		c = m.ok(global, "PATCH", path+"/"+id(c), obj{"description": "Third", "expectedUpdatedAt": c["updatedAt"]})
	}, "dish_type.updated")
	m.want(m.call(global, "PATCH", path+"/"+id(c), obj{"name": "ZZ Z", "expectedUpdatedAt": b["updatedAt"]}), 409, "CATALOGUE_CHANGED")
	m.want(m.call(global, "PATCH", path+"/nope", obj{"name": "ZZ Z", "expectedUpdatedAt": b["updatedAt"]}), 404, "NOT_FOUND")
	seen := []string{id(a), id(b), id(c), id(d)}
	m.want(m.call(here, "PUT", path+"/order", obj{"ids": seen, "expectedIds": seen}), 403, "GLOBAL_SCOPE_REQUIRED")
	m.want(m.call(global, "PUT", path+"/order", obj{"ids": seen[:3], "expectedIds": seen}), 409, "CATALOGUE_CHANGED")
	m.logged(func() {
		m.ok(global, "PUT", path+"/order", obj{"ids": []string{id(b), id(a), id(c), id(d)}, "expectedIds": seen})
	}, "dish_type.reordered")
	m.want(m.call(global, "PUT", path+"/order", obj{"ids": seen, "expectedIds": seen}), 409, "CATALOGUE_CHANGED")

	// A merchant chooses up to three, in its own order; an item needs none.
	ctx := m.get("/context")
	if got := list(ctx, "dishTypes"); len(got) != 4 || id(got[0]) != id(b) || ctx["limits"].(obj)["dishTypes"] != 3.0 {
		t.Fatalf("offered: %v", got)
	}
	body := func(name string, types ...string) obj {
		return with(m.itemBody(name, 500), obj{"dishTypeIds": append([]string{}, types...), "offerings": []any{at(m.outlets[0], nil)}})
	}
	m.want(m.call(m.owner, "POST", catM+"/items", body("ZZ X", id(a), id(b), id(c), id(d))), 400, "TOO_MANY_TAGS")
	m.want(m.call(m.owner, "POST", catM+"/items", body("ZZ X", "nope")), 400, "DISH_TYPE_NOT_AVAILABLE")
	item := m.status(m.ok(m.owner, "POST", catM+"/items", body("ZZ Both", id(c), id(a))), "ACTIVE")
	plain := m.item("ZZ Plain", 300)
	says := func(o obj) string {
		out := []string{}
		for _, x := range list(o, "dishTypes") {
			out = append(out, x["name"].(string))
		}
		return strings.Join(out, ",")
	}
	if says(item) != "ZZ C,ZZ A" || says(plain) != "" {
		t.Fatalf("%q and %q", says(item), says(plain))
	}
	// A client that does not know of them leaves them.
	edit := m.itemBody("ZZ Both", 600)
	item = m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(edit, obj{"expectedUpdatedAt": item["updatedAt"]}))
	if says(item) != "ZZ C,ZZ A" {
		t.Fatalf("taken away: %q", says(item))
	}

	// Customers narrow a feed by them, and the ones without are there when they do not.
	m.trades()
	near := "&latitude=-1.281&longitude=36.821"
	feed := func(q string) (string, map[string]float64) {
		p := m.want(m.browse("/discovery/meals?"+q+near), 200, "").data
		out, counts := []string{}, map[string]float64{}
		for _, x := range list(p, "meals") {
			out = append(out, x["name"].(string))
		}
		for _, x := range list(p, "availableDishTypes") {
			counts[x["slug"].(string)] = x["count"].(float64)
		}
		return strings.Join(out, ","), counts
	}
	if got, n := feed(""); strings.Count(got, "ZZ Plain") != 2 || strings.Count(got, "ZZ Both") != 1 || n["zz-a"] != 1 || n["zz-c"] != 1 || len(n) != 2 {
		t.Fatalf("%s %v", got, n)
	}
	if got, _ := feed("dishTypeId=" + id(a)); got != "ZZ Both" {
		t.Fatal(got)
	}
	if got, _ := feed("dishTypeId=" + id(b)); got != "" {
		t.Fatal(got)
	}
	if p := m.want(m.browse("/discovery/outlets?dishTypeId="+id(a)+near), 200, "").data; p["total"] != 1.0 || list(p, "outlets")[0]["outletId"] != m.outlets[0] {
		t.Fatalf("%v", p)
	}
	if _, items := m.page(m.outlets[0], ""); says(items["ZZ Both"]) != "ZZ C,ZZ A" || says(items["ZZ Plain"]) != "" {
		t.Fatalf("%v", items)
	}

	// Withdrawn, customers no longer see it, the item keeps it and nobody new takes it.
	before := m.purged("city-inventory")
	for _, x := range list(m.ok(global, "GET", path, nil), "dishTypes") {
		if id(x) == id(a) {
			if x["usedBy"] != 1.0 {
				t.Fatalf("%v", x)
			}
			a = x
		}
	}
	m.ok(global, "PATCH", path+"/"+id(a), obj{"status": "DEPRECATED", "expectedUpdatedAt": a["updatedAt"]})
	if m.purged("city-inventory") != before+1 {
		t.Fatal("customers were not told")
	}
	if got, n := feed(""); !strings.Contains(got, "ZZ Both") || len(n) != 1 {
		t.Fatalf("%s %v", got, n)
	}
	if got, _ := feed("dishTypeId=" + id(a)); got != "" {
		t.Fatal(got)
	}
	m.want(m.call(m.owner, "POST", catM+"/items", body("ZZ New", id(a))), 400, "DISH_TYPE_NOT_AVAILABLE")
	item = m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(edit, obj{"dishTypeIds": []string{id(a)}, "expectedUpdatedAt": item["updatedAt"]}))
	if got := list(item, "dishTypes"); len(got) != 1 || got[0]["withdrawn"] != true {
		t.Fatalf("%v", got)
	}
	m.logged(func() {
		m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(edit, obj{"dishTypeIds": []string{}, "expectedUpdatedAt": item["updatedAt"]}))
	}, "menu_item.updated")
	// The database holds the maximum too.
	if _, err := m.db.Exec(context.Background(), `INSERT INTO "MenuItemDishType" ("menuItemId","dishTypeId","position") VALUES ($1,$2,3)`, id(item), id(b)); err == nil {
		t.Fatal("a fourth place")
	}
}

// Every change is in the history of what it touched, for as long as there is an
// audit row, whether or not the thing is still there.
func TestCatalogueHistory(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	history := func(w who, kind, of, query string) (obj, []obj) {
		t.Helper()
		p := m.ok(w, "GET", catA+"/history/"+kind+"/"+of+query, nil)
		return p, list(p, "events")
	}
	actions := func(events []obj) string {
		out := []string{}
		for _, e := range events {
			out = append(out, e["action"].(string))
		}
		return strings.Join(out, ",")
	}
	gone := func(kind, name string, w who) bool {
		t.Helper()
		for _, s := range list(m.ok(w, "GET", catA+"/history/"+kind+"?state=removed&merchant="+m.owner.merchant, nil), "subjects") {
			if s["name"] == name && s["removedAt"] != nil {
				return true
			}
		}
		return false
	}

	sauce := m.addOn("ZZ Sauce", 50)
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	extras := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(sauce)})
	stew := m.item("ZZ Stew", 500, id(size), id(extras))
	other := m.item("ZZ Other", 400)
	m.exec(`DELETE FROM "AuditLog"`)

	// A shared group's change, and an add-on's, are in the item's history, and not
	// in another item's.
	large := id(list(size, "choices")[1])
	m.ok(m.owner, "PATCH", catM+"/modifier-options/"+large+"/availability", obj{"isAvailable": false})
	m.ok(m.owner, "PATCH", catM+"/add-ons/"+id(sauce)+"/availability", obj{"isAvailable": false})
	m.ok(m.owner, "PATCH", catM+"/outlets/"+a+"/add-ons/"+id(sauce)+"/availability", obj{"isAvailable": false})
	p, events := history(boss, "items", id(stew), "")
	if actions(events) != "add_on.outlet_availability_changed,add_on.availability_changed,modifier_option.availability_changed" || p["total"] != 3.0 {
		t.Fatalf("the item: %v", actions(events))
	}
	if e := events[0]; e["about"].(obj)["name"] != "ZZ Sauce" || e["outlet"].(obj)["id"] != a || e["actor"].(obj)["type"] != "MERCHANT" || e["actor"].(obj)["name"] == nil || e["changes"].(obj)["after"] == nil {
		t.Fatalf("%v", e)
	}
	if _, events := history(boss, "items", id(other), ""); len(events) != 0 {
		t.Fatalf("another item: %v", actions(events))
	}
	if _, events := history(boss, "modifier-groups", id(size), ""); actions(events) != "modifier_option.availability_changed" {
		t.Fatalf("the group: %v", actions(events))
	}
	if _, events := history(boss, "add-ons", id(sauce), ""); len(events) != 2 {
		t.Fatalf("the add-on: %v", actions(events))
	}

	// A price at one outlet is that offering's and the item's; a market admin reads
	// of their outlets only.
	stew = m.get("/items/" + id(stew))
	m.want(m.price(stew, with(at(b, 450), seen(nil))), 200, "")
	at := id(m.offering(m.get("/items/"+id(stew)), b))
	if c := p["currency"].(obj); c["code"] == "" || c["minorUnitDigits"] == nil {
		t.Fatalf("the history says prices in no currency: %v", c)
	}
	if p, events := history(boss, "offerings", at, ""); actions(events) != "meal.price_changed" || p["subject"].(obj)["outlet"].(obj)["id"] != b {
		t.Fatalf("the offering: %v", p)
	}
	near := m.market(true, iam.PermMerchantsMealsRead)
	if _, events := history(near, "items", id(stew), ""); len(events) != 4 {
		t.Fatalf("a market with both outlets: %v", actions(events))
	}
	m.exec(`UPDATE "Outlet" SET "latitude"=50 WHERE "id"=$1`, b)
	if _, events := history(near, "items", id(stew), ""); strings.Contains(actions(events), "meal.") || len(events) != 3 {
		t.Fatalf("a market with one: %v", actions(events))
	}
	m.want(m.call(near, "GET", catA+"/history/offerings/"+at, nil), 404, "NOT_FOUND")

	// A menu's own, what its schedule did, and what the outlet became by it.
	lunch := m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)))
	m.want(m.schedule(change{kind: "MENU_PUBLISH", menu: id(lunch), at: later(3e12 * 4)}, nil), 201, "")
	m.due()
	if x, y := m.run(); x != 1 || y != 0 {
		t.Fatalf("%d %d", x, y)
	}
	_, events = history(boss, "menus", id(lunch), "")
	if got := actions(events); !strings.Contains(got, "catalogue_menu.published") || !strings.Contains(got, "outlet_catalogue.menus_adopted") || !strings.Contains(got, "scheduled_change.created") || len(events) != 4 {
		t.Fatalf("the menu: %v", got)
	}
	for _, e := range events {
		if e["action"] == "catalogue_menu.published" && e["scheduledChangeId"] == nil {
			t.Fatal("not said to be scheduled")
		}
	}
	m.want(m.menuStatus(m.get("/menus/"+id(lunch)), "RETIRED"), 200, "")

	// What was deleted, archived or retired is still there to be read.
	m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(m.itemBody("ZZ Stew", 500), obj{"expectedUpdatedAt": m.get("/items/" + id(stew))["updatedAt"]}))
	for _, path := range []string{"/items/" + id(stew), "/modifier-groups/" + id(size), "/modifier-groups/" + id(extras)} {
		m.want(m.call(m.owner, "DELETE", catM+path, nil), 200, "")
	}
	m.exec(`UPDATE "AddOn" SET "archivedAt"=now() WHERE "id"=$1`, id(sauce))
	for kind, name := range map[string]string{"items": "ZZ Stew", "offerings": "ZZ Stew", "modifier-groups": "ZZ Size", "add-ons": "ZZ Sauce", "menus": "ZZ Lunch"} {
		if !gone(kind, name, boss) {
			t.Errorf("%s: the removed one is not listed", kind)
		}
	}
	p, events = history(boss, "items", id(stew), "?pageSize=1")
	if p["subject"].(obj)["removedAt"] == nil || len(events) != 1 || events[0]["action"] != "menu_item.deleted" || p["totalPages"].(float64) < 6 {
		t.Fatalf("a deleted item: %v", p)
	}
	if _, next := history(boss, "items", id(stew), "?pageSize=1&page=2"); len(next) != 1 || next[0]["id"] == events[0]["id"] {
		t.Fatal("the second page repeats the first")
	}
	if _, events := history(boss, "modifier-groups", id(size), ""); events[0]["action"] != "modifier_group.deleted" {
		t.Fatalf("a deleted group: %v", actions(events))
	}

	// The oldest rows are in the archive, and still read.
	m.exec(`INSERT INTO "AuditLogArchive" ("id","adminUserId","merchantUserId","action","entityType","entityId","changes","metadata","createdAt")
		SELECT "id","adminUserId","merchantUserId","action","entityType","entityId","changes","metadata","createdAt" FROM "AuditLog"`)
	m.exec(`DELETE FROM "AuditLog"`)
	if q, _ := history(boss, "items", id(stew), ""); q["total"] != p["total"] {
		t.Fatalf("archived: %v of %v", q["total"], p["total"])
	}

	// Another country's admin, and a merchant, have none.
	m.want(m.call(m.admin(m.elsewhere, iam.PermMerchantsMealsRead), "GET", catA+"/history/items/"+id(stew), nil), 404, "NOT_FOUND")
	m.want(m.call(boss, "GET", catA+"/history/orders", nil), 404, "NOT_FOUND")
	if r := m.call(m.owner, "GET", catA+"/history/items/"+id(stew), nil); r.status != 401 {
		t.Fatalf("a merchant: %d", r.status)
	}
	if r := m.call(m.admin(m.country, iam.PermMerchantsOutletsRead), "GET", catA+"/history/items/"+id(stew), nil); r.status != 403 {
		t.Fatalf("without the permission: %d", r.status)
	}
}

// A scheduled change that found nothing to do says so, and is on the record.
func TestScheduledChangeWithoutEffect(t *testing.T) {
	m := newMenu(t)
	stew := m.item("ZZ Stew", 500)
	x := m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: later(3e12 * 4)}, 650), 201, "").data
	m.exec(`UPDATE "MenuItem" SET "basePriceMinor"=650 WHERE "id"=$1`, id(stew))
	m.due()
	m.logged(func() { m.run() }, "scheduled_change.no_effect")
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	for _, w := range []struct {
		who  who
		path string
	}{{m.owner, catM}, {boss, catA}} {
		got := list(m.ok(w.who, "GET", w.path+"/scheduled-changes?status=NO_EFFECT", nil), "scheduledChanges")
		if len(got) != 1 || id(got[0]) != id(x) || got[0]["status"] != "NO_EFFECT" || got[0]["endedAt"] == nil || got[0]["failure"] != nil {
			t.Fatalf("%v", got)
		}
	}
	if e := list(m.ok(boss, "GET", catA+"/history/items/"+id(stew), nil), "events"); len(e) != 1 || e[0]["about"].(obj)["name"] != "ZZ Stew" {
		t.Fatalf("%v", e)
	}
	if n := m.count(`SELECT count(*)::int FROM "MerchantNotification" WHERE "type"='CATALOGUE_CHANGE_FAILED'`); n != 0 {
		t.Fatal("told that it failed")
	}
}

// Nothing that has a history can be deleted with it: the database refuses.
func TestHardDeletesAreRefused(t *testing.T) {
	m := newMenu(t)
	stew := m.item("ZZ Stew", 500)
	at := id(m.offering(stew, m.outlets[0]))
	m.exec(`INSERT INTO "Discount" ("merchantId","name","type","percentBps","startsAt") VALUES ($1,'ZZ Offer','PERCENTAGE_OFF_ITEMS',1000,now())`, m.owner.merchant)
	refused := func(what, table, id string) {
		t.Helper()
		_, err := m.db.Exec(context.Background(), `DELETE FROM "`+table+`" WHERE "id"=$1`, id)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || (pg.Code != "23503" && pg.Code != "23001") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("an item with offerings", "MenuItem", id(stew))
	refused("a merchant with a catalogue", "MerchantAccount", m.owner.merchant)
	refused("an outlet that sells", "Outlet", m.outlets[0])

	// Money's history holds a merchant on its own, with nothing else in the way.
	method := m.one(`INSERT INTO "PaymentMethod" ("code","name","type") VALUES ('ZZ_BANK','ZZ Bank','BANK') RETURNING "id"`)
	method = m.one(`INSERT INTO "CountryPaymentMethod" ("countryId","paymentMethodId","direction") VALUES ($1,$2,'OUTBOUND') RETURNING "id"`, m.country, method)
	for table, insert := range map[string]string{
		"MerchantCommissionRateHistory": `INSERT INTO "MerchantCommissionRateHistory" ("merchantId","changedByAdminId","newRateBps") SELECT $1, 'zz', 1500 WHERE $2 <> ''`,
		"MerchantPayoutAccount":         `INSERT INTO "MerchantPayoutAccount" ("merchantId","countryPaymentMethodId") VALUES ($1,$2)`,
	} {
		id := m.merchant().merchant
		m.exec(`DELETE FROM "MerchantMember" WHERE "merchantId"=$1`, id)
		m.exec(insert, id, method)
		refused("a merchant with "+table, "MerchantAccount", id)
		m.exec(`DELETE FROM "`+table+`" WHERE "merchantId"=$1`, id)
		m.exec(`DELETE FROM "MerchantAccount" WHERE "id"=$1`, id) // nothing else was holding it
	}

	// And no later relation may take history with it: only what is a part of its
	// parent, and says nothing without it, goes too.
	rows, err := m.db.Query(context.Background(), `SELECT c.conname::text FROM pg_constraint c WHERE c.contype='f' AND c.confdeltype='c'
		AND c.confrelid::regclass::text = ANY(ARRAY['"MerchantAccount"','"Outlet"','"MenuItem"','"Meal"','"MealPlan"','"MenuSection"','"ModifierGroup"','"ModifierOption"','"AddOn"','"CatalogueMenu"','"Discount"','"Menu"']) ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	if left, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(left) != 0 {
		t.Fatalf("still deleted with their parent: %v %v", left, err)
	}
	if n := m.count(`SELECT count(*)::int FROM "Meal" WHERE "id"=$1`, at); n != 1 {
		t.Fatal("an offering went")
	}
}
