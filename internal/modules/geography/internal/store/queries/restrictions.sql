-- Geographic restrictions (Go ADR-0003 §2.6, §4.3, geography slice 7).
-- Geography is the only writer of "GeographicRestriction". Rows are never
-- deleted. Every UPDATE is conditional on the "updatedAt" the request read
-- (0 rows = 409), sets "updatedAt" itself, and refuses a lifted or expired
-- row in SQL as well as in the service (immutable after expiry or lift).
-- State is derived from the clock passed in as @now (never the database's):
--   SCHEDULED  not lifted and @now < startsAt
--   ACTIVE     not lifted, startsAt <= @now, endsAt null or @now < endsAt
--   EXPIRED    not lifted and endsAt <= @now
--   LIFTED     liftedAt set
-- Spatial work stays in SQL (ADR-0004); the raw geometry is never selected.

-- name: ListRestrictions :many
-- scope_global, or the restriction's country in scope_country_ids, or (a
-- MARKET scope, read-only; slice 13) a restriction targeting an area in
-- scope_area_ids or a zone of one; an own-boundary restriction is never in a
-- MARKET scope. state
-- ('' = any), country_id, target_kind ('BOUNDARY' | 'MARKETPLACE_AREA' |
-- 'OPERATIONAL_ZONE'), area_id (the area as target, or as the area of a
-- zone target) and zone_id narrow further.
SELECT r."id", r."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       r."boundaries" AS "ownBoundaries", COALESCE(r."boundaries", a."boundaries", z."boundaries") AS "effectiveBoundaries",
       r."marketplaceAreaId", ta."name" AS "targetAreaName", ta."authorizedAt" AS "targetAreaAuthorizedAt", ta."retiredAt" AS "targetAreaRetiredAt",
       r."operationalZoneId", z."name" AS "targetZoneName", z."marketplaceAreaId" AS "targetZoneAreaId", za."name" AS "targetZoneAreaName",
       z."activatedAt" AS "targetZoneActivatedAt", z."retiredAt" AS "targetZoneRetiredAt",
       r."category", r."reason",
       r."blocksRegistration", r."blocksOrdering", r."blocksPlatformDelivery", r."blocksMerchantDelivery", r."blocksPickup",
       r."startsAt", r."endsAt", r."liftedAt", r."liftedById", r."liftReason", r."createdById", r."createdAt", r."updatedAt"
FROM "GeographicRestriction" r
JOIN "Country" c ON c."id" = r."countryId"
LEFT JOIN "MarketplaceArea" ta ON ta."id" = r."marketplaceAreaId"
LEFT JOIN "MarketplaceArea" a ON a."id" = r."marketplaceAreaId"
LEFT JOIN "OperationalZone" z ON z."id" = r."operationalZoneId"
LEFT JOIN "MarketplaceArea" za ON za."id" = z."marketplaceAreaId"
WHERE (@scope_global::boolean OR r."countryId" = ANY(@scope_country_ids::text[])
       OR r."marketplaceAreaId" = ANY(@scope_area_ids::text[]) OR z."marketplaceAreaId" = ANY(@scope_area_ids::text[]))
  AND (@country_id::text = '' OR r."countryId" = @country_id::text)
  AND (@target_kind::text = ''
       OR (@target_kind::text = 'BOUNDARY' AND r."boundaries" IS NOT NULL)
       OR (@target_kind::text = 'MARKETPLACE_AREA' AND r."marketplaceAreaId" IS NOT NULL)
       OR (@target_kind::text = 'OPERATIONAL_ZONE' AND r."operationalZoneId" IS NOT NULL))
  AND (@area_id::text = '' OR r."marketplaceAreaId" = @area_id::text OR z."marketplaceAreaId" = @area_id::text)
  AND (@zone_id::text = '' OR r."operationalZoneId" = @zone_id::text)
  AND (@state::text = ''
       OR (@state::text = 'LIFTED' AND r."liftedAt" IS NOT NULL)
       OR (@state::text = 'SCHEDULED' AND r."liftedAt" IS NULL AND @now::timestamp < r."startsAt")
       OR (@state::text = 'ACTIVE' AND r."liftedAt" IS NULL AND r."startsAt" <= @now::timestamp AND (r."endsAt" IS NULL OR @now::timestamp < r."endsAt"))
       OR (@state::text = 'EXPIRED' AND r."liftedAt" IS NULL AND r."endsAt" IS NOT NULL AND r."endsAt" <= @now::timestamp))
ORDER BY r."startsAt" DESC, r."id";

