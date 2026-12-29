-- name: GroupsOfItems :many
SELECT x."menuItemId", x."position", sqlc.embed(g)
FROM "MenuItemModifierGroup" x JOIN "ModifierGroup" g ON g."id" = x."groupId"
WHERE x."menuItemId" = ANY(@item_ids::text[]) AND g."deletedAt" IS NULL
ORDER BY x."menuItemId", x."position", g."id";

-- name: GroupIDs :many
SELECT "id" FROM "ModifierGroup"
WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND (@kind::text = '' OR "kind"::text = @kind)
ORDER BY lower("name"), "id";

-- name: GroupsByID :many
SELECT * FROM "ModifierGroup" WHERE "id" = ANY(@ids::text[]) AND "deletedAt" IS NULL ORDER BY lower("name"), "id";

-- name: OwnGroupIDs :many
-- Which of the ids are this merchant's own live groups.
SELECT "id" FROM "ModifierGroup" WHERE "id" = ANY(@ids::text[]) AND "merchantId" = @merchant_id AND "deletedAt" IS NULL;

-- name: ChoicesOfGroups :many
-- A choice with its add-on's name, price and state, where it is an add-on.
SELECT o."id", o."groupId", COALESCE(o."name", a."name", '')::text AS "name", o."priceDeltaMinor", COALESCE(o."priceDeltaMinor", a."priceMinor", 0)::int AS "priceMinor",
  o."isAvailable", COALESCE(o."addOnId", '')::text AS "addOnId", COALESCE(a."priceMinor", 0)::int AS "addOnPriceMinor", COALESCE(a."isAvailable", true)::boolean AS "addOnAvailable",
  (a."archivedAt" IS NOT NULL)::boolean AS "addOnArchived", COALESCE(a."reviewStatus"::text, '')::text AS "addOnReview"
FROM "ModifierOption" o LEFT JOIN "AddOn" a ON a."id" = o."addOnId"
WHERE o."groupId" = ANY(@group_ids::text[]) AND o."deletedAt" IS NULL
ORDER BY o."groupId", o."position", o."id";

-- name: ItemsOfGroups :many
SELECT x."groupId", i."id", i."name", i."status"::text AS "status"
FROM "MenuItemModifierGroup" x JOIN "MenuItem" i ON i."id" = x."menuItemId"
WHERE x."groupId" = ANY(@group_ids::text[]) AND i."deletedAt" IS NULL
ORDER BY x."groupId", lower(i."name"), i."id";

-- name: ItemsOfGroup :many
SELECT x."menuItemId" FROM "MenuItemModifierGroup" x JOIN "MenuItem" i ON i."id" = x."menuItemId" WHERE x."groupId" = @group_id AND i."deletedAt" IS NULL ORDER BY 1;

-- name: GroupForUpdate :one
SELECT * FROM "ModifierGroup" WHERE "id" = @id AND "merchantId" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: InsertGroup :one
INSERT INTO "ModifierGroup" ("merchantId", "name", "description", "kind", "minSelect", "maxSelect", "reviewStatus", "flagReasons", "flaggedAt", "merchantUpdatedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @name, sqlc.narg(description), @kind, @min_select, @max_select, @review_status, @flag_reasons, sqlc.narg(flagged_at), @now, @now, @now)
RETURNING "id";

-- name: UpdateGroup :exec
UPDATE "ModifierGroup" SET "name" = @name, "description" = sqlc.narg(description), "kind" = @kind, "minSelect" = @min_select, "maxSelect" = @max_select,
  "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetGroupReview :exec
UPDATE "ModifierGroup" SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at), "rejectionReason" = sqlc.narg(rejection_reason),
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: DeleteGroup :exec
UPDATE "ModifierGroup" SET "deletedAt" = @now, "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: ParkChoices :exec
-- Every live choice of the group gives up its name, and the ones that stay are
-- then written back: a swap of two names never meets a name still held.
UPDATE "ModifierOption" SET "deletedAt" = @now, "updatedAt" = @now WHERE "groupId" = @group_id AND "deletedAt" IS NULL;

-- name: PlaceChoice :execrows
-- Its availability is left: sold out is no edit.
UPDATE "ModifierOption" SET "name" = sqlc.narg(name), "priceDeltaMinor" = sqlc.narg(price_delta_minor), "position" = @position, "deletedAt" = NULL, "updatedAt" = @now
WHERE "id" = @id AND "groupId" = @group_id;

-- name: InsertChoice :exec
INSERT INTO "ModifierOption" ("merchantId", "groupId", "addOnId", "name", "priceDeltaMinor", "position", "createdAt", "updatedAt")
VALUES (@merchant_id, @group_id, sqlc.narg(add_on_id), sqlc.narg(name), sqlc.narg(price_delta_minor), @position, @now, @now);

-- name: UnresolvedGroups :many
-- The words of the merchant's groups an admin has not cleared.
SELECT g."id", g."name", g."description", g."flagReasons",
  ARRAY(SELECT o."name" FROM "ModifierOption" o WHERE o."groupId" = g."id" AND o."deletedAt" IS NULL AND o."name" IS NOT NULL)::text[] AS "choices"
FROM "ModifierGroup" g
WHERE g."merchantId" = @merchant_id AND g."deletedAt" IS NULL AND g."reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED');

-- name: ClearItemGroups :exec
DELETE FROM "MenuItemModifierGroup" WHERE "menuItemId" = @item_id;

-- name: AddItemGroups :exec
INSERT INTO "MenuItemModifierGroup" ("menuItemId", "merchantId", "groupId", "position")
SELECT @item_id, @merchant_id, g."id", (g."n" - 1)::int FROM unnest(@group_ids::text[]) WITH ORDINALITY AS g("id", "n");

-- name: ChoiceForUpdate :one
-- A group's own choice. An add-on is sold out as itself, not here.
SELECT o.* FROM "ModifierOption" o JOIN "ModifierGroup" g ON g."id" = o."groupId"
WHERE o."id" = @id AND o."merchantId" = @merchant_id AND o."addOnId" IS NULL AND o."deletedAt" IS NULL AND g."deletedAt" IS NULL
FOR UPDATE OF o;

-- name: SetChoiceAvailability :exec
UPDATE "ModifierOption" SET "isAvailable" = @is_available, "updatedAt" = @now WHERE "id" = @id;
