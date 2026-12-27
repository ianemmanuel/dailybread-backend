package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// A menu, from an empty draft to two outlets at two prices, with one audit row
// for each thing that changed and none for what did not.
func TestCatalogueAuthoring(t *testing.T) {
	m := newMenu(t)
	c := m.get("/context")
	if len(list(c, "types")) == 0 || len(list(c, "outlets")) != 2 || c["currency"].(obj)["code"] != "KES" || c["capabilities"].(obj)["author"] != true {
		t.Fatalf("context: %v", c)
	}
	var item obj
	bare := with(m.itemBody("ZZ Stew", 500), obj{"typeId": nil})
	m.logged(func() { item = m.ok(m.owner, "POST", catM+"/items", bare) }, "menu_item.created")
	if item["status"] != "DRAFT" || item["allergens"] != nil || len(list(item, "offerings")) != 0 {
		t.Fatalf("draft: %v", item)
	}
	path := catM + "/items/" + id(item)
	m.logged(func() {
		m.want(m.call(m.owner, "POST", path+"/status", obj{"status": "ACTIVE", "expectedUpdatedAt": item["updatedAt"]}), 400, "ITEM_INCOMPLETE")
	})
	m.logged(func() {
		item = m.ok(m.owner, "PUT", path, with(m.itemBody("ZZ Stew", 500), obj{"expectedUpdatedAt": item["updatedAt"]}))
	}, "menu_item.updated")
	m.logged(func() { // the same again: no version, no audit
		same := m.ok(m.owner, "PUT", path, with(m.itemBody("ZZ Stew", 500), obj{"expectedUpdatedAt": item["updatedAt"]}))
		if same["updatedAt"] != item["updatedAt"] {
			t.Fatal("a save that changed nothing made a new version")
		}
	})
	m.logged(func() { item = m.status(item, "ACTIVE") }, "menu_item.status_changed")

	unseen := obj{"offered": false, "priceMinorOverride": nil}
	m.logged(func() {
		item = m.ok(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{with(at(m.outlets[0], nil), obj{"expected": unseen}), with(at(m.outlets[1], 650), obj{"expected": unseen})}})
	}, "meal.offered", "meal.offered")
	prices := map[string]float64{}
	for _, o := range list(item, "offerings") {
		prices[o["outletId"].(string)] = o["listPriceMinor"].(float64)
	}
	if prices[m.outlets[0]] != 500 || prices[m.outlets[1]] != 650 {
		t.Fatalf("prices: %v", prices)
	}
	// Seen before the other tab's save: refused, whole.
	m.logged(func() {
		m.want(m.call(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{with(at(m.outlets[1], 700), obj{"expected": obj{"offered": true, "priceMinorOverride": nil}})}}), 409, "OFFERING_CHANGED")
	})
	// Withdrawn and offered again: the same row, so its history and controls stay.
	was := list(item, "offerings")[0]
	seen := obj{"offered": true, "priceMinorOverride": was["priceMinorOverride"]}
	outlet := was["outletId"].(string)
	m.logged(func() {
		m.ok(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{obj{"outletId": outlet, "offered": false, "expected": seen}}})
	}, "meal.withdrawn")
	item = m.ok(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{with(at(outlet, nil), obj{"expected": unseen})}})
	if !slices.ContainsFunc(list(item, "offerings"), func(o obj) bool { return id(o) == id(was) }) {
		t.Fatal("offered again as another row")
	}

	m.want(m.call(m.owner, "POST", catM+"/items", m.itemBody(" zz  stew ", 500)), 201, "") // another name to the database: two spaces
	m.want(m.call(m.owner, "POST", catM+"/items", m.itemBody(" zz stew ", 500)), 409, "DUPLICATE_MEAL_NAME")
	m.want(m.call(m.owner, "POST", catM+"/items", m.itemBody("ZZ Free", 0)), 400, "INVALID_PRICE")
	m.want(m.call(m.owner, "PUT", path, obj{"name": "x"}), 400, "MISSING_FIELDS")
	m.want(m.call(m.owner, "PUT", path, with(m.itemBody("ZZ Stew", 900), obj{"expectedUpdatedAt": "2020-01-01T00:00:00.000Z"})), 409, "CATALOGUE_CHANGED")

	// Sections, and the order inside them.
	section := m.ok(m.owner, "POST", catM+"/sections", obj{"name": "ZZ Mains"})
	in := with(m.itemBody("ZZ Pilau", 400), obj{"sectionId": id(section)})
	a, b := m.ok(m.owner, "POST", catM+"/items", in), m.ok(m.owner, "POST", catM+"/items", with(in, obj{"name": "ZZ Biryani"}))
	m.want(m.call(m.owner, "PUT", catM+"/items/order", obj{"sectionId": id(section), "itemIds": []string{id(b)}}), 400, "INCOMPLETE_ORDER")
	m.ok(m.owner, "PUT", catM+"/items/order", obj{"sectionId": id(section), "itemIds": []string{id(b), id(a)}})
	m.logged(func() {
		m.ok(m.owner, "PUT", catM+"/items/order", obj{"sectionId": id(section), "itemIds": []string{id(b), id(a)}})
		m.ok(m.owner, "PUT", catM+"/sections/order", obj{"sectionIds": []string{id(section)}})
	})
	if got := list(m.get("/items?sectionId="+id(section)), "items"); len(got) != 2 || id(got[0]) != id(b) {
		t.Fatalf("order: %v", got)
	}
	// Deleted: gone for the merchant, kept for what refers to it.
	m.logged(func() { m.ok(m.owner, "DELETE", path, nil) }, "menu_item.deleted")
	m.want(m.call(m.owner, "GET", path, nil), 404, "NOT_FOUND")
	if m.count(`SELECT count(*)::int FROM "Meal" WHERE "menuItemId"=$1`, id(item)) != 2 {
		t.Fatal("its offerings are gone")
	}
}

