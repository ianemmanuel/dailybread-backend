-- Country and city facts other modules ask for by id (package store, Facts),
-- on the caller's connection.

-- name: CountryFacts :one
-- The currency as the Express backend resolves it (getCurrenciesForCountries);
-- one that is not a row of "Currency" is not configured, and has no code here.
SELECT c."id", c."name", c."slug", COALESCE(c."timezones"[1], 'UTC')::text AS "timezone", c."outletInspectionPolicy"::text AS "inspectionPolicy",
       u."code" AS "currencyCode", COALESCE(u."symbol", c."currencySymbol", u."code", '')::text AS "currencySymbol", u."minorUnitDigits" AS "currencyDigits"
FROM "Country" c LEFT JOIN "Currency" u ON u."code" = COALESCE(c."currencyCode", c."currency") WHERE c."id" = @id;

-- name: CountryIDOfSlug :one
SELECT "id" FROM "Country" WHERE "slug" = @slug;

-- name: CountryNamesByID :many
SELECT "id", "name" FROM "Country" WHERE "id" = ANY(@ids::text[]);

-- name: CityNamesByID :many
SELECT "id", "name" FROM "City" WHERE "id" = ANY(@ids::text[]);

-- name: CityIsInCountry :one
SELECT EXISTS (SELECT 1 FROM "City" WHERE "id" = @city_id AND "countryId" = @country_id)::bool;
