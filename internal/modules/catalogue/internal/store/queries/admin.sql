-- The ERP's reads (menu PLAN §6.2). Two scope parameters narrow each: "countries"
-- (NULL: every one) and "reach", the outlets of a market admin (NULL: not
-- narrowed by outlet). MerchantAccount, MerchantProfile, Outlet, City and Country
-- are read here only to name and place what is listed (docs/table-ownership.md).

-- name: CountryByRefInScope :one
SELECT "id" FROM "Country"
WHERE ("id" = @ref::text OR "slug" = @ref::text) AND (sqlc.narg(countries)::text[] IS NULL OR "id" = ANY(sqlc.narg(countries)::text[]));

-- name: AdminItems :many
-- Drafts are the merchant's unfinished work: listed only when asked for.
SELECT i."id", i."name", i."description", i."basePriceMinor", i."status"::text AS "status", i."reviewStatus", i."flagReasons", i."flaggedAt", i."rejectionReason",
  i."adminStatus"::text AS "adminStatus", i."isCombo", i."createdAt", i."updatedAt", i."sectionId", COALESCE(s."name", '')::text AS "sectionName",
  m."id" AS "merchantId", m."legalBusinessName", m."countryId"::text AS "countryId",
  COALESCE((SELECT p."imageKey" FROM "MenuItemImage" p WHERE p."menuItemId" = i."id" ORDER BY p."position" LIMIT 1), '')::text AS "imageKey",
  (SELECT count(*) FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."deletedAt" IS NULL)::int AS "outlets",
  count(*) OVER () AS "total"
