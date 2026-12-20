-- The merchant profile (merchant PLAN 1.7): the public brand a merchant shows
-- customers. Merchant is its only writer; Express keeps the stale-flag sweep's
-- staleNotifiedAt column (documented split) and every read.

-- name: MerchantForProfile :one
SELECT "id", "status"::text AS "status", "countryId", "legalBusinessName"
FROM "MerchantAccount"
WHERE "id" = @merchant_id AND "deletedAt" IS NULL;

-- name: MerchantProfileLocked :one
-- The merchant's profile row, locked for a save.
SELECT * FROM "MerchantProfile" WHERE "merchantAccountId" = @merchant_id FOR UPDATE;

-- name: MerchantProfileByMerchant :one
SELECT * FROM "MerchantProfile" WHERE "merchantAccountId" = @merchant_id;

-- name: InsertMerchantProfile :one
INSERT INTO "MerchantProfile" ("merchantAccountId", "displayName", "tagline", "description", "story", "logoStorageKey",
    "coverStorageKey", "publicEmail", "publicPhone", "website", "socialLinks", "primaryCuisineId", "foundedYear",
    "reviewStatus", "flagReasons", "flagDetails", "flaggedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @display_name, @tagline, @description, @story, @logo_storage_key, @cover_storage_key,
    @public_email, @public_phone, @website, @social_links, @primary_cuisine_id, @founded_year,
    @review_status::"ProfileReviewStatus", @flag_reasons::text[], @flag_details, @flagged_at, @now, @now)
RETURNING "id";

-- name: UpdateMerchantProfile :exec
UPDATE "MerchantProfile"
SET "displayName" = @display_name, "tagline" = @tagline, "description" = @description, "story" = @story,
    "logoStorageKey" = @logo_storage_key, "coverStorageKey" = @cover_storage_key, "publicEmail" = @public_email,
    "publicPhone" = @public_phone, "website" = @website, "socialLinks" = @social_links,
    "primaryCuisineId" = @primary_cuisine_id, "foundedYear" = @founded_year,
    "reviewStatus" = @review_status::"ProfileReviewStatus", "flagReasons" = @flag_reasons::text[],
    "flagDetails" = @flag_details, "flaggedAt" = @flagged_at, "rejectionReason" = @rejection_reason,
    "staleNotifiedAt" = @stale_notified_at, "updatedAt" = @now
WHERE "id" = @id;

-- name: ClearProfileCuisines :exec
DELETE FROM "MerchantProfileCuisine" WHERE "merchantProfileId" = @profile_id;

-- name: ClearProfileDietaryTags :exec
DELETE FROM "MerchantProfileDietaryTag" WHERE "merchantProfileId" = @profile_id;

-- name: ClearProfileBusinessCategories :exec
DELETE FROM "MerchantProfileBusinessCategory" WHERE "merchantProfileId" = @profile_id;

-- name: InsertProfileCuisines :exec
INSERT INTO "MerchantProfileCuisine" ("merchantProfileId", "cuisineId")
SELECT @profile_id, x FROM unnest(@ids::text[]) AS x;

-- name: InsertProfileDietaryTags :exec
INSERT INTO "MerchantProfileDietaryTag" ("merchantProfileId", "dietaryTagId")
SELECT @profile_id, x FROM unnest(@ids::text[]) AS x;

-- name: InsertProfileBusinessCategories :exec
INSERT INTO "MerchantProfileBusinessCategory" ("merchantProfileId", "businessCategoryId")
SELECT @profile_id, x FROM unnest(@ids::text[]) AS x;

-- name: ProfileCuisines :many
SELECT c."id", c."slug", c."name", c."description"
FROM "MerchantProfileCuisine" pc JOIN "Cuisine" c ON c."id" = pc."cuisineId"
WHERE pc."merchantProfileId" = @profile_id
ORDER BY c."name", c."id";

-- name: ProfileDietaryTags :many
SELECT t."id", t."slug", t."name", t."description"
FROM "MerchantProfileDietaryTag" pt JOIN "DietaryTag" t ON t."id" = pt."dietaryTagId"
WHERE pt."merchantProfileId" = @profile_id
ORDER BY t."name", t."id";

-- name: ProfileBusinessCategoryIDs :many
SELECT "businessCategoryId" FROM "MerchantProfileBusinessCategory"
WHERE "merchantProfileId" = @profile_id ORDER BY "businessCategoryId";

-- name: AvailableCuisines :many
-- Active in the catalogue AND switched on for the merchant's country.
SELECT c."id", c."slug", c."name", c."description"
FROM "Cuisine" c
WHERE c."deletedAt" IS NULL AND c."status" = 'ACTIVE'
  AND EXISTS (SELECT 1 FROM "CuisineCountry" k WHERE k."cuisineId" = c."id" AND k."countryId" = @country_id AND k."status" = 'ACTIVE')
ORDER BY c."name", c."id";

-- name: AvailableDietaryTags :many
SELECT t."id", t."slug", t."name", t."description"
FROM "DietaryTag" t
WHERE t."deletedAt" IS NULL AND t."status" = 'ACTIVE'
  AND EXISTS (SELECT 1 FROM "DietaryTagCountry" k WHERE k."dietaryTagId" = t."id" AND k."countryId" = @country_id AND k."status" = 'ACTIVE')
ORDER BY t."name", t."id";

-- name: AvailableBusinessCategories :many
SELECT bc."id", bc."code", bc."name", bc."slug", bc."description"
FROM "BusinessCategory" bc
JOIN "BusinessCategoryCountry" k ON k."businessCategoryId" = bc."id"
WHERE bc."status" = 'ACTIVE' AND k."countryId" = @country_id AND k."status" = 'ACTIVE'
ORDER BY bc."name", bc."id";

-- name: DuplicateDisplayName :one
-- The same public name (any case) on another merchant's profile in the country.
SELECT EXISTS (
    SELECT 1 FROM "MerchantProfile" p JOIN "MerchantAccount" a ON a."id" = p."merchantAccountId"
    WHERE lower(p."displayName") = lower(@display_name) AND p."merchantAccountId" <> @merchant_id AND a."countryId" = @country_id
);

-- name: PublishProfile :exec
UPDATE "MerchantProfile" SET "isPublished" = true, "publishedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: UnpublishProfile :exec
UPDATE "MerchantProfile" SET "isPublished" = false, "updatedAt" = @now WHERE "id" = @id;

-- name: ApproveProfile :exec
UPDATE "MerchantProfile"
SET "reviewStatus" = 'MANUALLY_APPROVED', "reviewedAt" = @now, "reviewedByAdminId" = @admin_id,
    "rejectionReason" = NULL, "updatedAt" = @now
WHERE "id" = @id;

-- name: RejectProfile :exec
-- A rejection force-unpublishes. publishedAt stays when the profile was not
-- live (as in Express); it is cleared only when the rejection takes it down.
UPDATE "MerchantProfile"
SET "reviewStatus" = 'MANUALLY_REJECTED', "reviewedAt" = @now, "reviewedByAdminId" = @admin_id,
    "rejectionReason" = @reason, "isPublished" = false,
    "publishedAt" = CASE WHEN "isPublished" THEN NULL ELSE "publishedAt" END, "updatedAt" = @now
WHERE "id" = @id;

-- name: MerchantCountryForAdmin :one
SELECT "id", "countryId", "legalBusinessName" FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL;

