package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// The preflight of docs/menu/PLAN.md §4.2: each must find nothing.
var cataloguePreflight = map[string]string{
	"links across merchants": `SELECT count(*)::int FROM "MenuItemModifierGroup" x JOIN "MenuItem" i ON i."id" = x."menuItemId"
		JOIN "ModifierGroup" g ON g."id" = x."groupId" WHERE i."merchantId" <> g."merchantId"`,
	"impossible selection rules": `SELECT count(*)::int FROM "ModifierGroup" WHERE "minSelect" < 0 OR "maxSelect" < 1 OR "minSelect" > "maxSelect"`,
	"offerings at another merchant's outlet": `SELECT count(*)::int FROM "Meal" m JOIN "MenuItem" i ON i."id" = m."menuItemId"
		JOIN "Outlet" o ON o."id" = m."outletId" WHERE o."merchantId" <> i."merchantId"`,
}

// before is a database one migration short of the named one, and what applies it.
func before(t *testing.T, migration string) (f *cfx, apply func() error) {
	t.Helper()
	u, files := emptyDB(t)
	at := -1
	for i, n := range files {
		if strings.HasSuffix(n, "_"+migration+".sql") {
			at = i
		}
	}
	if at < 0 {
		t.Fatal("migration not found")
	}
	migrate(t, u, files[:at])
	f = &cfx{t: t, db: openDB(t, u)}
	sql, err := os.ReadFile(files[at])
	if err != nil {
		t.Fatal(err)
	}
	return f, func() error {
		_, err := f.db.Exec(context.Background(), string(sql)) // one implicit transaction, as Atlas runs it
		return err
	}
}

// oldMerchant is a merchant with one outlet, in tables both migrations start from.
func oldMerchant(f *cfx, tag string) (merchant, outlet string) {
	country := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('Mig '||$1,'Q'||$1,'KES','+99'||$1,'mig-'||$1,'ACTIVE') RETURNING "id"`, tag)
	city := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('City '||$1,$2,'ACTIVE') RETURNING "id"`, tag, country)
	kind := f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('T '||$1,'t-'||$1) RETURNING "id"`, tag)
	user := f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_mig_'||$1,'mig-'||$1||'@example.test') RETURNING "id"`, tag)
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, kind, user)
	merchant = f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
			"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
			VALUES ($1,$2,$3,'Mig '||$4,'mig-'||$4||'@example.test','+99970','Z','Z','Somewhere',$5) RETURNING "id"`, kind, app, country, tag, user)
	outlet = f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status")
			VALUES ($1,$2,'Out '||$3,'Somewhere',0,0,'ACTIVE') RETURNING "id"`, merchant, city, tag)
	return merchant, outlet
}

