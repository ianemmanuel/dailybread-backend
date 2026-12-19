-- AdminUserScope: the CITY tier becomes MARKET (Go ADR-0002 §2.4 as amended
-- in geography slice 13; Go ADR-0003 §7, decision 8). IAM still owns the
-- table; the market is a MarketplaceArea, named by id together with its
-- country.
--
-- HAND-WRITTEN. Atlas cannot express this change: it refuses to drop the enum
-- value CITY. RENAME VALUE keeps the value's position and, unlike ADD VALUE,
-- may be used in the same transaction.
--
-- PRODUCTION DATA. There is no stored City -> MarketplaceArea link (ADR-0003
-- decision 1), so a CITY assignment cannot be given a market
-- deterministically. This migration therefore REFUSES to run while any
-- CITY-scoped row exists. Before applying it to a database that has some,
-- each such admin must be reassigned explicitly (PUT
-- /api/admin/v1/users/{id}/assignment: audited, clears grants) to GLOBAL,
-- COUNTRY, or, once this migration has run, a MARKET. GLOBAL and COUNTRY rows
-- carry no city and are kept unchanged. The development database had none.
--
-- DEPLOYMENT. Old code selects "cityId" and new code selects
-- "marketplaceAreaId", so neither runs against the other's schema: stop both
-- backends, take a pg_dump, apply, start the new builds.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "AdminUserScope" WHERE "scopeType" = 'CITY' OR "cityId" IS NOT NULL) THEN
    RAISE EXCEPTION 'AdminUserScope has CITY-scoped rows; reassign each admin explicitly before this migration (no deterministic City-to-market mapping exists)';
  END IF;
END $$;
-- Rename the enum value in place (position kept)
ALTER TYPE "AdminScopeType" RENAME VALUE 'CITY' TO 'MARKET';
-- Create index "MarketplaceArea_id_countryId_key" to table: "MarketplaceArea"
CREATE UNIQUE INDEX "MarketplaceArea_id_countryId_key" ON "MarketplaceArea" ("id", "countryId");
-- Drop index "AdminUserScope_adminUserId_scopeType_countryId_cityId_key" from table: "AdminUserScope"
DROP INDEX "AdminUserScope_adminUserId_scopeType_countryId_cityId_key";
-- Drop index "AdminUserScope_cityId_idx" from table: "AdminUserScope"
DROP INDEX "AdminUserScope_cityId_idx";
-- Modify "AdminUserScope" table
ALTER TABLE "AdminUserScope" DROP CONSTRAINT "AdminUserScope_shape_check", DROP CONSTRAINT "AdminUserScope_cityId_fkey", DROP COLUMN "cityId", ADD COLUMN "marketplaceAreaId" text NULL, ADD CONSTRAINT "AdminUserScope_shape_check" CHECK ((("scopeType" = 'GLOBAL'::"AdminScopeType") AND ("countryId" IS NULL) AND ("marketplaceAreaId" IS NULL)) OR (("scopeType" = 'COUNTRY'::"AdminScopeType") AND ("countryId" IS NOT NULL) AND ("marketplaceAreaId" IS NULL)) OR (("scopeType" = 'MARKET'::"AdminScopeType") AND ("countryId" IS NOT NULL) AND ("marketplaceAreaId" IS NOT NULL))), ADD CONSTRAINT "AdminUserScope_marketplaceAreaId_countryId_fkey" FOREIGN KEY ("marketplaceAreaId", "countryId") REFERENCES "MarketplaceArea" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Named explicitly: the default name would be 68 characters, which Postgres
-- truncates to 63 and leaves as drift against this schema.
-- Create index "AdminUserScope_adminUserId_scopeType_countryId_areaId_key" to table: "AdminUserScope"
CREATE UNIQUE INDEX "AdminUserScope_adminUserId_scopeType_countryId_areaId_key" ON "AdminUserScope" ("adminUserId", "scopeType", "countryId", "marketplaceAreaId");
-- Create index "AdminUserScope_marketplaceAreaId_idx" to table: "AdminUserScope"
CREATE INDEX "AdminUserScope_marketplaceAreaId_idx" ON "AdminUserScope" ("marketplaceAreaId");