-- name: GetRestriction :one
SELECT r."id", r."countryId", c."name" AS "countryName", c."code" AS "countryCode",
       r."boundaries" AS "ownBoundaries", COALESCE(r."boundaries", a."boundaries", z."boundaries") AS "effectiveBoundaries",
       r."marketplaceAreaId", ta."name" AS "targetAreaName", ta."authorizedAt" AS "targetAreaAuthorizedAt", ta."retiredAt" AS "targetAreaRetiredAt",
       r."operationalZoneId", z."name" AS "targetZoneName", z."marketplaceAreaId" AS "targetZoneAreaId", za."name" AS "targetZoneAreaName",
       z."activatedAt" AS "targetZoneActivatedAt", z."retiredAt" AS "targetZoneRetiredAt",
       r."category", r."reason",
       r."blocksRegistration", r."blocksOrdering", r."blocksPlatformDelivery", r."blocksMerchantDelivery", r."blocksPickup",
       r."startsAt", r."endsAt", r."liftedAt", r."liftedById", r."liftReason", r."createdById", r."createdAt", r."updatedAt"
FROM "GeographicRestriction" r
JOIN "Country" c ON c."id" = r."countryId"
LEFT JOIN "MarketplaceArea" ta ON ta."id" = r."marketplaceAreaId"
LEFT JOIN "MarketplaceArea" a ON a."id" = r."marketplaceAreaId"
LEFT JOIN "OperationalZone" z ON z."id" = r."operationalZoneId"
LEFT JOIN "MarketplaceArea" za ON za."id" = z."marketplaceAreaId"
WHERE r."id" = @id;

-- name: LockRestriction :one
-- The restriction's own row, locked for the rest of the transaction: a
-- modify and a lift that race serialise here, and the loser re-reads the
-- winner's "updatedAt" and "liftedAt".
SELECT r."id", r."updatedAt", r."startsAt", r."endsAt", r."liftedAt"
FROM "GeographicRestriction" r WHERE r."id" = @id FOR UPDATE;

-- name: ShareLockAreaTarget :one
-- A new restriction's area target, share-locked so a retirement racing the
-- create cannot commit between this check and the insert.
SELECT a."id", a."countryId", a."retiredAt" FROM "MarketplaceArea" a WHERE a."id" = @id FOR SHARE;

-- name: ShareLockZoneTarget :one
-- A new restriction's zone target (and its area's country), share-locked
-- for the same reason.
SELECT z."id", a."countryId", z."retiredAt", a."retiredAt" AS "areaRetiredAt"
FROM "OperationalZone" z JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
WHERE z."id" = @id FOR SHARE OF z;

-- name: InsertRestriction :one
INSERT INTO "GeographicRestriction" ("countryId", "boundaries", "marketplaceAreaId", "operationalZoneId", "category", "reason",
       "blocksRegistration", "blocksOrdering", "blocksPlatformDelivery", "blocksMerchantDelivery", "blocksPickup",
       "startsAt", "endsAt", "createdById", "createdAt", "updatedAt")
VALUES (@country_id, sqlc.narg(boundaries)::jsonb, sqlc.narg(marketplace_area_id), sqlc.narg(operational_zone_id), @category, @reason,
        @blocks_registration, @blocks_ordering, @blocks_platform_delivery, @blocks_merchant_delivery, @blocks_pickup,
        @starts_at, sqlc.narg(ends_at), @created_by_id, @now, @now)
RETURNING "id";

-- name: UpdateRestriction :execrows
-- Only a restriction that is neither lifted nor expired at @now.
UPDATE "GeographicRestriction"
SET "boundaries" = sqlc.narg(boundaries)::jsonb, "category" = @category, "reason" = @reason,
    "blocksRegistration" = @blocks_registration, "blocksOrdering" = @blocks_ordering,
    "blocksPlatformDelivery" = @blocks_platform_delivery, "blocksMerchantDelivery" = @blocks_merchant_delivery,
    "blocksPickup" = @blocks_pickup, "startsAt" = @starts_at, "endsAt" = sqlc.narg(ends_at), "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "liftedAt" IS NULL AND ("endsAt" IS NULL OR "endsAt" > @now::timestamp);

-- name: LiftRestriction :execrows
-- A lift before startsAt is a cancellation (§4.3); an expired one cannot be lifted.
UPDATE "GeographicRestriction"
SET "liftedAt" = @now, "liftedById" = @actor_id, "liftReason" = @lift_reason, "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected AND "liftedAt" IS NULL AND ("endsAt" IS NULL OR "endsAt" > @now::timestamp);

-- name: RestrictionSnapshot :one
-- The whole row as the revision stores it (ADR-0003 §2.7), GeoJSON
-- included, the generated geometry left out.
SELECT (to_jsonb(r) - 'geom')::jsonb AS "snapshot" FROM "GeographicRestriction" r WHERE r."id" = @id;

-- name: InsertRestrictionAudit :exec
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@admin_user_id, @action, 'GeographicRestriction', @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: CountRestrictionsOfZone :one
-- Restrictions of any state that target a zone: a zone with one cannot be
-- deleted (the FK would refuse it; this gives the reason).
SELECT count(*)::bigint FROM "GeographicRestriction" WHERE "operationalZoneId" = @id;

-- name: CountRestrictionsOfArea :one
SELECT count(*)::bigint FROM "GeographicRestriction" WHERE "marketplaceAreaId" = @id;