// The catalogue_foundation migration over a database Express has been writing:
// every id is kept, nothing that was on sale stops being, and data it would
// have to guess about stops it with nothing changed.
func TestCatalogueFoundationMigration(t *testing.T) {
	setup := func(t *testing.T) (*cfx, func() error) { return before(t, "catalogue_foundation") }
	merchant := oldMerchant
	const (
		listable = `SELECT coalesce(string_agg(m."id", ',' ORDER BY m."id"), '') FROM "Meal" m JOIN "MenuItem" i ON i."id" = m."menuItemId"
			WHERE m."deletedAt" IS NULL AND m."adminStatus" = 'ACTIVE' AND m."adminHiddenAt" IS NULL AND i."deletedAt" IS NULL AND i."adminStatus" = 'ACTIVE'
			  AND i."reviewStatus" IN ('AUTO_APPROVED','MANUALLY_APPROVED') AND `
		ids    = `SELECT string_agg("id", ',' ORDER BY "id") FROM (SELECT "id" FROM "MenuItem" UNION ALL SELECT "id" FROM "Meal" UNION ALL SELECT "id" FROM "ModifierGroup" UNION ALL SELECT "id" FROM "ModifierOption" UNION ALL SELECT "id" FROM "MealEscalation") x`
		column = `SELECT count(*)::int FROM information_schema.columns WHERE table_name = 'MenuItem' AND column_name = 'status'`
	)
	clean := func(f *cfx, want string) {
		f.t.Helper()
		for name, q := range cataloguePreflight {
			if n := f.count(q); (n != 0) != (name == want) {
				f.t.Errorf("preflight %q finds %d", name, n)
			}
		}
	}

	t.Run("empty", func(t *testing.T) {
		f, apply := setup(t)
		clean(f, "")
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if f.count(`SELECT count(*)::int FROM "MenuItemType"`) != 6 || f.count(`SELECT count(*)::int FROM "Allergen"`) != 14 {
			t.Fatal("starting rows")
		}
		// The starting list is approved for nobody.
		if f.count(`SELECT (SELECT count(*) FROM "AllergenCountry")::int + (SELECT count(*) FROM "CountryAllergenReview")::int`) != 0 {
			t.Fatal("a country was given a list")
		}
	})

	t.Run("a merchant's catalogue", func(t *testing.T) {
		f, apply := setup(t)
		m, o := merchant(f, "A")
		item := func(name, more string) string {
			id := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor") VALUES ($1,$2,50000) RETURNING "id"`, m, name)
			if more != "" {
				f.exec(`UPDATE "MenuItem" SET `+more+` WHERE "id" = $1`, id)
			}
			f.exec(`INSERT INTO "Meal" ("menuItemId","outletId") VALUES ($1,$2)`, id, o)
			return id
		}
		sold := item("Sold", "")
		archived := item("Archived", `"isArchived" = true`)
		item("Suspended", `"adminStatus" = 'SUSPENDED'`)
		item("Banned", `"adminStatus" = 'BANNED'`)
		item("Deleted", `"deletedAt" = now()`)
		group := func(item, name string) string {
			id := f.one(`INSERT INTO "ModifierGroup" ("merchantId","name","minSelect","maxSelect") VALUES ($1,$2,1,2) RETURNING "id"`, m, name)
			if item != "" {
				f.exec(`INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId") VALUES ($1,$2)`, item, id)
			}
			return id
		}
		for i := 0; i < 10; i++ {
			group(sold, "Group "+string(rune('A'+i)))
		}
		orphan := group("", "On nothing")
		f.exec(`INSERT INTO "ModifierOption" ("groupId","name","priceDeltaMinor") VALUES ($1,'Small',-100), ($1,'Large',200)`, orphan)
		// Express frees a deleted choice's name with a placeholder; an older row may still hold it.
		f.exec(`INSERT INTO "ModifierOption" ("groupId","name","deletedAt") VALUES ($1,'Medium',now())`, orphan)
		meal := f.one(`SELECT "id" FROM "Meal" WHERE "menuItemId" = $1`, sold)
		adm := f.one(`INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ('zz-mig@example.test','Z','Z') RETURNING "id"`)
		f.exec(`INSERT INTO "MealEscalation" ("mealId","menuItemId","outletId","cityId","countryId","note","createdById","assignedToId")
			SELECT $1, (SELECT "menuItemId" FROM "Meal" WHERE "id" = $1), o."id", o."cityId", c."countryId", 'please look at this', $3, $3 FROM "Outlet" o JOIN "City" c ON c."id" = o."cityId" WHERE o."id" = $2`, meal, o, adm)

		clean(f, "")
		before, on := f.one(ids), f.one(listable+`NOT i."isArchived"`)
		if on != meal {
			t.Fatalf("listable before: %q", on)
		}
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if got := f.one(ids); got != before {
			t.Fatal("ids changed")
		}
		if got := f.one(listable + `i."status" = 'ACTIVE'`); got != on {
			t.Fatalf("listable was %q, is %q", on, got)
		}
		if f.one(`SELECT "status"::text FROM "MenuItem" WHERE "id" = $1`, archived) != "ARCHIVED" ||
			f.count(`SELECT count(*)::int FROM "MenuItem" WHERE "status" = 'ACTIVE'`) != 4 || f.count(`SELECT count(*)::int FROM "MenuItem" WHERE "typeId" IS NOT NULL OR "allergensDeclaredAt" IS NOT NULL`) != 0 {
			t.Fatal("status, or an answer nobody gave")
		}
		if f.count(`SELECT count(*)::int FROM "ModifierGroup" WHERE "kind" = 'MODIFIER' AND "minSelect" = 1 AND "maxSelect" = 2`) != 11 {
			t.Fatal("group rules")
		}
		if f.count(`SELECT count(*)::int FROM "ModifierOption" WHERE "merchantId" = $1 AND "addOnId" IS NULL`, m) != 3 ||
			f.count(`SELECT count(*)::int FROM "MenuItemModifierGroup" WHERE "merchantId" = $1`, m) != 10 {
			t.Fatal("merchants not filled in")
		}
		// What Express could not do: one group on two items, and a deleted choice's name again.
		f.exec(`INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId","merchantId") VALUES ($1,$3,$4),($2,$3,$4)`, sold, archived, orphan, m)
		f.exec(`INSERT INTO "ModifierOption" ("groupId","merchantId","name","priceDeltaMinor") VALUES ($1,$2,'Medium',0)`, orphan, m)
	})

	t.Run("data it would have to guess about", func(t *testing.T) {
		for name, spoil := range map[string]func(f *cfx, a, b string){
			"links across merchants": func(f *cfx, a, b string) {
				f.exec(`WITH i AS (INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor") VALUES ($1,'I',1) RETURNING "id"),
					g AS (INSERT INTO "ModifierGroup" ("merchantId","name") VALUES ($2,'G') RETURNING "id")
					INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId") SELECT i."id", g."id" FROM i, g`, a, b)
			},
			"impossible selection rules": func(f *cfx, a, _ string) {
				f.exec(`INSERT INTO "ModifierGroup" ("merchantId","name","minSelect","maxSelect") VALUES ($1,'G',3,1)`, a)
			},
		} {
			t.Run(name, func(t *testing.T) {
				f, apply := setup(t)
				a, _ := merchant(f, "A")
				b, _ := merchant(f, "B")
				spoil(f, a, b)
				clean(f, name)
				if err := apply(); err == nil {
					t.Fatal("applied over it")
				}
				if f.count(column) != 0 {
					t.Fatal("half applied")
				}
			})
		}
	})
}

