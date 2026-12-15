-- Operational zones (Go ADR-0003 §2.5, geography slice 6). Geography is the
-- only writer of "OperationalZone". Every UPDATE is conditional on the
-- "updatedAt" the request read (0 rows = 409) and sets "updatedAt" itself.
-- Spatial work stays in SQL (ADR-0004): PostGIS is schema-qualified,
-- parameters are cast so sqlc types them, the raw geometry is never
-- selected, and every query here has a database test.

-- name: ListZones :many
-- scope_global, or the zone's area's country in scope_country_ids.
-- area_id, country_id and state narrow further ('' = any).
SELECT z."id", z."marketplaceAreaId", a."name" AS "areaName", a."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       z."name", z."publicName", z."boundaries",
       z."orderingEnabled", z."platformDeliveryEnabled", z."merchantDeliveryEnabled", z."pickupEnabled", z."mealPlansEnabled",
       z."activatedAt", z."activatedById", z."retiredAt", z."retiredById", z."createdById", z."createdAt", z."updatedAt",
       a."authorizedAt" AS "areaAuthorizedAt", a."retiredAt" AS "areaRetiredAt",
       EXISTS (SELECT 1 FROM "GeographyRevision" r WHERE r."entityType" = 'OPERATIONAL_ZONE' AND r."entityId" = z."id" AND r."action" = 'activated')::boolean AS "everActivated"
FROM "OperationalZone" z
JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
JOIN "Country" c ON c."id" = a."countryId"
WHERE (@scope_global::boolean OR a."countryId" = ANY(@scope_country_ids::text[]))
  AND (@area_id::text = '' OR z."marketplaceAreaId" = @area_id::text)
  AND (@country_id::text = '' OR a."countryId" = @country_id::text)
  AND (@state::text = ''
       OR (@state::text = 'DRAFT' AND z."activatedAt" IS NULL AND z."retiredAt" IS NULL)
       OR (@state::text = 'ACTIVE' AND z."activatedAt" IS NOT NULL AND z."retiredAt" IS NULL)
       OR (@state::text = 'RETIRED' AND z."retiredAt" IS NOT NULL))
ORDER BY c."name", a."name", z."name", z."id";

-- name: GetZone :one
SELECT z."id", z."marketplaceAreaId", a."name" AS "areaName", a."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       z."name", z."publicName", z."boundaries",
       z."orderingEnabled", z."platformDeliveryEnabled", z."merchantDeliveryEnabled", z."pickupEnabled", z."mealPlansEnabled",
       z."activatedAt", z."activatedById", z."retiredAt", z."retiredById", z."createdById", z."createdAt", z."updatedAt",
       a."authorizedAt" AS "areaAuthorizedAt", a."retiredAt" AS "areaRetiredAt",
       EXISTS (SELECT 1 FROM "GeographyRevision" r WHERE r."entityType" = 'OPERATIONAL_ZONE' AND r."entityId" = z."id" AND r."action" = 'activated')::boolean AS "everActivated"
FROM "OperationalZone" z
JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
JOIN "Country" c ON c."id" = a."countryId"
WHERE z."id" = @id;

-- name: GetZoneArea :one
-- The area a zone is created in or checked against: its lifecycle and
-- whether it has a boundary. Read inside the write transaction, after the
-- global boundary lock, so area retirement and zone activation serialise.
SELECT a."id", a."countryId", a."authorizedAt", a."retiredAt", (a."boundaries" IS NOT NULL)::boolean AS "hasBoundary"
FROM "MarketplaceArea" a WHERE a."id" = @id;

-- name: ZoneOutsideArea :one
-- Whether the candidate GeoJSON is NOT covered by the area (ST_CoveredBy:
-- sharing the area's edge is inside). True also when the area has no boundary.
SELECT NOT COALESCE(extensions.ST_CoveredBy(
         extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON(@boundaries::text), 4326)), a."geom"), false)::boolean AS "outside"
FROM "MarketplaceArea" a WHERE a."id" = @area_id;

-- name: OverlappingZones :many
-- Non-retired sibling zones whose interior meets the candidate's:
-- intersecting and not merely touching (ADR-0003 §2.5).
SELECT z."id", z."name"
FROM "OperationalZone" z,
     (SELECT extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON(@boundaries::text), 4326)) AS g) s
WHERE z."marketplaceAreaId" = @area_id
  AND z."retiredAt" IS NULL
  AND z."id" <> @exclude_id::text
  AND extensions.ST_Intersects(z."geom", s.g)
  AND NOT extensions.ST_Touches(z."geom", s.g)
