package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Part 2: what each outlet does its own way, menus, combos and scheduled changes.

const localLayout = "2006-01-02T15:04"

func nairobi(t time.Time) string {
	loc, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		panic(err)
	}
	return t.In(loc).Format(localLayout)
}

// later is a time to come on the fixture's clock.
func later(d time.Duration) string { return nairobi(time.Now().Add(d)) }

func find(xs []obj, key, value string) obj {
	i := slices.IndexFunc(xs, func(x obj) bool { return x[key] == value })
	if i < 0 {
		return nil
	}
	return xs[i]
}

func (m *menu) offering(item obj, outlet string) obj {
	m.t.Helper()
	return find(list(m.get("/items/"+id(item)), "offerings"), "outletId", outlet)
}

func (m *menu) price(item obj, changes ...any) res {
	m.t.Helper()
	return m.call(m.owner, "PUT", catM+"/items/"+id(item)+"/offerings", obj{"offerings": changes})
}

func TestCatalogueOutletPrices(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	item := m.item("ZZ Stew", 999)
	list999 := func(outlet string) float64 { return m.offering(item, outlet)["listPriceMinor"].(float64) }

	m.logged(func() {
		m.want(m.price(item, with(at(a, percent(1050)), seen(nil)), with(at(b, fixed(-99)), seen(nil))), 200, "")
	}, "meal.price_changed", "meal.price_changed")
	if list999(a) != 1104 || list999(b) != 900 { // 999 × 1.105 = 1103.895
		t.Fatalf("listed at %v and %v", list999(a), list999(b))
	}
	m.logged(func() { m.want(m.price(item, with(at(a, percent(1050)), seen(percent(1050)))), 200, "") })
	m.want(m.price(item, with(at(a, 700), seen(percent(1000)))), 409, "OFFERING_CHANGED")

	// An adjustment follows the item's price; a price of the outlet's own does not.
	m.want(m.price(item, with(at(a, 700), seen(percent(1050)))), 200, "")
	item = m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(m.itemBody("ZZ Stew", 2000), obj{"expectedUpdatedAt": item["updatedAt"]}))
	if list999(a) != 700 || list999(b) != 1901 {
		t.Fatalf("after another price: %v and %v", list999(a), list999(b))
	}
	// And holds it to a price above zero everywhere, all or nothing.
	m.logged(func() {
		if r := m.call(m.owner, "PUT", catM+"/items/"+id(item), with(m.itemBody("ZZ Stew", 99), obj{"expectedUpdatedAt": item["updatedAt"]})); r.status != 400 {
			t.Fatalf("free at one outlet: %d %s", r.status, r.raw)
		}
		for _, bad := range []any{obj{"mode": "PERCENTAGE", "bps": -10000}, obj{"mode": "FIXED", "amountMinor": 0}, obj{"mode": "EXACT"}, obj{"mode": "HALF"}, obj{"mode": "EXACT", "amountMinor": 100, "bps": 5}} {
			if r := m.price(item, obj{"outletId": a, "offered": true, "price": bad, "expected": seen(700)["expected"]}); r.status != 400 {
				t.Errorf("%v: %d %s", bad, r.status, r.raw)
			}
		}
	})
	if n := m.count(`SELECT count(*)::int FROM "Meal" WHERE "priceMinorOverride"=700 OR "priceAdjustmentMinor"=-99`); n != 2 {
		t.Fatalf("%d rules kept", n)
	}
	// Withdrawn and back: whatever it is asked to be, not what it was.
	m.want(m.price(item, obj{"outletId": b, "offered": false, "expected": seen(fixed(-99))["expected"]}), 200, "")
	m.want(m.price(item, with(at(b, nil), obj{"expected": obj{"offered": false}})), 200, "")
	if list999(b) != 2000 {
		t.Fatalf("back at %v", list999(b))
	}
}

func TestCatalogueTimedSoldOut(t *testing.T) {
	m := newMenu(t)
	here := m.outlets[0]
	item := m.item("ZZ Stew", 500)
	path := catM + "/outlets/" + here + "/offerings/" + id(m.offering(item, here)) + "/availability"
	staff := m.member("STAFF", here)
	until := later(2 * time.Hour)
	m.logged(func() {
		m.ok(staff, "PATCH", path, obj{"isAvailable": false, "until": until})
		m.ok(staff, "PATCH", path, obj{"isAvailable": false, "until": until})
	}, "meal.availability_changed")
	if o := m.offering(item, here); o["isAvailable"] != false || o["soldOutUntil"] == nil {
		t.Fatalf("sold out: %v", o)
	}
	m.want(m.call(staff, "PATCH", path, obj{"isAvailable": false, "until": later(-time.Hour)}), 400, "TIME_PASSED")
	m.want(m.call(staff, "PATCH", path, obj{"isAvailable": false, "until": "2027-02-30T10:00"}), 400, "INVALID_TIME")
	if r := m.call(staff, "PATCH", path, obj{"isAvailable": true, "until": until}); r.status != 400 {
		t.Fatalf("back, until: %d", r.status)
	}
	// Its time comes: back, with nothing having run.
	m.exec(`UPDATE "Meal" SET "soldOutUntil"=now() - interval '1 second' WHERE "outletId"=$1`, here)
	if o := m.offering(item, here); o["isAvailable"] != true || o["soldOutUntil"] != nil {
		t.Fatalf("its time has come: %v", o)
	}
	m.logged(func() { m.ok(staff, "PATCH", path, obj{"isAvailable": true}) }) // it is
	// Sold out again after that is a new mark, until someone says.
	m.logged(func() { m.ok(staff, "PATCH", path, obj{"isAvailable": false}) }, "meal.availability_changed")
	if m.count(`SELECT count(*)::int FROM "Meal" WHERE "outletId"=$1 AND NOT "isAvailable" AND "soldOutUntil" IS NULL`, here) != 1 {
		t.Fatal("an old time stayed on the row")
	}
	m.exec(`UPDATE "Country" SET "timezones"='{Nowhere/Set}'`)
	m.want(m.call(staff, "PATCH", path, obj{"isAvailable": false, "until": until}), 409, "OUTLET_TIME_UNKNOWN")
}