// The offering_merchant migration: every offering keeps its id and gets its
// item's merchant, and one at another merchant's outlet stops it, changing nothing.
func TestOfferingMerchantMigration(t *testing.T) {
	const rows = `SELECT string_agg((to_jsonb(m) - 'merchantId' - 'updatedAt')::text, ',' ORDER BY m."id") FROM "Meal" m`
	const offer = `INSERT INTO "Meal" ("menuItemId","outletId","deletedAt") VALUES ($1,$2,CASE WHEN $3::bool THEN now() END)`
	item := func(f *cfx, merchant string) string {
		return f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor") VALUES ($1,'I'||($2::int)::text,1) RETURNING "id"`, merchant, f.seq())
	}

	t.Run("valid", func(t *testing.T) {
		f, apply := before(t, "offering_merchant")
		a, oa := oldMerchant(f, "A")
		b, ob := oldMerchant(f, "B")
		f.exec(offer, item(f, a), oa, false)
		f.exec(offer, item(f, a), oa, true) // withdrawn: history still refers to it
		f.exec(offer, item(f, b), ob, false)
		was := f.one(rows)
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if f.one(rows) != was {
			t.Fatal("offerings changed")
		}
		if n := f.count(`SELECT count(*)::int FROM "Meal" m JOIN "MenuItem" i ON i."id" = m."menuItemId" JOIN "Outlet" o ON o."id" = m."outletId"
			WHERE m."merchantId" = i."merchantId" AND m."merchantId" = o."merchantId"`); n != 3 {
			t.Fatalf("%d of 3 have their merchant", n)
		}
	})

	for name, withdrawn := range map[string]bool{"offered": false, "withdrawn": true} {
		t.Run("at another merchant's outlet, "+name, func(t *testing.T) {
			f, apply := before(t, "offering_merchant")
			a, oa := oldMerchant(f, "A")
			_, ob := oldMerchant(f, "B")
			f.exec(offer, item(f, a), oa, false)
			f.exec(offer, item(f, a), ob, withdrawn)
			if f.count(cataloguePreflight["offerings at another merchant's outlet"]) != 1 {
				t.Fatal("the preflight does not find it")
			}
			was := f.one(rows)
			var refused *pgconn.PgError
			if err := apply(); !errors.As(err, &refused) || refused.ConstraintName != "Meal_outletId_merchantId_fkey" {
				t.Fatalf("applied, or refused for another reason: %v", err)
			}
			if f.one(rows) != was || f.count(`SELECT count(*)::int FROM information_schema.columns WHERE table_name = 'Meal' AND column_name = 'merchantId'`) != 0 {
				t.Fatal("half applied")
			}
		})
	}
}