// One add-on in two groups on three items: changed once, with a preview that
// says exactly what the save then does.
func TestCatalogueSharedChanges(t *testing.T) {
	m := newMenu(t)
	cheese := m.addOn("ZZ Extra cheese", 100)
	g1 := m.group("ZZ Toppings", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	g2 := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(cheese), "groupPriceMinor": 150})
	x, y, z := m.item("ZZ A", 500, id(g1)), m.item("ZZ B", 600, id(g1)), m.item("ZZ C", 700, id(g2))
	m.want(m.call(m.owner, "PUT", catM+"/items/"+id(x), with(m.itemBody("ZZ A", 500, id(g1), id(g2)), obj{"expectedUpdatedAt": x["updatedAt"]})), 409, "DUPLICATE_ADD_ON_ON_ITEM")
	path := catM + "/add-ons/" + id(cheese)
	save := obj{"name": "ZZ Extra cheese", "description": nil, "priceMinor": 120, "allergens": nil, "expectedUpdatedAt": cheese["updatedAt"]}

	m.logged(func() { m.want(m.call(m.owner, "PUT", path, save), 409, "IMPACT_CONFIRMATION_REQUIRED") })
	var preview obj
	m.logged(func() { preview = m.ok(m.owner, "POST", path+"/impact", with(save, obj{"change": "SAVE"})) })
	if preview["confirmationRequired"] != true || len(list(preview, "items")) != 3 || len(list(preview, "prices")) != 1 {
		t.Fatalf("impact: %v", preview) // ZZ Extras has its own price: only ZZ Toppings moves
	}
	if p := list(preview, "prices")[0]; p["beforeMinor"] != 100.0 || p["afterMinor"] != 120.0 || p["group"] != "ZZ Toppings" {
		t.Fatalf("price: %v", p)
	}
	if m.get("/add-ons/" + id(cheese))["priceMinor"] != 100.0 {
		t.Fatal("a preview was kept")
	}
	key := obj{"impactKey": preview["impactKey"]}
	// The key is for this change, not another.
	m.want(m.call(m.owner, "PUT", path, with(with(save, key), obj{"priceMinor": 130})), 409, "IMPACT_CHANGED")
	// And for these items: a fourth one starts using the group before the save.
	w := m.item("ZZ D", 800, id(g1))
	m.want(m.call(m.owner, "PUT", path, with(save, key)), 409, "IMPACT_CHANGED")
	preview = m.ok(m.owner, "POST", path+"/impact", with(save, obj{"change": "SAVE"}))
	m.logged(func() { m.ok(m.owner, "PUT", path, with(save, obj{"impactKey": preview["impactKey"]})) }, "add_on.updated")

	price := func(item obj, group string) float64 {
		t.Helper()
		for _, g := range list(m.get("/items/"+id(item)), "groups") {
			if id(g) == group {
				return list(g, "choices")[0]["priceMinor"].(float64)
			}
		}
		t.Fatalf("no group %s", group)
		return 0
	}
	if price(y, id(g1)) != 120 || price(z, id(g2)) != 150 || price(w, id(g1)) != 120 {
		t.Fatal("prices after the change")
	}

	// Archived: the groups keep it, customers and new groups do not get it.
	now := m.get("/add-ons/" + id(cheese))
	ask := obj{"expectedUpdatedAt": now["updatedAt"], "change": "ARCHIVE"}
	preview = m.ok(m.owner, "POST", path+"/impact", ask)
	m.logged(func() {
		m.ok(m.owner, "POST", path+"/archive", obj{"expectedUpdatedAt": now["updatedAt"], "impactKey": preview["impactKey"]})
	}, "add_on.archived")
	m.want(m.call(m.owner, "POST", catM+"/modifier-groups", groupBody("ZZ New", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})), 409, "ADD_ON_ARCHIVED")
	if part := list(list(m.get("/items/"+id(y)), "groups")[0], "choices")[0]["addOn"].(obj); part["withheld"] != true {
		t.Fatalf("archived add-on: %v", part)
	}
}

// No save, whichever side it comes from, ends with an item that could be sold for
// nothing at some outlet.
func TestCatalogueNoFreeItem(t *testing.T) {
	m := newMenu(t)
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", -200), own("Large", 100))
	item := m.item("ZZ Soup", 300, id(size))
	path := catM + "/items/" + id(item)
	cheap := m.call(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{with(at(m.outlets[0], 200), obj{"expected": obj{"offered": true, "priceMinorOverride": nil}})}})
	m.want(cheap, 400, "OPTIONS_ZERO_OUT_DISH")
	m.want(m.call(m.owner, "PUT", path, with(m.itemBody("ZZ Soup", 150, id(size)), obj{"expectedUpdatedAt": item["updatedAt"]})), 400, "OPTIONS_ZERO_OUT_DISH")
	gpath := catM + "/modifier-groups/" + id(size)
	small, large := list(size, "choices")[0], list(size, "choices")[1]
	edit := with(groupBody("ZZ Size", "VARIANT", 1, 1, obj{"id": id(small), "name": "Small", "priceMinor": -300}, obj{"id": id(large), "name": "Large", "priceMinor": 100}),
		obj{"expectedUpdatedAt": size["updatedAt"]})
	m.want(m.call(m.owner, "PUT", gpath, edit), 400, "OPTIONS_ZERO_OUT_DISH")
	if p := m.ok(m.owner, "POST", gpath+"/impact", edit); p["blocked"] != true {
		t.Fatalf("impact of a refused change: %v", p)
	}

	// Two saves, each fine alone: the outlet's price to 250, and small to −280.
	// Whoever comes second is refused.
	for range 4 {
		var wg sync.WaitGroup
		var a, b res
		wg.Add(2)
		g := m.get("/modifier-groups/" + id(size))
		body := with(groupBody("ZZ Size", "VARIANT", 1, 1, obj{"id": id(small), "name": "Small", "priceMinor": -280}, obj{"id": id(large), "name": "Large", "priceMinor": 100}),
			obj{"expectedUpdatedAt": g["updatedAt"]})
		go func() {
			defer wg.Done()
			a = m.call(m.owner, "PUT", path+"/offerings", obj{"offerings": []any{with(at(m.outlets[0], 250), obj{"expected": obj{"offered": true, "priceMinorOverride": nil}})}})
		}()
		go func() { defer wg.Done(); b = m.call(m.owner, "PUT", gpath, body) }()
		wg.Wait()
		if (a.status == 200) == (b.status == 200) {
			t.Fatalf("both or neither: %d %s, %d %s", a.status, a.code, b.status, b.code)
		}
		if n := m.count(`SELECT count(*)::int FROM "Meal" l JOIN "MenuItem" i ON i."id"=l."menuItemId" JOIN "MenuItemModifierGroup" x ON x."menuItemId"=i."id"
			JOIN "ModifierOption" o ON o."groupId"=x."groupId" AND o."deletedAt" IS NULL WHERE COALESCE(l."priceMinorOverride", i."basePriceMinor") + o."priceDeltaMinor" <= 0`); n != 0 {
			t.Fatal("something is free")
		}
		m.exec(`UPDATE "Meal" SET "priceMinorOverride"=NULL WHERE "menuItemId"=$1`, id(item))
		m.exec(`UPDATE "ModifierOption" SET "priceDeltaMinor"=-200 WHERE "id"=$1`, id(small))
	}
}