func TestCatalogueOutletChoices(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	cheese := m.addOn("ZZ Cheese", 100)
	extras := m.group("ZZ Extras", "ADD_ON", 0, 1, obj{"addOnId": id(cheese)})
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	m.item("ZZ Stew", 500, id(extras), id(size))
	small, large := id(list(size, "choices")[0]), id(list(size, "choices")[1])
	path := func(outlet, kind, id string) string {
		return catM + "/outlets/" + outlet + "/" + kind + "/" + id + "/availability"
	}
	off, on := obj{"isAvailable": false}, obj{"isAvailable": true}
	staff := m.member("STAFF", a)
	m.logged(func() {
		m.ok(staff, "PATCH", path(a, "modifier-options", small), off)
		m.ok(staff, "PATCH", path(a, "modifier-options", small), off)
		m.ok(staff, "PATCH", path(a, "add-ons", id(cheese)), obj{"isAvailable": false, "until": later(time.Hour)})
	}, "modifier_option.outlet_availability_changed", "add_on.outlet_availability_changed")
	m.want(m.call(staff, "PATCH", path(b, "modifier-options", small), off), 404, "NOT_FOUND")
	// Something must be left of what customers have to choose from.
	m.logged(func() {
		m.want(m.call(staff, "PATCH", path(a, "modifier-options", large), off), 400, "REQUIRED_GROUP_UNSATISFIABLE")
	})
	state := func(outlet string) (choice, addOn obj) {
		v := m.get("/outlets/" + outlet + "/menu")
		return find(list(v, "choices"), "id", small), find(list(v, "addOns"), "id", id(cheese))
	}
	if c, x := state(a); c["isAvailable"] != false || x["isAvailable"] != false || x["soldOutUntil"] == nil {
		t.Fatalf("here: %v %v", c, x)
	}
	if c, x := state(b); c["isAvailable"] != true || x["isAvailable"] != true {
		t.Fatalf("there: %v %v", c, x)
	}
	// Off everywhere shows as such, and the item is short at the one outlet that is out of the rest.
	m.ok(m.owner, "PATCH", catM+"/modifier-options/"+small+"/availability", off)
	if c, _ := state(b); c["soldOutEverywhere"] != true {
		t.Fatalf("everywhere: %v", c)
	}
	m.want(m.call(m.owner, "PATCH", catM+"/modifier-options/"+small+"/availability", obj{"isAvailable": false, "until": later(time.Hour)}), 400, "VALIDATION_ERROR")
	m.ok(m.owner, "PATCH", catM+"/modifier-options/"+small+"/availability", on)
	m.exec(`UPDATE "OutletAddOnSoldOut" SET "until"=now() - interval '1 second'`)
	if _, x := state(a); x["isAvailable"] != true {
		t.Fatalf("its time has come: %v", x)
	}
	m.logged(func() { m.ok(staff, "PATCH", path(a, "modifier-options", small), on) }, "modifier_option.outlet_availability_changed")
}

func TestCatalogueOutletSections(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	ids := []string{}
	for _, n := range []string{"ZZ Starters", "ZZ Mains", "ZZ Drinks"} {
		ids = append(ids, id(m.ok(m.owner, "POST", catM+"/sections", obj{"name": n})))
	}
	item := m.item("ZZ Stew", 500)
	path := catM + "/outlets/" + a + "/sections"
	follow := obj{"order": nil, "hidden": []string{}}
	mine := obj{"order": []string{ids[2], ids[0], ids[1]}, "hidden": []string{ids[1]}}
	m.logged(func() { m.ok(m.owner, "PUT", path, with(mine, obj{"expected": follow})) }, "outlet_section.arranged")
	m.logged(func() {
		m.want(m.call(m.owner, "PUT", path, with(follow, obj{"expected": follow})), 409, "ARRANGEMENT_CHANGED")
	})
	names := func(outlet string) string {
		out := []string{}
		for _, s := range list(m.get("/outlets/"+outlet+"/menu"), "sections") {
			out = append(out, fmt.Sprint(s["name"], s["hidden"]))
		}
		return strings.Join(out, ",")
	}
	if names(a) != "ZZ Drinksfalse,ZZ Startersfalse,ZZ Mainstrue" || names(b) != "ZZ Startersfalse,ZZ Mainsfalse,ZZ Drinksfalse" {
		t.Fatalf("%s | %s", names(a), names(b))
	}
	if r := m.call(m.owner, "PUT", path, obj{"order": []string{ids[0]}, "hidden": []string{}, "expected": mine}); r.status != 400 && r.status != 409 {
		t.Fatalf("part of an order: %d", r.status)
	}
	// An item's own section at one outlet; gone with the section.
	o := m.offering(item, a)
	move := catM + "/outlets/" + a + "/offerings/" + id(o) + "/section"
	m.logged(func() { m.ok(m.owner, "PUT", move, obj{"sectionId": ids[2], "expected": nil}) }, "meal.section_changed")
	m.want(m.call(m.owner, "PUT", move, obj{"sectionId": ids[1], "expected": nil}), 409, "OFFERING_CHANGED")
	if m.offering(item, a)["sectionId"] != ids[2] || m.offering(item, b)["sectionId"] != nil {
		t.Fatal("not moved at one outlet only")
	}
	m.ok(m.owner, "DELETE", catM+"/sections/"+ids[2], nil)
	if m.offering(item, a)["sectionId"] != nil || names(a) != "ZZ Startersfalse,ZZ Mainstrue" {
		t.Fatalf("after the section went: %v, %s", m.offering(item, a), names(a))
	}
	m.want(m.call(m.member("OUTLET_MANAGER", a), "PUT", path, with(follow, obj{"expected": mine})), 403, "MERCHANT_PERMISSION_DENIED")
}

