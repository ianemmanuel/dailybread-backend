-- Create "GeographicRestriction" table
CREATE TABLE "GeographicRestriction" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson(boundaries), 4326))) STORED,
  "marketplaceAreaId" text NULL,
  "operationalZoneId" text NULL,
  "category" text NOT NULL,
  "reason" text NOT NULL,
  "blocksRegistration" boolean NOT NULL DEFAULT false,
  "blocksOrdering" boolean NOT NULL DEFAULT false,
  "blocksPlatformDelivery" boolean NOT NULL DEFAULT false,
  "blocksMerchantDelivery" boolean NOT NULL DEFAULT false,
  "blocksPickup" boolean NOT NULL DEFAULT false,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NULL,
  "liftedAt" timestamp(3) NULL,
  "liftedById" text NULL,
  "liftReason" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "GeographicRestriction_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_operationalZoneId_fkey" FOREIGN KEY ("operationalZoneId") REFERENCES "OperationalZone" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_boundaries_type_check" CHECK ((boundaries IS NULL) OR ((boundaries ->> 'type'::text) = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text]))),
  CONSTRAINT "GeographicRestriction_category_check" CHECK (category = ANY (ARRAY['SECURITY'::text, 'CIVIL_UNREST'::text, 'INFRASTRUCTURE'::text, 'REGULATORY'::text, 'ENVIRONMENTAL'::text, 'PERMANENT_NO_SERVICE'::text, 'OTHER'::text])),
  CONSTRAINT "GeographicRestriction_effect_check" CHECK ("blocksRegistration" OR "blocksOrdering" OR "blocksPlatformDelivery" OR "blocksMerchantDelivery" OR "blocksPickup"),
  CONSTRAINT "GeographicRestriction_geom_valid_check" CHECK ((geom IS NULL) OR extensions.st_isvalid(geom)),
  CONSTRAINT "GeographicRestriction_lift_check" CHECK ((("liftedAt" IS NULL) = ("liftReason" IS NULL)) AND (("liftedAt" IS NULL) = ("liftedById" IS NULL))),
  CONSTRAINT "GeographicRestriction_one_target_check" CHECK (num_nonnulls(boundaries, "marketplaceAreaId", "operationalZoneId") = 1),
  CONSTRAINT "GeographicRestriction_window_check" CHECK (("endsAt" IS NULL) OR ("endsAt" > "startsAt"))
);
-- Create index "GeographicRestriction_countryId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_countryId_idx" ON "GeographicRestriction" ("countryId");
-- Create index "GeographicRestriction_geom_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_geom_idx" ON "GeographicRestriction" USING GIST ("geom");
-- Create index "GeographicRestriction_marketplaceAreaId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_marketplaceAreaId_idx" ON "GeographicRestriction" ("marketplaceAreaId");
-- Create index "GeographicRestriction_operationalZoneId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_operationalZoneId_idx" ON "GeographicRestriction" ("operationalZoneId");