FROM "MenuItem" i JOIN "MerchantAccount" m ON m."id" = i."merchantId" LEFT JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE i."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@outlet_id::text = '' OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = @outlet_id AND l."deletedAt" IS NULL))
  AND (@review_status::text = '' OR i."reviewStatus"::text = @review_status)
  AND (@admin_status::text = '' OR i."adminStatus"::text = @admin_status)
  AND (@flag_reason::text = '' OR @flag_reason = ANY(i."flagReasons"))
  AND CASE WHEN @status::text = '' THEN i."status" <> 'DRAFT' ELSE i."status"::text = @status END
  AND (@search::text = '' OR i."name" ILIKE '%' || @search || '%' OR i."description" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%')
ORDER BY (i."reviewStatus" = 'FLAGGED') DESC, i."flaggedAt" DESC NULLS LAST, i."updatedAt" DESC, i."id"
LIMIT @page_size OFFSET @page_offset;

-- name: AdminItemCounts :one
SELECT count(*) FILTER (WHERE i."reviewStatus" = 'FLAGGED')::int AS "flagged", count(*) FILTER (WHERE i."reviewStatus" = 'MANUALLY_REJECTED')::int AS "rejected",
  count(*) FILTER (WHERE i."adminStatus" = 'SUSPENDED')::int AS "suspended", count(*) FILTER (WHERE i."adminStatus" = 'BANNED')::int AS "banned"
FROM "MenuItem" i JOIN "MerchantAccount" m ON m."id" = i."merchantId"
WHERE i."deletedAt" IS NULL AND m."deletedAt" IS NULL AND i."status" <> 'DRAFT'
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: AdminItemInScope :one
SELECT sqlc.embed(i), m."legalBusinessName", m."countryId"::text AS "countryId"
FROM "MenuItem" i JOIN "MerchantAccount" m ON m."id" = i."merchantId"
WHERE i."id" = @id AND i."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])));

-- name: AdminItemOutlets :many
SELECT l."id", l."outletId", o."name" AS "outletName", o."addressLine1", COALESCE(c."name", '')::text AS "cityName", o."status"::text AS "outletStatus",
  o."reviewStatus"::text AS "outletReviewStatus", o."clearanceStatus"::text AS "outletClearance", l."isAvailable", l."soldOutUntil", i."basePriceMinor",
  l."priceMinorOverride", l."priceAdjustmentMinor", l."priceAdjustmentBps", l."adminStatus"::text AS "adminStatus", l."adminHiddenAt"
FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId" JOIN "Outlet" o ON o."id" = l."outletId" LEFT JOIN "City" c ON c."id" = o."cityId"
WHERE l."menuItemId" = @item_id AND l."deletedAt" IS NULL ORDER BY o."name", l."id";

-- name: AdminGroups :many
SELECT g."id", g."flaggedAt", m."id" AS "merchantId", m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM "ModifierGroup" g JOIN "MerchantAccount" m ON m."id" = g."merchantId"
WHERE g."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "MenuItemModifierGroup" x JOIN "Meal" l ON l."menuItemId" = x."menuItemId"
    JOIN "MenuItem" i ON i."id" = x."menuItemId" AND i."deletedAt" IS NULL WHERE x."groupId" = g."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@id::text = '' OR g."id" = @id)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@review_status::text = '' OR g."reviewStatus"::text = @review_status)
  AND (@search::text = '' OR g."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%')
ORDER BY (g."reviewStatus" = 'FLAGGED') DESC, g."flaggedAt" DESC NULLS LAST, g."updatedAt" DESC, g."id"
LIMIT @page_size OFFSET @page_offset;

-- name: AdminGroupCounts :one
SELECT count(*) FILTER (WHERE g."reviewStatus" = 'FLAGGED')::int AS "flagged", count(*) FILTER (WHERE g."reviewStatus" = 'MANUALLY_REJECTED')::int AS "rejected"
FROM "ModifierGroup" g JOIN "MerchantAccount" m ON m."id" = g."merchantId"
WHERE g."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "MenuItemModifierGroup" x JOIN "Meal" l ON l."menuItemId" = x."menuItemId"
    JOIN "MenuItem" i ON i."id" = x."menuItemId" AND i."deletedAt" IS NULL WHERE x."groupId" = g."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: AdminAddOns :many
SELECT a."id", a."flaggedAt", m."id" AS "merchantId", m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM "AddOn" a JOIN "MerchantAccount" m ON m."id" = a."merchantId"
WHERE m."deletedAt" IS NULL AND (a."archivedAt" IS NULL OR @id::text <> '')
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "ModifierOption" o JOIN "ModifierGroup" g ON g."id" = o."groupId" AND g."deletedAt" IS NULL
    JOIN "MenuItemModifierGroup" x ON x."groupId" = g."id" JOIN "MenuItem" i ON i."id" = x."menuItemId" AND i."deletedAt" IS NULL JOIN "Meal" l ON l."menuItemId" = i."id"
    WHERE o."addOnId" = a."id" AND o."deletedAt" IS NULL AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@id::text = '' OR a."id" = @id)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@review_status::text = '' OR a."reviewStatus"::text = @review_status)
  AND (@search::text = '' OR a."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%')
ORDER BY (a."reviewStatus" = 'FLAGGED') DESC, a."flaggedAt" DESC NULLS LAST, a."updatedAt" DESC, a."id"
LIMIT @page_size OFFSET @page_offset;

-- name: AdminAddOnCounts :one
SELECT count(*) FILTER (WHERE a."reviewStatus" = 'FLAGGED')::int AS "flagged", count(*) FILTER (WHERE a."reviewStatus" = 'MANUALLY_REJECTED')::int AS "rejected"
FROM "AddOn" a JOIN "MerchantAccount" m ON m."id" = a."merchantId"
WHERE m."deletedAt" IS NULL AND a."archivedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "ModifierOption" o JOIN "ModifierGroup" g ON g."id" = o."groupId" AND g."deletedAt" IS NULL
    JOIN "MenuItemModifierGroup" x ON x."groupId" = g."id" JOIN "MenuItem" i ON i."id" = x."menuItemId" AND i."deletedAt" IS NULL JOIN "Meal" l ON l."menuItemId" = i."id"
    WHERE o."addOnId" = a."id" AND o."deletedAt" IS NULL AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: AdminOfferings :many
SELECT sqlc.embed(l), i."name" AS "itemName", i."basePriceMinor", i."status"::text AS "itemStatus", i."deletedAt" AS "itemDeletedAt", i."adminStatus"::text AS "itemAdminStatus",
  i."reviewStatus" AS "itemReview", i."isCombo",
  COALESCE((SELECT p."imageKey" FROM "MenuItemImage" p WHERE p."menuItemId" = i."id" ORDER BY p."position" LIMIT 1), '')::text AS "imageKey",
  EXISTS (SELECT 1 FROM "MenuItemModifierGroup" x JOIN "ModifierGroup" g ON g."id" = x."groupId"
    WHERE x."menuItemId" = i."id" AND g."deletedAt" IS NULL AND g."reviewStatus" NOT IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')) AS "groupUnsolved",
  o."name" AS "outletName", o."deletedAt" AS "outletDeletedAt", o."cityId", COALESCE(c."name", '')::text AS "cityName", o."addressLine1", o."neighborhood",
  o."status"::text AS "outletStatus", o."reviewStatus"::text AS "outletReviewStatus", o."clearanceStatus"::text AS "outletClearance",
  m."id" AS "merchantId", m."legalBusinessName", COALESCE(p."displayName", '')::text AS "displayName", m."countryId"::text AS "countryId", n."name" AS "countryName",
  count(*) OVER () AS "total"
FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId" JOIN "Outlet" o ON o."id" = l."outletId" JOIN "MerchantAccount" m ON m."id" = o."merchantId"
  JOIN "Country" n ON n."id" = m."countryId" LEFT JOIN "MerchantProfile" p ON p."merchantAccountId" = m."id" LEFT JOIN "City" c ON c."id" = o."cityId"
WHERE m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR l."outletId" = ANY(sqlc.narg(reach)::text[]))
  AND (@id::text = '' OR l."id" = @id)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@outlet_id::text = '' OR l."outletId" = @outlet_id)
  AND CASE @state::text
    WHEN 'all' THEN true
    WHEN 'removed' THEN l."deletedAt" IS NOT NULL OR i."deletedAt" IS NOT NULL OR o."deletedAt" IS NOT NULL
    ELSE l."deletedAt" IS NULL AND i."deletedAt" IS NULL AND o."deletedAt" IS NULL AND CASE @state::text
      WHEN 'available' THEN (l."isAvailable" OR l."soldOutUntil" <= @now::timestamp) AND i."status" = 'ACTIVE'
      WHEN 'unavailable' THEN NOT l."isAvailable" AND (l."soldOutUntil" IS NULL OR l."soldOutUntil" > @now::timestamp)
      WHEN 'draft' THEN i."status" = 'DRAFT'
      WHEN 'archived' THEN i."status" = 'ARCHIVED'
      ELSE true END
    END
  AND CASE @control::text
    WHEN 'none' THEN l."adminStatus" = 'ACTIVE' AND l."adminHiddenAt" IS NULL
    WHEN 'hidden' THEN l."adminHiddenAt" IS NOT NULL
    WHEN 'suspended' THEN l."adminStatus" = 'SUSPENDED'
    ELSE true END
  AND (@search::text = '' OR i."name" ILIKE '%' || @search || '%' OR o."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%'
    OR p."displayName" ILIKE '%' || @search || '%')
