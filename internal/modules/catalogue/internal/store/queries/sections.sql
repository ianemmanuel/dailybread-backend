-- name: SectionsOf :many
SELECT s."id", s."name", s."position", s."updatedAt", s."reviewStatus", s."flagReasons", s."rejectionReason",
  (SELECT count(*) FROM "MenuItem" i WHERE i."sectionId" = s."id" AND i."deletedAt" IS NULL)::int AS "items"
FROM "MenuSection" s WHERE s."merchantId" = @merchant_id AND s."deletedAt" IS NULL
ORDER BY s."position", s."name", s."id";

-- name: SectionForUpdate :one
SELECT * FROM "MenuSection" WHERE "id" = @id AND "merchantId" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: SectionNameTaken :one
SELECT EXISTS (SELECT 1 FROM "MenuSection"
  WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND lower("name") = lower(@name::text) AND "id" <> @except_id::text);

-- name: InsertSection :one
INSERT INTO "MenuSection" ("merchantId", "name", "reviewStatus", "flagReasons", "flaggedAt", "position", "createdAt", "updatedAt")
VALUES (@merchant_id, @name, @review_status, @flag_reasons, sqlc.narg(flagged_at), (SELECT COALESCE(max(s."position"), -1) + 1 FROM "MenuSection" s WHERE s."merchantId" = @merchant_id AND s."deletedAt" IS NULL), @now, @now)
RETURNING "id";

-- name: RenameSection :exec
UPDATE "MenuSection" SET "name" = @name, "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at), "rejectionReason" = NULL, "updatedAt" = @now
WHERE "id" = @id;

-- name: EmptySection :execrows
-- Its items stay on the menu, without a section.
UPDATE "MenuItem" SET "sectionId" = NULL, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "sectionId" = @id::text AND "deletedAt" IS NULL;

-- name: DeleteSection :exec
UPDATE "MenuSection" SET "deletedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: ReorderSections :exec
UPDATE "MenuSection" s SET "position" = (o."n" - 1)::int, "updatedAt" = @now
FROM unnest(@ids::text[]) WITH ORDINALITY AS o("id", "n")
WHERE s."id" = o."id" AND s."merchantId" = @merchant_id;

-- name: ClearSectionAtOutlets :exec
-- Items an outlet had moved into it follow the merchant's arrangement again.
UPDATE "Meal" SET "sectionId" = NULL, "updatedAt" = @now WHERE "sectionId" = @id::text;

-- name: DropOutletSections :exec
DELETE FROM "OutletSection" WHERE "sectionId" = @id;
