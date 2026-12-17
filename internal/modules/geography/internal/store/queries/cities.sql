-- City as a locality (Go ADR-0003 §2.3, §16; geography slice 11). Geography is
-- the only writer of "City" (docs/table-ownership.md). A City has a name, an
-- optional map centre and a status; Go never writes its legacy slug, code,
-- timezone or boundary columns (slice 12 drops them). Every UPDATE is
-- conditional on the "updatedAt" the request read (0 rows = 409) and sets
-- "updatedAt" itself.

-- name: CityList :many
-- A page of cities in the caller's scope, ordered by name or status (asc or
-- desc) and then name and id. @search is a case-insensitive substring of the
-- name ('' = none), @country_id '' = every country in scope.
SELECT c."id", c."countryId", co."name" AS "countryName", co."code" AS "countryCode", co."slug" AS "countrySlug",
       c."name", c."status"::text AS "status", c."latitude", c."longitude", c."createdByAdminId",
       c."deactivatedAt", c."deactivatedByAdminId", c."deactivationReason",
       trim(concat(u."firstName", ' ', u."lastName"))::text AS "deactivatedByName",
       c."createdAt", c."updatedAt"
FROM "City" c
JOIN "Country" co ON co."id" = c."countryId"
LEFT JOIN "AdminUser" u ON u."id" = c."deactivatedByAdminId"
WHERE (@country_id::text = '' OR c."countryId" = @country_id::text)
  AND (@status::text = '' OR c."status"::text = @status::text)
  AND (@search::text = '' OR position(lower(@search::text) in lower(c."name")) > 0)
  AND (@scope_global::boolean
       OR c."countryId" = ANY(@scope_country_ids::text[])
       OR c."id" = ANY(@scope_city_ids::text[]))
ORDER BY
  (CASE WHEN @sort::text = 'status' AND @descending::boolean = false THEN c."status"::text END) ASC,
  (CASE WHEN @sort::text = 'status' AND @descending::boolean = true THEN c."status"::text END) DESC,
  (CASE WHEN @sort::text = 'name' AND @descending::boolean = true THEN lower(c."name") END) DESC,
  lower(c."name") ASC, c."id" ASC
LIMIT @take OFFSET @skip;

-- name: CityCount :one
-- The total of CityList's filter.
SELECT count(*)::int AS "total"
FROM "City" c
WHERE (@country_id::text = '' OR c."countryId" = @country_id::text)
  AND (@status::text = '' OR c."status"::text = @status::text)
  AND (@search::text = '' OR position(lower(@search::text) in lower(c."name")) > 0)
  AND (@scope_global::boolean
       OR c."countryId" = ANY(@scope_country_ids::text[])
       OR c."id" = ANY(@scope_city_ids::text[]));

-- name: CityByID :one
SELECT c."id", c."countryId", co."name" AS "countryName", co."code" AS "countryCode", co."slug" AS "countrySlug",
       c."name", c."status"::text AS "status", c."latitude", c."longitude", c."createdByAdminId",
       c."deactivatedAt", c."deactivatedByAdminId", c."deactivationReason",
       trim(concat(u."firstName", ' ', u."lastName"))::text AS "deactivatedByName",
       c."createdAt", c."updatedAt"
FROM "City" c
JOIN "Country" co ON co."id" = c."countryId"
LEFT JOIN "AdminUser" u ON u."id" = c."deactivatedByAdminId"
WHERE c."id" = @id;

-- name: CityCountry :one
-- The country a city is created in.
SELECT "id", "name", "code", "slug" FROM "Country" WHERE "id" = @id;

-- name: CityCountryStatusShared :one
-- The status of the country a city is created in, read in the creating
-- transaction with a share lock: a concurrent deactivation of the country
-- (an UPDATE of this row) waits until the city insert commits, so a city is
-- never added to a country that was deactivated in between.
SELECT "status"::text AS "status" FROM "Country" WHERE "id" = @id FOR SHARE;

-- name: CityNameLock :exec
-- Serialises writers of one country's city names, so the case-insensitive
-- duplicate check below cannot be passed by two writers at once.
SELECT pg_advisory_xact_lock(hashtext('geography:city-names:' || @country_id::text));

-- name: CityNameTaken :one
-- Another city of the country with the same name, ignoring case.
SELECT EXISTS (
  SELECT 1 FROM "City"
  WHERE "countryId" = @country_id AND lower("name") = lower(@name::text) AND "id" <> @except_id::text
) AS "taken";

-- name: InsertCity :one
-- A new city is ACTIVE with no slug, code, timezone or boundary.
INSERT INTO "City" ("countryId", "name", "latitude", "longitude", "status", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@country_id, @name, sqlc.narg(latitude), sqlc.narg(longitude), 'ACTIVE', @created_by_admin_id, @now, @now)
RETURNING "id";

-- name: UpdateCity :execrows
-- Absent fields (NULL) keep their value.
UPDATE "City"
SET "name" = coalesce(sqlc.narg(name)::text, "name"),
    "latitude" = coalesce(sqlc.narg(latitude)::double precision, "latitude"),
    "longitude" = coalesce(sqlc.narg(longitude)::double precision, "longitude"),
    "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: ActivateCity :execrows
-- The deactivation columns are temporary compatibility fields (slice 12 drops them).
UPDATE "City"
SET "status" = 'ACTIVE', "deactivatedAt" = NULL, "deactivatedByAdminId" = NULL, "deactivationReason" = NULL,
    "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: DeactivateCity :execrows
UPDATE "City"
SET "status" = 'INACTIVE', "deactivatedAt" = @now, "deactivatedByAdminId" = @actor_id, "deactivationReason" = @reason,
    "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: InsertCityAudit :exec
-- The write's AuditLog row, in the write's transaction.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@admin_user_id, @action, 'City', @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: AuthorizedAreaCounts :many
-- Per country: its authorized, non-retired marketplace areas (the launch
-- checklist, decision 11). A draft or retired area does not count.
SELECT "countryId", count(*)::int AS "total"
FROM "MarketplaceArea"
WHERE "countryId" = ANY(@country_ids::text[]) AND "authorizedAt" IS NOT NULL AND "retiredAt" IS NULL
GROUP BY "countryId";
