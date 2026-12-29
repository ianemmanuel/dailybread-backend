package app

import (
	"strings"
	"testing"
)

// The catalogue_governance migration over a database admins and merchants have
// been using: it adds what is missing and touches nothing that is there.
func TestCatalogueGovernanceMigration(t *testing.T) {
	// What the platform's lists and the merchants' rows say, without the columns it adds.
	rows := map[string]string{
		"cuisines":       `SELECT coalesce(string_agg(c::text, '|' ORDER BY c."id"), '') FROM "Cuisine" c WHERE c."id" LIKE 'mine-%'`,
		"dietary tags":   `SELECT coalesce(string_agg(c::text, '|' ORDER BY c."id"), '') FROM "DietaryTag" c WHERE c."id" LIKE 'mine-%'`,
		"reasons":        `SELECT coalesce(string_agg(concat_ws('~',"id","code","label","description","appliesTo"::text,"isActive","countryId","createdAt"), '|' ORDER BY "id"), '') FROM "AdminActionReason" WHERE "id" LIKE 'mine-%'`,
		"availability":   `SELECT coalesce(string_agg(concat_ws('~',"id","countryId","cuisineId","status","createdAt"), '|' ORDER BY "id"), '') FROM "CuisineCountry"`,
		"items":          `SELECT coalesce(string_agg(i::text, '|' ORDER BY i."id"), '') FROM "MenuItem" i`,
		"offerings":      `SELECT coalesce(string_agg(l::text, '|' ORDER BY l."id"), '') FROM "Meal" l`,
		"tags of items":  `SELECT coalesce(string_agg(x::text, '|' ORDER BY x::text), '') FROM "MenuItemCuisine" x`,
		"old menus":      `SELECT coalesce(string_agg(x, '|' ORDER BY x), '') FROM (SELECT m::text AS x FROM "Menu" m UNION ALL SELECT m::text FROM "MenuMeal" m) y`,
		"past decisions": `SELECT coalesce(string_agg(a::text, '|' ORDER BY a."id"), '') FROM "AuditLog" a`,
		"commission":     `SELECT coalesce(string_agg(h::text, '|' ORDER BY h."id"), '') FROM "MerchantCommissionRateHistory" h`,
	}
	t.Run("a populated database", func(t *testing.T) {
		f, apply := before(t, "catalogue_governance")
		m, o := oldMerchant(f, "A")
		country := f.one(`SELECT "countryId" FROM "MerchantAccount" WHERE "id"=$1`, m)
		// An admin renamed one, withdrew one, wrote a description, chose a picture; and one is the platform's own no more.
		f.exec(`INSERT INTO "Cuisine" ("id","code","slug","name","description","status","imageKey","originalImageKey","imageWidth","imageHeight","imageBlurDataUrl") VALUES
			('mine-1','KENYAN','kenyan','Kenyan home cooking','Ours','ACTIVE','k.webp','k.png',512,512,'data:,'), ('mine-2','PIZZA','pizza','Pizza','','SUSPENDED',NULL,NULL,NULL,NULL,NULL),
			('mine-3','ZZ_OWN','zz-own','ZZ Own',NULL,'ACTIVE',NULL,NULL,NULL,NULL,NULL)`)
		f.exec(`INSERT INTO "DietaryTag" ("id","code","slug","name","status") VALUES ('mine-1','HALAL','halal','Halal certified','ACTIVE')`)
		f.exec(`INSERT INTO "CuisineCountry" ("countryId","cuisineId","status") VALUES ($1,'mine-1','INACTIVE'), ($1,'mine-3','ACTIVE')`, country)
		// A platform reason somebody reworded and switched off, and a country's version of it.
		f.exec(`INSERT INTO "AdminActionReason" ("id","code","label","description","appliesTo","isActive","countryId") VALUES
			('mine-1','OTHER_POLICY','Reworded','Ours','{menu_item.banned}',false,NULL), ('mine-2','OTHER_POLICY','Here','Ours here','{menu_item.banned}',true,$1),
			('mine-3','ZZ_LOCAL','Only here','Local','{menu_item.banned}',true,$1)`, country)
		item := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","status") VALUES ($1,'Stew',500,'ACTIVE') RETURNING "id"`, m)
		meal := f.one(`INSERT INTO "Meal" ("menuItemId","outletId","merchantId") VALUES ($1,$2,$3) RETURNING "id"`, item, o, m)
		f.exec(`INSERT INTO "MenuItemCuisine" ("menuItemId","cuisineId") VALUES ($1,'mine-1'), ($1,'mine-2')`, item)
		menu := f.one(`INSERT INTO "Menu" ("outletId","name","imageOriginalKey","imageKey","imageWidth","imageHeight","imageBlurDataUrl") VALUES ($1,'Lunch','menus/1','menus/1.webp',800,600,'data:,') RETURNING "id"`, o)
		f.exec(`INSERT INTO "MenuMeal" ("menuId","mealId","outletId") VALUES ($1,$2,$3)`, menu, meal, o)
		f.exec(`INSERT INTO "AuditLog" ("action","entityType","entityId","metadata") VALUES ('menu_item.banned','MenuItem',$1,'{"reason":{"code":"OTHER_POLICY","label":"As it was worded then"}}')`, item)
		f.exec(`INSERT INTO "MerchantCommissionRateHistory" ("merchantId","changedByAdminId","newRateBps") VALUES ($1,'zz',1500)`, m)

		was := map[string]string{}
		for what, q := range rows {
			if was[what] = f.one(q); was[what] == "" {
				t.Fatalf("nothing of %s to keep", what)
			}
		}
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		for what, q := range rows {
			if f.one(q) != was[what] {
				t.Errorf("%s changed:\n%s\n%s", what, was[what], f.one(q))
			}
		}
		for what, c := range map[string]struct {
			q    string
			want int
		}{
			"one cuisine of each code":  {`SELECT count(*)::int FROM "Cuisine" WHERE "code" IN ('KENYAN','PIZZA')`, 2},
			"the missing cuisines came": {`SELECT count(*)::int FROM "Cuisine"`, 24},
			"and the dietary tags":      {`SELECT count(*)::int FROM "DietaryTag"`, 8},
			"no country offers more":    {`SELECT count(*)::int FROM "CuisineCountry"`, 2},
			"no dish type was guessed":  {`SELECT count(*)::int FROM "DishType"`, 0},
			"nor given to an item":      {`SELECT count(*)::int FROM "MenuItemDishType"`, 0},
			"a platform reason is one":  {`SELECT count(*)::int - count(DISTINCT "code")::int FROM "AdminActionReason" WHERE "countryId" IS NULL`, 0},
		} {
			if got := f.count(c.q); got != c.want {
				t.Errorf("%s: %d, want %d", what, got, c.want)
			}
		}
	})
	// What it cannot decide stops it, whole: the database is as it was.
	for what, sql := range map[string]string{
		"names a country that does not exist": `INSERT INTO "AdminActionReason" ("code","label","countryId") VALUES ('ZZ','ZZ','nowhere')`,
		"share a code":                        `INSERT INTO "AdminActionReason" ("code","label") VALUES ('ZZ','One'), ('ZZ','Two')`,
	} {
		t.Run(what, func(t *testing.T) {
			f, apply := before(t, "catalogue_governance")
			f.exec(sql)
			if err := apply(); err == nil || !strings.Contains(err.Error(), what) {
				t.Fatalf("%v", err)
			}
			if n := f.count(`SELECT count(*)::int FROM pg_class WHERE relname='DishType'`); n != 0 {
				t.Fatal("half applied")
			}
		})
	}
}