func pick(item obj, upcharge int) obj { return obj{"itemId": id(item), "upchargeMinor": upcharge} }
func part(name string, required bool, picks ...obj) obj {
	return obj{"name": name, "required": required, "items": picks}
}

func (m *menu) comboBody(name string, price int, slots ...any) obj {
	return with(m.itemBody(name, price), obj{"isCombo": true, "slots": slots})
}

func TestCatalogueCombos(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", -100), own("Large", 100))
	burger, wrap, cola := m.item("ZZ Burger", 700), m.item("ZZ Wrap", 600), m.item("ZZ Cola", 200, id(size))
	draft := m.ok(m.owner, "POST", catM+"/items", m.itemBody("ZZ Draft", 100))
	body := m.comboBody("ZZ Lunch", 800, part("Main", true, pick(burger, 0), pick(wrap, 50)), part("Drink", false, pick(cola, 30)))
	body["offerings"] = []any{at(a, nil), at(b, percent(-1000))}
	combo := m.ok(m.owner, "POST", catM+"/items", body)
	if combo["isCombo"] != true || len(list(combo, "slots")) != 2 || len(list(list(combo, "slots")[0], "items")) != 2 {
		t.Fatalf("combo: %v", combo["slots"])
	}
	combo = m.status(combo, "ACTIVE")
	bad := func(code string, status int, body obj) {
		t.Helper()
		m.want(m.call(m.owner, "POST", catM+"/items", body), status, code)
	}
	bad("COMBO_IN_COMBO", 400, m.comboBody("ZZ X", 800, part("Main", true, pick(combo, 0))))
	bad("COMBO_HAS_NO_GROUPS", 400, with(m.comboBody("ZZ X", 800), obj{"groupIds": []string{id(size)}}))
	bad("NOT_A_COMBO", 400, with(m.itemBody("ZZ X", 800), obj{"slots": []any{part("Main", true, pick(burger, 0))}}))
	bad("DUPLICATE_SLOT_ITEM", 400, m.comboBody("ZZ X", 800, part("Main", true, pick(burger, 0), pick(burger, 5))))
	bad("DUPLICATE_SLOT_NAME", 400, m.comboBody("ZZ X", 800, part("Main", true, pick(burger, 0)), part("main", true, pick(wrap, 0))))
	bad("INVALID_PRICE", 400, m.comboBody("ZZ X", 800, part("Main", true, pick(burger, -1))))
	// A draft may be unfinished; what goes on the menu may not.
	for i, x := range []struct {
		code  string
		price int
		slot  obj
	}{{"ITEM_INCOMPLETE", 800, part("Main", true)}, {"OPTIONS_ZERO_OUT_DISH", 60, part("Drink", true, pick(cola, 0))}} { // a small cola takes 100 off
		d := m.ok(m.owner, "POST", catM+"/items", m.comboBody(fmt.Sprintf("ZZ Unfinished %d", i), x.price, x.slot))
		m.want(m.call(m.owner, "POST", catM+"/items/"+id(d)+"/status", obj{"status": "ACTIVE", "expectedUpdatedAt": d["updatedAt"]}), 400, x.code)
	}
	hollow := m.ok(m.owner, "POST", catM+"/items", m.comboBody("ZZ Hollow", 800, part("Main", true, pick(draft, 0))))
	m.want(m.call(m.owner, "POST", catM+"/items/"+id(hollow)+"/status", obj{"status": "ACTIVE", "expectedUpdatedAt": hollow["updatedAt"]}), 400, "ITEM_INCOMPLETE")

	// Missing only where a compulsory part has nothing left.
	sell := func(item obj, outlet string, on bool) {
		m.ok(m.owner, "PATCH", catM+"/outlets/"+outlet+"/offerings/"+id(m.offering(item, outlet))+"/availability", obj{"isAvailable": on})
	}
	missing := func(outlet string) string { return fmt.Sprint(m.offering(combo, outlet)["missing"]) }
	sell(cola, a, false)
	sell(burger, a, false)
	if missing(a) != "[]" {
		t.Fatalf("a wrap is left: %s", missing(a))
	}
	sell(wrap, a, false)
	if missing(a) != "[Main]" || missing(b) != "[]" {
		t.Fatalf("no main: %s, elsewhere %s", missing(a), missing(b))
	}
	sell(wrap, a, true)

	// What it is made of cannot be deleted, or bring its price to zero.
	v := func(i obj) obj { return obj{"expectedUpdatedAt": m.get("/items/" + id(i))["updatedAt"]} }
	m.want(m.call(m.owner, "DELETE", catM+"/items/"+id(burger), v(burger)), 409, "ITEM_IN_COMBO")
	m.status(m.get("/items/"+id(burger)), "ARCHIVED")
	if missing(a) != "[]" {
		t.Fatalf("the wrap is left: %s", missing(a))
	}
	m.status(m.get("/items/"+id(wrap)), "ARCHIVED") // allowed: the combo is what is unavailable then
	if missing(a) != "[Main]" || missing(b) != "[Main]" {
		t.Fatalf("no main anywhere: %s %s", missing(a), missing(b))
	}
	m.status(m.get("/items/"+id(wrap)), "ACTIVE")
	g := m.get("/modifier-groups/" + id(size))
	cs := list(g, "choices")
	edit := with(groupBody("ZZ Size", "VARIANT", 1, 1, obj{"id": id(cs[0]), "name": "Small", "priceMinor": -900}, obj{"id": id(cs[1]), "name": "Large", "priceMinor": 100}), obj{"expectedUpdatedAt": g["updatedAt"]})
	m.want(m.call(m.owner, "PUT", catM+"/modifier-groups/"+id(size), edit), 400, "OPTIONS_ZERO_OUT_DISH")

	// A part that stays keeps its id, and a combo is sold like any item.
	combo = m.get("/items/" + id(combo))
	kept := id(list(combo, "slots")[0])
	edited := with(m.comboBody("ZZ Lunch", 850, with(part("Mains", true, pick(wrap, 0)), obj{"id": kept})), obj{"expectedUpdatedAt": combo["updatedAt"]})
	delete(edited, "isCombo")
	combo = m.ok(m.owner, "PUT", catM+"/items/"+id(combo), edited)
	if s := list(combo, "slots"); len(s) != 1 || id(s[0]) != kept || combo["isCombo"] != true {
		t.Fatalf("slots: %v", s)
	}
	n, err := m.m.catalogue.SellableListings(context.Background(), m.db, []string{b})
	if err != nil || n[b] != 3 { // the wrap, the cola and the combo
		t.Fatalf("sellable: %v %v", n, err)
	}
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	d := m.ok(boss, "GET", catA+"/offerings/"+id(m.offering(combo, b)), nil)
	if d["listable"] != true || len(d["blockers"].([]any)) != 0 {
		t.Fatalf("ERP: %v", d["blockers"])
	}
}

