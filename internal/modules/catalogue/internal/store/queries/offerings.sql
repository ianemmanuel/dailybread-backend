-- name: OfferingsOfItems :many
-- Where items are offered now.
SELECT * FROM "Meal" WHERE "menuItemId" = ANY(@item_ids::text[]) AND "deletedAt" IS NULL ORDER BY "menuItemId", "outletId";

-- name: OfferingAtForUpdate :one
-- The one row of an item at an outlet, withdrawn or not.
SELECT * FROM "Meal" WHERE "menuItemId" = @item_id AND "outletId" = @outlet_id FOR UPDATE;

-- name: InsertOffering :one
-- The database refuses an outlet or an item of any other merchant.
INSERT INTO "Meal" ("outletId", "menuItemId", "merchantId", "priceMinorOverride", "priceAdjustmentMinor", "priceAdjustmentBps", "merchantUpdatedAt", "createdAt", "updatedAt")
VALUES (@outlet_id, @item_id, @merchant_id, sqlc.narg(exact), sqlc.narg(fixed), sqlc.narg(bps), @now, @now, @now) RETURNING "id";

-- name: SetOffering :exec
-- Offered, withdrawn or priced. The platform's controls and sold out are left.
UPDATE "Meal" SET "deletedAt" = sqlc.narg(deleted_at), "priceMinorOverride" = sqlc.narg(exact), "priceAdjustmentMinor" = sqlc.narg(fixed), "priceAdjustmentBps" = sqlc.narg(bps),
  "merchantUpdatedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: OfferingForUpdate :one
SELECT l.*, i."name" AS "itemName" FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId"
WHERE l."id" = @id AND l."outletId" = @outlet_id AND l."deletedAt" IS NULL AND i."merchantId" = @merchant_id AND i."deletedAt" IS NULL
FOR UPDATE OF l;

-- name: SetOfferingAvailability :exec
-- until: when it is back by itself; NULL is until somebody says so.
UPDATE "Meal" SET "isAvailable" = @is_available, "soldOutUntil" = sqlc.narg(until), "merchantUpdatedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: SetOfferingSection :exec
UPDATE "Meal" SET "sectionId" = sqlc.narg(section_id), "merchantUpdatedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: ItemsAtOutlet :many
-- What an outlet offers, in the order of the merchant.
SELECT i."id" FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId" LEFT JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE l."outletId" = @outlet_id AND l."merchantId" = @merchant_id AND l."deletedAt" IS NULL AND i."deletedAt" IS NULL
ORDER BY s."position" NULLS LAST, s."name", i."position", i."name", i."id";
