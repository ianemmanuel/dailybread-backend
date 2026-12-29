-- What an outlet trades on that is Merchant Management's own (packages trading
-- and readiness; merchant PLAN Part 4). Where it sits, its clearance, its
-- merchant's finances and what it sells are asked of their owners.

-- name: TradingOutlets :many
-- Facts, not a verdict: package trading decides. The override is the open
-- record, which may have lapsed.
SELECT o."id", o."merchantId", o."name", o."status"::text AS "status", o."reviewStatus"::text AS "reviewStatus", o."clearanceStatus"::text AS "clearanceStatus",
       o."latitude", o."longitude", o."cityId", o."operatingFormatId", o."inheritsOperatingHours", o."merchantDisabledAt", o."temporarilyClosedUntil",
       m."status"::text AS "merchantStatus", m."countryId", m."merchantTypeId", COALESCE(p."reviewStatus"::text, '')::text AS "profileReview",
       EXISTS (SELECT 1 FROM "OutletSuspension" s WHERE s."outletId" = o."id" AND s."liftedAt" IS NULL AND s."source" = 'PLATFORM') AS "platformSuspended",
       EXISTS (SELECT 1 FROM "OutletSuspension" s WHERE s."outletId" = o."id" AND s."liftedAt" IS NULL AND s."source" = 'COMPLIANCE') AS "complianceSuspended",
       COALESCE(v."mode"::text, '')::text AS "overrideMode", v."startsAt" AS "overrideStartsAt", v."endsAt" AS "overrideEndsAt", COALESCE(v."untilBoundary", false)::bool AS "overrideUntilBoundary", v."reason" AS "overrideReason"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
LEFT JOIN "MerchantProfile" p ON p."merchantAccountId" = m."id"
LEFT JOIN "OutletAvailabilityOverride" v ON v."outletId" = o."id" AND v."endedAt" IS NULL
WHERE o."id" = ANY(@ids::text[]) AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL;

-- name: OutletPlaces :many
-- Where a merchant's outlets are, to find the clock of each.
SELECT o."id", o."latitude", o."longitude", m."countryId" FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."merchantId" = @merchant_id AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL ORDER BY o."id";

-- name: SellableCandidates :many
-- The outlets that may be sellable by what is stored here: of one country, or
-- in a box of coordinates. Everything this leaves out, trading would refuse.
SELECT o."id"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
JOIN "MerchantProfile" p ON p."merchantAccountId" = m."id"
WHERE o."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND o."status" = 'ACTIVE' AND m."status" = 'ACTIVE' AND o."clearanceStatus" = 'CLEARED'
  AND o."reviewStatus" IN ('AUTO_APPROVED', 'MANUALLY_APPROVED') AND p."reviewStatus" IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(min_lat)::float8 IS NULL OR o."latitude" BETWEEN sqlc.narg(min_lat)::float8 AND @max_lat::float8 AND o."longitude" BETWEEN @min_lng::float8 AND @max_lng::float8)
ORDER BY o."id"
LIMIT @most;

-- name: OutletDays :many
-- Each outlet's own standing week. DISTINCT ON: weeks written before the
-- Go backend owned them could hold a day twice; the latest stands.
SELECT DISTINCT ON ("outletId", "dayOfWeek") "outletId", "dayOfWeek"::text AS "dayOfWeek", "openTime", "closeTime", "isClosed"
FROM "OutletOperatingHours"
WHERE "outletId" = ANY(@outlet_ids::text[]) AND "isActive" AND "validFrom" IS NULL
ORDER BY "outletId", "dayOfWeek", "updatedAt" DESC, "id";

-- name: MerchantDays :many
SELECT "merchantId", "dayOfWeek"::text AS "dayOfWeek", "openTime", "closeTime", "isClosed"
FROM "MerchantOperatingHours"
WHERE "merchantId" = ANY(@merchant_ids::text[]) AND "isActive"
ORDER BY "merchantId", "dayOfWeek";

-- name: PendingOutletPage :many
SELECT "id" FROM "Outlet" WHERE "status" = 'PENDING_ACTIVATION' AND "deletedAt" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: PendingOutletsOfMerchant :many
SELECT "id" FROM "Outlet" WHERE "merchantId" = @merchant_id AND "status" = 'PENDING_ACTIVATION' AND "deletedAt" IS NULL ORDER BY "id" LIMIT 50;

-- name: OutletStatusOf :one
SELECT "status"::text FROM "Outlet" WHERE "id" = @id AND "deletedAt" IS NULL;

-- name: OutletPages :many
-- What an outlet's own page shows beside its profile, and what it charges and asks
-- for: public, whoever reads it. Whether it may be shown is package trading's.
SELECT o."id", o."addressLine1", o."neighborhood", o."phone", o."ratings", o."totalReviews", o."isFeatured", o."deliveryRadius", o."deliveryFeeMinor", o."minimumOrderMinor",
       ARRAY(SELECT t."dietaryTagId" FROM "MerchantProfileDietaryTag" t JOIN "MerchantProfile" p ON p."id" = t."merchantProfileId" WHERE p."merchantAccountId" = o."merchantId" ORDER BY 1)::text[] AS "dietaryTagIds"
FROM "Outlet" o WHERE o."id" = ANY(@ids::text[]) AND o."deletedAt" IS NULL;
