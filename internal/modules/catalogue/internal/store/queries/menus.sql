-- name: MenuIDs :many
-- outlets: only the menus assigned to one of them; NULL is every one.
SELECT m."id" FROM "CatalogueMenu" m
WHERE m."merchantId" = @merchant_id
  AND (@status::text = '' OR m."status"::text = @status)
  AND (sqlc.narg(outlets)::text[] IS NULL OR EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" o WHERE o."menuId" = m."id" AND o."outletId" = ANY(sqlc.narg(outlets)::text[])))
ORDER BY (m."status" = 'RETIRED'), lower(m."name"), m."id";

-- name: MenusByID :many
SELECT * FROM "CatalogueMenu" WHERE "id" = ANY(@ids::text[]);

-- name: MenuForUpdate :one
SELECT * FROM "CatalogueMenu" WHERE "id" = @id AND "merchantId" = @merchant_id FOR UPDATE;

-- name: MenuNameTaken :one
SELECT EXISTS (SELECT 1 FROM "CatalogueMenu"
  WHERE "merchantId" = @merchant_id AND "status" <> 'RETIRED' AND lower("name") = lower(@name::text) AND "id" <> @except_id::text);

-- name: InsertMenu :one
INSERT INTO "CatalogueMenu" ("merchantId", "name", "merchantUpdatedAt", "createdAt", "updatedAt") VALUES (@merchant_id, @name, @now, @now, @now) RETURNING *;

-- name: UpdateMenu :exec
UPDATE "CatalogueMenu" SET "name" = @name, "description" = sqlc.narg(description), "alwaysOn" = @always_on,
  "imageOriginalKey" = sqlc.narg(image_original_key), "imageKey" = sqlc.narg(image_key), "imageWidth" = sqlc.narg(image_width), "imageHeight" = sqlc.narg(image_height),
  "imageBlurDataUrl" = sqlc.narg(image_blur_data_url), "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SetMenuStatus :exec
UPDATE "CatalogueMenu" SET "status" = @status, "merchantUpdatedAt" = @now, "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: OldMenuHasImage :one
-- A converted menu shares its picture with the menu it came from, whose row is
-- kept until Part 4: the file stays while that row names it.
SELECT EXISTS (SELECT 1 FROM "Menu" WHERE "imageKey" = @image_key::text);

-- name: ItemsOfMenus :many
SELECT x."menuId", i."id", i."name", i."status"::text AS "status", i."isCombo"
FROM "CatalogueMenuItem" x JOIN "MenuItem" i ON i."id" = x."menuItemId" LEFT JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE x."menuId" = ANY(@menu_ids::text[]) AND i."deletedAt" IS NULL
ORDER BY x."menuId", s."position" NULLS LAST, s."name", i."position", i."name", i."id";

-- name: OutletsOfMenus :many
SELECT * FROM "CatalogueMenuOutlet" WHERE "menuId" = ANY(@menu_ids::text[]) ORDER BY "menuId", "outletId";

-- name: WindowsOfMenus :many
SELECT "menuId", "outletId", "dayOfWeek"::text AS "dayOfWeek", "openTime", "closeTime" FROM "CatalogueMenuWindow"
WHERE "menuId" = ANY(@menu_ids::text[]) ORDER BY "menuId", "outletId" NULLS FIRST, "CatalogueMenuWindow"."dayOfWeek", "openTime", "closeTime";

-- name: DatesOfMenus :many
SELECT "menuId", "outletId", to_char("date", 'YYYY-MM-DD')::text AS "day", "openTime", "closeTime" FROM "CatalogueMenuDate"
WHERE "menuId" = ANY(@menu_ids::text[]) ORDER BY "menuId", "outletId" NULLS FIRST, "date", "openTime", "closeTime";

-- name: ClearMenuItems :exec
DELETE FROM "CatalogueMenuItem" WHERE "menuId" = @menu_id AND "menuItemId" <> ALL(@keep::text[]);

-- name: AddMenuItems :exec
INSERT INTO "CatalogueMenuItem" ("menuId", "menuItemId", "merchantId", "createdAt")
SELECT @menu_id, unnest(@item_ids::text[]), @merchant_id, @now ON CONFLICT DO NOTHING;

-- name: ClearMenuOutlets :exec
DELETE FROM "CatalogueMenuOutlet" WHERE "menuId" = @menu_id AND "outletId" <> ALL(@keep::text[]);

-- name: SetMenuOutlet :exec
-- always_on NULL: the schedule of the menu itself applies here.
INSERT INTO "CatalogueMenuOutlet" ("menuId", "outletId", "merchantId", "alwaysOn", "createdAt", "updatedAt")
VALUES (@menu_id, @outlet_id, @merchant_id, sqlc.narg(always_on), @now, @now)
ON CONFLICT ("menuId", "outletId") DO UPDATE SET "alwaysOn" = EXCLUDED."alwaysOn", "updatedAt" = EXCLUDED."updatedAt";

-- name: ClearMenuWindows :exec
DELETE FROM "CatalogueMenuWindow" WHERE "menuId" = @menu_id;

-- name: ClearMenuDates :exec
DELETE FROM "CatalogueMenuDate" WHERE "menuId" = @menu_id;

-- name: AddMenuWindow :exec
INSERT INTO "CatalogueMenuWindow" ("menuId", "outletId", "dayOfWeek", "openTime", "closeTime") VALUES (@menu_id, sqlc.narg(outlet_id), @day_of_week, @open_time, @close_time);

-- name: AddMenuDate :exec
-- Without times: not served that day.
INSERT INTO "CatalogueMenuDate" ("menuId", "outletId", "date", "openTime", "closeTime") VALUES (@menu_id, sqlc.narg(outlet_id), @day::date, sqlc.narg(open_time), sqlc.narg(close_time));

-- name: AdminMenus :many
SELECT x."id", m."id" AS "merchantId", m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM "CatalogueMenu" x JOIN "MerchantAccount" m ON m."id" = x."merchantId"
WHERE m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" o WHERE o."menuId" = x."id" AND o."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@id::text = '' OR x."id" = @id)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@outlet_id::text = '' OR EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" o WHERE o."menuId" = x."id" AND o."outletId" = @outlet_id))
  AND (@status::text = '' OR x."status"::text = @status)
  AND (@search::text = '' OR x."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%')
ORDER BY x."updatedAt" DESC, x."id"
LIMIT @page_size OFFSET @page_offset;
