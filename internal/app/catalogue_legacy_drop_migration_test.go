package app

import (
	"strings"
	"testing"
)

// The old menu tables and columns go, and nothing else does: the items, offerings,
// escalations and copied menus stay as they were. An old menu nobody copied stops it.
func TestCatalogueLegacyDropMigration(t *testing.T) {
	const (
		left = `SELECT ((SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('Menu','MenuMeal'))
			+ (SELECT count(*) FROM information_schema.columns WHERE table_schema='public'
				AND (table_name,column_name) IN (('MenuItem','isArchived'),('MealEscalation','cityId'))))::int`
		kept = `SELECT coalesce(string_agg(x, '|' ORDER BY x), '') FROM (
			SELECT (to_jsonb(i) - 'isArchived')::text AS x FROM "MenuItem" i
			UNION ALL SELECT (to_jsonb(e) - 'cityId')::text FROM "MealEscalation" e
			UNION ALL SELECT to_jsonb(l)::text FROM "Meal" l UNION ALL SELECT to_jsonb(c)::text FROM "CatalogueMenu" c) y`
	)
	fill := func(f *cfx) (merchant, menu string) {
		m, o := oldMerchant(f, "A")
		item := f.one(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","isArchived","status") VALUES ($1,'Stew',500,true,'ARCHIVED') RETURNING "id"`, m)
		meal := f.one(`INSERT INTO "Meal" ("merchantId","outletId","menuItemId") VALUES ($1,$2,$3) RETURNING "id"`, m, o, item)
		menu = f.one(`INSERT INTO "Menu" ("outletId","name","imageOriginalKey","imageKey","imageWidth","imageHeight","imageBlurDataUrl") VALUES ($1,'Lunch','menus/1','menus/1.webp',1,1,'x') RETURNING "id"`, o)
		f.exec(`INSERT INTO "MenuMeal" ("menuId","mealId","outletId") VALUES ($1,$2,$3)`, menu, meal, o)
		admin := f.one(`INSERT INTO "AdminUser" ("externalAuthId","email","firstName","lastName") VALUES ('user_drop','drop@example.test','Z','Z') RETURNING "id"`)
		f.exec(`INSERT INTO "MealEscalation" ("mealId","menuItemId","outletId","cityId","countryId","note","createdById","assignedToId")
			SELECT $1,$2,o."id",o."cityId",c."countryId",'Look',$4,$4 FROM "Outlet" o JOIN "City" c ON c."id"=o."cityId" WHERE o."id"=$3`, meal, item, o, admin)
		return m, menu
	}
	t.Run("an empty database", func(t *testing.T) {
		f, apply := before(t, "catalogue_legacy_drop")
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if n := f.count(left); n != 0 {
			t.Fatalf("%d left", n)
		}
	})
	t.Run("a filled one", func(t *testing.T) {
		f, apply := before(t, "catalogue_legacy_drop")
		m, menu := fill(f)
		f.exec(`INSERT INTO "CatalogueMenu" ("id","merchantId","name") VALUES ($1,$2,'Lunch')`, menu, m)
		was := f.one(kept)
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if n := f.count(left); n != 0 {
			t.Fatalf("%d left", n)
		}
		if got := f.one(kept); got != was || strings.Count(got, "|") != 3 {
			t.Fatalf("changed:\n%s\n%s", was, got)
		}
	})
	t.Run("a menu nobody copied", func(t *testing.T) {
		f, apply := before(t, "catalogue_legacy_drop")
		fill(f)
		if err := apply(); err == nil || !strings.Contains(err.Error(), "never copied") {
			t.Fatalf("not refused: %v", err)
		}
		if n := f.count(left); n != 4 {
			t.Fatalf("%d of 4 left after a refusal", n)
		}
	})
}