func always() obj { return obj{"alwaysOn": true, "windows": []any{}, "dates": []any{}} }
func windows(ws ...any) obj {
	return obj{"alwaysOn": false, "windows": ws, "dates": []any{}}
}
func window(day, from, to string) obj {
	return obj{"dayOfWeek": day, "openTime": from, "closeTime": to}
}
func serves(outlet string, schedule any) obj { return obj{"outletId": outlet, "schedule": schedule} }

func menuBody(name string, schedule obj, items []obj, outlets ...any) obj {
	ids := []string{}
	for _, i := range items {
		ids = append(ids, id(i))
	}
	return obj{"name": name, "description": nil, "image": nil, "schedule": schedule, "itemIds": ids, "outlets": append([]any{}, outlets...)}
}

func (m *menu) menuStatus(x obj, to string) res {
	m.t.Helper()
	return m.call(m.owner, "POST", catM+"/menus/"+id(x)+"/status", obj{"status": to, "expectedUpdatedAt": m.get("/menus/" + id(x))["updatedAt"]})
}

func TestCatalogueMenus(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	stew := m.item("ZZ Stew", 500)
	draft := m.ok(m.owner, "POST", catM+"/items", m.itemBody("ZZ Draft", 100))
	save := func(x obj, body obj) res {
		return m.call(m.owner, "PUT", catM+"/menus/"+id(x), with(body, obj{"expectedUpdatedAt": m.get("/menus/" + id(x))["updatedAt"]}))
	}
	var x obj
	m.logged(func() { x = m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", windows(), nil)) }, "catalogue_menu.created")
	if x["status"] != "DRAFT" {
		t.Fatalf("new: %v", x)
	}
	m.want(m.call(m.owner, "POST", catM+"/menus", menuBody("zz lunch", always(), nil)), 409, "DUPLICATE_MENU_NAME")
	// Everything missing at once.
	r := m.want(m.menuStatus(x, "PUBLISHED"), 400, "MENU_INCOMPLETE")
	if !strings.Contains(r.raw, "itemIds") || !strings.Contains(r.raw, `"outlets"`) {
		t.Fatalf("missing: %s", r.raw)
	}
	m.want(save(x, menuBody("ZZ Lunch", windows(), []obj{draft}, serves(a, nil))), 200, "")
	if r = m.want(m.menuStatus(x, "PUBLISHED"), 400, "MENU_INCOMPLETE"); !strings.Contains(r.raw, "itemIds") || !strings.Contains(r.raw, "schedule") {
		t.Fatalf("missing: %s", r.raw)
	}
	for _, s := range []obj{with(always(), obj{"windows": []any{window("MONDAY", "10:00", "11:00")}}), windows(window("FUNDAY", "10:00", "11:00")), windows(window("MONDAY", "10:00", "10:00")),
		windows(window("MONDAY", "25:00", "10:00")), windows(window("MONDAY", "10:00", "11:00"), window("MONDAY", "10:00", "11:00")),
		with(always(), obj{"dates": []any{obj{"date": "2027-02-30", "hours": []any{}}}}),
		with(always(), obj{"dates": []any{obj{"date": "2027-02-03", "hours": []any{}}, obj{"date": "2027-02-03", "hours": []any{}}}})} {
		m.want(save(x, menuBody("ZZ Lunch", s, []obj{stew}, serves(a, nil))), 400, "INVALID_SCHEDULE")
	}
	// One outlet by the menu's schedule, another by its own; today differs from both.
	today := nairobi(time.Now())[:10]
	mine := with(always(), obj{"dates": []any{obj{"date": today, "hours": []any{}}}})
	m.logged(func() {
		x = m.want(save(x, menuBody("ZZ Lunch", always(), []obj{stew, draft}, serves(a, nil), serves(b, mine))), 200, "").data
	}, "catalogue_menu.updated")
	places := list(x, "outlets")
	now := find(places, "id", a)["serving"].(obj)
	not := find(places, "id", b)["serving"].(obj)
	if now["now"] != true || not["now"] != false || not["nextAt"] == nil {
		t.Fatalf("serving: %v, %v", now, not)
	}
	m.logged(func() {
		m.want(save(x, menuBody("ZZ Lunch", always(), []obj{stew, draft}, serves(a, nil), serves(b, mine))), 200, "")
	}) // the same
	old := x
	m.logged(func() { x = m.want(m.menuStatus(x, "PUBLISHED"), 200, "").data }, "catalogue_menu.published", "outlet_catalogue.menus_adopted", "outlet_catalogue.menus_adopted")
	m.want(m.call(m.owner, "PUT", catM+"/menus/"+id(x), with(menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)), obj{"expectedUpdatedAt": old["updatedAt"]})), 409, "CATALOGUE_CHANGED")
	m.want(save(x, menuBody("ZZ Lunch", always(), nil, serves(a, nil))), 400, "MENU_INCOMPLETE") // it is published
	m.want(m.menuStatus(x, "DRAFT"), 400, "INVALID_STATUS_TRANSITION")
	m.want(m.menuStatus(x, "PUBLISHED"), 400, "ALREADY_IN_STATE")
	m.logged(func() { m.want(m.menuStatus(x, "RETIRED"), 200, "") }, "catalogue_menu.retired")
	other := m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", always(), []obj{stew}, serves(b, nil))) // the name is free again
	m.want(m.menuStatus(x, "PUBLISHED"), 409, "DUPLICATE_MENU_NAME")

	// Who covers one outlet sees its menus, and only that outlet on them.
	w := m.member("OUTLET_MANAGER", a)
	seen := list(m.ok(w, "GET", catM+"/menus", nil), "menus")
	if len(seen) != 1 || id(seen[0]) != id(x) || len(list(seen[0], "outlets")) != 1 {
		t.Fatalf("they see %v", seen)
	}
	m.want(m.call(w, "GET", catM+"/menus/"+id(other), nil), 404, "MENU_NOT_FOUND")
	// An outlet closed for good is not added, nor in the way.
	gone := m.outlet(m.owner.merchant, "ACTIVE")
	m.exec(`UPDATE "Outlet" SET "status"='DECOMMISSIONED', "decommissionedAt"=now(), "decommissionReason"='Closed' WHERE "id"=$1`, gone)
	m.want(save(other, menuBody("ZZ Lunch", always(), []obj{stew}, serves(b, nil), serves(gone, nil))), 409, "OUTLET_CLOSED")

	boss, far := m.admin(m.country, iam.PermMerchantsMealsRead), m.market(false, iam.PermMerchantsMealsRead)
	if n := len(list(m.ok(boss, "GET", catA+"/menus", nil), "menus")); n != 2 {
		t.Fatalf("the ERP lists %d", n)
	}
	if n := len(list(m.ok(boss, "GET", catA+"/menus?outlet="+a, nil), "menus")); n != 1 {
		t.Fatalf("the ERP lists %d at one outlet", n)
	}
	m.ok(boss, "GET", catA+"/menus/"+id(x), nil)
	m.want(m.call(far, "GET", catA+"/menus/"+id(x), nil), 404, "NOT_FOUND")
	m.want(m.call(m.admin(m.elsewhere, iam.PermMerchantsMealsRead), "GET", catA+"/menus/"+id(x), nil), 404, "NOT_FOUND")
}

