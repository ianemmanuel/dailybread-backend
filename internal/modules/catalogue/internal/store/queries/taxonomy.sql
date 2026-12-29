-- name: ItemTypes :many
SELECT t.*, (SELECT count(*) FROM "MenuItem" i WHERE i."typeId" = t."id" AND i."deletedAt" IS NULL)::int AS "items"
FROM "MenuItemType" t ORDER BY t."position", t."name";

-- name: ItemTypeActive :one
SELECT EXISTS (SELECT 1 FROM "MenuItemType" WHERE "id" = @id AND "status" = 'ACTIVE');

-- name: Allergens :many
SELECT a.*, (SELECT count(*) FROM "AllergenCountry" c WHERE c."allergenId" = a."id")::int AS "countries"
FROM "Allergen" a ORDER BY a."position", a."name";

-- name: AllergensOffered :many
-- What a merchant in the country declares from: the entries its law asks for,
-- or the whole active list while nobody has said.
SELECT a."id", a."code", a."name", a."description" FROM "Allergen" a
WHERE a."status" = 'ACTIVE' AND (
  EXISTS (SELECT 1 FROM "AllergenCountry" c WHERE c."countryId" = @country_id AND c."allergenId" = a."id")
  OR NOT EXISTS (SELECT 1 FROM "AllergenCountry" c WHERE c."countryId" = @country_id))
ORDER BY a."position", a."name";

-- name: CuisinesOffered :many
SELECT c."id", c."slug", c."name", c."description" FROM "Cuisine" c JOIN "CuisineCountry" x ON x."cuisineId" = c."id"
WHERE x."countryId" = @country_id AND x."status" = 'ACTIVE' AND c."status" = 'ACTIVE' AND c."deletedAt" IS NULL ORDER BY c."name";

-- name: DietaryTagsOffered :many
SELECT c."id", c."slug", c."name", c."description" FROM "DietaryTag" c JOIN "DietaryTagCountry" x ON x."dietaryTagId" = c."id"
WHERE x."countryId" = @country_id AND x."status" = 'ACTIVE' AND c."status" = 'ACTIVE' AND c."deletedAt" IS NULL ORDER BY c."name";

-- name: ItemTypeForUpdate :one
SELECT * FROM "MenuItemType" WHERE "id" = @id FOR UPDATE;

-- name: InsertItemType :one
INSERT INTO "MenuItemType" ("code", "name", "position", "createdAt", "updatedAt")
VALUES (@code, @name, (SELECT COALESCE(max(t."position"), -1) + 1 FROM "MenuItemType" t), @now, @now) RETURNING *;

-- name: UpdateItemType :one
UPDATE "MenuItemType" SET "name" = @name, "position" = @position, "status" = @status, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id RETURNING *;

-- name: AllergenForUpdate :one
SELECT * FROM "Allergen" WHERE "id" = @id FOR UPDATE;

-- name: InsertAllergen :one
INSERT INTO "Allergen" ("code", "name", "description", "position", "createdAt", "updatedAt")
VALUES (@code, @name, sqlc.narg(description), (SELECT COALESCE(max(a."position"), -1) + 1 FROM "Allergen" a), @now, @now) RETURNING *;

-- name: UpdateAllergen :one
UPDATE "Allergen" SET "name" = @name, "description" = sqlc.narg(description), "position" = @position, "status" = @status,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id RETURNING *;

-- name: AllergenOnCountryLists :one
SELECT count(*)::int FROM "AllergenCountry" WHERE "allergenId" = @id;

-- name: LockCountryAllergens :exec
-- One change of a country's list at a time.
SELECT pg_advisory_xact_lock(hashtext('catalogue:allergens:' || @country_id::text));

-- name: ActiveAllergensForShare :many
-- Held, so that none is withdrawn while a country's list takes it.
SELECT "id" FROM "Allergen" WHERE "id" = ANY(@ids::text[]) AND "status" = 'ACTIVE' FOR SHARE;

