-- Create enum type "OutletOverrideMode"
CREATE TYPE "OutletOverrideMode" AS ENUM ('FORCE_OPEN', 'FORCE_CLOSED');
-- Create "MerchantOperatingHours" table
CREATE TABLE "MerchantOperatingHours" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "dayOfWeek" "DayOfWeek" NOT NULL,
  "openTime" text NOT NULL,
  "closeTime" text NOT NULL,
  "isClosed" boolean NOT NULL DEFAULT false,
  "isActive" boolean NOT NULL DEFAULT true,
  "validUntil" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantOperatingHours_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantOperatingHours_history_check" CHECK ("isActive" = ("validUntil" IS NULL))
);
-- Create index "MerchantOperatingHours_merchantId_dayOfWeek_active_key" to table: "MerchantOperatingHours"
CREATE UNIQUE INDEX "MerchantOperatingHours_merchantId_dayOfWeek_active_key" ON "MerchantOperatingHours" ("merchantId", "dayOfWeek") WHERE "isActive";
-- Create index "MerchantOperatingHours_merchantId_idx" to table: "MerchantOperatingHours"
CREATE INDEX "MerchantOperatingHours_merchantId_idx" ON "MerchantOperatingHours" ("merchantId");
-- Modify "Outlet" table
ALTER TABLE "Outlet" ADD COLUMN "inheritsOperatingHours" boolean NOT NULL DEFAULT false;
-- Create "OutletAvailabilityOverride" table
CREATE TABLE "OutletAvailabilityOverride" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "mode" "OutletOverrideMode" NOT NULL,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NOT NULL,
  "untilBoundary" boolean NOT NULL,
  "createdByMerchantUserId" text NULL,
  "endedAt" timestamp(3) NULL,
  "endedByMerchantUserId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletAvailabilityOverride_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletAvailabilityOverride_endedByMerchantUserId_fkey" FOREIGN KEY ("endedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletAvailabilityOverride_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletAvailabilityOverride_period_check" CHECK ("endsAt" > "startsAt")
);
-- Create index "OutletAvailabilityOverride_outletId_idx" to table: "OutletAvailabilityOverride"
CREATE INDEX "OutletAvailabilityOverride_outletId_idx" ON "OutletAvailabilityOverride" ("outletId");
-- Create index "OutletAvailabilityOverride_outletId_open_key" to table: "OutletAvailabilityOverride"
CREATE UNIQUE INDEX "OutletAvailabilityOverride_outletId_open_key" ON "OutletAvailabilityOverride" ("outletId") WHERE ("endedAt" IS NULL);
-- Create "OutletReadinessPolicy" table
CREATE TABLE "OutletReadinessPolicy" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "merchantTypeId" text NULL,
  "operatingFormatId" text NULL,
  "activation" text NULL,
  "finance" text NULL,
  "catalogue" text NULL,
  "inspection" text NULL,
  "reason" text NOT NULL,
  "createdByAdminId" text NULL,
  "updatedByAdminId" text NULL,
  "endedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletReadinessPolicy_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletReadinessPolicy_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_updatedByAdminId_fkey" FOREIGN KEY ("updatedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletReadinessPolicy_levels_check" CHECK ((activation = ANY (ARRAY['AUTOMATIC'::text, 'MANUAL'::text])) AND (finance = ANY (ARRAY['ADVISORY'::text, 'REVIEW'::text, 'REQUIRED'::text])) AND (catalogue = ANY (ARRAY['ADVISORY'::text, 'REVIEW'::text, 'REQUIRED'::text])) AND (inspection = 'REQUIRED'::text)),
  CONSTRAINT "OutletReadinessPolicy_speaks_check" CHECK (num_nonnulls(activation, finance, catalogue, inspection) > 0)
);
-- Create index "OutletReadinessPolicy_scope_open_key" to table: "OutletReadinessPolicy"
CREATE UNIQUE INDEX "OutletReadinessPolicy_scope_open_key" ON "OutletReadinessPolicy" ("countryId", (COALESCE("cityId", ''::text)), (COALESCE("merchantTypeId", ''::text)), (COALESCE("operatingFormatId", ''::text))) WHERE ("endedAt" IS NULL);
