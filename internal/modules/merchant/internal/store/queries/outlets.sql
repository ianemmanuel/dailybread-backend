-- What Merchant Management gives Geography about its own merchants and
-- outlets (geography slice 9; Go ADR-0003 §5.1, decision 7). Read only.

-- name: MerchantCountry :one
SELECT "countryId" FROM "MerchantAccount" WHERE "id" = @id;

-- name: OutletLocations :many
-- Every outlet that is not deleted, of a merchant registered in one of the
-- countries, with its point.
SELECT o."id", o."name", o."merchantId", m."legalBusinessName" AS "merchantName",
       m."countryId", o."cityId", o."latitude", o."longitude"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE m."countryId" = ANY(@country_ids::text[]) AND o."deletedAt" IS NULL
ORDER BY o."id";

-- name: OutletCountsByCity :many
-- Non-deleted outlets per city (geography slice 11: the ERP's city list and
-- leaderboard). Geography passes the city ids it lists and never reads "Outlet".
SELECT "cityId", count(*)::int AS "total"
FROM "Outlet"
WHERE "cityId" = ANY(@city_ids::text[]) AND "deletedAt" IS NULL
GROUP BY "cityId";

-- name: OutletStatusCountsForCity :many
-- A city's non-deleted outlets by admin status (the ERP's city snapshot).
SELECT "adminStatus"::text AS "adminStatus", count(*)::int AS "total"
FROM "Outlet"
WHERE "cityId" = @city_id AND "deletedAt" IS NULL
GROUP BY "adminStatus";
