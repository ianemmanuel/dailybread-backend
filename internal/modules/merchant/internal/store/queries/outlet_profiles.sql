-- Outlet profile overrides (merchant PLAN 1.9; architecture §3): an outlet's
-- explicit overrides of its merchant's profile, with inheritance, additions
-- and exclusions.

-- name: OutletForProfile :one
-- The caller's own outlet, locked: its merchant is the access check, so
-- another merchant's outlet reads as missing.
SELECT o."id", o."merchantId", o."status"::text AS "status", m."countryId"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = @outlet_id AND o."merchantId" = @merchant_id AND o."deletedAt" IS NULL
FOR UPDATE OF o;

-- name: OutletForAdminProfile :one
SELECT o."id", o."merchantId", o."status"::text AS "status", m."countryId"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = @outlet_id AND o."deletedAt" IS NULL;

-- name: MerchantProfileFacts :one
-- The merchant's profile values an outlet inherits (no row: nothing to inherit).
SELECT "displayName", "tagline", "description", "publicEmail", "publicPhone",
       "logoStorageKey", "coverStorageKey", "primaryCuisineId"
FROM "MerchantProfile"
WHERE "merchantAccountId" = @merchant_id;

-- name: MerchantBusinessCategoryIDs :many
SELECT pbc."businessCategoryId"
FROM "MerchantProfileBusinessCategory" pbc
JOIN "MerchantProfile" p ON p."id" = pbc."merchantProfileId"
WHERE p."merchantAccountId" = @merchant_id
ORDER BY pbc."businessCategoryId";

-- name: OutletProfileByOutlet :one
SELECT "outletId", "displayName", "tagline", "description", "publicEmail", "publicPhone",
       "logoStorageKey", "coverStorageKey", "createdAt", "updatedAt"
FROM "OutletProfile"
WHERE "outletId" = @outlet_id;

-- name: OutletCategoryOverrides :many
SELECT "businessCategoryId", "mode"::text AS "mode"
FROM "OutletProfileBusinessCategory"
WHERE "outletId" = @outlet_id
ORDER BY "businessCategoryId";

-- name: OutletCuisineOverrides :many
SELECT "cuisineId", "mode"::text AS "mode"
FROM "OutletProfileCuisine"
WHERE "outletId" = @outlet_id
ORDER BY "cuisineId";

-- name: InsertOutletProfile :exec
INSERT INTO "OutletProfile" ("outletId", "merchantId", "displayName", "tagline", "description", "publicEmail",
                             "publicPhone", "logoStorageKey", "coverStorageKey", "createdAt", "updatedAt")
VALUES (@outlet_id, @merchant_id, @display_name, @tagline, @description, @public_email,
        @public_phone, @logo_storage_key, @cover_storage_key, @now, @now);

-- name: UpdateOutletProfile :execrows
-- Conditional on the version the caller read (optimistic lock).
UPDATE "OutletProfile"
SET "displayName" = @display_name, "tagline" = @tagline, "description" = @description,
    "publicEmail" = @public_email, "publicPhone" = @public_phone,
    "logoStorageKey" = @logo_storage_key, "coverStorageKey" = @cover_storage_key, "updatedAt" = @now
WHERE "outletId" = @outlet_id AND "updatedAt" = @expected;

-- name: ClearOutletCategoryOverrides :exec
DELETE FROM "OutletProfileBusinessCategory" WHERE "outletId" = @outlet_id;

-- name: ClearOutletCuisineOverrides :exec
DELETE FROM "OutletProfileCuisine" WHERE "outletId" = @outlet_id;

-- name: InsertOutletCategoryOverrides :exec
INSERT INTO "OutletProfileBusinessCategory" ("outletId", "businessCategoryId", "mode")
SELECT @outlet_id, x, @mode
FROM unnest(@category_ids::text[]) AS x;

-- name: InsertOutletCuisineOverrides :exec
INSERT INTO "OutletProfileCuisine" ("outletId", "cuisineId", "mode")
SELECT @outlet_id, x, @mode
FROM unnest(@cuisine_ids::text[]) AS x;

-- name: UsableBusinessCategories :many
-- Of the ids, those that are ACTIVE and enabled in the country.
SELECT bc."id"
FROM "BusinessCategory" bc
JOIN "BusinessCategoryCountry" bcc ON bcc."businessCategoryId" = bc."id"
WHERE bc."id" = ANY(@ids::text[]) AND bc."status" = 'ACTIVE'
  AND bcc."countryId" = @country_id AND bcc."status" = 'ACTIVE';

-- name: UsableCuisines :many
SELECT "id" FROM "Cuisine"
WHERE "id" = ANY(@ids::text[]) AND "status" = 'ACTIVE' AND "deletedAt" IS NULL;
