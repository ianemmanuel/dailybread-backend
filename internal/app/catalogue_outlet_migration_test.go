package app

import (
	"fmt"
	"strings"
	"testing"
)

// The one thing the outlet_catalogue migration refuses to guess about.
const foreignSections = `SELECT count(*)::int FROM "MenuItem" i JOIN "MenuSection" s ON s."id" = i."sectionId" WHERE s."merchantId" <> i."merchantId"`

// The outlet_catalogue migration over a catalogue in use: the old menus become
// the merchant's own under their ids, with their items and pictures, and stay
// where they were; nothing already sold is priced or placed otherwise.
func TestOutletCatalogueMigration(t *testing.T) {
	const (
		rows = `SELECT coalesce(string_agg(x::text, '|' ORDER BY x::text), '') FROM (
			SELECT "id", "menuItemId", "outletId", "priceMinorOverride", "isAvailable", "deletedAt", "adminStatus", "adminHiddenAt", "updatedAt" FROM "Meal") x`
		items = `SELECT coalesce(string_agg(x::text, '|' ORDER BY x::text), '') FROM (SELECT "id", "name", "basePriceMinor", "sectionId", "position", "status", "isArchived", "updatedAt" FROM "MenuItem") x`
		old   = `SELECT coalesce(string_agg(x::text, '|' ORDER BY x::text), '') FROM (SELECT m::text AS x FROM "Menu" m UNION ALL SELECT m::text FROM "MenuMeal" m) x`
	)
	// fill is two merchants' catalogues with old menus on them.
	fill := func(f *cfx) (merchants, sections []string) {
		for i, tag := range []string{"A", "B"} {
			m, o := oldMerchant(f, tag)
			o2 := f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status") SELECT "merchantId","cityId",'Two '||$2,'Road',0,0,'ACTIVE' FROM "Outlet" WHERE "id"=$1 RETURNING "id"`, o, tag)
			s := f.one(`INSERT INTO "MenuSection" ("merchantId","name","position") VALUES ($1,'Mains',0) RETURNING "id"`, m)
			meals := []string{}
			for n := range 5 {
				item := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","sectionId","status") VALUES ($1,'I'||$2::text,$3,$4,'ACTIVE') RETURNING "id"`, m, fmt.Sprint(n), 500+n, s)
				meals = append(meals, f.one(`INSERT INTO "Meal" ("menuItemId","outletId","merchantId","isAvailable","priceMinorOverride") VALUES ($1,$2,$3,$4,$5) RETURNING "id"`, item, o, m, n != 2, map[bool]any{true: 450, false: nil}[n == 1]))
				f.exec(`INSERT INTO "Meal" ("menuItemId","outletId","merchantId") VALUES ($1,$2,$3)`, item, o2, m)
			}
			f.exec(`UPDATE "Meal" SET "deletedAt"=now() WHERE "id"=$1`, meals[4])
			for n := range 2 { // two of a name, at one outlet, as nothing stopped it
				id := f.one(`INSERT INTO "Menu" ("outletId","name","description","imageOriginalKey","imageKey","imageWidth","imageHeight","imageBlurDataUrl","createdAt")
					VALUES ($1,'Lunch',$2,$3,$3||'.webp',800,600,'data:,','2026-01-02') RETURNING "id"`, o, fmt.Sprint("Of ", tag), fmt.Sprintf("menus/%d-%d", i, n))
				for _, l := range meals[n:] {
					f.exec(`INSERT INTO "MenuMeal" ("menuId","mealId","outletId") VALUES ($1,$2,$3)`, id, l, o)
				}
			}
			merchants, sections = append(merchants, m), append(sections, s)
		}
		return merchants, sections
	}

	t.Run("a populated catalogue", func(t *testing.T) {
		f, apply := before(t, "outlet_catalogue")
		fill(f)
		was := []string{f.one(rows), f.one(items), f.one(old)}
		if f.count(foreignSections) != 0 {
			t.Fatal("preflight")
		}
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		for i, q := range []string{rows, items, old} {
			if f.one(q) != was[i] {
				t.Errorf("rows of kind %d changed", i)
			}
		}
		for name, q := range map[string]string{
			"menus not converted whole": `SELECT count(*)::int FROM "Menu" m LEFT JOIN "CatalogueMenu" c ON c."id"=m."id" LEFT JOIN "Outlet" o ON o."id"=m."outletId"
				WHERE c."id" IS NULL OR c."merchantId"<>o."merchantId" OR c."name"<>m."name" OR c."description" IS DISTINCT FROM m."description" OR c."status"<>'DRAFT' OR NOT c."alwaysOn"
				  OR (c."imageKey",c."imageOriginalKey",c."imageWidth",c."imageHeight",c."imageBlurDataUrl",c."createdAt",c."updatedAt") IS DISTINCT FROM (m."imageKey",m."imageOriginalKey",m."imageWidth",m."imageHeight",m."imageBlurDataUrl",m."createdAt",m."updatedAt")`,
			"menus nobody had":     `SELECT count(*)::int FROM "CatalogueMenu" WHERE "id" NOT IN (SELECT "id" FROM "Menu")`,
			"outlets not kept":     `SELECT count(*)::int FROM "Menu" m WHERE NOT EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" x WHERE x."menuId"=m."id" AND x."outletId"=m."outletId" AND x."alwaysOn" IS NULL)`,
			"items not kept":       `SELECT count(*)::int FROM "MenuMeal" x JOIN "Meal" l ON l."id"=x."mealId" WHERE NOT EXISTS (SELECT 1 FROM "CatalogueMenuItem" c WHERE c."menuId"=x."menuId" AND c."menuItemId"=l."menuItemId")`,
			"offerings adjusted":   `SELECT count(*)::int FROM "Meal" WHERE num_nonnulls("priceAdjustmentMinor","priceAdjustmentBps","soldOutUntil","sectionId")>0`,
			"items made combos":    `SELECT count(*)::int FROM "MenuItem" WHERE "isCombo"`,
			"items nobody put on":  `SELECT abs((SELECT count(*) FROM "CatalogueMenuItem") - (SELECT count(*) FROM "MenuMeal"))::int`,
			"not four menus of 18": `SELECT abs(4 - (SELECT count(*) FROM "CatalogueMenu"))::int + abs(18 - (SELECT count(*) FROM "CatalogueMenuItem"))::int`,
		} {
			if n := f.count(q); n != 0 {
				t.Errorf("%s: %d", name, n)
			}
		}
	})

	t.Run("a section of another merchant", func(t *testing.T) {
		f, apply := before(t, "outlet_catalogue")
		merchants, sections := fill(f)
		f.exec(`UPDATE "MenuItem" SET "sectionId"=$1 WHERE "merchantId"=$2 AND "name"='I0'`, sections[1], merchants[0])
		if f.count(foreignSections) != 1 {
			t.Fatal("the preflight does not find it")
		}
		was := f.one(rows) + f.one(items) + f.one(old)
		if err := apply(); err == nil || !strings.Contains(err.Error(), "MenuItem_sectionId_merchantId_fkey") {
			t.Fatalf("applied: %v", err)
		}
		if f.one(rows)+f.one(items)+f.one(old) != was || f.count(`SELECT count(*)::int FROM information_schema.tables WHERE table_name='CatalogueMenu'`) != 0 {
			t.Fatal("it left something behind")
		}
	})
}