type change struct{ kind, menu, item, outlet, at, zone string }

func (m *menu) schedule(c change, price any) res {
	m.t.Helper()
	b := obj{"kind": c.kind, "at": c.at}
	for k, v := range map[string]string{"menuId": c.menu, "itemId": c.item, "outletId": c.outlet, "timezone": c.zone} {
		if v != "" {
			b[k] = v
		}
	}
	if price != nil {
		b["price"] = priced(price)
		if o, ok := price.(obj); ok {
			b["price"] = o
		}
	}
	return m.call(m.owner, "POST", catM+"/scheduled-changes", b)
}

func (m *menu) due() {
	m.exec(`UPDATE "CatalogueScheduledChange" SET "effectiveAt"=now() - interval '1 minute' WHERE "status"='PENDING'`)
}

func (m *menu) run() (int, int) {
	m.t.Helper()
	made, failed, err := m.m.catalogue.RunScheduledChanges(context.Background())
	if err != nil {
		m.t.Fatal(err)
	}
	return made, failed
}

func TestCatalogueScheduledChanges(t *testing.T) {
	m := newMenu(t)
	a, b := m.outlets[0], m.outlets[1]
	stew := m.item("ZZ Stew", 500)
	lunch := m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)))
	soon := later(3 * time.Hour)
	var up obj
	m.logged(func() {
		up = m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: soon}, 650), 201, "").data
	}, "scheduled_change.created")
	if up["localTime"] != soon || up["timezone"] != "Africa/Nairobi" || up["status"] != "PENDING" {
		t.Fatalf("scheduled: %v", up)
	}
	m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: a, at: soon}, percent(-1000)), 201, "")
	m.want(m.schedule(change{kind: "MENU_PUBLISH", menu: id(lunch), at: soon}, nil), 201, "")
	m.logged(func() {
		m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: later(5 * time.Hour)}, 700), 409, "CHANGE_ALREADY_SCHEDULED")
		m.want(m.schedule(change{kind: "MENU_RETIRE", menu: id(lunch), at: soon}, nil), 409, "CHANGE_ALREADY_SCHEDULED")
		m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: b, at: soon}, nil), 400, "INVALID_FIELD")
		m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: b, at: soon}, obj{"mode": "INHERITED"}), 409, "NOTHING_TO_CHANGE")
		m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: b, at: later(-time.Hour)}, 5), 400, "TIME_PASSED")
		m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: b, at: later(400 * 24 * time.Hour)}, 5), 400, "INVALID_TIME")
		if r := m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: b, at: soon}, fixed(-500)); r.status != 400 {
			t.Fatalf("free: %d %s", r.status, r.raw)
		}
	})
	if n := m.count(`SELECT count(*)::int FROM "Meal" WHERE num_nonnulls("priceMinorOverride","priceAdjustmentMinor","priceAdjustmentBps")>0`); n != 0 {
		t.Fatal("scheduling changed a price")
	}

	// Shown where it matters, and a save by hand must have seen it.
	stew = m.get("/items/" + id(stew))
	if p, _ := stew["pendingChange"].(obj); p == nil || id(p) != id(up) || m.offering(stew, a)["pendingChange"] == nil || m.get("/menus/" + id(lunch))["pendingChange"] == nil {
		t.Fatalf("not shown: %v", stew["pendingChange"])
	}
	edit := with(m.itemBody("ZZ Stew", 550), obj{"expectedUpdatedAt": stew["updatedAt"]})
	m.want(m.call(m.owner, "PUT", catM+"/items/"+id(stew), edit), 409, "PENDING_CHANGE")
	m.ok(m.owner, "PUT", catM+"/items/"+id(stew), with(edit, obj{"acknowledgedChanges": []string{id(up)}}))
	m.want(m.price(stew, with(at(a, 1), seen(nil))), 409, "PENDING_CHANGE")
	m.want(m.menuStatus(lunch, "PUBLISHED"), 409, "PENDING_CHANGE")

	// Nothing is due; then all of it is, once, however many run it.
	if x, y := m.run(); x+y != 0 {
		t.Fatalf("early: %d %d", x, y)
	}
	m.due()
	m.logged(func() {
		var wg sync.WaitGroup
		var mu sync.Mutex
		total := 0
		for range 4 {
			wg.Go(func() {
				x, y, err := m.m.catalogue.RunScheduledChanges(context.Background())
				mu.Lock()
				defer mu.Unlock()
				if err != nil || y != 0 {
					t.Errorf("%d failed, %v", y, err)
				}
				total += x
			})
		}
		wg.Wait()
		x, _ := m.run() // whoever lost the lock left nothing behind
		if total+x != 3 {
			t.Errorf("made %d", total+x)
		}
	}, "menu_item.updated", "meal.price_changed", "catalogue_menu.published", "outlet_catalogue.menus_adopted")
	if o := m.offering(stew, a); o["listPriceMinor"] != float64(585) || m.get("/menus/" + id(lunch))["status"] != "PUBLISHED" {
		t.Fatalf("after: %v", o)
	}
	if n := m.count(`SELECT count(*)::int FROM "AuditLog" WHERE "metadata"->>'scheduledChangeId' IS NOT NULL AND "merchantUserId"=$1`, m.owner.id); n != 4 { // the three, and that the outlet is now governed by menus
		t.Fatalf("%d of 4 audited as scheduled by the owner", n)
	}
	m.want(m.call(m.owner, "DELETE", catM+"/scheduled-changes/"+id(up), nil), 409, "SCHEDULED_CHANGE_ENDED")

	// Cancelled, it never happens, and another may be set.
	x := m.want(m.schedule(change{kind: "MENU_RETIRE", menu: id(lunch), at: soon}, nil), 201, "").data
	m.logged(func() {
		if v := m.ok(m.owner, "DELETE", catM+"/scheduled-changes/"+id(x), nil); v["status"] != "CANCELLED" {
			t.Fatalf("cancelled: %v", v)
		}
	}, "scheduled_change.cancelled")
	m.want(m.schedule(change{kind: "MENU_RETIRE", menu: id(lunch), at: soon}, nil), 201, "")

	// Who covers another outlet sees neither this outlet's changes nor its menus'.
	w := m.member("OUTLET_MANAGER", b)
	for _, c := range list(m.ok(w, "GET", catM+"/scheduled-changes", nil), "scheduledChanges") {
		if c["kind"] != "ITEM_PRICE" {
			t.Errorf("they see %v", c)
		}
	}
	boss := m.admin(m.country, iam.PermMerchantsMealsRead)
	if n := len(list(m.ok(boss, "GET", catA+"/scheduled-changes?status=PENDING", nil), "scheduledChanges")); n != 1 {
		t.Fatalf("the ERP lists %d", n)
	}
	if n := len(list(m.ok(m.market(false, iam.PermMerchantsMealsRead), "GET", catA+"/scheduled-changes", nil), "scheduledChanges")); n != 0 {
		t.Fatalf("another market lists %d", n)
	}
}