// Who may mark what sold out (the staff permission, and the managers').
func TestCatalogueSoldOut(t *testing.T) {
	m := newMenu(t)
	cheese := m.addOn("ZZ Cheese", 100)
	g := m.group("ZZ Toppings", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	item := m.item("ZZ Stew", 500, id(g), id(size))
	offering := map[string]string{}
	for _, o := range list(item, "offerings") {
		offering[o["outletId"].(string)] = id(o)
	}
	here, there := m.outlets[0], m.outlets[1]
	at := func(outlet, offering string) string {
		return catM + "/outlets/" + outlet + "/offerings/" + offering + "/availability"
	}
	off, on := obj{"isAvailable": false}, obj{"isAvailable": true}
	choice := catM + "/modifier-options/" + id(list(size, "choices")[0]) + "/availability"
	extra := catM + "/add-ons/" + id(cheese) + "/availability"

	for _, role := range []string{"STAFF", "OUTLET_MANAGER"} {
		w := m.member(role, here)
		m.logged(func() { m.ok(w, "PATCH", at(here, offering[here]), off) }, "meal.availability_changed")
		if m.one(`SELECT "merchantUserId" FROM "AuditLog" WHERE "entityType"='Meal' AND "entityId"=$1`, offering[here]) != w.id {
			t.Fatal("not audited as the person who did it")
		}
		m.logged(func() { m.ok(w, "PATCH", at(here, offering[here]), off) }) // a double tap
		m.logged(func() { m.ok(w, "PATCH", at(here, offering[here]), on) }, "meal.availability_changed")
		m.want(m.call(w, "PATCH", at(there, offering[there]), off), 404, "NOT_FOUND")
		m.want(m.call(w, "PATCH", at(here, offering[there]), off), 404, "NOT_FOUND") // the other outlet's, through their own
		// Nothing wider: not everywhere at once, no price, no menu, no outlet pause.
		for _, c := range [][3]any{{"PATCH", choice, off}, {"PATCH", extra, off}, {"PUT", catM + "/items/" + id(item) + "/offerings", obj{"offerings": []any{}}},
			{"POST", catM + "/items", m.itemBody("ZZ No", 1)}, {"DELETE", catM + "/items/" + id(item), nil}, {"POST", catM + "/items/" + id(item) + "/status", obj{"status": "ARCHIVED"}}} {
			if r := m.call(w, c[0].(string), c[1].(string), c[2]); r.status != 403 {
				t.Fatalf("%s: %v %v = %d %s", role, c[0], c[1], r.status, r.raw)
			}
		}
		if got := list(m.ok(w, "GET", catM+"/items/"+id(item), nil), "offerings"); len(got) != 1 || got[0]["outletId"] != here {
			t.Fatalf("%s sees %v", role, got)
		}
	}
	everywhere := m.member("STAFF") // every outlet, one at a time
	m.ok(everywhere, "PATCH", at(there, offering[there]), off)
	m.want(m.call(everywhere, "PATCH", choice, off), 403, "MERCHANT_PERMISSION_DENIED")

	// An edit of the menu never undoes a sold-out mark, nor is it refused for one.
	m.ok(m.owner, "PUT", catM+"/items/"+id(item)+"/offerings", obj{"offerings": []any{obj{"outletId": there, "offered": true, "priceMinorOverride": 550, "expected": obj{"offered": true, "priceMinorOverride": nil}}}})
	if m.count(`SELECT count(*)::int FROM "Meal" WHERE "id"=$1 AND NOT "isAvailable" AND "priceMinorOverride"=550`, offering[there]) != 1 {
		t.Fatal("a price change touched the sold-out mark")
	}
	m.logged(func() { m.ok(m.owner, "PATCH", choice, off) }, "modifier_option.availability_changed")
	m.logged(func() { m.ok(m.owner, "PATCH", extra, off) }, "add_on.availability_changed")
}

// Nothing of a merchant's exists for another.
func TestCatalogueIsolation(t *testing.T) {
	m := newMenu(t)
	cheese := m.addOn("ZZ Cheese", 100)
	g := m.group("ZZ Toppings", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	item := m.item("ZZ Stew", 500, id(g))
	section := m.ok(m.owner, "POST", catM+"/sections", obj{"name": "ZZ Mains"})
	offer := list(item, "offerings")[0]
	b := m.merchant()
	mine := m.outlet(b.merchant, "ACTIVE")
	v := obj{"expectedUpdatedAt": item["updatedAt"]}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/items/" + id(item), nil},
		{"PUT", "/items/" + id(item), with(m.itemBody("ZZ Mine", 1), v)},
		{"DELETE", "/items/" + id(item), nil},
		{"POST", "/items/" + id(item) + "/status", with(v, obj{"status": "ARCHIVED"})},
		{"PUT", "/items/" + id(item) + "/offerings", obj{"offerings": []any{}}},
		{"GET", "/modifier-groups/" + id(g), nil},
		{"PUT", "/modifier-groups/" + id(g), with(groupBody("ZZ", "VARIANT", 0, 1, own("a", 0)), v)},
		{"POST", "/modifier-groups/" + id(g) + "/impact", with(groupBody("ZZ", "VARIANT", 0, 1, own("a", 0)), v)},
		{"DELETE", "/modifier-groups/" + id(g), nil},
		{"GET", "/add-ons/" + id(cheese), nil},
		{"PUT", "/add-ons/" + id(cheese), with(v, obj{"name": "ZZ", "description": nil, "priceMinor": 1, "allergens": nil})},
		{"POST", "/add-ons/" + id(cheese) + "/archive", v},
		{"PATCH", "/add-ons/" + id(cheese) + "/availability", obj{"isAvailable": false}},
		{"PATCH", "/modifier-options/" + id(list(g, "choices")[0]) + "/availability", obj{"isAvailable": false}},
		{"PATCH", "/sections/" + id(section), obj{"name": "ZZ Mine"}},
		{"DELETE", "/sections/" + id(section), nil},
		{"PATCH", "/outlets/" + offer["outletId"].(string) + "/offerings/" + id(offer) + "/availability", obj{"isAvailable": false}},
		{"PATCH", "/outlets/" + mine + "/offerings/" + id(offer) + "/availability", obj{"isAvailable": false}},
		// Theirs, on something of mine.
		{"POST", "/items", m.itemBody("ZZ Mine", 1, id(g))},
		{"POST", "/items", with(m.itemBody("ZZ Mine", 1), obj{"sectionId": id(section)})},
		{"PUT", "/items/order", obj{"sectionId": id(section), "itemIds": []string{}}},
		{"POST", "/items", with(m.itemBody("ZZ Mine", 1), obj{"offerings": []any{at(m.outlets[0], nil)}})},
		{"POST", "/modifier-groups", groupBody("ZZ Mine", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})},
	} {
		if r := m.call(b, c.method, catM+c.path, c.body); r.status != 404 {
			t.Errorf("%s %s = %d %.200s", c.method, c.path, r.status, r.raw)
		}
	}
	if n := len(list(m.ok(b, "GET", catM+"/items", nil), "items")); n != 0 {
		t.Errorf("they see %d items", n)
	}
	if n := m.count(`SELECT count(*)::int FROM "MenuItem" WHERE "merchantId"=$1`, b.merchant); n != 0 {
		t.Errorf("%d items were made", n)
	}

	// Nor can their own item move into my section.
	own := m.ok(b, "POST", catM+"/items", m.itemBody("ZZ Own", 1))
	m.want(m.call(b, "PUT", catM+"/items/"+id(own), with(m.itemBody("ZZ Own", 1), obj{"sectionId": id(section), "expectedUpdatedAt": own["updatedAt"]})), 404, "SECTION_NOT_FOUND")
}