-- name: CountryAllergens :many
SELECT a."id", a."code", a."name", a."description" FROM "AllergenCountry" c JOIN "Allergen" a ON a."id" = c."allergenId"
WHERE c."countryId" = @country_id ORDER BY a."position", a."name";

-- name: RemoveCountryAllergens :exec
DELETE FROM "AllergenCountry" WHERE "countryId" = @country_id AND "allergenId" <> ALL(@keep::text[]);

-- name: AddCountryAllergens :exec
INSERT INTO "AllergenCountry" ("countryId", "allergenId", "createdByAdminId", "createdAt")
SELECT @country_id, a."id", @admin_id::text, @now FROM unnest(@ids::text[]) AS a("id") ON CONFLICT DO NOTHING;

-- name: OpenAllergenReview :one
SELECT * FROM "CountryAllergenReview" WHERE "countryId" = @country_id AND "endedAt" IS NULL;

-- name: EndAllergenReview :exec
UPDATE "CountryAllergenReview" SET "endedAt" = @now::timestamp, "updatedAt" = @now::timestamp WHERE "id" = @id;

-- name: InsertAllergenReview :one
INSERT INTO "CountryAllergenReview" ("countryId", "source", "approvedByAdminId", "approvedAt", "createdAt", "updatedAt")
VALUES (@country_id, @source, @admin_id, @now, @now, @now) RETURNING "id";

-- name: CuisinesByID :many
SELECT "id", "name", "slug" FROM "Cuisine" WHERE "id" = ANY(@ids::text[]);

-- name: DietaryTagsByID :many
SELECT "id", "name", "slug" FROM "DietaryTag" WHERE "id" = ANY(@ids::text[]);

-- name: TagsByID :many
SELECT "id", "slug", "name", "description" FROM "Cuisine" WHERE "id" = ANY(@ids::text[])
UNION ALL SELECT "id", "slug", "name", "description" FROM "DietaryTag" WHERE "id" = ANY(@ids::text[])
ORDER BY 3, 1;

-- name: DishTypes :many
SELECT t.*, (SELECT count(*) FROM "MenuItemDishType" x JOIN "MenuItem" i ON i."id" = x."menuItemId" WHERE x."dishTypeId" = t."id" AND i."deletedAt" IS NULL)::int AS "items"
FROM "DishType" t ORDER BY t."position", t."name", t."id";

-- name: LockDishTypes :exec
-- Two of one name are told apart by nothing: one is added or renamed at a time.
SELECT pg_advisory_xact_lock(hashtext('catalogue:dish-types'));

-- name: DishTypeForUpdate :one
SELECT * FROM "DishType" WHERE "id" = @id FOR UPDATE;

-- name: InsertDishType :one
INSERT INTO "DishType" ("code", "name", "description", "position", "createdAt", "updatedAt")
VALUES (@code, @name, sqlc.narg(description), (SELECT COALESCE(max(t."position"), -1) + 1 FROM "DishType" t), @now, @now) RETURNING *;

-- name: UpdateDishType :one
UPDATE "DishType" SET "name" = @name, "description" = sqlc.narg(description), "position" = @position, "status" = @status,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id RETURNING *;

-- name: ReorderDishTypes :exec
UPDATE "DishType" t SET "position" = (o."n" - 1)::int, "updatedAt" = GREATEST(@now, t."updatedAt" + interval '1 millisecond')
FROM unnest(@ids::text[]) WITH ORDINALITY AS o("id", "n") WHERE t."id" = o."id" AND t."position" <> o."n" - 1;

-- name: DishTypesOffered :many
SELECT "id", "name", "description" FROM "DishType" WHERE "status" = 'ACTIVE' ORDER BY "position", "name", "id";

-- name: DishTypesChoosable :many
-- Held, so that none is withdrawn while an item takes it. One the item has may stay.
SELECT t."id" FROM "DishType" t WHERE t."id" = ANY(@ids::text[])
  AND (t."status" = 'ACTIVE' OR EXISTS (SELECT 1 FROM "MenuItemDishType" x WHERE x."dishTypeId" = t."id" AND x."menuItemId" = @item_id)) FOR SHARE OF t;
