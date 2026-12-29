-- name: ItemPage :many
-- A page of a merchant's items, as the merchant arranged them: by section, those
-- without one last. "" and '{}' narrow nothing; section 'none' is those without.
SELECT i."id", count(*) OVER () AS "total"
FROM "MenuItem" i LEFT JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE i."merchantId" = @merchant_id AND i."deletedAt" IS NULL
  AND (@search::text = '' OR i."name" ILIKE '%' || @search || '%' OR i."description" ILIKE '%' || @search || '%')
  AND (@status::text = '' OR i."status"::text = @status)
  AND (@section_id::text = '' OR i."sectionId" = @section_id OR (@section_id = 'none' AND i."sectionId" IS NULL))
  AND (@outlet_id::text = '' OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = @outlet_id AND l."deletedAt" IS NULL))
ORDER BY s."position" NULLS LAST, s."name", i."position", i."name", i."id"
LIMIT @page_size OFFSET @page_offset;

-- name: ItemsByID :many
SELECT sqlc.embed(i), COALESCE(t."name", '')::text AS "typeName", COALESCE(t."status" = 'ACTIVE', false)::boolean AS "typeActive",
  COALESCE(s."name", '')::text AS "sectionName"
FROM "MenuItem" i
LEFT JOIN "MenuItemType" t ON t."id" = i."typeId"
LEFT JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE i."id" = ANY(@ids::text[]) AND i."deletedAt" IS NULL
ORDER BY i."name", i."id";

-- name: ItemForUpdate :one
SELECT * FROM "MenuItem" WHERE "id" = @id AND "merchantId" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: ItemNameTaken :one
SELECT EXISTS (SELECT 1 FROM "MenuItem"
  WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND lower("name") = lower(@name::text) AND "id" <> @except_id::text);

-- name: NextItemPosition :one
SELECT (COALESCE(max("position"), -1) + 1)::int FROM "MenuItem"
WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND "sectionId" IS NOT DISTINCT FROM sqlc.narg(section_id)::text;

-- name: InsertItem :one
-- A draft with what every item has; UpdateItem writes the rest.
INSERT INTO "MenuItem" ("merchantId", "name", "basePriceMinor", "isCombo", "merchantUpdatedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @name, @base_price_minor, @is_combo, @now, @now, @now)
RETURNING *;

-- name: UpdateItem :exec
UPDATE "MenuItem" SET "sectionId" = sqlc.narg(section_id), "typeId" = sqlc.narg(type_id), "name" = @name, "description" = sqlc.narg(description),
  "portionSize" = sqlc.narg(portion_size), "prepTimeMinutes" = sqlc.narg(prep_time_minutes), "ingredients" = sqlc.narg(ingredients),
  "basePriceMinor" = @base_price_minor, "allergensDeclaredAt" = sqlc.narg(allergens_declared_at), "position" = @position,
  "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetItemPrice :exec
UPDATE "MenuItem" SET "basePriceMinor" = @base_price_minor, "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetItemReview :exec
-- An item's content review. A version goes up with it: what an admin or the
-- merchant had read is no longer what is there.
UPDATE "MenuItem" SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at),
  "rejectionReason" = sqlc.narg(rejection_reason), "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetItemStatus :exec
UPDATE "MenuItem" SET "status" = @status, "flaggedAt" = sqlc.narg(flagged_at), "merchantUpdatedAt" = @now,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: DeleteItem :exec
-- Soft: meal plans, and later orders, refer to it.
UPDATE "MenuItem" SET "deletedAt" = @now, "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: ItemIDsInSection :many
SELECT "id" FROM "MenuItem"
WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND "sectionId" IS NOT DISTINCT FROM sqlc.narg(section_id)::text
ORDER BY "position", "name", "id";

-- name: ReorderItems :exec
-- A place in a list is no version of an item: "merchantUpdatedAt" is left.
UPDATE "MenuItem" i SET "position" = (o."n" - 1)::int, "updatedAt" = GREATEST(@now, i."updatedAt" + interval '1 millisecond')
FROM unnest(@ids::text[]) WITH ORDINALITY AS o("id", "n")
WHERE i."id" = o."id" AND i."merchantId" = @merchant_id AND i."position" <> o."n" - 1;

-- name: CuisinesOfItems :many
SELECT x."menuItemId", c."id", c."name", c."slug" FROM "MenuItemCuisine" x JOIN "Cuisine" c ON c."id" = x."cuisineId"
WHERE x."menuItemId" = ANY(@ids::text[]) ORDER BY c."name";

-- name: DietaryTagsOfItems :many
SELECT x."menuItemId", c."id", c."name", c."slug" FROM "MenuItemDietaryTag" x JOIN "DietaryTag" c ON c."id" = x."dietaryTagId"
WHERE x."menuItemId" = ANY(@ids::text[]) ORDER BY c."name";

-- name: DishTypesOfItems :many
SELECT x."menuItemId", t."id", t."name", lower(replace(t."code", '_', '-'))::text AS "slug", (t."status" <> 'ACTIVE')::boolean AS "withdrawn"
FROM "MenuItemDishType" x JOIN "DishType" t ON t."id" = x."dishTypeId" WHERE x."menuItemId" = ANY(@ids::text[]) ORDER BY x."menuItemId", x."position";

-- name: ClearItemDishTypes :exec
DELETE FROM "MenuItemDishType" WHERE "menuItemId" = @id;

-- name: AddItemDishTypes :exec
INSERT INTO "MenuItemDishType" ("menuItemId", "dishTypeId", "position") SELECT @id, o."id", (o."n" - 1)::int FROM unnest(@type_ids::text[]) WITH ORDINALITY AS o("id", "n");

-- name: AllergensOfItems :many
SELECT x."menuItemId", x."presence"::text AS "presence", a."id", a."name" FROM "MenuItemAllergen" x JOIN "Allergen" a ON a."id" = x."allergenId"
WHERE x."menuItemId" = ANY(@ids::text[]) ORDER BY a."position", a."name";

-- name: ClearItemCuisines :exec
DELETE FROM "MenuItemCuisine" WHERE "menuItemId" = @id AND "cuisineId" <> ALL(@keep::text[]);

-- name: AddItemCuisines :exec
INSERT INTO "MenuItemCuisine" ("menuItemId", "cuisineId") SELECT @id, unnest(@cuisine_ids::text[]) ON CONFLICT DO NOTHING;

-- name: ClearItemDietaryTags :exec
DELETE FROM "MenuItemDietaryTag" WHERE "menuItemId" = @id AND "dietaryTagId" <> ALL(@keep::text[]);

-- name: AddItemDietaryTags :exec
INSERT INTO "MenuItemDietaryTag" ("menuItemId", "dietaryTagId") SELECT @id, unnest(@tag_ids::text[]) ON CONFLICT DO NOTHING;

-- name: ClearItemAllergens :exec
DELETE FROM "MenuItemAllergen" WHERE "menuItemId" = @id;

-- name: AddItemAllergen :exec
INSERT INTO "MenuItemAllergen" ("menuItemId", "allergenId", "presence") VALUES (@id, @allergen_id, @presence);