const rude = "ZZ fuck"

// What a flag does: an add-on's hides one choice, a group's takes its items off.
func TestCatalogueReview(t *testing.T) {
	m := newMenu(t)
	read := []iam.PermissionKey{iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate}
	admin := m.admin(m.country, read...)
	sellable := func() int {
		t.Helper()
		got, err := m.m.catalogue.SellableListings(t.Context(), m.db, m.outlets)
		if err != nil {
			t.Fatal(err)
		}
		return got[m.outlets[0]]
	}
	cheese := m.addOn(rude+" cheese", 100)
	extras := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	item := m.item("ZZ Stew", 500, id(extras), id(size))
	if cheese["reviewStatus"] != "FLAGGED" || item["reviewStatus"] != "AUTO_APPROVED" || sellable() != 1 {
		t.Fatalf("a flagged add-on: %v %v", item["reviewStatus"], sellable())
	}
	gpath := catM + "/modifier-groups/" + id(size)
	small, large := list(size, "choices")[0], list(size, "choices")[1]
	choices := func(name string) []obj {
		return []obj{{"id": id(small), "name": name, "priceMinor": 0}, {"id": id(large), "name": "Large", "priceMinor": 100}}
	}
	size = m.ok(m.owner, "PUT", gpath, with(groupBody("ZZ Size", "VARIANT", 1, 1, choices(rude)...), obj{"expectedUpdatedAt": size["updatedAt"]}))
	item = m.get("/items/" + id(item))
	if size["reviewStatus"] != "FLAGGED" || item["reviewStatus"] != "FLAGGED" || sellable() != 0 {
		t.Fatalf("a flagged group: %v %v %d", size["reviewStatus"], item["reviewStatus"], sellable())
	}

	// The queues, and the verdicts.
	if q := m.ok(admin, "GET", catA+"/overview", nil); q["items"].(obj)["flagged"] != 1.0 || q["modifierGroups"].(obj)["flagged"] != 1.0 || q["addOns"].(obj)["flagged"] != 1.0 {
		t.Fatalf("overview: %v", q)
	}
	ipath, apath := catA+"/items/"+id(item), catA+"/modifier-groups/"+id(size)
	m.want(m.call(admin, "POST", ipath+"/approve", obj{"expectedUpdatedAt": item["updatedAt"]}), 409, "MODIFIER_GROUP_UNRESOLVED")
	m.want(m.call(admin, "POST", apath+"/approve", obj{}), 400, "MISSING_FIELDS")
	m.want(m.call(admin, "POST", apath+"/send-back", obj{"expectedUpdatedAt": size["updatedAt"]}), 400, "REASON_REQUIRED")
	m.want(m.call(admin, "POST", apath+"/send-back", obj{"expectedUpdatedAt": size["updatedAt"], "reason": "no"}), 400, "UNSUPPORTED_FIELD")
	m.want(m.call(admin, "POST", apath+"/send-back", obj{"expectedUpdatedAt": size["updatedAt"], "reasonCode": "ZZ_DISH_BAN"}), 400, "REASON_NOT_APPLICABLE")
	m.want(m.call(admin, "POST", apath+"/send-back", obj{"expectedUpdatedAt": size["updatedAt"], "reasonCode": "OTHER", "merchantMessage": "short"}), 400, "OTHER_NEEDS_EXPLANATION")
	var back obj
	m.logged(func() {
		back = m.ok(admin, "POST", apath+"/send-back", obj{"expectedUpdatedAt": size["updatedAt"], "reasonCode": "ZZ_GROUP_SEND_BACK", "internalNote": "secret"})
	}, "modifier_group.sent_back")
	if back["reviewStatus"] != "MANUALLY_REJECTED" || !strings.Contains(m.one(`SELECT "message" FROM "MerchantNotification" WHERE "type"='MEAL_OPTIONS_REJECTED'`), "Please change this") ||
		m.count(`SELECT count(*)::int FROM "MerchantNotification" WHERE "message" LIKE '%secret%'`) != 0 {
		t.Fatalf("sent back: %v", back)
	}
	// Opened before the merchant's edit, judged after it: refused.
	old := m.get("/modifier-groups/" + id(size))
	size = m.ok(m.owner, "PUT", gpath, with(groupBody("ZZ Size", "VARIANT", 1, 1, choices("Small")...), obj{"expectedUpdatedAt": old["updatedAt"]}))
	m.want(m.call(admin, "POST", apath+"/approve", obj{"expectedUpdatedAt": old["updatedAt"]}), 409, "CATALOGUE_CHANGED")
	m.logged(func() { m.ok(admin, "POST", apath+"/approve", obj{"expectedUpdatedAt": size["updatedAt"]}) }, "modifier_group.approved")
	if sellable() != 1 {
		t.Fatal("the item did not come back with its group")
	}
	m.want(m.call(admin, "POST", ipath+"/approve", obj{"expectedUpdatedAt": item["updatedAt"]}), 409, "CATALOGUE_CHANGED")

	// The add-on's own verdict, which moves no item.
	m.logged(func() {
		m.ok(admin, "POST", catA+"/add-ons/"+id(cheese)+"/send-back", obj{"expectedUpdatedAt": cheese["updatedAt"], "reasonCode": "OTHER", "merchantMessage": "Please use a name for the whole family."})
	}, "add_on.sent_back")
	cheese = m.get("/add-ons/" + id(cheese))
	if cheese["rejectionReason"] != "Please use a name for the whole family." || sellable() != 1 {
		t.Fatalf("add-on: %v", cheese)
	}
	m.logged(func() {
		m.ok(admin, "POST", catA+"/add-ons/"+id(cheese)+"/approve", obj{"expectedUpdatedAt": cheese["updatedAt"]})
	}, "add_on.approved")

	// A draft is in no queue, whatever it says.
	draft := m.ok(m.owner, "POST", catM+"/items", m.itemBody(rude+" pie", 500))
	if n := len(list(m.ok(admin, "GET", catA+"/items?reviewStatus=FLAGGED", nil), "items")); n != 0 {
		t.Fatalf("%d in the queue", n)
	}
	m.want(m.call(admin, "POST", catA+"/items/"+id(draft)+"/approve", obj{"expectedUpdatedAt": draft["updatedAt"]}), 409, "INVALID_STATUS_TRANSITION")
	draft = m.status(draft, "ACTIVE")
	if n := len(list(m.ok(admin, "GET", catA+"/items?reviewStatus=FLAGGED", nil), "items")); n != 1 {
		t.Fatalf("%d in the queue", n)
	}
	m.logged(func() {
		m.ok(admin, "POST", catA+"/items/"+id(draft)+"/send-back", obj{"expectedUpdatedAt": draft["updatedAt"], "reasonCode": "ZZ_DISH_SEND_BACK"})
	}, "menu_item.sent_back")
	r := m.call(admin, "GET", catA+"/items/export?reviewStatus=MANUALLY_REJECTED", nil)
	if r.status != 200 || strings.Count(r.raw, "\r\n") != 1 || !strings.Contains(r.raw, "KES,2") {
		t.Fatalf("export: %d %s", r.status, r.raw)
	}
}

