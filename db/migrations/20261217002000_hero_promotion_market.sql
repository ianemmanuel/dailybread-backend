-- HeroPromotion: a CITY promotion becomes a MARKET promotion (Go ADR-0003 §15).
-- Marketing still owns the table; the market is a MarketplaceArea, named by id.
--
-- HAND-WRITTEN. Atlas cannot express this change: it refuses to drop the enum
-- value CITY, and recreating the type would move the value. The resolver
-- ranks by "scope" ASC, so MARKET must keep CITY's first position;
-- RENAME VALUE keeps it.
--
-- PRODUCTION DATA. There is no stored City -> MarketplaceArea link (ADR-0003
-- decision 1), so a CITY promotion cannot be given a market deterministically.
-- This migration therefore REFUSES to run while any CITY-scoped row exists,
-- archived and soft-deleted rows included. Before applying it to a database
-- that has some, the owner must map each one to a market (or archive and
-- re-create it as a MARKET promotion after this migration) by an approved,
-- reviewed data change. GLOBAL and COUNTRY rows carry no city and are kept
-- unchanged. The development database had none.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "HeroPromotion" WHERE "scope" = 'CITY' OR "cityId" IS NOT NULL) THEN
    RAISE EXCEPTION 'HeroPromotion has CITY-scoped rows; map each to a MarketplaceArea before this migration (no deterministic City-to-market mapping exists)';
  END IF;
END $$;
-- Rename the enum value in place (position kept)
ALTER TYPE "HeroPromotionScope" RENAME VALUE 'CITY' TO 'MARKET';
-- Drop index "HeroPromotion_cityId_status_idx" from table: "HeroPromotion"
DROP INDEX "HeroPromotion_cityId_status_idx";
-- Modify "HeroPromotion" table
ALTER TABLE "HeroPromotion" DROP CONSTRAINT "HeroPromotion_cityId_fkey", DROP COLUMN "cityId", ADD COLUMN "marketplaceAreaId" text NULL, ADD CONSTRAINT "HeroPromotion_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "HeroPromotion_marketplaceAreaId_status_idx" to table: "HeroPromotion"
CREATE INDEX "HeroPromotion_marketplaceAreaId_status_idx" ON "HeroPromotion" ("marketplaceAreaId", "status");
