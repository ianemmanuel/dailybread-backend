-- What one outlet does differently: choices and add-ons it is out of, and how it
-- arranges the merchant's sections.

-- name: ChoicesOff :many
-- Where the choices of groups are switched off, an add-on as itself.
-- "until" may have passed: the reader compares.
SELECT o."id" AS "optionId", c."outletId", c."until" FROM "ModifierOption" o JOIN "OutletChoiceSoldOut" c ON c."optionId" = o."id"
WHERE o."groupId" = ANY(@group_ids::text[]) AND o."deletedAt" IS NULL
UNION ALL
SELECT o."id", a."outletId", a."until" FROM "ModifierOption" o JOIN "OutletAddOnSoldOut" a ON a."addOnId" = o."addOnId"
WHERE o."groupId" = ANY(@group_ids::text[]) AND o."deletedAt" IS NULL;

-- name: ChoiceOffAt :one
SELECT * FROM "OutletChoiceSoldOut" WHERE "outletId" = @outlet_id AND "optionId" = @option_id;

-- name: SetChoiceOff :exec
INSERT INTO "OutletChoiceSoldOut" ("outletId", "optionId", "merchantId", "until", "createdAt", "updatedAt")
VALUES (@outlet_id, @option_id, @merchant_id, sqlc.narg(until), @now, @now)
ON CONFLICT ("outletId", "optionId") DO UPDATE SET "until" = EXCLUDED."until", "updatedAt" = EXCLUDED."updatedAt";

-- name: ClearChoiceOff :exec
DELETE FROM "OutletChoiceSoldOut" WHERE "outletId" = @outlet_id AND "optionId" = @option_id;

-- name: AddOnOffAt :one
SELECT * FROM "OutletAddOnSoldOut" WHERE "outletId" = @outlet_id AND "addOnId" = @add_on_id;

-- name: SetAddOnOff :exec
INSERT INTO "OutletAddOnSoldOut" ("outletId", "addOnId", "merchantId", "until", "createdAt", "updatedAt")
VALUES (@outlet_id, @add_on_id, @merchant_id, sqlc.narg(until), @now, @now)
ON CONFLICT ("outletId", "addOnId") DO UPDATE SET "until" = EXCLUDED."until", "updatedAt" = EXCLUDED."updatedAt";

-- name: ClearAddOnOff :exec
DELETE FROM "OutletAddOnSoldOut" WHERE "outletId" = @outlet_id AND "addOnId" = @add_on_id;

-- name: SectionsAt :many
-- The sections of the merchant as the outlet has them: its own order where it has
-- one, and a section it has not placed yet last.
SELECT s."id", s."name", s."reviewStatus", COALESCE(x."isHidden", false)::boolean AS "isHidden", x."position" AS "ownPosition"
FROM "MenuSection" s LEFT JOIN "OutletSection" x ON x."sectionId" = s."id" AND x."outletId" = @outlet_id
WHERE s."merchantId" = @merchant_id AND s."deletedAt" IS NULL
ORDER BY x."position" NULLS LAST, s."position", s."name", s."id";

-- name: ClearSectionsAt :exec
DELETE FROM "OutletSection" WHERE "outletId" = @outlet_id;

-- name: PlaceSectionAt :exec
INSERT INTO "OutletSection" ("outletId", "sectionId", "merchantId", "isHidden", "position", "createdAt", "updatedAt")
VALUES (@outlet_id, @section_id, @merchant_id, @is_hidden, sqlc.narg(position), @now, @now);

-- name: SectionsOfOutlets :many
-- As SectionsAt, for many outlets, without the hidden ones.
SELECT o."id" AS "outletId", s."id", s."name", s."reviewStatus"
FROM "Outlet" o JOIN "MenuSection" s ON s."merchantId" = o."merchantId" LEFT JOIN "OutletSection" x ON x."sectionId" = s."id" AND x."outletId" = o."id"
WHERE o."id" = ANY(@outlet_ids::text[]) AND s."deletedAt" IS NULL AND NOT COALESCE(x."isHidden", false)
ORDER BY o."id", x."position" NULLS LAST, s."position", s."name", s."id";
