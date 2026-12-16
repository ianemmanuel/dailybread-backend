-- Customer Management: a customer's chosen market (ConsumerMarket, "Your
-- cities") is keyed by the MarketplaceArea, not the City (Go ADR-0003
-- decision 1 and §11; geography slice 10). City and MarketplaceArea have no
-- stored link (decision 1), so an existing City-keyed row has NO
-- deterministic area: this migration does not guess one. It refuses to run
-- while any row exists, so no customer preference is dropped or misassigned
-- silently. A database with rows needs a reviewed, separate mapping first
-- (or an explicit decision to discard them). The dev database had 0 rows.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "ConsumerMarket") THEN
    RAISE EXCEPTION 'ConsumerMarket has rows keyed by City; map them to MarketplaceAreas before this migration (no deterministic City-to-area mapping exists)';
  END IF;
END
$$;
-- Modify "ConsumerMarket" table
ALTER TABLE "ConsumerMarket" DROP COLUMN "cityId", ADD COLUMN "marketplaceAreaId" text NOT NULL, ADD CONSTRAINT "ConsumerMarket_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "ConsumerMarket_consumerAccountId_marketplaceAreaId_key" to table: "ConsumerMarket"
CREATE UNIQUE INDEX "ConsumerMarket_consumerAccountId_marketplaceAreaId_key" ON "ConsumerMarket" ("consumerAccountId", "marketplaceAreaId");
-- Create index "ConsumerMarket_marketplaceAreaId_idx" to table: "ConsumerMarket"
CREATE INDEX "ConsumerMarket_marketplaceAreaId_idx" ON "ConsumerMarket" ("marketplaceAreaId");