// What the database itself refuses.
func TestCatalogueOutletConstraints(t *testing.T) {
	f := newCfx(t)
	a, b := f.merchant().merchant, f.merchant().merchant
	oa, ob := f.outlet(a, "ACTIVE"), f.outlet(b, "ACTIVE")
	item := func(m string) string {
		return f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor") VALUES ($1,'I'||gen_random_uuid()::text,100) RETURNING "id"`, m)
	}
	section := func(m string) string {
		return f.one(`INSERT INTO "MenuSection" ("merchantId","name","position") VALUES ($1,'S',0) RETURNING "id"`, m)
	}
	menu := func(m string) string {
		return f.one(`INSERT INTO "CatalogueMenu" ("merchantId","name") VALUES ($1,'M') RETURNING "id"`, m)
	}
	ia, ib, sb, ma := item(a), item(b), section(b), menu(a)
	f.exec(`INSERT INTO "Meal" ("menuItemId","outletId","merchantId") VALUES ($1,$2,$3)`, ia, oa, a)
	f.exec(`INSERT INTO "CatalogueMenuOutlet" ("menuId","outletId","merchantId") VALUES ($1,$2,$3)`, ma, oa, a)
	combo := f.one(`INSERT INTO "ComboSlot" ("comboId","merchantId","name","isRequired","position") VALUES ($1,$2,'P',true,0) RETURNING "id"`, item(a), a)
	const scheduled = `INSERT INTO "CatalogueScheduledChange" ("merchantId","kind","menuId","menuItemId","outletId","price","effectiveAt","timezone") VALUES ($1,$2::text::"CatalogueChangeKind",$3,$4,$5,$6,now(),'UTC')`
	price := `{"mode":"EXACT","amountMinor":1}`
	f.exec(scheduled, a, "ITEM_PRICE", nil, ia, nil, price)
	f.exec(scheduled, a, "OFFERING_PRICE", nil, ia, oa, price)
	f.exec(scheduled, a, "MENU_PUBLISH", ma, nil, nil, nil)
	for _, c := range []struct {
		name, constraint, sql string
		args                  []any
	}{
		{"two prices", "Meal_price_rule_check", `UPDATE "Meal" SET "priceMinorOverride"=1,"priceAdjustmentMinor"=1`, nil},
		{"an adjustment of nothing", "Meal_price_rule_check", `UPDATE "Meal" SET "priceAdjustmentMinor"=0`, nil},
		{"everything off", "Meal_price_rule_check", `UPDATE "Meal" SET "priceAdjustmentBps"=-10000`, nil},
		{"on sale, sold out until", "Meal_soldOutUntil_check", `UPDATE "Meal" SET "soldOutUntil"=now()`, nil},
		{"another merchant's section", "Meal_sectionId_merchantId_fkey", `UPDATE "Meal" SET "sectionId"=$1`, []any{sb}},
		{"an item in another merchant's section", "MenuItem_sectionId_merchantId_fkey", `UPDATE "MenuItem" SET "sectionId"=$1 WHERE "id"=$2`, []any{sb, ia}},
		{"another merchant's item on a menu", "CatalogueMenuItem_menuItemId_merchantId_fkey", `INSERT INTO "CatalogueMenuItem" ("menuId","menuItemId","merchantId") VALUES ($1,$2,$3)`, []any{ma, ib, a}},
		{"a menu at another merchant's outlet", "CatalogueMenuOutlet_outletId_merchantId_fkey", `INSERT INTO "CatalogueMenuOutlet" ("menuId","outletId","merchantId") VALUES ($1,$2,$3)`, []any{ma, ob, a}},
		{"hours at an outlet it is not at", "CatalogueMenuWindow_menuId_outletId_fkey", `INSERT INTO "CatalogueMenuWindow" ("menuId","outletId","dayOfWeek","openTime","closeTime") VALUES ($1,$2,'MONDAY','10:00','11:00')`, []any{ma, ob}},
		{"a time that is none", "CatalogueMenuWindow_time_check", `INSERT INTO "CatalogueMenuWindow" ("menuId","dayOfWeek","openTime","closeTime") VALUES ($1,'MONDAY','24:00','11:00')`, []any{ma}},
		{"half a time", "CatalogueMenuDate_time_check", `INSERT INTO "CatalogueMenuDate" ("menuId","date","openTime") VALUES ($1,'2027-01-01','10:00')`, []any{ma}},
		{"part of a picture", "CatalogueMenu_image_check", `UPDATE "CatalogueMenu" SET "imageKey"='k'`, nil},
		{"another merchant's item in a combo", "ComboSlotItem_menuItemId_merchantId_fkey", `INSERT INTO "ComboSlotItem" ("slotId","menuItemId","merchantId","upchargeMinor","position") VALUES ($1,$2,$3,0,0)`, []any{combo, ib, a}},
		{"an upcharge below zero", "ComboSlotItem_upchargeMinor_check", `INSERT INTO "ComboSlotItem" ("slotId","menuItemId","merchantId","upchargeMinor","position") VALUES ($1,$2,$3,-1,0)`, []any{combo, ia, a}},
		{"a menu's price", "CatalogueScheduledChange_target_check", scheduled, []any{a, "MENU_RETIRE", ma, nil, nil, price}},
		{"a price twice", "CatalogueScheduledChange_item_pending_key", scheduled, []any{a, "ITEM_PRICE", nil, ia, nil, price}},
		{"an outlet's price twice", "CatalogueScheduledChange_offering_pending_key", scheduled, []any{a, "OFFERING_PRICE", nil, ia, oa, price}},
		{"a menu twice", "CatalogueScheduledChange_menu_pending_key", scheduled, []any{a, "MENU_RETIRE", ma, nil, nil, nil}},
		{"failed without a reason", "CatalogueScheduledChange_end_check", `UPDATE "CatalogueScheduledChange" SET "status"='FAILED',"endedAt"=now()`, nil},
		{"another merchant's menu, later", "CatalogueScheduledChange_menuId_merchantId_fkey", scheduled, []any{b, "MENU_RETIRE", menu(a), nil, nil, nil}},
	} {
		if _, got := f.refusedBy(c.sql, c.args...); got != c.constraint {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.constraint)
		}
	}
}

