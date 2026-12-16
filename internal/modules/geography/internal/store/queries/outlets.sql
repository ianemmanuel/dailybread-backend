-- Merchant-facing geography and the outlets left outside (Go ADR-0003 §5.1,
-- decision 7; geography slice 9). Geography never reads "Outlet": outlet
-- points come from Merchant Management through the interface Geography
-- declares, and arrive here as parallel arrays. These statements only say
-- which of those points the marketplace areas cover.

-- name: MerchantCities :many
-- The ACTIVE cities of one country (the outlet address locality, P3's list).
SELECT "id", "name", "code" FROM "City"
WHERE "countryId" = @country_id AND "status" = 'ACTIVE'
ORDER BY "name", "id";

-- name: CoverageAreas :many
-- The authorized, non-retired areas of one country, for the merchant's map
-- (decision D3 of slice 9: no zones, no restrictions).
SELECT "id", "publicName", "boundaries", "outletRegistrationEnabled" FROM "MarketplaceArea"
WHERE "countryId" = @country_id AND "authorizedAt" IS NOT NULL AND "retiredAt" IS NULL AND "boundaries" IS NOT NULL
ORDER BY "publicName", "id";

-- name: PointsCoveredByArea :many
-- Which points the area's current boundary covers (edge inside).
SELECT (@ids::text[])[s.i]::text AS "id"
FROM generate_series(1, cardinality(@ids::text[])) AS s(i)
JOIN "MarketplaceArea" a ON a."id" = @area_id
WHERE extensions.ST_Covers(a."geom",
        extensions.ST_SetSRID(extensions.ST_MakePoint((@lngs::float8[])[s.i], (@lats::float8[])[s.i]), 4326))
ORDER BY 1;

-- name: PointsOutsideEveryArea :many
-- Which points no authorized, non-retired area covers.
SELECT (@ids::text[])[s.i]::text AS "id"
FROM generate_series(1, cardinality(@ids::text[])) AS s(i)
WHERE NOT EXISTS (
  SELECT 1 FROM "MarketplaceArea" ma
  WHERE ma."authorizedAt" IS NOT NULL AND ma."retiredAt" IS NULL
    AND extensions.ST_Covers(ma."geom",
          extensions.ST_SetSRID(extensions.ST_MakePoint((@lngs::float8[])[s.i], (@lats::float8[])[s.i]), 4326)))
ORDER BY 1;

-- name: AllCountryIDs :many
-- Every country (a GLOBAL viewer's scope for the outlets-outside list).
SELECT "id" FROM "Country" ORDER BY "id";
