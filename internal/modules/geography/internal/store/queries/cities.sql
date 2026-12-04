-- name: OperatingCityRows :many
-- getOperatingCities (customer.geo.service.ts): an ACTIVE city of an ACTIVE
-- country that is open to customers. This is the statement Prisma sends, LEFT
-- JOIN and all, without ORDER BY: the first city whose boundary holds a point
-- wins, so the order must be the one Express sees.
SELECT c."id", c."name", c."slug", c."countryId", c."timezone", c."status"::text AS "status",
       c."latitude", c."longitude", c."boundary", c."boundingBox"
FROM "City" c
LEFT JOIN "Country" j0 ON j0."id" = c."countryId"
WHERE c."status" = 'ACTIVE'
  AND j0."status" = 'ACTIVE' AND j0."readyForCustomerOperations" AND j0."id" IS NOT NULL;

-- name: ActiveZoneRows :many
SELECT "id", "name", "publicName", "boundaries", "level"::text, "operationalStatus"::text,
       "status"::text, "cityId"
FROM "Zone"
WHERE "status" = 'ACTIVE' AND "cityId" = ANY(@city_ids::text[]);
