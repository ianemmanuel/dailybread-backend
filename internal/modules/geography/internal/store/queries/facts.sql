-- Country and city facts other modules ask for by id (package store, Facts),
-- on the caller's connection.

-- name: CountryFacts :one
SELECT "id", "name", "slug", COALESCE("timezones"[1], 'UTC')::text AS "timezone", "outletInspectionPolicy"::text AS "inspectionPolicy"
FROM "Country" WHERE "id" = @id;

-- name: CountryIDOfSlug :one
SELECT "id" FROM "Country" WHERE "slug" = @slug;

-- name: CountryNamesByID :many
SELECT "id", "name" FROM "Country" WHERE "id" = ANY(@ids::text[]);

-- name: CityNamesByID :many
SELECT "id", "name" FROM "City" WHERE "id" = ANY(@ids::text[]);

-- name: CityIsInCountry :one
SELECT EXISTS (SELECT 1 FROM "City" WHERE "id" = @city_id AND "countryId" = @country_id)::bool;
