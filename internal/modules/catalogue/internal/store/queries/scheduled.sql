-- name: PendingOfItems :many
-- The changes waiting on items: their own price (no outlet), or at one outlet.
SELECT * FROM "CatalogueScheduledChange" WHERE "menuItemId" = ANY(@item_ids::text[]) AND "status" = 'PENDING' ORDER BY "effectiveAt", "id";

-- name: PendingOfMenus :many
SELECT * FROM "CatalogueScheduledChange" WHERE "menuId" = ANY(@menu_ids::text[]) AND "status" = 'PENDING' ORDER BY "effectiveAt", "id";

-- name: InsertScheduled :one
INSERT INTO "CatalogueScheduledChange" ("merchantId", "kind", "menuId", "menuItemId", "outletId", "price", "effectiveAt", "timezone", "createdByMerchantUserId", "createdAt", "updatedAt")
VALUES (@merchant_id, @kind, sqlc.narg(menu_id), sqlc.narg(menu_item_id), sqlc.narg(outlet_id), sqlc.narg(price), @effective_at, @timezone, sqlc.narg(merchant_user_id), @now, @now)
RETURNING "id";

-- name: ScheduledForUpdate :one
SELECT * FROM "CatalogueScheduledChange" WHERE "id" = @id AND "merchantId" = @merchant_id FOR UPDATE;

-- name: NextDue :one
SELECT "id", "merchantId" FROM "CatalogueScheduledChange"
WHERE "status" = 'PENDING' AND "effectiveAt" <= @now AND "id" <> ALL(@skip::text[]) ORDER BY "effectiveAt", "id" LIMIT 1;

-- name: EndScheduled :exec
UPDATE "CatalogueScheduledChange" SET "status" = @status, "endedAt" = @now, "cancelledByMerchantUserId" = sqlc.narg(cancelled_by),
  "failureCode" = sqlc.narg(failure_code), "failureMessage" = sqlc.narg(failure_message), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'PENDING';

-- name: ScheduledChanges :many
-- What waits, soonest first, then what ended, latest first. outlets leaves out
-- the changes of any other outlet, and of a menu that none of them serves. countries and reach are as in admin.sql.
SELECT sqlc.embed(x), COALESCE(i."name", '')::text AS "itemName", COALESCE(n."name", '')::text AS "menuName", COALESCE(o."name", '')::text AS "outletName",
  m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM "CatalogueScheduledChange" x JOIN "MerchantAccount" m ON m."id" = x."merchantId"
  LEFT JOIN "MenuItem" i ON i."id" = x."menuItemId" LEFT JOIN "CatalogueMenu" n ON n."id" = x."menuId" LEFT JOIN "Outlet" o ON o."id" = x."outletId"
WHERE m."deletedAt" IS NULL
  AND (@id::text = '' OR x."id" = @id)
  AND (@merchant_id::text = '' OR x."merchantId" = @merchant_id)
  AND (@status::text = '' OR x."status"::text = @status)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (sqlc.narg(outlets)::text[] IS NULL OR CASE
    WHEN x."outletId" IS NOT NULL THEN x."outletId" = ANY(sqlc.narg(outlets)::text[])
    WHEN x."menuId" IS NOT NULL THEN EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" p WHERE p."menuId" = x."menuId" AND p."outletId" = ANY(sqlc.narg(outlets)::text[]))
    ELSE true END)
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR CASE
    WHEN x."outletId" IS NOT NULL THEN x."outletId" = ANY(sqlc.narg(reach)::text[])
    WHEN x."menuId" IS NOT NULL THEN EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" p WHERE p."menuId" = x."menuId" AND p."outletId" = ANY(sqlc.narg(reach)::text[]))
    ELSE EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = x."menuItemId" AND l."outletId" = ANY(sqlc.narg(reach)::text[])) END)
ORDER BY (x."status" = 'PENDING') DESC, CASE WHEN x."status" = 'PENDING' THEN x."effectiveAt" END, x."endedAt" DESC, x."id"
LIMIT @page_size OFFSET @page_offset;