// What can no longer be done when its time comes is not done in part: nothing
// changes, and the merchant is told.
func TestCatalogueScheduledFailure(t *testing.T) {
	m := newMenu(t)
	a := m.outlets[0]
	stew, soup := m.item("ZZ Stew", 500), m.item("ZZ Soup", 300)
	soon := later(3 * time.Hour)
	x := m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: soon}, 200), 201, "").data
	m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(soup), at: soon}, 350), 201, "")
	// Since then an outlet takes 250 off: at 200 it would give the stew away.
	m.want(m.price(stew, with(at(a, fixed(-250)), seen(nil))), 200, "")
	m.due()
	m.logged(func() {
		if made, failed := m.run(); made != 1 || failed != 1 {
			t.Fatalf("made %d, failed %d", made, failed)
		}
		if made, failed := m.run(); made+failed != 0 {
			t.Fatalf("again: %d %d", made, failed)
		}
	}, "menu_item.updated", "scheduled_change.failed")
	if m.get("/items/" + id(stew))["basePriceMinor"] != float64(500) || m.get("/items/" + id(soup))["basePriceMinor"] != float64(350) {
		t.Fatal("the failed one changed something, or took the other with it")
	}
	all := list(m.get("/scheduled-changes?status=FAILED"), "scheduledChanges")
	if len(all) != 1 || id(all[0]) != id(x) || all[0]["failure"] == nil {
		t.Fatalf("failed: %v", all)
	}
	if n := m.count(`SELECT count(*)::int FROM "MerchantNotification" WHERE "merchantId"=$1 AND "type"='CATALOGUE_CHANGE_FAILED' AND "message" LIKE '%ZZ Stew%'`, m.owner.merchant); n != 1 {
		t.Fatalf("told %d times", n)
	}
	// An account that is suspended when the time comes changes nothing.
	m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: soon}, 900), 201, "")
	m.exec(`UPDATE "MerchantAccount" SET "status"='SUSPENDED' WHERE "id"=$1`, m.owner.merchant)
	m.due()
	if made, failed := m.run(); made != 0 || failed != 1 {
		t.Fatalf("suspended: %d %d", made, failed)
	}
}

