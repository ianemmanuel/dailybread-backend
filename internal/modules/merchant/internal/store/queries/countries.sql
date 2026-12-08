-- Reads Geography's country routes need from Merchant Management's tables
-- (merchant accounts and merchant types), through merchant.Module.

-- name: MerchantAccountCounts :many
-- Every MerchantAccount row per country, deleted ones included, as Prisma's
-- Country._count of merchants counts them.
SELECT "countryId", count(*)::int AS "count"
FROM "MerchantAccount"
WHERE "countryId" = ANY(@country_ids::text[])
GROUP BY "countryId";

-- name: MerchantTypeLinkCounts :many
-- Per country: every MerchantTypeCountry row (Country._count of
-- merchantTypes) and the ACTIVE ones (the launch checklist's count).
SELECT "countryId", count(*)::int AS "total",
       (count(*) FILTER (WHERE "status" = 'ACTIVE'))::int AS "active"
FROM "MerchantTypeCountry"
WHERE "countryId" = ANY(@country_ids::text[])
GROUP BY "countryId";

-- name: CountriesOfferingMerchantTypes :many
-- Countries with at least one ACTIVE link to an ACTIVE, undeleted merchant
-- type: what a merchant can apply under there.
SELECT DISTINCT mtc."countryId"
FROM "MerchantTypeCountry" mtc
JOIN "MerchantType" mt ON mt."id" = mtc."merchantTypeId"
WHERE mtc."status" = 'ACTIVE' AND mt."status" = 'ACTIVE' AND mt."deletedAt" IS NULL;

-- name: ActiveMerchantAccountCount :one
-- A country's live merchants as deactivateCountry counts them (status
-- ACTIVE, not deleted): reported, not a gate.
SELECT count(*)::int
FROM "MerchantAccount"
WHERE "countryId" = @country_id AND "status" = 'ACTIVE' AND "deletedAt" IS NULL;
