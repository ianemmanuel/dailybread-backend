package app

import "testing"

// The approved first dish types: all twelve, in order, on no item; and what an
// admin had already added is left alone.
func TestDishTypeNamesMigration(t *testing.T) {
	const names = `SELECT coalesce(string_agg("name", '|' ORDER BY "position", "name"), '') FROM "DishType"`
	const approved = "Burger|Pizza|Sandwich|Wrap|Salad|Soup|Stew & Curry|Rice Dish|Pasta & Noodles|Grill|Savoury Pastry|Platter"
	t.Run("an empty list", func(t *testing.T) {
		f, apply := before(t, "dish_type_names")
		m, _ := oldMerchant(f, "A")
		f.exec(`INSERT INTO "MenuItem" ("merchantId","name","basePriceMinor","status") VALUES ($1,'Stew',500,'ACTIVE')`, m)
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if got := f.one(names); got != approved {
			t.Fatal(got)
		}
		if n := f.count(`SELECT count(*)::int FROM "DishType" WHERE "status"='ACTIVE' AND "description" IS NOT NULL AND "position" BETWEEN 0 AND 11`); n != 12 {
			t.Fatalf("%d as approved", n)
		}
		if n := f.count(`SELECT count(*)::int FROM "MenuItemDishType"`); n != 0 {
			t.Fatal("an item was given one")
		}
	})
	t.Run("a list with some already", func(t *testing.T) {
		f, apply := before(t, "dish_type_names")
		f.exec(`INSERT INTO "DishType" ("code","name","position","status") VALUES ('SOUP','Broth',0,'DEPRECATED'), ('PIZZAS','pizza',4,'ACTIVE')`)
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if got := f.one(names); got != "Broth|pizza|Burger|Sandwich|Wrap|Salad|Stew & Curry|Rice Dish|Pasta & Noodles|Grill|Savoury Pastry|Platter" {
			t.Fatal(got)
		}
		if n := f.count(`SELECT count(*)::int FROM "DishType" WHERE "code"='SOUP' AND "status"='DEPRECATED' AND "description" IS NULL`); n != 1 {
			t.Fatal("an admin's own was changed")
		}
	})
}
