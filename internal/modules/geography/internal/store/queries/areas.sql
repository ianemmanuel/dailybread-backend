-- Marketplace areas (Go ADR-0003 §2.4, geography slice 5). Geography is the
-- only writer of "MarketplaceArea" and "GeographyRevision". Every UPDATE is
-- conditional on the "updatedAt" the request read (0 rows = 409) and sets
-- "updatedAt" itself. Spatial work stays in SQL (ADR-0004): PostGIS is
-- schema-qualified, parameters are cast so sqlc types them, the raw geometry
-- is never selected, and every query here has a database test.

-- name: ListAreas :many
-- scope_global, or the area's country in scope_country_ids. country_id and
-- state narrow further ('' = any). state is derived from the timestamps.
SELECT a."id", a."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       a."name", a."publicName", a."slug", a."timezone", a."boundaries",
       a."outletRegistrationEnabled", a."externalPlatformDeliveryEnabled", a."externalMerchantDeliveryEnabled",
       a."authorizedAt", a."authorizedById", a."retiredAt", a."retiredById", a."createdById",
       a."createdAt", a."updatedAt"
FROM "MarketplaceArea" a
JOIN "Country" c ON c."id" = a."countryId"
WHERE (@scope_global::boolean OR a."countryId" = ANY(@scope_country_ids::text[]))
  AND (@country_id::text = '' OR a."countryId" = @country_id::text)
  AND (@state::text = ''
       OR (@state::text = 'DRAFT' AND a."authorizedAt" IS NULL AND a."retiredAt" IS NULL)
       OR (@state::text = 'AUTHORIZED' AND a."authorizedAt" IS NOT NULL AND a."retiredAt" IS NULL)
       OR (@state::text = 'RETIRED' AND a."retiredAt" IS NOT NULL))
ORDER BY c."name", a."name", a."id";

-- name: GetArea :one
SELECT a."id", a."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       a."name", a."publicName", a."slug", a."timezone", a."boundaries",
       a."outletRegistrationEnabled", a."externalPlatformDeliveryEnabled", a."externalMerchantDeliveryEnabled",
       a."authorizedAt", a."authorizedById", a."retiredAt", a."retiredById", a."createdById",
       a."createdAt", a."updatedAt"
FROM "MarketplaceArea" a
JOIN "Country" c ON c."id" = a."countryId"
WHERE a."id" = @id;

-- name: GetAreaCountry :one
SELECT "id", "name", "code" FROM "Country" WHERE "id" = @id;

-- name: LockAreaBoundaries :exec
-- Serialises every boundary write (decision 2, ADR-0003 §2.4): the overlap
-- check and the write that follows it cannot interleave with another's.
SELECT pg_advisory_xact_lock(hashtext('geography:marketplace-area-boundaries'));

-- name: CheckGeometry :one
-- Whether GeoJSON (already shape-checked in Go) makes a valid geometry, and
-- why not, exactly as the generated column will build it.
SELECT extensions.ST_IsValid(g)::boolean AS "valid", extensions.ST_IsValidReason(g)::text AS "reason"
FROM (SELECT extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON(@boundaries::text), 4326)) AS g) s;

-- name: OverlappingAreas :many
-- Non-retired areas whose interior meets the candidate's: intersecting and
-- not merely touching (ADR-0003 §2.4). Global, across countries. ST_Intersects
-- uses the GiST index through its support function.
SELECT a."id", a."countryId", a."name"
FROM "MarketplaceArea" a,
     (SELECT extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON(@boundaries::text), 4326)) AS g) s
WHERE a."retiredAt" IS NULL
  AND a."id" <> @exclude_id::text
  AND extensions.ST_Intersects(a."geom", s.g)
  AND NOT extensions.ST_Touches(a."geom", s.g)
ORDER BY a."id"
LIMIT 5;

-- name: InsertArea :one
INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone", "boundaries", "createdById", "createdAt", "updatedAt")
VALUES (@country_id, @name, @public_name, @slug, @timezone, sqlc.narg(boundaries)::jsonb, @created_by_id, @now, @now)
RETURNING "id";

-- name: UpdateAreaDetails :execrows
UPDATE "MarketplaceArea"
SET "name" = @name, "publicName" = @public_name, "slug" = @slug, "timezone" = @timezone, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: SetAreaBoundary :execrows
UPDATE "MarketplaceArea"
SET "boundaries" = sqlc.narg(boundaries)::jsonb, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: SetAreaPolicy :execrows
UPDATE "MarketplaceArea"
SET "outletRegistrationEnabled" = @outlet_registration_enabled,
    "externalPlatformDeliveryEnabled" = @external_platform_delivery_enabled,
    "externalMerchantDeliveryEnabled" = @external_merchant_delivery_enabled,
    "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "retiredAt" IS NULL;

-- name: AuthorizeArea :execrows
UPDATE "MarketplaceArea"
SET "authorizedAt" = @now, "authorizedById" = @actor_id, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "authorizedAt" IS NULL AND "retiredAt" IS NULL AND "boundaries" IS NOT NULL;

-- name: RetireArea :execrows
UPDATE "MarketplaceArea"
SET "retiredAt" = @now, "retiredById" = @actor_id, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "authorizedAt" IS NOT NULL AND "retiredAt" IS NULL;

-- name: DeleteDraftArea :execrows
DELETE FROM "MarketplaceArea"
WHERE "id" = @id AND "updatedAt" = @expected AND "authorizedAt" IS NULL AND "retiredAt" IS NULL;

-- name: AreaSnapshot :one
-- The whole row as the revision stores it (ADR-0003 §2.7), GeoJSON
-- included, the generated geometry left out.
SELECT (to_jsonb(a) - 'geom')::jsonb AS "snapshot" FROM "MarketplaceArea" a WHERE a."id" = @id;

-- name: InsertRevision :one
-- Append-only: no UPDATE or DELETE of "GeographyRevision" exists.
INSERT INTO "GeographyRevision" ("entityType", "entityId", "action", "snapshot", "reason", "actorAdminId", "createdAt")
VALUES (@entity_type, @entity_id, @action, @snapshot::jsonb, sqlc.narg(reason), @actor_admin_id, @created_at)
RETURNING "id";

-- name: ListRevisions :many
SELECT r."id", r."action", r."snapshot", r."reason", r."actorAdminId", r."createdAt",
       u."firstName" AS "actorFirstName", u."lastName" AS "actorLastName", u."email" AS "actorEmail"
FROM "GeographyRevision" r
LEFT JOIN "AdminUser" u ON u."id" = r."actorAdminId"
WHERE r."entityType" = @entity_type AND r."entityId" = @entity_id
ORDER BY r."createdAt" DESC, r."id" DESC;

-- name: InsertAreaAudit :exec
-- The ERP's audit view stays complete (ADR-0003 §2.7); in the write's transaction.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@admin_user_id, @action, 'MarketplaceArea', @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: RegistrationAreaAt :many
-- The spatial half of registration eligibility (ADR-0003 §5.1 rules 1-2;
-- the rule itself is slice 8): authorized, non-retired areas of the country
-- with registration on that cover the point. ST_Covers includes the edge;
-- where two areas share an edge, the lowest id wins (§5).
SELECT a."id"
FROM "MarketplaceArea" a
WHERE a."countryId" = @country_id
  AND a."authorizedAt" IS NOT NULL AND a."retiredAt" IS NULL
  AND a."outletRegistrationEnabled"
  AND extensions.ST_Covers(a."geom", extensions.ST_SetSRID(extensions.ST_MakePoint(@lng::float8, @lat::float8), 4326))
ORDER BY a."id"
LIMIT 1;
