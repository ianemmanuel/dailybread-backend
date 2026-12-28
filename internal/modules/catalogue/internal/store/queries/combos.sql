-- name: SlotsOfCombos :many
SELECT * FROM "ComboSlot" WHERE "comboId" = ANY(@combo_ids::text[]) ORDER BY "comboId", "position", "id";

-- name: ItemsOfSlots :many
SELECT x.*, s."comboId" FROM "ComboSlotItem" x JOIN "ComboSlot" s ON s."id" = x."slotId"
WHERE s."comboId" = ANY(@combo_ids::text[]) ORDER BY x."slotId", x."position", x."menuItemId";

-- name: CombosWith :many
-- The live combos any of the items is a component of.
SELECT DISTINCT c."id", c."name" FROM "ComboSlotItem" x JOIN "ComboSlot" s ON s."id" = x."slotId" JOIN "MenuItem" c ON c."id" = s."comboId"
WHERE x."menuItemId" = ANY(@item_ids::text[]) AND c."deletedAt" IS NULL ORDER BY c."name", c."id";

-- name: OwnItems :many
-- Which of the ids are live items of this merchant.
SELECT "id", "isCombo", "status"::text AS "status" FROM "MenuItem" WHERE "id" = ANY(@ids::text[]) AND "merchantId" = @merchant_id AND "deletedAt" IS NULL;

-- name: InsertSlot :one
INSERT INTO "ComboSlot" ("comboId", "merchantId", "name", "isRequired", "position", "createdAt", "updatedAt")
VALUES (@combo_id, @merchant_id, @name, @is_required, @position, @now, @now) RETURNING "id";

-- name: UpdateSlot :execrows
UPDATE "ComboSlot" SET "name" = @name, "isRequired" = @is_required, "position" = @position, "updatedAt" = @now WHERE "id" = @id AND "comboId" = @combo_id;

-- name: DropSlots :exec
DELETE FROM "ComboSlot" WHERE "comboId" = @combo_id AND "id" <> ALL(@keep::text[]);

-- name: ClearSlotItems :exec
DELETE FROM "ComboSlotItem" WHERE "slotId" = @slot_id;

-- name: AddSlotItem :exec
INSERT INTO "ComboSlotItem" ("slotId", "menuItemId", "merchantId", "upchargeMinor", "position") VALUES (@slot_id, @menu_item_id, @merchant_id, @upcharge_minor, @position);
