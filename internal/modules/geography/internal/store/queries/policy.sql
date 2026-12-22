-- Evaluation facts (Go ADR-0003 §3, §5; geography slice 8). Read only: one
-- statement per evaluation, so every fact of one answer comes from one
-- snapshot. The rules themselves are Go (internal/policy); this only finds
-- what lies at each point. Spatial work stays in SQL (ADR-0004) and every
-- predicate here can use a GiST index.
--
-- Points arrive as parallel arrays, in order (ord = 1..n). Each point's
-- evaluation country (the country whose restrictions apply, decision D1) is
-- its country_ids entry when not '' (registration: the supplied country), else
-- the placement country of the point whose ord is its country_from entry when
-- > 0 (delivery: a destination judged with its outlet's country), else its own
-- placement area's country (point policy). No evaluation country = no
-- restriction applies.
--
-- Placement: the authorized, non-retired area that covers the point
-- (ST_Covers: the edge is inside), the lowest id on a shared edge (§5); then
-- the non-retired zone of that area that covers it, drafts included (§5.2
-- rule 4), lowest id first.
--
-- Restrictions apply when their country is the evaluation country, they are
-- ACTIVE at @at (RestrictionStateAt: not lifted, startsAt <= @at, endsAt null
-- or @at < endsAt) and their geometry covers the point: their own boundary,
-- or the CURRENT boundary of the area or zone they target, retired targets
-- included (decision D2). A target without a boundary covers nothing.

-- name: EvaluationFacts :many
WITH pts AS (
  SELECT s.i::int AS ord,
         extensions.ST_SetSRID(extensions.ST_MakePoint((@lngs::float8[])[s.i], (@lats::float8[])[s.i]), 4326) AS g,
         (@country_ids::text[])[s.i] AS cid, (@country_from::int[])[s.i] AS cfrom
  FROM generate_series(1, cardinality(@lngs::float8[])) AS s(i)
), placed AS (
  SELECT p.ord, p.g, p.cid, p.cfrom,
         a."id" AS area_id, a."countryId" AS area_country, a."name" AS area_name, a."publicName" AS area_public_name, a."slug" AS area_slug,
         a."timezone" AS area_timezone, a."outletRegistrationEnabled" AS area_registration,
         a."externalPlatformDeliveryEnabled" AS area_ext_platform, a."externalMerchantDeliveryEnabled" AS area_ext_merchant,
         z."id" AS zone_id, z."name" AS zone_name, z."publicName" AS zone_public_name,
         (z."activatedAt" IS NOT NULL) AS zone_active,
         z."orderingEnabled" AS zone_ordering, z."platformDeliveryEnabled" AS zone_platform,
         z."merchantDeliveryEnabled" AS zone_merchant, z."pickupEnabled" AS zone_pickup, z."mealPlansEnabled" AS zone_meal_plans
  FROM pts p
  LEFT JOIN LATERAL (
    SELECT ma.* FROM "MarketplaceArea" ma
    WHERE ma."authorizedAt" IS NOT NULL AND ma."retiredAt" IS NULL AND extensions.ST_Covers(ma."geom", p.g)
    ORDER BY ma."id" LIMIT 1) a ON true
  LEFT JOIN LATERAL (
    SELECT oz.* FROM "OperationalZone" oz
    WHERE oz."marketplaceAreaId" = a."id" AND oz."retiredAt" IS NULL AND extensions.ST_Covers(oz."geom", p.g)
    ORDER BY oz."id" LIMIT 1) z ON true
), ctx AS (
  SELECT pl.*,
         CASE WHEN pl.cid <> '' THEN pl.cid
              WHEN pl.cfrom > 0 THEN (SELECT o.area_country FROM placed o WHERE o.ord = pl.cfrom)
              ELSE pl.area_country END AS eval_country
  FROM placed pl
)
SELECT c.ord::int AS "ord",
       COALESCE(c.area_id, '')::text AS "areaId", COALESCE(c.area_country, '')::text AS "areaCountryId",
       COALESCE(c.area_name, '')::text AS "areaName", COALESCE(c.area_public_name, '')::text AS "areaPublicName",
       COALESCE(c.area_slug, '')::text AS "areaSlug",
       COALESCE(c.area_timezone, '')::text AS "areaTimezone", COALESCE(c.area_registration, false)::boolean AS "areaRegistration",
       COALESCE(c.area_ext_platform, false)::boolean AS "areaExtPlatform", COALESCE(c.area_ext_merchant, false)::boolean AS "areaExtMerchant",
       COALESCE(c.zone_id, '')::text AS "zoneId", COALESCE(c.zone_name, '')::text AS "zoneName",
       COALESCE(c.zone_public_name, '')::text AS "zonePublicName", COALESCE(c.zone_active, false)::boolean AS "zoneActive",
       COALESCE(c.zone_ordering, false)::boolean AS "zoneOrdering", COALESCE(c.zone_platform, false)::boolean AS "zonePlatform",
       COALESCE(c.zone_merchant, false)::boolean AS "zoneMerchant", COALESCE(c.zone_pickup, false)::boolean AS "zonePickup",
       COALESCE(c.zone_meal_plans, false)::boolean AS "zoneMealPlans",
       COALESCE(ec."id", '')::text AS "evalCountryId", COALESCE(ec."name", '')::text AS "evalCountryName",
       COALESCE(ec."code", '')::text AS "evalCountryCode", COALESCE(ec."status"::text, '')::text AS "evalCountryStatus",
       COALESCE(ec."readyForMerchantOnboarding", false)::boolean AS "evalCountryMerchantReady",
       COALESCE(ec."readyForCustomerOperations", false)::boolean AS "evalCountryCustomerReady",
       COALESCE(rs.blocks_registration, false)::boolean AS "blocksRegistration",
       COALESCE(rs.blocks_ordering, false)::boolean AS "blocksOrdering",
       COALESCE(rs.blocks_platform, false)::boolean AS "blocksPlatformDelivery",
       COALESCE(rs.blocks_merchant, false)::boolean AS "blocksMerchantDelivery",
       COALESCE(rs.blocks_pickup, false)::boolean AS "blocksPickup",
       COALESCE(rs.details, '[]'::jsonb)::jsonb AS "restrictions"
FROM ctx c
LEFT JOIN "Country" ec ON ec."id" = c.eval_country
LEFT JOIN LATERAL (
  SELECT bool_or(r."blocksRegistration") AS blocks_registration, bool_or(r."blocksOrdering") AS blocks_ordering,
         bool_or(r."blocksPlatformDelivery") AS blocks_platform, bool_or(r."blocksMerchantDelivery") AS blocks_merchant,
         bool_or(r."blocksPickup") AS blocks_pickup,
         jsonb_agg(jsonb_build_object(
           'id', r."id",
           'targetKind', CASE WHEN r."marketplaceAreaId" IS NOT NULL THEN 'MARKETPLACE_AREA'
                              WHEN r."operationalZoneId" IS NOT NULL THEN 'OPERATIONAL_ZONE' ELSE 'BOUNDARY' END,
           'targetId', COALESCE(r."marketplaceAreaId", r."operationalZoneId"),
           'category', r."category", 'reason', r."reason",
           'blocksRegistration', r."blocksRegistration", 'blocksOrdering', r."blocksOrdering",
           'blocksPlatformDelivery', r."blocksPlatformDelivery", 'blocksMerchantDelivery', r."blocksMerchantDelivery",
           'blocksPickup', r."blocksPickup",
           'startsAt', r."startsAt", 'endsAt', r."endsAt") ORDER BY r."id") AS details
  FROM (
    SELECT gr.* FROM "GeographicRestriction" gr
    WHERE gr."geom" IS NOT NULL AND extensions.ST_Covers(gr."geom", c.g)
    UNION
    SELECT gr.* FROM "MarketplaceArea" ta JOIN "GeographicRestriction" gr ON gr."marketplaceAreaId" = ta."id"
    WHERE extensions.ST_Covers(ta."geom", c.g)
    UNION
    SELECT gr.* FROM "OperationalZone" tz JOIN "GeographicRestriction" gr ON gr."operationalZoneId" = tz."id"
    WHERE extensions.ST_Covers(tz."geom", c.g)
  ) r
  WHERE c.eval_country IS NOT NULL
    AND r."countryId" = c.eval_country
    AND r."liftedAt" IS NULL
    AND r."startsAt" <= @at::timestamp
    AND (r."endsAt" IS NULL OR @at::timestamp < r."endsAt")
) rs ON true
ORDER BY c.ord;

-- name: CountryTakesMerchants :one
-- countryOpen(c, true) in internal/policy, for a question with no point.
SELECT EXISTS (SELECT 1 FROM "Country" WHERE "id" = @id AND "status" = 'ACTIVE' AND "readyForMerchantOnboarding");
