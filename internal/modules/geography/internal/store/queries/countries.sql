-- The country reads (Go ADR-0003 slice 3): C1, C3 and P7. Each is the
-- statement Prisma sends for the Express service it ports
-- (admin.country.service.ts, meta/controllers/countries).
--
-- Scope (iam.ScopeArgs): GLOBAL sees every country; a COUNTRY scope its
-- country; a CITY scope the country its city belongs to (decision 9: identity
-- fields only; the handler leaves out counts and the checklist).

-- name: CountryPage :many
-- C1 with a non-negative take: name ASC, OFFSET skip, LIMIT take.
SELECT c."id", c."name", c."slug", c."code", c."currency", c."phoneCode", c."timezones",
       c."status"::text AS "status", c."createdAt", c."readyForMerchantOnboarding", c."readyForCustomerOperations"
FROM "Country" c
WHERE (sqlc.narg(status)::text IS NULL OR c."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR c."name" ILIKE '%' || sqlc.narg(search)::text || '%')
  AND (@scope_global::boolean
       OR c."id" = ANY(@scope_country_ids::text[])
       OR EXISTS (SELECT 1 FROM "City" ci WHERE ci."countryId" = c."id" AND ci."id" = ANY(@scope_city_ids::text[])))
ORDER BY c."name" ASC
OFFSET @skip::bigint LIMIT @take::bigint;

-- name: CountryPageFromEnd :many
-- C1 with a negative take: Prisma reads backwards (name DESC, OFFSET skip,
-- LIMIT -take) and returns the rows in ascending order again; the caller
-- reverses them.
SELECT c."id", c."name", c."slug", c."code", c."currency", c."phoneCode", c."timezones",
       c."status"::text AS "status", c."createdAt", c."readyForMerchantOnboarding", c."readyForCustomerOperations"
FROM "Country" c
WHERE (sqlc.narg(status)::text IS NULL OR c."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR c."name" ILIKE '%' || sqlc.narg(search)::text || '%')
  AND (@scope_global::boolean
       OR c."id" = ANY(@scope_country_ids::text[])
       OR EXISTS (SELECT 1 FROM "City" ci WHERE ci."countryId" = c."id" AND ci."id" = ANY(@scope_city_ids::text[])))
ORDER BY c."name" DESC
OFFSET @skip::bigint LIMIT @take::bigint;

-- name: CountryCount :one
SELECT count(*)::int
FROM "Country" c
WHERE (sqlc.narg(status)::text IS NULL OR c."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR c."name" ILIKE '%' || sqlc.narg(search)::text || '%')
  AND (@scope_global::boolean
       OR c."id" = ANY(@scope_country_ids::text[])
       OR EXISTS (SELECT 1 FROM "City" ci WHERE ci."countryId" = c."id" AND ci."id" = ANY(@scope_city_ids::text[])));

-- name: CityCounts :many
-- Per country: every City row (Country._count of cities) and the ACTIVE ones
-- (the launch checklist's cityCount).
SELECT "countryId", count(*)::int AS "total",
       (count(*) FILTER (WHERE "status" = 'ACTIVE'))::int AS "active"
FROM "City"
WHERE "countryId" = ANY(@country_ids::text[])
GROUP BY "countryId";

-- name: CountryByRef :one
-- C3's resolveCountryId + findUnique, inside the scope: unknown and out of
-- scope are the same "no row" (G-5). by_id picks the uuid branch, as
-- UUID_RE does in Express.
SELECT c."id", c."name", c."code", c."slug", c."currency", c."currencySymbol", c."currencyCode", c."phoneCode",
       c."timezones", c."status"::text AS "status", c."createdByAdminId", c."createdAt", c."updatedAt",
       c."readyForMerchantOnboarding", c."merchantOnboardingReadyAt", c."merchantOnboardingReadyById",
       c."readyForCustomerOperations", c."customerOperationsReadyAt", c."customerOperationsReadyById",
       c."outletInspectionPolicy"::text AS "outletInspectionPolicy"
FROM "Country" c
WHERE (CASE WHEN @by_id::boolean THEN c."id" = @ref::text ELSE c."slug" = @ref::text END)
  AND (@scope_global::boolean
       OR c."id" = ANY(@scope_country_ids::text[])
       OR EXISTS (SELECT 1 FROM "City" ci WHERE ci."countryId" = c."id" AND ci."id" = ANY(@scope_city_ids::text[])))
LIMIT 1;

-- name: CountryCities :many
-- C3's cities: name ASC, narrowed to a CITY scope's city (empty = every city).
SELECT "id", "name", "slug", "code", "timezone", "status"::text AS "status", "latitude", "longitude",
       "osmId", "boundarySource", "boundarySetAt", "boundingBox"
FROM "City"
WHERE "countryId" = @country_id
  AND (cardinality(@only_city_ids::text[]) = 0 OR "id" = ANY(@only_city_ids::text[]))
ORDER BY "name" ASC;

-- name: OnboardingCountries :many
-- P7: ACTIVE countries among those Merchant Management says offer a merchant
-- type, name ASC.
SELECT "id", "name", "code", "currency", "phoneCode", "currencySymbol"
FROM "Country"
WHERE "status" = 'ACTIVE' AND "id" = ANY(@country_ids::text[])
ORDER BY "name" ASC;
