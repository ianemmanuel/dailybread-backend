-- What Merchant Management gives Geography about its own merchants and
-- outlets (geography slice 9; Go ADR-0003 §5.1, decision 7). Read only.

-- name: MerchantCountry :one
SELECT "countryId" FROM "MerchantAccount" WHERE "id" = @id;

-- name: OutletLocations :many
-- Every outlet that is not deleted or decommissioned (merchant PLAN 1.8), of
-- a merchant registered in one of the countries, with its point.
SELECT o."id", o."name", o."merchantId", m."legalBusinessName" AS "merchantName",
       m."countryId", o."cityId", o."latitude", o."longitude"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE m."countryId" = ANY(@country_ids::text[]) AND o."deletedAt" IS NULL AND o."status" <> 'DECOMMISSIONED'
ORDER BY o."id";

-- name: OutletCountsByCity :many
-- Outlets per city that are not deleted or decommissioned (geography slice
-- 11: the ERP's city list and leaderboard). Geography passes the city ids it
-- lists and never reads "Outlet".
SELECT "cityId", count(*)::int AS "total"
FROM "Outlet"
WHERE "cityId" = ANY(@city_ids::text[]) AND "deletedAt" IS NULL AND "status" <> 'DECOMMISSIONED'
GROUP BY "cityId";

-- name: OutletStatusCountsForCity :many
-- A city's non-deleted outlets by lifecycle (the ERP's city snapshot), under
-- the snapshot's keys: ACTIVE; SUSPENDED (a platform suspension, or the
-- interim compliance marker, PLAN G-1(b)); BANNED (= DECOMMISSIONED, the
-- snapshot's existing name); PENDING_ACTIVATION is its own key.
SELECT (CASE
          WHEN "status" = 'DECOMMISSIONED' THEN 'BANNED'
          WHEN "status" = 'SUSPENDED' OR "adminStatus" = 'SUSPENDED_COMPLIANCE' THEN 'SUSPENDED'
          ELSE "status"::text
        END)::text AS "adminStatus", count(*)::int AS "total"
FROM "Outlet"
WHERE "cityId" = @city_id AND "deletedAt" IS NULL
GROUP BY 1;
