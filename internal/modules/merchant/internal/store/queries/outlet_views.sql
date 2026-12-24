-- The outlets the merchant app and the ERP list and show (package views;
-- merchant PLAN 4.9). What an outlet may do now is package trading's.

-- name: OutletPage :many
-- Both lists: the merchant's (its own outlets, a restricted member's among
-- them) and the ERP's (every merchant's in scope). An empty filter is any.
SELECT o."id", count(*) OVER () AS "total"
FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (@merchant_id::text = '' OR o."merchantId" = @merchant_id)
  AND (sqlc.narg(outlet_ids)::text[] IS NULL OR o."id" = ANY(sqlc.narg(outlet_ids)::text[]))
  AND (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@city_id::text = '' OR o."cityId" = @city_id)
  AND (@review_status::text = '' OR o."reviewStatus"::text = @review_status)
  AND (@status::text = '' OR o."status"::text = @status)
  AND (NOT @by_compliance::bool OR EXISTS (SELECT 1 FROM "OutletSuspension" s WHERE s."outletId" = o."id" AND s."liftedAt" IS NULL AND s."source" = 'COMPLIANCE'))
  AND (@search::text = '' OR strpos(lower(o."name"), lower(@search)) > 0
       OR (@merchant_id::text <> '' AND strpos(lower(o."addressLine1"), lower(@search)) > 0)
       OR (@merchant_id::text = '' AND strpos(lower(m."legalBusinessName"), lower(@search)) > 0))
ORDER BY CASE WHEN @flagged_first::bool THEN o."flaggedAt" END DESC NULLS LAST,
         CASE WHEN @flagged_first::bool THEN o."createdAt" END DESC,
         o."isMainOutlet" DESC, o."createdAt", o."id"
LIMIT @page_size OFFSET @page_offset;

-- name: OutletCounts :one
-- The ERP's cards: the whole scope, whatever the list is filtered by.
SELECT count(*) FILTER (WHERE o."reviewStatus" = 'FLAGGED') AS "flagged",
       count(*) FILTER (WHERE o."status" = 'SUSPENDED') AS "suspended",
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM "OutletSuspension" s WHERE s."outletId" = o."id" AND s."liftedAt" IS NULL AND s."source" = 'COMPLIANCE')) AS "byCompliance",
       count(*) FILTER (WHERE o."status" = 'DECOMMISSIONED') AS "decommissioned",
       count(*) FILTER (WHERE o."clearanceStatus" = 'PENDING_DOCUMENTS') AS "pendingDocuments"
FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."deletedAt" IS NULL AND m."deletedAt" IS NULL
  AND (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: OutletRecords :many
SELECT o."id", o."merchantId", m."legalBusinessName", m."countryId", o."cityId", c."name" AS "cityName", o."name", o."slug", o."avatar", o."bio",
       o."addressLine1", o."addressLine2", o."neighborhood", o."postalCode", o."latitude", o."longitude", o."deliveryRadius",
       o."deliveryFeeMinor", o."minimumOrderMinor", o."phone", o."email", o."isMainOutlet", o."ratings", o."totalReviews",
       o."status"::text AS "status", o."reviewStatus"::text AS "reviewStatus", o."clearanceStatus"::text AS "clearanceStatus",
       o."flagReasons", o."flaggedAt", o."rejectionReason", o."adminSuspendedAt", o."adminSuspendUntil", o."adminSuspensionReason",
       o."decommissionedAt", o."decommissionReason", o."activatedAt", o."activatedByAdminId", o."createdAt", o."updatedAt"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
JOIN "City" c ON c."id" = o."cityId"
WHERE o."id" = ANY(@ids::text[]) AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL;

-- name: OutletCitiesOf :many
SELECT DISTINCT c."id", c."name"
FROM "Outlet" o JOIN "City" c ON c."id" = o."cityId"
WHERE o."merchantId" = @merchant_id AND o."deletedAt" IS NULL
  AND (sqlc.narg(outlet_ids)::text[] IS NULL OR o."id" = ANY(sqlc.narg(outlet_ids)::text[]))
ORDER BY c."name", c."id";

-- name: CuisineNames :many
SELECT "id", "slug", "name" FROM "Cuisine" WHERE "id" = ANY(@ids::text[]) ORDER BY "name", "id";
