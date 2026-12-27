-- name: AddOnIDs :many
SELECT "id" FROM "AddOn"
WHERE "merchantId" = @merchant_id AND (@search::text = '' OR "name" ILIKE '%' || @search || '%') AND ("archivedAt" IS NOT NULL) = @archived::boolean
ORDER BY lower("name"), "id";

-- name: AddOnsByID :many
SELECT * FROM "AddOn" WHERE "id" = ANY(@ids::text[]) ORDER BY lower("name"), "id";

-- name: AddOnForUpdate :one
SELECT * FROM "AddOn" WHERE "id" = @id AND "merchantId" = @merchant_id FOR UPDATE;

-- name: OwnAddOns :many
SELECT "id", "name", ("archivedAt" IS NOT NULL)::boolean AS "archived" FROM "AddOn" WHERE "id" = ANY(@ids::text[]) AND "merchantId" = @merchant_id;

-- name: AddOnNameTaken :one
SELECT EXISTS (SELECT 1 FROM "AddOn"
  WHERE "merchantId" = @merchant_id AND "archivedAt" IS NULL AND lower("name") = lower(@name::text) AND "id" <> @except_id::text);

-- name: InsertAddOn :one
INSERT INTO "AddOn" ("merchantId", "name", "description", "priceMinor", "allergensDeclaredAt", "reviewStatus", "flagReasons", "flaggedAt", "merchantUpdatedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @name, sqlc.narg(description), @price_minor, sqlc.narg(allergens_declared_at), @review_status, @flag_reasons, sqlc.narg(flagged_at), @now, @now, @now)
RETURNING "id";

-- name: UpdateAddOn :exec
UPDATE "AddOn" SET "name" = @name, "description" = sqlc.narg(description), "priceMinor" = @price_minor, "allergensDeclaredAt" = sqlc.narg(allergens_declared_at),
  "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetAddOnReview :exec
UPDATE "AddOn" SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at), "rejectionReason" = sqlc.narg(rejection_reason),
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetAddOnArchived :exec
UPDATE "AddOn" SET "archivedAt" = sqlc.narg(archived_at), "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetAddOnAvailability :exec
UPDATE "AddOn" SET "isAvailable" = @is_available, "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: AllergensOfAddOns :many
SELECT x."addOnId", x."presence"::text AS "presence", a."id", a."name" FROM "AddOnAllergen" x JOIN "Allergen" a ON a."id" = x."allergenId"
WHERE x."addOnId" = ANY(@ids::text[]) ORDER BY a."position", a."name";

-- name: ClearAddOnAllergens :exec
DELETE FROM "AddOnAllergen" WHERE "addOnId" = @id;

-- name: AddAddOnAllergen :exec
INSERT INTO "AddOnAllergen" ("addOnId", "allergenId", "presence") VALUES (@id, @allergen_id, @presence);

-- name: GroupsOfAddOns :many
SELECT DISTINCT o."addOnId"::text AS "addOnId", g."id", g."name" FROM "ModifierOption" o JOIN "ModifierGroup" g ON g."id" = o."groupId"
WHERE o."addOnId" = ANY(@ids::text[]) AND o."deletedAt" IS NULL AND g."deletedAt" IS NULL
ORDER BY 1, 3, 2;

-- name: ItemsOfAddOn :many
SELECT DISTINCT i."id" FROM "ModifierOption" o
JOIN "ModifierGroup" g ON g."id" = o."groupId" AND g."deletedAt" IS NULL
JOIN "MenuItemModifierGroup" x ON x."groupId" = g."id"
JOIN "MenuItem" i ON i."id" = x."menuItemId" AND i."deletedAt" IS NULL
WHERE o."addOnId" = @add_on_id::text AND o."deletedAt" IS NULL
ORDER BY 1;

-- name: UnresolvedAddOns :many
SELECT "id", "name", "description", "flagReasons" FROM "AddOn"
WHERE "merchantId" = @merchant_id AND "reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED');
