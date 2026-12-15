-- Create "GeographyRevision" table
CREATE TABLE "GeographyRevision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "entityType" text NOT NULL,
  "entityId" text NOT NULL,
  "action" text NOT NULL,
  "snapshot" jsonb NOT NULL,
  "reason" text NULL,
  "actorAdminId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "GeographyRevision_entityType_check" CHECK ("entityType" = ANY (ARRAY['MARKETPLACE_AREA'::text, 'OPERATIONAL_ZONE'::text, 'RESTRICTION'::text]))
);
-- Create index "GeographyRevision_entityType_entityId_createdAt_idx" to table: "GeographyRevision"
CREATE INDEX "GeographyRevision_entityType_entityId_createdAt_idx" ON "GeographyRevision" ("entityType", "entityId", "createdAt");
-- Create "MarketplaceArea" table
CREATE TABLE "MarketplaceArea" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "name" text NOT NULL,
  "publicName" text NOT NULL,
  "slug" text NOT NULL,
  "timezone" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson(boundaries), 4326))) STORED,
  "outletRegistrationEnabled" boolean NOT NULL DEFAULT false,
  "externalPlatformDeliveryEnabled" boolean NOT NULL DEFAULT true,
  "externalMerchantDeliveryEnabled" boolean NOT NULL DEFAULT true,
  "authorizedAt" timestamp(3) NULL,
  "authorizedById" text NULL,
  "retiredAt" timestamp(3) NULL,
  "retiredById" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MarketplaceArea_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MarketplaceArea_authorized_boundary_check" CHECK (("authorizedAt" IS NULL) OR (boundaries IS NOT NULL)),
  CONSTRAINT "MarketplaceArea_boundaries_type_check" CHECK ((boundaries ->> 'type'::text) = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text])),
  CONSTRAINT "MarketplaceArea_geom_valid_check" CHECK (extensions.st_isvalid(geom)),
  CONSTRAINT "MarketplaceArea_retired_authorized_check" CHECK (("retiredAt" IS NULL) OR ("authorizedAt" IS NOT NULL))
);
-- Create index "MarketplaceArea_countryId_idx" to table: "MarketplaceArea"
CREATE INDEX "MarketplaceArea_countryId_idx" ON "MarketplaceArea" ("countryId");
-- Create index "MarketplaceArea_countryId_name_active_key" to table: "MarketplaceArea"
CREATE UNIQUE INDEX "MarketplaceArea_countryId_name_active_key" ON "MarketplaceArea" ("countryId", "name") WHERE ("retiredAt" IS NULL);
-- Create index "MarketplaceArea_geom_idx" to table: "MarketplaceArea"
CREATE INDEX "MarketplaceArea_geom_idx" ON "MarketplaceArea" USING GIST ("geom");
-- Create index "MarketplaceArea_slug_active_key" to table: "MarketplaceArea"
CREATE UNIQUE INDEX "MarketplaceArea_slug_active_key" ON "MarketplaceArea" ("slug") WHERE ("retiredAt" IS NULL);