// Outlets on different clocks: a change everywhere is one instant, on a clock
// the merchant names.
func TestCatalogueScheduleZones(t *testing.T) {
	m := newMenu(t)
	west := m.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status") VALUES ($1,$2,'ZZ West','1 Road',-1.5,10.5,'ACTIVE') RETURNING "id"`, m.owner.merchant, m.city)
	m.exec(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
		VALUES ($1,'ZZ West','ZZ West','zz-west','Africa/Lagos','{"type":"Polygon","coordinates":[[[10,-2],[11,-2],[11,-1],[10,-1],[10,-2]]]}',now())`, m.country)
	stew := m.item("ZZ Stew", 500)
	m.want(m.price(stew, with(at(west, nil), obj{"expected": obj{"offered": false}})), 200, "")
	soon := later(5 * time.Hour)
	c := change{kind: "ITEM_PRICE", item: id(stew), at: soon}
	m.want(m.schedule(c, 600), 400, "TIMEZONE_REQUIRED")
	c.zone = "Europe/Paris"
	m.want(m.schedule(c, 600), 400, "TIMEZONE_REQUIRED")
	c.zone = "Africa/Lagos"
	x := m.want(m.schedule(c, 600), 201, "").data
	// Two hours behind Nairobi: the same local time is two hours later.
	lagos, err := time.Parse(time.RFC3339, x["effectiveAt"].(string))
	if err != nil || nairobi(lagos.Add(-2*time.Hour)) != soon || x["localTime"] != soon {
		t.Fatalf("at %v (%v)", x, err)
	}
	// At one outlet, that outlet's, whatever is asked.
	y := m.want(m.schedule(change{kind: "OFFERING_PRICE", item: id(stew), outlet: west, at: soon, zone: "Africa/Nairobi"}, 600), 201, "").data
	if y["timezone"] != "Africa/Lagos" {
		t.Fatalf("on %v", y["timezone"])
	}
}

// Nothing of Part 2 exists for another merchant, nor is it for every role.
func TestCatalogueOutletAccess(t *testing.T) {
	m := newMenu(t)
	a := m.outlets[0]
	cheese := m.addOn("ZZ Cheese", 100)
	size := m.group("ZZ Size", "VARIANT", 1, 1, own("Small", 0), own("Large", 100))
	stew := m.item("ZZ Stew", 500, id(size))
	section := m.ok(m.owner, "POST", catM+"/sections", obj{"name": "ZZ Mains"})
	lunch := m.ok(m.owner, "POST", catM+"/menus", menuBody("ZZ Lunch", always(), []obj{stew}, serves(a, nil)))
	soon := later(time.Hour)
	x := m.want(m.schedule(change{kind: "ITEM_PRICE", item: id(stew), at: soon}, 600), 201, "").data
	offer, choice := id(m.offering(stew, a)), id(list(size, "choices")[0])
	other := m.merchant()
	theirs := m.outlet(other.merchant, "ACTIVE")
	off, none := obj{"isAvailable": false}, obj{"order": nil, "hidden": []string{}}
	version := obj{"expectedUpdatedAt": lunch["updatedAt"]}
	staff, manager := m.member("STAFF", a), m.member("OUTLET_MANAGER", a)
	for _, c := range []struct {
		method, path string
		body         any
		everyone     bool // of the merchant who covers the outlet
	}{
		{"GET", "/menus/" + id(lunch), nil, true},
		{"PUT", "/menus/" + id(lunch), with(menuBody("ZZ Theirs", always(), nil), version), false},
		{"POST", "/menus/" + id(lunch) + "/status", with(version, obj{"status": "RETIRED"}), false},
		{"DELETE", "/scheduled-changes/" + id(x), nil, false},
		{"POST", "/scheduled-changes", obj{"kind": "ITEM_PRICE", "itemId": id(stew), "price": priced(1), "at": soon}, false},
		{"POST", "/scheduled-changes", obj{"kind": "MENU_RETIRE", "menuId": id(lunch), "at": soon}, false},
		{"GET", "/outlets/" + a + "/menu", nil, true},
		{"PUT", "/outlets/" + a + "/sections", with(none, obj{"expected": none}), false},
		{"PUT", "/outlets/" + a + "/offerings/" + offer + "/section", obj{"sectionId": nil, "expected": nil}, false},
		{"PATCH", "/outlets/" + a + "/modifier-options/" + choice + "/availability", off, true},
		{"PATCH", "/outlets/" + a + "/add-ons/" + id(cheese) + "/availability", off, true},
	} {
		if r := m.call(other, c.method, catM+c.path, c.body); r.status != 404 {
			t.Errorf("another merchant: %s %s = %d %.200s", c.method, c.path, r.status, r.raw)
		}
		for _, w := range []who{staff, manager} {
			if r := m.call(w, c.method, catM+c.path, c.body); (r.status == 200) != c.everyone || (!c.everyone && r.status != 403) {
				t.Errorf("%s %s = %d %.200s", c.method, c.path, r.status, r.raw)
			}
		}
	}
	// Theirs, on something of mine: through their own outlet, menu or combo.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/menus", menuBody("ZZ Theirs", always(), []obj{stew})},
		{"POST", "/menus", menuBody("ZZ Theirs", always(), nil, serves(a, nil))},
		{"POST", "/items", with(m.comboBody("ZZ Theirs", 800, part("Main", true, pick(stew, 0))), obj{"typeId": nil})},
		{"PATCH", "/outlets/" + theirs + "/modifier-options/" + choice + "/availability", off},
		{"PATCH", "/outlets/" + theirs + "/add-ons/" + id(cheese) + "/availability", off},
		{"PUT", "/outlets/" + theirs + "/offerings/" + offer + "/section", obj{"sectionId": id(section), "expected": nil}},
		{"PUT", "/outlets/" + theirs + "/sections", obj{"order": nil, "hidden": []string{id(section)}, "expected": none}},
	} {
		if r := m.call(other, c.method, catM+c.path, c.body); r.status != 404 {
			t.Errorf("%s %s = %d %.200s", c.method, c.path, r.status, r.raw)
		}
	}
	if len(list(m.ok(other, "GET", catM+"/menus", nil), "menus"))+len(list(m.ok(other, "GET", catM+"/scheduled-changes", nil), "scheduledChanges")) != 0 {
		t.Error("they see mine")
	}
}

// A menu's picture, as an item's: published only for a menu that is saved. One
// that came from an old menu stays in storage while the old row names it.
func TestCatalogueMenuPictures(t *testing.T) {
	m := newMenu(t)
	file := photoFile()
	stage := func() string {
		p := m.ok(m.owner, "POST", catM+"/images/uploads", obj{"contentType": "image/png", "fileSize": len(file)})
		m.files.store(m.files.put, file)
		return p["uploadId"].(string)
	}
	up := stage()
	body := func(image any) obj { return with(menuBody("ZZ Lunch", always(), nil), obj{"image": image}) }
	save := func(x obj, image any) res {
		return m.call(m.owner, "PUT", catM+"/menus/"+id(x), with(body(image), obj{"expectedUpdatedAt": x["updatedAt"]}))
	}
	m.want(m.call(m.owner, "POST", catM+"/menus", with(body(obj{"uploadId": up}), obj{"itemIds": []string{"nope"}})), 404, "NOT_FOUND")
	if m.media.count() != 0 {
		t.Fatal("a refused save published a picture")
	}
	x := m.ok(m.owner, "POST", catM+"/menus", body(obj{"uploadId": up}))
	if i, _ := x["image"].(obj); i == nil || !strings.HasPrefix(i["url"].(string), "https://media.example/") || m.media.count() != 1 {
		t.Fatalf("picture: %v", x["image"])
	}
	x = m.want(save(x, obj{"keep": true}), 200, "").data
	x = m.want(save(x, obj{"uploadId": stage()}), 200, "").data
	if m.media.count() != 1 || m.files.keys("meal-images/") != 1 {
		t.Fatalf("replaced: %d public", m.media.count())
	}
	// As if converted: the old menu has the same picture.
	m.exec(`INSERT INTO "Menu" ("id","outletId","name","imageOriginalKey","imageKey","imageWidth","imageHeight","imageBlurDataUrl")
		SELECT "id",$2,"name","imageOriginalKey","imageKey","imageWidth","imageHeight","imageBlurDataUrl" FROM "CatalogueMenu" WHERE "id"=$1`, id(x), m.outlets[0])
	x = m.want(save(x, nil), 200, "").data
	if x["image"] != nil || m.media.count() != 1 {
		t.Fatalf("the old menu's picture went: %v, %d", x["image"], m.media.count())
	}
	m.want(save(x, obj{"keep": true}), 400, "INVALID_FIELD")
}