// The platform's sanctions on an item, and its controls on one offering.
func TestCatalogueSanctions(t *testing.T) {
	m := newMenu(t)
	item := m.item("ZZ Stew", 500)
	mod := m.admin(m.country, iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate)
	boss := m.admin(m.country, iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate, iam.PermMerchantsMealsEnforce)
	path := catA + "/items/" + id(item) + "/status"
	ban := obj{"status": "BANNED", "expectedStatus": "ACTIVE", "reasonCode": "ZZ_DISH_BAN"}
	m.want(m.call(mod, "POST", path, ban), 403, "FORBIDDEN")
	m.want(m.call(boss, "POST", path, obj{"status": "BANNED"}), 400, "MISSING_FIELDS")
	m.want(m.call(boss, "POST", path, with(ban, obj{"expectedStatus": "SUSPENDED"})), 409, "STATUS_CHANGED")
	m.logged(func() { m.ok(boss, "POST", path, ban) }, "menu_item.banned")
	m.want(m.call(m.owner, "PUT", catM+"/items/"+id(item), with(m.itemBody("ZZ New", 1), obj{"expectedUpdatedAt": item["updatedAt"]})), 403, "MEAL_BANNED")
	m.want(m.call(boss, "POST", path, obj{"status": "SUSPENDED", "expectedStatus": "BANNED"}), 409, "INVALID_STATUS_TRANSITION")
	m.logged(func() { m.ok(boss, "POST", path, obj{"status": "ACTIVE", "expectedStatus": "BANNED"}) }, "menu_item.unbanned")
	if n := m.count(`SELECT count(*)::int FROM "OutboxMessage" WHERE "topic"='catalogue.storefront.purge'`); n < 2 {
		t.Fatalf("%d purges", n)
	}

	offer := list(item, "offerings")[0]
	opath := catA + "/offerings/" + id(offer)
	seen := obj{"expectedStatus": "ACTIVE", "expectedHidden": false}
	m.logged(func() { m.ok(mod, "POST", opath+"/hide", with(seen, obj{"reasonCode": "ZZ_LISTING_HIDE"})) }, "meal.hidden")
	m.want(m.call(mod, "POST", opath+"/suspend", with(seen, obj{"reasonCode": "ZZ_LISTING_SUSPEND"})), 403, "FORBIDDEN")
	m.want(m.call(boss, "POST", opath+"/suspend", with(seen, obj{"reasonCode": "ZZ_LISTING_SUSPEND"})), 409, "STATUS_CHANGED")
	hidden := obj{"expectedStatus": "ACTIVE", "expectedHidden": true}
	m.ok(boss, "POST", opath+"/suspend", with(hidden, obj{"reasonCode": "ZZ_LISTING_SUSPEND"}))
	d := m.ok(boss, "GET", opath, nil)
	if fmt.Sprint(d["blockers"]) != "[LISTING_SUSPENDED LISTING_HIDDEN]" || d["listable"] != false || len(list(d, "decisions")) != 2 ||
		list(d, "decisions")[1]["reason"].(obj)["code"] != "ZZ_LISTING_HIDE" || !strings.HasPrefix(list(d, "decisions")[0]["by"].(string), "Ada") {
		t.Fatalf("offering: %v", d)
	}
	// What the merchant does with it leaves the controls on, and lifting one leaves the other.
	m.logged(func() {
		m.ok(boss, "POST", opath+"/reinstate", obj{"expectedStatus": "SUSPENDED", "expectedHidden": true})
	}, "meal.reinstated")
	m.logged(func() { m.ok(mod, "POST", opath+"/unhide", hidden) }, "meal.unhidden")
	if d := m.ok(boss, "GET", opath, nil); d["listable"] != true {
		t.Fatalf("offering: %v", d["blockers"])
	}
}

