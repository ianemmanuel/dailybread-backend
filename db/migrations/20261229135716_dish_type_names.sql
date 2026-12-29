-- The first dish types: the twelve names the product owner approved on 29 December 2026
-- (docs/menu/PLAN.md §21.4). Rows only, hand-written: no structure changes and no item is given one.
-- One an admin already added, by its code or its name, stays as it is, and these come after it. From
-- here on they are an admin's to rename, reorder or withdraw.
INSERT INTO "DishType" ("code", "name", "description", "position")
SELECT n."code", n."name", n."description", (SELECT COALESCE(max(d."position"), -1) FROM "DishType" d) + n."place"
FROM (VALUES
  (1, 'BURGER', 'Burger', 'A filled patty in a bun'),
  (2, 'PIZZA', 'Pizza', 'Topped, baked flat dough'),
  (3, 'SANDWICH', 'Sandwich', 'Filling between bread'),
  (4, 'WRAP', 'Wrap', 'Filling rolled in flatbread'),
  (5, 'SALAD', 'Salad', 'Mostly cold, mixed vegetables or grains'),
  (6, 'SOUP', 'Soup', 'A liquid dish eaten with a spoon'),
  (7, 'STEW_CURRY', 'Stew & Curry', 'Food cooked and served in sauce'),
  (8, 'RICE_DISH', 'Rice Dish', 'Rice is the dish itself'),
  (9, 'PASTA_NOODLES', 'Pasta & Noodles', 'Pasta or noodles are the base'),
  (10, 'GRILL', 'Grill', 'Grilled or roasted meat, fish or vegetables'),
  (11, 'SAVOURY_PASTRY', 'Savoury Pastry', 'Filled or baked savoury dough'),
  (12, 'PLATTER', 'Platter', 'An assortment served together')
) AS n ("place", "code", "name", "description")
WHERE NOT EXISTS (SELECT 1 FROM "DishType" d WHERE d."code" = n."code" OR lower(d."name") = lower(n."name"));
