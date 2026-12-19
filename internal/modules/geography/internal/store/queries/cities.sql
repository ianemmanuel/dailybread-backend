-- City as a locality (Go ADR-0003 §2.3, §16, §17; geography slices 11 and 12).
-- Geography is the only writer of "City" (docs/table-ownership.md). A City has
-- a name, an optional map centre and a status; its legacy slug, code, timezone,
-- boundary and deactivation columns were dropped in slice 12. Every UPDATE is
-- conditional on the "updatedAt" the request read (0 rows = 409) and sets
-- "updatedAt" itself.

-- name: CityList :many
-- A page of cities in the caller's scope, ordered by name or status (asc or
-- desc) and then name and id. @search is a case-insensitive substring of the
-- name ('' = none), @country_id '' = every country in scope.
SELECT c."id", c."countryId", co."name" AS "countryName", co."code" AS "countryCode", co."slug" AS "countrySlug",
       c."name", c."status"::text AS "status", c."latitude", c."longitude", c."createdByAdminId",
       d."createdAt" AS "deactivatedAt", d."adminUserId" AS "deactivatedByAdminId", COALESCE(d."reason", '')::text AS "deactivationReason",
       trim(concat(u."firstName", ' ', u."lastName"))::text AS "deactivatedByName",
       c."createdAt", c."updatedAt"
FROM "City" c
JOIN "Country" co ON co."id" = c."countryId"
LEFT JOIN LATERAL (
  -- The deactivation facts of an INACTIVE city come from its AuditLog (slice
  -- 12, D1; the columns are gone): the latest "city.deactivated" row, unless a
  -- later "city.activated" row exists (then the audit does not explain the
  -- current state, and nothing is shown rather than a stale reason). Express
  -- and Go both wrote this action with the reason in metadata.reason.
  SELECT a."createdAt", a."adminUserId", (a."metadata" ->> 'reason')::text AS "reason"
  FROM "AuditLog" a
  WHERE c."status" = 'INACTIVE'
    AND a."entityType" = 'City' AND a."entityId" = c."id" AND a."action" = 'city.deactivated'
    AND NOT EXISTS (
      SELECT 1 FROM "AuditLog" b
      WHERE b."entityType" = 'City' AND b."entityId" = c."id" AND b."action" = 'city.activated'
        AND b."createdAt" > a."createdAt")
  ORDER BY a."createdAt" DESC, a."id" DESC
  LIMIT 1
) d ON true
LEFT JOIN "AdminUser" u ON u."id" = d."adminUserId"
WHERE (@country_id::text = '' OR c."countryId" = @country_id::text)
  AND (@status::text = '' OR c."status"::text = @status::text)
  AND (@search::text = '' OR position(lower(@search::text) in lower(c."name")) > 0)
  AND (@scope_global::boolean
       OR c."countryId" = ANY(@scope_country_ids::text[])
       OR (c."countryId" = ANY(@scope_market_country_ids::text[]) AND c."status" = 'ACTIVE'))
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
       OR (c."countryId" = ANY(@scope_market_country_ids::text[]) AND c."status" = 'ACTIVE'));

-- name: CityByID :one
SELECT c."id", c."countryId", co."name" AS "countryName", co."code" AS "countryCode", co."slug" AS "countrySlug",
       c."name", c."status"::text AS "status", c."latitude", c."longitude", c."createdByAdminId",
       d."createdAt" AS "deactivatedAt", d."adminUserId" AS "deactivatedByAdminId", COALESCE(d."reason", '')::text AS "deactivationReason",
       trim(concat(u."firstName", ' ', u."lastName"))::text AS "deactivatedByName",
       c."createdAt", c."updatedAt"
FROM "City" c
JOIN "Country" co ON co."id" = c."countryId"
LEFT JOIN LATERAL (
  -- The deactivation facts of an INACTIVE city come from its AuditLog (slice
  -- 12, D1; the columns are gone): the latest "city.deactivated" row, unless a
  -- later "city.activated" row exists (then the audit does not explain the
  -- current state, and nothing is shown rather than a stale reason). Express
  -- and Go both wrote this action with the reason in metadata.reason.
  SELECT a."createdAt", a."adminUserId", (a."metadata" ->> 'reason')::text AS "reason"
  FROM "AuditLog" a
  WHERE c."status" = 'INACTIVE'
    AND a."entityType" = 'City' AND a."entityId" = c."id" AND a."action" = 'city.deactivated'
    AND NOT EXISTS (
      SELECT 1 FROM "AuditLog" b
      WHERE b."entityType" = 'City' AND b."entityId" = c."id" AND b."action" = 'city.activated'
        AND b."createdAt" > a."createdAt")
  ORDER BY a."createdAt" DESC, a."id" DESC
  LIMIT 1
) d ON true
LEFT JOIN "AdminUser" u ON u."id" = d."adminUserId"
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
-- Who deactivated a city, when and why is its "city.deactivated" AuditLog row,
-- written in the same transaction (slice 12, D1); the row only changes status.
UPDATE "City"
SET "status" = 'ACTIVE', "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: DeactivateCity :execrows
UPDATE "City"
SET "status" = 'INACTIVE', "updatedAt" = @now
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
