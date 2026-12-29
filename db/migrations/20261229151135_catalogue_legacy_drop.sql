-- The end of the first menu tables and of two columns nothing reads. This cannot be undone:
-- it refuses while an old menu was not copied into "CatalogueMenu".
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "Menu" m WHERE NOT EXISTS (SELECT 1 FROM "CatalogueMenu" c WHERE c."id" = m."id")) THEN
    RAISE EXCEPTION 'a "Menu" was never copied into "CatalogueMenu"; decide what becomes of it before this migration';
  END IF;
END $$;
-- Modify "MealEscalation" table
ALTER TABLE "MealEscalation" DROP COLUMN "cityId";
-- Modify "MenuItem" table
ALTER TABLE "MenuItem" DROP COLUMN "isArchived";
-- Drop "MenuMeal" table
DROP TABLE "MenuMeal";
-- Drop "Menu" table
DROP TABLE "Menu";