ORDER BY l."updatedAt" DESC, l."id"
LIMIT @page_size OFFSET @page_offset;

-- name: AdminOfferingCounts :one
SELECT count(*)::int AS "current", count(*) FILTER (WHERE NOT l."isAvailable" AND (l."soldOutUntil" IS NULL OR l."soldOutUntil" > @now::timestamp))::int AS "unavailable",
  count(*) FILTER (WHERE l."adminHiddenAt" IS NOT NULL)::int AS "hidden", count(*) FILTER (WHERE l."adminStatus" = 'SUSPENDED')::int AS "suspended"
FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId" JOIN "Outlet" o ON o."id" = l."outletId" JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE m."deletedAt" IS NULL AND l."deletedAt" IS NULL AND i."deletedAt" IS NULL AND o."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR l."outletId" = ANY(sqlc.narg(reach)::text[]))
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: OfferingHistory :many
-- One actor's side of an offering's history: decisions by admins, or the
-- merchant's own changes. Apart, so that a kitchen's sold-out changes never push
-- the decisions out.
SELECT "id", "action", "changes", "metadata", "createdAt", COALESCE("adminUserId", '')::text AS "adminId", COALESCE("merchantUserId", '')::text AS "merchantUserId"
FROM "AuditLog"
WHERE "entityType" = 'Meal' AND "entityId" = @id::text AND CASE WHEN @by_admin::boolean THEN "merchantUserId" IS NULL ELSE "merchantUserId" IS NOT NULL END
ORDER BY "createdAt" DESC, "id" LIMIT 20;
