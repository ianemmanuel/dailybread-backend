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

-- name: MerchantProfileFacts :many
-- What outlets inherit. The primary cuisine is a cuisine of the profile even
-- when it was not listed among them.
SELECT p."merchantAccountId" AS "merchantId", p."displayName", p."tagline", p."description", p."publicEmail", p."publicPhone",
       p."logoStorageKey", p."coverStorageKey",
       ARRAY(SELECT c."businessCategoryId" FROM "MerchantProfileBusinessCategory" c WHERE c."merchantProfileId" = p."id" ORDER BY 1)::text[] AS "categoryIds",
       ARRAY(SELECT c."cuisineId" FROM "MerchantProfileCuisine" c WHERE c."merchantProfileId" = p."id"
             UNION SELECT p."primaryCuisineId" WHERE p."primaryCuisineId" IS NOT NULL ORDER BY 1)::text[] AS "cuisineIds"
FROM "MerchantProfile" p
WHERE p."merchantAccountId" = ANY(@merchant_ids::text[]);

-- name: OutletProfilesOf :many
SELECT "outletId", "displayName", "tagline", "description", "publicEmail", "publicPhone", "logoStorageKey", "coverStorageKey", "updatedAt"
FROM "OutletProfile" WHERE "outletId" = ANY(@outlet_ids::text[]);

-- name: OutletCategoryOverrides :many
SELECT "outletId", "businessCategoryId", "mode"::text AS "mode" FROM "OutletProfileBusinessCategory"
WHERE "outletId" = ANY(@outlet_ids::text[]) ORDER BY "outletId", "businessCategoryId";

-- name: OutletCuisineOverrides :many
SELECT "outletId", "cuisineId", "mode"::text AS "mode" FROM "OutletProfileCuisine"
WHERE "outletId" = ANY(@outlet_ids::text[]) ORDER BY "outletId", "cuisineId";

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
-- Of the ids, those that are ACTIVE and enabled in the country, as for the
-- merchant's own profile.
SELECT c."id" FROM "Cuisine" c
WHERE c."id" = ANY(@ids::text[]) AND c."status" = 'ACTIVE' AND c."deletedAt" IS NULL
  AND EXISTS (SELECT 1 FROM "CuisineCountry" k WHERE k."cuisineId" = c."id" AND k."countryId" = @country_id AND k."status" = 'ACTIVE');

-- name: OutletProfileForScreening :one
-- What an outlet says of itself in place of its merchant, and whether its name
-- is another merchant's public name in the country.
SELECT p."displayName", p."tagline", p."description",
       EXISTS (SELECT 1 FROM "MerchantProfile" x
               JOIN "MerchantAccount" xa ON xa."id" = x."merchantAccountId"
               JOIN "MerchantAccount" me ON me."id" = p."merchantId"
               WHERE lower(x."displayName") = lower(p."displayName") AND xa."id" <> me."id" AND xa."countryId" = me."countryId") AS "nameTaken"
FROM "OutletProfile" p WHERE p."outletId" = @outlet_id;

-- name: SetOutletReview :execrows
UPDATE "Outlet"
SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = @flagged_at, "rejectionReason" = NULL, "updatedAt" = @now
WHERE "id" = @id;

-- name: ProfileMediaInUse :many
-- Of the keys, those the merchant's profile or any of its outlets' still show.
SELECT k::text FROM unnest(@keys::text[]) AS k
WHERE EXISTS (SELECT 1 FROM "MerchantProfile" p WHERE p."merchantAccountId" = @merchant_id AND k IN (p."logoStorageKey", p."coverStorageKey"))
   OR EXISTS (SELECT 1 FROM "OutletProfile" o WHERE o."merchantId" = @merchant_id AND k IN (o."logoStorageKey", o."coverStorageKey"));

-- name: TaxonomyNames :many
SELECT "id", "name" FROM "BusinessCategory" WHERE "id" = ANY(@ids::text[])
UNION ALL
SELECT "id", "name" FROM "Cuisine" WHERE "id" = ANY(@ids::text[]);