// What the catalogue's constraints refuse, one row for each.
func TestCatalogueConstraints(t *testing.T) {
	f := newCfx(t)
	a, b := f.merchant().merchant, f.merchant().merchant
	item := func(m string) string {
		return f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor") VALUES ($1,'I',100) RETURNING "id"`, m)
	}
	group := func(m, kind string, min, max int) string {
		return f.one(`INSERT INTO "ModifierGroup" ("merchantId","name","kind","minSelect","maxSelect") VALUES ($1,'G',$2::"ModifierGroupKind",$3,$4) RETURNING "id"`, m, kind, min, max)
	}
	addOn := func(m, name string) string {
		return f.one(`INSERT INTO "AddOn" ("merchantId","name","priceMinor") VALUES ($1,$2,100) RETURNING "id"`, m, name)
	}
	ia, ga, extras, cheese, foreign := item(a), group(a, "MODIFIER", 0, 3), group(a, "ADD_ON", 0, 3), addOn(a, "Cheese"), addOn(b, "Cheese")
	if f.one(`SELECT "status"::text FROM "MenuItem" WHERE "id" = $1`, ia) != "DRAFT" {
		t.Fatal("a new item is not a draft")
	}
	const option = `INSERT INTO "ModifierOption" ("groupId","merchantId","name","priceDeltaMinor","addOnId","isAvailable") VALUES ($1,$2,$3,$4,$5,$6)`
	const newGroup = `INSERT INTO "ModifierGroup" ("merchantId","name","kind","minSelect","maxSelect") VALUES ($1,'G',$2::text::"ModifierGroupKind",$3,$4)`
	f.exec(option, extras, a, nil, nil, cheese, true)
	f.exec(option, ga, a, "Own", 0, nil, true)
	admin := f.admin("")
	f.exec(`INSERT INTO "CountryAllergenReview" ("countryId","source","approvedByAdminId") VALUES ($1,'The law',$2)`, f.country, admin.id)
	oa, ob, ib := f.outlet(a, "ACTIVE"), f.outlet(b, "ACTIVE"), item(b)
	const offering = `INSERT INTO "Meal" ("menuItemId","outletId","merchantId") VALUES ($1,$2,$3)`
	f.exec(offering, ia, oa, a)
	for _, c := range []struct {
		name, constraint, sql string
		args                  []any
	}{
		{"another merchant's group on an item", "MenuItemModifierGroup_groupId_merchantId_fkey", `INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId","merchantId") VALUES ($1,$2,$3)`, []any{ia, group(b, "MODIFIER", 0, 1), a}},
		{"an item under another merchant", "MenuItemModifierGroup_menuItemId_merchantId_fkey", `INSERT INTO "MenuItemModifierGroup" ("menuItemId","groupId","merchantId") VALUES ($1,$2,$3)`, []any{ia, group(b, "MODIFIER", 0, 1), b}},
		{"an item at another merchant's outlet", "Meal_outletId_merchantId_fkey", offering, []any{ia, ob, a}},
		{"another merchant's item at an outlet", "Meal_menuItemId_merchantId_fkey", offering, []any{ib, oa, a}},
		{"an offering moved to another merchant's outlet", "Meal_outletId_merchantId_fkey", `UPDATE "Meal" SET "outletId"=$2 WHERE "menuItemId"=$1`, []any{ia, ob}},
		{"an offering given another merchant's item", "Meal_menuItemId_merchantId_fkey", `UPDATE "Meal" SET "menuItemId"=$2 WHERE "menuItemId"=$1`, []any{ia, ib}},
		{"an item moved to another merchant while offered", "Meal_outletId_merchantId_fkey", `UPDATE "MenuItem" SET "merchantId"=$2,"name"='Elsewhere' WHERE "id"=$1`, []any{ia, b}},
		{"an outlet moved to another merchant while it offers", "Meal_menuItemId_merchantId_fkey", `UPDATE "Outlet" SET "merchantId"=$2 WHERE "id"=$1`, []any{oa, b}},
		{"another merchant's add-on", "ModifierOption_addOnId_merchantId_fkey", option, []any{extras, a, nil, nil, foreign, true}},
		{"a choice under another merchant", "ModifierOption_groupId_merchantId_fkey", option, []any{ga, b, "X", 0, nil, true}},
		{"an add-on choice with a name", "ModifierOption_choice_check", option, []any{extras, a, "Cheese", nil, addOn(a, "One"), true}},
		{"an add-on choice below zero", "ModifierOption_choice_check", option, []any{extras, a, nil, -1, addOn(a, "Two"), true}},
		{"an add-on choice sold out by itself", "ModifierOption_choice_check", option, []any{extras, a, nil, nil, addOn(a, "Three"), false}},
		{"a choice with no name", "ModifierOption_choice_check", option, []any{ga, a, nil, 0, nil, true}},
		{"a choice with no price", "ModifierOption_choice_check", option, []any{ga, a, "Free", nil, nil, true}},
		{"a name twice in a group", "ModifierOption_groupId_name_live_key", option, []any{ga, a, "Own", 5, nil, true}},
		{"an add-on twice in a group", "ModifierOption_groupId_addOnId_live_key", option, []any{extras, a, nil, 5, cheese, true}},
		{"a variant that is optional", "ModifierGroup_selection_check", newGroup, []any{a, "VARIANT", 0, 1}},
		{"a variant that picks two", "ModifierGroup_selection_check", newGroup, []any{a, "VARIANT", 1, 2}},
		{"a compulsory add-on", "ModifierGroup_selection_check", newGroup, []any{a, "ADD_ON", 1, 1}},
		{"a minimum over the maximum", "ModifierGroup_selection_check", newGroup, []any{a, "MODIFIER", 2, 1}},
		{"an add-on below zero", "AddOn_priceMinor_check", `INSERT INTO "AddOn" ("merchantId","name","priceMinor") VALUES ($1,'Neg',-1)`, []any{a}},
		{"an add-on name twice", "AddOn_merchantId_name_active_key", `INSERT INTO "AddOn" ("merchantId","name","priceMinor") VALUES ($1,'Cheese',1)`, []any{a}},
		{"two approvals in force", "CountryAllergenReview_countryId_open_key", `INSERT INTO "CountryAllergenReview" ("countryId","source","approvedByAdminId") VALUES ($1,'Another',$2)`, []any{f.country, admin.id}},
		{"an approval with no source", "CountryAllergenReview_source_check", `INSERT INTO "CountryAllergenReview" ("countryId","source","approvedByAdminId","endedAt") VALUES ($1,' ',$2,now())`, []any{f.country, admin.id}},
	} {
		if _, got := f.refusedBy(c.sql, c.args...); got != c.constraint {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.constraint)
		}
	}
	f.exec(`UPDATE "AddOn" SET "archivedAt" = now() WHERE "id" = $1`, cheese)
	f.exec(`INSERT INTO "AddOn" ("merchantId","name","priceMinor") VALUES ($1,'Cheese',1)`, a)
}
