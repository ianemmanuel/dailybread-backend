-- The markets customers browse (Go ADR-0003 decision 1, §10; geography slice
-- 10). A market is a MarketplaceArea: authorized, not retired, with a
-- boundary, in an ACTIVE country that is ready for customer operations. Read
-- only. Whether anyone may order at a point is policy (policy.sql), never this
-- list.

-- name: ListedMarkets :many
SELECT a."id", a."publicName", a."slug", a."timezone",
       c."id" AS "countryId", c."name" AS "countryName", c."slug" AS "countrySlug", c."code" AS "countryCode"
FROM "MarketplaceArea" a
JOIN "Country" c ON c."id" = a."countryId"
WHERE a."authorizedAt" IS NOT NULL AND a."retiredAt" IS NULL AND a."geom" IS NOT NULL
  AND c."status" = 'ACTIVE' AND c."readyForCustomerOperations"
ORDER BY c."name", c."id", a."id";

-- name: CustomerCountries :many
SELECT "id" FROM "Country" WHERE "status" = 'ACTIVE' AND "readyForCustomerOperations" ORDER BY "name", "id";

-- name: ListedMarketBySlug :one
-- One market and where to point a map at it: a point on its surface and its
-- bounding box. A viewport, never a location anything is evaluated at.
SELECT a."id", a."publicName", a."slug", a."timezone",
       c."id" AS "countryId", c."name" AS "countryName", c."slug" AS "countrySlug", c."code" AS "countryCode",
       extensions.ST_Y(extensions.ST_PointOnSurface(a."geom"))::float8 AS "centerLatitude",
       extensions.ST_X(extensions.ST_PointOnSurface(a."geom"))::float8 AS "centerLongitude",
       extensions.ST_YMax(extensions.Box3D(a."geom"))::float8 AS "north",
       extensions.ST_YMin(extensions.Box3D(a."geom"))::float8 AS "south",
       extensions.ST_XMax(extensions.Box3D(a."geom"))::float8 AS "east",
       extensions.ST_XMin(extensions.Box3D(a."geom"))::float8 AS "west"
FROM "MarketplaceArea" a
JOIN "Country" c ON c."id" = a."countryId"
WHERE a."slug" = @slug
  AND a."authorizedAt" IS NOT NULL AND a."retiredAt" IS NULL AND a."geom" IS NOT NULL
  AND c."status" = 'ACTIVE' AND c."readyForCustomerOperations";

-- name: MarketZoneNames :many
-- The public names of the market's zones where ordering is configured and
-- the zone is active: where the market operates. Durable, like the list it
-- replaces: a restriction is a point's answer, not this list's.
SELECT z."publicName"
FROM "OperationalZone" z
WHERE z."marketplaceAreaId" = @area_id
  AND z."activatedAt" IS NOT NULL AND z."retiredAt" IS NULL AND z."orderingEnabled";
