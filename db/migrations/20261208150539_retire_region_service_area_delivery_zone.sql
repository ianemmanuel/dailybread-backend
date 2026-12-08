-- Modify "MealPlanBatchZone" table
ALTER TABLE "MealPlanBatchZone" DROP COLUMN "deliveryZoneId";
-- Modify "Country" table
ALTER TABLE "Country" DROP COLUMN "regionId", ADD COLUMN "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP;
-- Drop "ServiceArea" table
DROP TABLE "ServiceArea";
-- Drop enum type "ServiceAreaMode"
DROP TYPE "ServiceAreaMode";
-- Drop "DeliveryZone" table
DROP TABLE "DeliveryZone";
-- Drop "Region" table
DROP TABLE "Region";