ORDER BY z."id"
LIMIT 5;

-- name: ZonesOutsideBoundary :many
-- Non-retired zones of an area that the candidate area boundary would not
-- cover (closes G-8). A zone without a boundary cannot fall outside.
SELECT z."id", z."name"
FROM "OperationalZone" z,
     (SELECT extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON(@boundaries::text), 4326)) AS g) s
WHERE z."marketplaceAreaId" = @area_id
  AND z."retiredAt" IS NULL
  AND z."geom" IS NOT NULL
  AND NOT extensions.ST_CoveredBy(z."geom", s.g)
ORDER BY z."name", z."id"
LIMIT 5;

-- name: CountAreaZones :one
-- Non-retired zones of an area: all, those with a boundary, and the active ones.
SELECT count(*)::bigint AS "live",
       (count(*) FILTER (WHERE z."boundaries" IS NOT NULL))::bigint AS "withBoundary",
       (count(*) FILTER (WHERE z."activatedAt" IS NOT NULL))::bigint AS "active",
       (SELECT count(*) FROM "OperationalZone" any_z WHERE any_z."marketplaceAreaId" = @area_id)::bigint AS "every"
FROM "OperationalZone" z
WHERE z."marketplaceAreaId" = @area_id AND z."retiredAt" IS NULL;

-- name: ZoneWasActivated :one
-- Whether the zone's history holds an activation: a zone that was ever
-- activated is retired, not deleted (§4.2).
SELECT EXISTS (SELECT 1 FROM "GeographyRevision" r
               WHERE r."entityType" = 'OPERATIONAL_ZONE' AND r."entityId" = @id AND r."action" = 'activated')::boolean AS "was";

-- name: InsertZone :one
INSERT INTO "OperationalZone" ("marketplaceAreaId", "name", "publicName", "boundaries", "createdById", "createdAt", "updatedAt")
VALUES (@area_id, @name, @public_name, sqlc.narg(boundaries)::jsonb, @created_by_id, @now, @now)
RETURNING "id";

-- name: InsertZoneFromAreaBoundary :one
-- "Create from area boundary": the zone starts as a copy of its area's
-- boundary (a market launched as a whole is one zone drawn from it).
INSERT INTO "OperationalZone" ("marketplaceAreaId", "name", "publicName", "boundaries", "createdById", "createdAt", "updatedAt")
SELECT a."id", @name, @public_name, a."boundaries", @created_by_id, @now, @now
FROM "MarketplaceArea" a WHERE a."id" = @area_id AND a."boundaries" IS NOT NULL
RETURNING "id";

-- name: UpdateZoneDetails :execrows
UPDATE "OperationalZone"
SET "name" = @name, "publicName" = @public_name, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: SetZoneBoundary :execrows
UPDATE "OperationalZone"
SET "boundaries" = sqlc.narg(boundaries)::jsonb, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: SetZoneCapabilities :execrows
UPDATE "OperationalZone"
SET "orderingEnabled" = @ordering_enabled, "platformDeliveryEnabled" = @platform_delivery_enabled,
    "merchantDeliveryEnabled" = @merchant_delivery_enabled, "pickupEnabled" = @pickup_enabled,
    "mealPlansEnabled" = @meal_plans_enabled, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: ActivateZone :execrows
UPDATE "OperationalZone"
SET "activatedAt" = @now, "activatedById" = @actor_id, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "activatedAt" IS NULL AND "retiredAt" IS NULL AND "boundaries" IS NOT NULL;

-- name: DeactivateZone :execrows
-- Clears activatedAt (§4.2); the revision keeps who activated it and when.
UPDATE "OperationalZone"
SET "activatedAt" = NULL, "activatedById" = NULL, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "activatedAt" IS NOT NULL AND "retiredAt" IS NULL;

-- name: RetireZone :execrows
UPDATE "OperationalZone"
SET "retiredAt" = @now, "retiredById" = @actor_id, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: DeleteDraftZone :execrows
DELETE FROM "OperationalZone"
WHERE "id" = @id AND "updatedAt" = @expected AND "activatedAt" IS NULL AND "retiredAt" IS NULL;

-- name: ZoneSnapshot :one
-- The whole row as the revision stores it (ADR-0003 §2.7), GeoJSON
-- included, the generated geometry left out.
SELECT (to_jsonb(z) - 'geom')::jsonb AS "snapshot" FROM "OperationalZone" z WHERE z."id" = @id;

-- name: InsertZoneAudit :exec
-- The ERP's audit view stays complete (ADR-0003 §2.7); in the write's transaction.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@admin_user_id, @action, 'OperationalZone', @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);