// The customer_menus migration over menus in use: an outlet with a published menu
// is governed from now on, and nobody else is; every name stands as cleared until
// it is screened; no row that was there changes.
func TestCustomerMenusMigration(t *testing.T) {
	f, apply := before(t, "customer_menus")
	const rows = `SELECT coalesce(string_agg(x::text, '|' ORDER BY x::text), '') FROM (
		SELECT "id", "name", "status"::text, "updatedAt" FROM "CatalogueMenu" UNION ALL SELECT "id", "name", '', "updatedAt" FROM "MenuSection"
		UNION ALL SELECT "id", "outletId", "adminStatus"::text, "updatedAt" FROM "Meal") x`
	want := []string{}
	for _, tag := range []string{"A", "B"} {
		m, first := oldMerchant(f, tag)
		outlets := []string{first}
		for i := range 3 {
			outlets = append(outlets, f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status") SELECT "merchantId","cityId",$2,'Road',0,0,'ACTIVE' FROM "Outlet" WHERE "id"=$1 RETURNING "id"`, first, fmt.Sprint(tag, i)))
		}
		s := f.one(`INSERT INTO "MenuSection" ("merchantId","name","position") VALUES ($1,'Mains',0) RETURNING "id"`, m)
		item := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","sectionId","status") VALUES ($1,'Stew',500,$2,'ACTIVE') RETURNING "id"`, m, s)
		f.exec(`INSERT INTO "Meal" ("menuItemId","outletId","merchantId") VALUES ($1,$2,$3)`, item, first, m)
		// Two published at the first outlet, a draft at the second, a retired one at the third, none at the fourth.
		for i, status := range []string{"PUBLISHED", "PUBLISHED", "DRAFT", "RETIRED"} {
			menu := f.one(`INSERT INTO "CatalogueMenu" ("merchantId","name","status") VALUES ($1,$2,$3) RETURNING "id"`, m, fmt.Sprint("Menu ", i), status)
			f.exec(`INSERT INTO "CatalogueMenuOutlet" ("menuId","outletId","merchantId") VALUES ($1,$2,$3)`, menu, outlets[max(0, i-1)], m)
		}
		want = append(want, first)
	}
	was := f.one(rows)
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	if f.one(rows) != was {
		t.Error("a row changed")
	}
	if f.count(`SELECT count(*)::int FROM "OutletCatalogue"`) != 2 || f.count(`SELECT count(*)::int FROM "OutletCatalogue" c JOIN "Outlet" o ON o."id"=c."outletId" AND o."merchantId"=c."merchantId" WHERE o."id" = ANY($1)`, want) != 2 {
		t.Error("not exactly the outlets with a published menu")
	}
	for _, table := range []string{"CatalogueMenu", "MenuSection"} {
		if n := f.count(`SELECT count(*)::int FROM "` + table + `" WHERE "reviewStatus"<>'AUTO_APPROVED' OR num_nonnulls("flagReasons","flaggedAt","reviewedAt","rejectionReason")>0`); n != 0 {
			t.Errorf("%s: %d names judged", table, n)
		}
	}
}