// A market admin sees what is sold in their market, acts on one offering, and
// hands the rest to an admin of the country.
func TestCatalogueMarketAdmin(t *testing.T) {
	m := newMenu(t)
	keys := []iam.PermissionKey{iam.PermMerchantsMealsRead, iam.PermMerchantsMealsModerate}
	here, elsewhere := m.market(true, keys...), m.market(false, keys...)
	country, global, stranger := m.admin(m.country, keys...), m.admin("", keys...), m.admin(m.elsewhere, keys...)
	g := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	item := m.item("ZZ Stew", 500, id(g))
	m.exec(`UPDATE "Outlet" SET "longitude"=20 WHERE "id"=$1`, m.outlets[1]) // outside
	unsold := m.status(m.ok(m.owner, "POST", catM+"/items", m.itemBody("ZZ Nowhere", 500)), "ACTIVE")
	ids := func(w who) []string {
		out := []string{}
		for _, i := range list(m.ok(w, "GET", catA+"/items", nil), "items") {
			out = append(out, id(i))
		}
		slices.Sort(out)
		return out
	}
	both := []string{id(item), id(unsold)}
	slices.Sort(both)
	for _, c := range []struct {
		w    who
		want []string
	}{{here, []string{id(item)}}, {elsewhere, []string{}}, {stranger, []string{}}, {country, both}, {global, both}} {
		if got := ids(c.w); !slices.Equal(got, c.want) {
			t.Fatalf("sees %v, want %v", got, c.want)
		}
	}
	d := m.ok(here, "GET", catA+"/items/"+id(item), nil)
	if len(list(d, "outlets")) != 1 || d["outsideScopeOutletCount"] != 1.0 || d["canActItemWide"] != false {
		t.Fatalf("item: %v", d)
	}
	inside, outside := "", ""
	for _, o := range list(item, "offerings") {
		if o["outletId"] == m.outlets[0] {
			inside = id(o)
		} else {
			outside = id(o)
		}
	}
	for _, w := range []who{elsewhere, stranger} {
		for _, p := range []string{"/items/" + id(item), "/modifier-groups/" + id(g), "/offerings/" + inside} {
			m.want(m.call(w, "GET", catA+p, nil), 404, "NOT_FOUND")
		}
	}
	m.want(m.call(here, "GET", catA+"/offerings/"+outside, nil), 404, "NOT_FOUND")
	m.want(m.call(here, "POST", catA+"/items/"+id(item)+"/send-back", obj{"expectedUpdatedAt": item["updatedAt"], "reasonCode": "ZZ_DISH_SEND_BACK"}), 403, "DISH_WIDE_ACTION_NEEDS_COUNTRY_SCOPE")
	m.want(m.call(here, "POST", catA+"/modifier-groups/"+id(g)+"/approve", obj{"expectedUpdatedAt": g["updatedAt"]}), 403, "DISH_WIDE_ACTION_NEEDS_COUNTRY_SCOPE")
	hide := obj{"expectedStatus": "ACTIVE", "expectedHidden": false}
	m.want(m.call(here, "POST", catA+"/offerings/"+inside+"/hide", with(hide, obj{"reasonCode": "OTHER", "merchantMessage": strings.Repeat("x", 30)})), 403, "OTHER_REASON_NOT_ALLOWED")
	m.ok(here, "POST", catA+"/offerings/"+inside+"/hide", with(hide, obj{"reasonCode": "ZZ_LISTING_HIDE"}))

	// Escalation: to country admins only, one at a time.
	epath := catA + "/offerings/" + inside
	found := list(m.ok(here, "GET", epath+"/escalation-recipients", nil), "recipients")
	if len(found) != 1 || id(found[0]) != country.id {
		t.Fatalf("recipients: %v", found)
	}
	ask := obj{"assignedToId": country.id, "note": "None of the reasons fits this one.", "requestedAction": "menu_item.banned"}
	m.want(m.call(country, "POST", epath+"/escalate", ask), 403, "ESCALATION_MARKET_ONLY")
	m.want(m.call(here, "POST", epath+"/escalate", with(ask, obj{"assignedToId": global.id})), 400, "INVALID_RECIPIENT")
	m.want(m.call(here, "POST", epath+"/escalate", with(ask, obj{"note": "short"})), 400, "ESCALATION_NOTE_REQUIRED")
	var e obj
	m.logged(func() { e = m.ok(here, "POST", epath+"/escalate", ask) }, "meal_escalation.created")
	m.want(m.call(here, "POST", epath+"/escalate", ask), 409, "ESCALATION_ALREADY_PENDING")
	m.want(m.call(here, "POST", catA+"/escalations/"+id(e)+"/resolve", obj{}), 403, "ESCALATION_RESOLVE_FORBIDDEN")
	m.want(m.call(stranger, "POST", catA+"/escalations/"+id(e)+"/resolve", obj{}), 404, "NOT_FOUND")
	if o := m.ok(country, "GET", catA+"/overview", nil)["escalations"].(obj); o["pending"] != 1.0 {
		t.Fatalf("overview: %v", o)
	}
	m.logged(func() { m.ok(country, "POST", catA+"/escalations/"+id(e)+"/resolve", obj{"note": "Done"}) }, "meal_escalation.resolved")
	m.want(m.call(country, "POST", catA+"/escalations/"+id(e)+"/resolve", obj{}), 409, "ESCALATION_ALREADY_RESOLVED")
}

