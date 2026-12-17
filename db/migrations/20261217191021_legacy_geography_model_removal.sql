-- Geography slice 12: the old geography model is removed (Go ADR-0003 §6,
-- §11, §17; decision 13). One geography model remains: Country, City as a
-- locality, MarketplaceArea, OperationalZone and GeographicRestriction.
--
-- Removed: the legacy "Zone" table (replaced by "OperationalZone"),
-- "Outlet"."zoneId" (not written since slice 9; membership is derived, D6),
-- "MarketSignal" (pre-launch interest gathering moves to a future growth or
-- marketing module, decision 13), their four enum types, and the twelve legacy
-- "City" columns (slug, code, timezone and the boundary columns, which moved to
-- MarketplaceArea; the deactivation columns, whose facts the "city.deactivated"
-- AuditLog row already holds and the City API now derives from it).
--
-- DESTRUCTIVE and irreversible: there is no down migration. Recovery is a
-- restore of the pg_dump taken before applying it (the slice 12 runbook in
-- DailyBread/docs/architecture/PROGRESS.md), or a forward migration.
--
-- It refuses to run while any of the removed structures holds data, so nothing
-- is dropped silently: a database with such data needs a reviewed decision
-- (export, or an explicit decision to discard) first. The development database
-- had none when this was written.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "Outlet" WHERE "zoneId" IS NOT NULL) THEN
    RAISE EXCEPTION 'slice 12 guard: an "Outlet" has a legacy "zoneId"; outlet zone membership is derived from its point. Clear it by a reviewed decision before this migration';
  END IF;
  IF EXISTS (SELECT 1 FROM "Zone") THEN
    RAISE EXCEPTION 'slice 12 guard: "Zone" has rows; the legacy zone model is retired (use OperationalZone). Export or discard them by a reviewed decision before this migration';
  END IF;
  IF EXISTS (SELECT 1 FROM "MarketSignal") THEN
    RAISE EXCEPTION 'slice 12 guard: "MarketSignal" has rows; pre-launch interest is no longer stored by Geography (decision 13). Export or discard them by a reviewed decision before this migration';
  END IF;
  IF EXISTS (SELECT 1 FROM "City" WHERE "code" IS NOT NULL OR "slug" IS NOT NULL OR "timezone" IS NOT NULL
      OR "boundary" IS NOT NULL OR "boundingBox" IS NOT NULL OR "osmId" IS NOT NULL OR "boundarySource" IS NOT NULL
      OR "boundarySetAt" IS NOT NULL OR "boundarySetById" IS NOT NULL) THEN
    RAISE EXCEPTION 'slice 12 guard: a "City" has legacy slug, code, timezone or boundary data; a market''s slug, timezone and boundary are the MarketplaceArea''s. Review and clear it before this migration';
  END IF;
  IF EXISTS (SELECT 1 FROM "City" WHERE "deactivatedAt" IS NOT NULL OR "deactivatedByAdminId" IS NOT NULL OR "deactivationReason" IS NOT NULL) THEN
    RAISE EXCEPTION 'slice 12 guard: a "City" has deactivation columns set; the City API derives them from its "city.deactivated" AuditLog row. Check each such city has that row, then clear the columns by a reviewed decision before this migration';
  END IF;
END
$$;
-- Modify "Outlet" table: its foreign key and index first, then the column
ALTER TABLE "Outlet" DROP CONSTRAINT "Outlet_zoneId_fkey";
DROP INDEX "Outlet_zoneId_idx";
ALTER TABLE "Outlet" DROP COLUMN "zoneId";
-- Drop "MarketSignal" table (its foreign keys to City, Zone and MerchantAccount go with it)
DROP TABLE "MarketSignal";
-- Drop "Zone" table (nothing references it any more)
DROP TABLE "Zone";
-- Drop enum type "ZoneLevel"
DROP TYPE "ZoneLevel";
-- Drop enum type "ZoneOperationalStatus"
DROP TYPE "ZoneOperationalStatus";
-- Drop enum type "MarketSignalType"
DROP TYPE "MarketSignalType";
-- Drop enum type "MarketSignalStatus"
DROP TYPE "MarketSignalStatus";
-- Modify "City" table: its legacy unique constraint and indexes first, then the columns
ALTER TABLE "City" DROP CONSTRAINT "City_code_key";
DROP INDEX "City_slug_key";
DROP INDEX "City_slug_idx";
ALTER TABLE "City" DROP COLUMN "code", DROP COLUMN "timezone", DROP COLUMN "boundary", DROP COLUMN "boundarySetAt", DROP COLUMN "boundarySetById", DROP COLUMN "boundarySource", DROP COLUMN "boundingBox", DROP COLUMN "osmId", DROP COLUMN "slug", DROP COLUMN "deactivatedAt", DROP COLUMN "deactivatedByAdminId", DROP COLUMN "deactivationReason";