// "Contains", "none" and "not declared" stay three answers, and a country's list
// is approved as exactly what was read.
func TestCatalogueAllergens(t *testing.T) {
	m := newMenu(t)
	milk, nuts := m.allergens[0], m.allergens[1]
	declared := func(v any) obj {
		return m.ok(m.owner, "POST", catM+"/items", with(m.itemBody(fmt.Sprint("ZZ ", m.seq()), 500), obj{"allergens": v}))
	}
	some := declared([]obj{{"allergenId": milk, "presence": "CONTAINS"}, {"allergenId": nuts, "presence": "MAY_CONTAIN"}})
	none, silent := declared([]obj{}), declared(nil)
	admin := m.admin(m.country, iam.PermMerchantsMealsRead)
	read := func(w who, base string, item obj) string {
		v := m.ok(w, "GET", base+"/items/"+id(item), nil)["allergens"]
		if v == nil {
			return "not declared"
		}
		out := []string{}
		for _, a := range v.([]any) {
			out = append(out, a.(obj)["presence"].(string))
		}
		slices.Sort(out)
		return "declared " + strings.Join(out, ",")
	}
	for item, want := range map[*obj]string{&some: "declared CONTAINS,MAY_CONTAIN", &none: "declared ", &silent: "not declared"} {
		if a, b := read(m.owner, catM, *item), read(admin, catA, *item); a != want || b != want {
			t.Fatalf("merchant %q, ERP %q, want %q", a, b, want)
		}
	}
	m.want(m.call(m.owner, "POST", catM+"/items", func() obj { b := m.itemBody("ZZ No", 1); delete(b, "allergens"); return b }()), 400, "MISSING_FIELDS")

	// The country's list, and its approval by someone who may.
	clerk := m.admin(m.country, iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite)
	lawyer := m.admin("", iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite, iam.PermSettingsAllergensApprove)
	path := catA + "/countries/" + m.country + "/allergens"
	m.want(m.call(clerk, "GET", catA+"/countries/"+m.elsewhere+"/allergens", nil), 404, "COUNTRY_NOT_FOUND")
	m.logged(func() {
		m.ok(clerk, "PUT", path, obj{"allergenIds": []string{milk}, "expectedAllergenIds": []string{}})
	}, "country_allergens.changed")
	m.want(m.call(clerk, "PUT", path, obj{"allergenIds": []string{nuts}, "expectedAllergenIds": []string{}}), 409, "CATALOGUE_CHANGED")
	source := "Food Labelling Regulations, section 12"
	m.want(m.call(clerk, "POST", path+"/approve", obj{"source": source, "allergenIds": []string{milk}}), 403, "FORBIDDEN")
	m.want(m.call(lawyer, "POST", path+"/approve", obj{"source": source, "allergenIds": []string{nuts}}), 409, "CATALOGUE_CHANGED")
	m.want(m.call(lawyer, "POST", path+"/approve", obj{"source": "", "allergenIds": []string{milk}}), 400, "SOURCE_REQUIRED")
	m.logged(func() {
		if d := m.ok(lawyer, "POST", path+"/approve", obj{"source": source, "allergenIds": []string{milk}}); d["approval"].(obj)["source"] != source {
			t.Fatalf("approval: %v", d)
		}
	}, "country_allergens.approved")
	m.logged(func() {
		m.ok(clerk, "PUT", path, obj{"allergenIds": []string{milk}, "expectedAllergenIds": []string{milk}})
	}) // the same: still approved
	m.want(m.call(lawyer, "PATCH", catA+"/allergens/"+milk, obj{"status": "DEPRECATED", "expectedUpdatedAt": allergen(m, lawyer, milk)["updatedAt"]}), 409, "ALLERGEN_IN_USE")
	m.logged(func() {
		if d := m.ok(clerk, "PUT", path, obj{"allergenIds": []string{nuts}, "expectedAllergenIds": []string{milk}}); d["approval"] != nil {
			t.Fatalf("still approved: %v", d)
		}
	}, "country_allergens.changed", "country_allergens.approval_ended")

	// Milk is off the list and then withdrawn: the declaration that has it stands.
	m.ok(lawyer, "PATCH", catA+"/allergens/"+milk, obj{"status": "DEPRECATED", "expectedUpdatedAt": allergen(m, lawyer, milk)["updatedAt"]})
	keep := []obj{{"allergenId": milk, "presence": "CONTAINS"}, {"allergenId": nuts, "presence": "MAY_CONTAIN"}}
	some = m.ok(m.owner, "PUT", catM+"/items/"+id(some), with(m.itemBody(some["name"].(string), 700), obj{"allergens": keep, "expectedUpdatedAt": some["updatedAt"]}))
	if got := read(m.owner, catM, some); got != "declared CONTAINS,MAY_CONTAIN" {
		t.Fatal(got)
	}
	m.want(m.call(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Milk", 1), obj{"allergens": keep})), 400, "ALLERGEN_NOT_AVAILABLE")

	// Item types: a global admin's, and a merchant's to choose.
	m.want(m.call(clerk, "POST", catA+"/item-types", obj{"code": "ZZ_DRINK", "name": "ZZ Drink"}), 403, "GLOBAL_SCOPE_REQUIRED")
	var kind obj
	m.logged(func() { kind = m.ok(lawyer, "POST", catA+"/item-types", obj{"code": "zz_drink", "name": "ZZ Drink"}) }, "menu_item_type.created")
	m.want(m.call(lawyer, "POST", catA+"/item-types", obj{"code": "ZZ_DRINK", "name": "Again"}), 409, "DUPLICATE_RECORD")
	m.ok(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Tea", 100), obj{"typeId": id(kind)}))
	m.ok(lawyer, "PATCH", catA+"/item-types/"+id(kind), obj{"status": "DEPRECATED", "expectedUpdatedAt": kind["updatedAt"]})
	m.want(m.call(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Juice", 100), obj{"typeId": id(kind)})), 400, "ITEM_TYPE_NOT_AVAILABLE")

	// A cuisine or a dietary tag withdrawn since: the item that has it is still saved.
	cuisine := m.one(`INSERT INTO "Cuisine" ("code","name","slug") VALUES ('ZZ_CUISINE','ZZ Cuisine','zz-cuisine') RETURNING "id"`)
	m.exec(`INSERT INTO "CuisineCountry" ("cuisineId","countryId") VALUES ($1,$2)`, cuisine, m.country)
	tag := m.one(`INSERT INTO "DietaryTag" ("code","name","slug") VALUES ('ZZ_TAG','ZZ Tag','zz-tag') RETURNING "id"`)
	m.exec(`INSERT INTO "DietaryTagCountry" ("dietaryTagId","countryId") VALUES ($1,$2)`, tag, m.country)
	tags := obj{"cuisineIds": []string{cuisine}, "dietaryTagIds": []string{tag}}
	tagged := m.ok(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Tagged", 100), tags))
	m.exec(`DELETE FROM "CuisineCountry"`)
	m.exec(`DELETE FROM "DietaryTagCountry"`)
	tagged = m.ok(m.owner, "PUT", catM+"/items/"+id(tagged), with(with(m.itemBody("ZZ Tagged", 200), tags), obj{"expectedUpdatedAt": tagged["updatedAt"]}))
	if len(list(tagged, "cuisines")) != 1 || len(list(tagged, "dietaryTags")) != 1 {
		t.Fatalf("tags lost: %v", tagged)
	}
	for field, v := range tags {
		m.want(m.call(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Untagged", 100), obj{field: v})), 400, "TAG_NOT_AVAILABLE")
	}
}

func allergen(m *menu, w who, want string) obj {
	for _, a := range list(m.ok(w, "GET", catA+"/allergens", nil), "allergens") {
		if id(a) == want {
			return a
		}
	}
	m.t.Fatal("no such allergen")
	return nil
}

func photoFile() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for x := range 800 {
		for y := range 600 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255}) //nolint:gosec // a gradient
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// A photo reaches the public bucket only on an item that was saved.
func TestCataloguePhotos(t *testing.T) {
	m := newMenu(t)
	file := photoFile()
	stage := func(w who, body []byte) string {
		p := m.ok(w, "POST", catM+"/images/uploads", obj{"contentType": "image/png", "fileSize": len(body)})
		m.files.store(m.files.put, body)
		return p["uploadId"].(string)
	}
	up := stage(m.owner, file)
	withPhoto := func(name, upload string) obj {
		return with(m.itemBody(name, 500), obj{"images": []obj{{"uploadId": upload}}})
	}
	m.want(m.call(m.owner, "POST", catM+"/items", with(withPhoto("ZZ Bad", up), obj{"typeId": "nope"})), 400, "ITEM_TYPE_NOT_AVAILABLE")
	if m.media.count() != 0 || m.files.keys("meal-images/") != 0 {
		t.Fatal("a refused save published a photo")
	}
	b := m.merchant()
	m.want(m.call(b, "POST", catM+"/items", withPhoto("ZZ Theirs", up)), 400, "UPLOAD_NOT_FOUND")
	item := m.ok(m.owner, "POST", catM+"/items", withPhoto("ZZ Stew", up))
	images := list(item, "images")
	if len(images) != 1 || m.media.count() != 1 || m.files.keys("meal-images/"+m.owner.merchant) != 1 || !strings.HasPrefix(item["mainImageUrl"].(string), "https://media.example/meals/") {
		t.Fatalf("photo: %v, %d public", images, m.media.count())
	}
	fake := stage(m.owner, []byte("<svg onload=alert(1)>"))
	r := m.call(m.owner, "PUT", catM+"/items/"+id(item), with(withPhoto("ZZ Stew", fake), obj{"expectedUpdatedAt": item["updatedAt"]}))
	if r.status != 400 || m.media.count() != 1 {
		t.Fatalf("a file that is no photo: %d %s", r.status, r.raw)
	}
	m.media.refuse = true
	third := stage(m.owner, file)
	if r := m.call(m.owner, "PUT", catM+"/items/"+id(item), with(withPhoto("ZZ Stew", third), obj{"expectedUpdatedAt": item["updatedAt"]})); r.status < 500 || m.files.keys("meal-images/") != 1 {
		t.Fatalf("storage down: %d, %d originals", r.status, m.files.keys("meal-images/"))
	}
	m.media.refuse = false
	item = m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(m.itemBody("ZZ Stew", 500), obj{"expectedUpdatedAt": item["updatedAt"]}))
	if len(list(item, "images")) != 0 || m.media.count() != 0 || m.files.keys("meal-images/") != 0 {
		t.Fatal("a removed photo is still there")
	}
}

// rules.Blockers explains exactly what the sellable query leaves out.
func TestCatalogueBlockersAgree(t *testing.T) {
	m := newMenu(t)
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	groups := map[string]string{}
	for _, s := range []string{"", "AUTO_APPROVED", "FLAGGED", "MANUALLY_APPROVED", "MANUALLY_REJECTED"} {
		if s != "" {
			groups[s] = m.one(`INSERT INTO "ModifierGroup" ("merchantId","name","reviewStatus") VALUES ($1,'ZZ '||$2::text,$2::text::"ProfileReviewStatus") RETURNING "id"`, m.owner.merchant, s)
		}
	}
	n, listed := 0, 0
	check := func(item, meal, group string) {
		t.Helper()
		n++
		outlet := m.outlet(m.owner.merchant, "ACTIVE")
		l := m.listing(m.owner.merchant, outlet)
		if item != "" {
			m.exec(`UPDATE "MenuItem" SET `+item+` WHERE "id"=(SELECT "menuItemId" FROM "Meal" WHERE "id"=$1)`, l)
		}
		if meal != "" {
			m.exec(`UPDATE "Meal" SET `+meal+` WHERE "id"=$1`, l)
		}
		if group != "" {
			m.exec(`INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId","merchantId") SELECT "menuItemId",$2,$3 FROM "Meal" WHERE "id"=$1`, l, group, m.owner.merchant)
		}
		got, err := m.m.catalogue.SellableListings(context.Background(), m.db, []string{outlet})
		if err != nil {
			t.Fatal(err)
		}
		d := m.ok(boss, "GET", catA+"/offerings/"+l, nil)
		if (got[outlet] == 1) != (d["listable"] == true) {
			t.Errorf("%q %q %q: sold %d, blockers %v", item, meal, group, got[outlet], d["blockers"])
		}
		listed += got[outlet]
	}
	for _, i := range []string{"", `"status"='DRAFT'`, `"status"='ARCHIVED'`, `"deletedAt"=now()`, `"adminStatus"='SUSPENDED'`, `"adminStatus"='BANNED'`, `"reviewStatus"='FLAGGED'`,
		`"reviewStatus"='MANUALLY_REJECTED'`, `"reviewStatus"='MANUALLY_APPROVED'`} {
		for _, l := range []string{"", `"isAvailable"=false`, `"deletedAt"=now()`, `"adminHiddenAt"=now()`, `"adminStatus"='SUSPENDED'`} {
			check(i, l, "")
		}
	}
	for _, g := range groups {
		check("", "", g)
	}
	if n != 49 || listed != 6 {
		t.Errorf("%d cases, %d listed", n, listed)
	}
}

// Archiving an add-on while a group two items share takes it in: whoever comes
// second is refused, so nobody archives what they were not shown.
func TestCatalogueArchiveWhileAdding(t *testing.T) {
	m := newMenu(t)
	egg := m.addOn("ZZ Egg", 100)
	extras := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(egg)})
	m.item("ZZ One", 500, id(extras))
	m.item("ZZ Two", 500, id(extras))
	kept, gpath := id(list(extras, "choices")[0]), catM+"/modifier-groups/"+id(extras)
	for i := range 4 {
		ham := m.addOn(fmt.Sprintf("ZZ Ham %d", i), 100)
		body := with(groupBody("ZZ Extras", "ADD_ON", 0, 1, obj{"id": kept, "addOnId": id(egg)}, obj{"addOnId": id(ham)}), obj{"expectedUpdatedAt": m.get("/modifier-groups/" + id(extras))["updatedAt"]})
		body["impactKey"] = m.ok(m.owner, "POST", gpath+"/impact", body)["impactKey"]
		var wg sync.WaitGroup
		var add, archive res
		wg.Add(2)
		go func() { defer wg.Done(); add = m.call(m.owner, "PUT", gpath, body) }()
		go func() {
			defer wg.Done()
			archive = m.call(m.owner, "POST", catM+"/add-ons/"+id(ham)+"/archive", obj{"expectedUpdatedAt": ham["updatedAt"]})
		}()
		wg.Wait()
		switch {
		case add.status == 200 && archive.code == "IMPACT_CONFIRMATION_REQUIRED":
		case archive.status == 200 && add.code == "ADD_ON_ARCHIVED":
		default:
			t.Fatalf("add %d %s, archive %d %s", add.status, add.code, archive.status, archive.code)
		}
		m.exec(`UPDATE "ModifierOption" SET "deletedAt"=now() WHERE "groupId"=$1 AND "id"<>$2`, id(extras), kept)
	}
}
