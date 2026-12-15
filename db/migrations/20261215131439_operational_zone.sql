-- Geography slice 6 (Go ADR-0003 §2.5, §4.2): operational zones, inside one
-- marketplace area. Written only by the Go backend (geography). Lifecycle is
-- derived (DRAFT / ACTIVE / RETIRED from activatedAt and retiredAt); coverage
-- by the area and sibling non-overlap are enforced by the service under the
-- global boundary lock. Name is unique per area among non-retired zones.
-- Create "OperationalZone" table
CREATE TABLE "OperationalZone" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "marketplaceAreaId" text NOT NULL,
  "name" text NOT NULL,
  "publicName" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson(boundaries), 4326))) STORED,
  "orderingEnabled" boolean NOT NULL DEFAULT false,
  "platformDeliveryEnabled" boolean NOT NULL DEFAULT false,
  "merchantDeliveryEnabled" boolean NOT NULL DEFAULT false,
  "pickupEnabled" boolean NOT NULL DEFAULT false,
  "mealPlansEnabled" boolean NOT NULL DEFAULT false,
  "activatedAt" timestamp(3) NULL,
  "activatedById" text NULL,
  "retiredAt" timestamp(3) NULL,
  "retiredById" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OperationalZone_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OperationalZone_activated_boundary_check" CHECK (("activatedAt" IS NULL) OR (boundaries IS NOT NULL)),
  CONSTRAINT "OperationalZone_boundaries_type_check" CHECK ((boundaries ->> 'type'::text) = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text])),
  CONSTRAINT "OperationalZone_geom_valid_check" CHECK (extensions.st_isvalid(geom))
);
-- Create index "OperationalZone_geom_idx" to table: "OperationalZone"
CREATE INDEX "OperationalZone_geom_idx" ON "OperationalZone" USING GIST ("geom");
-- Create index "OperationalZone_marketplaceAreaId_idx" to table: "OperationalZone"
CREATE INDEX "OperationalZone_marketplaceAreaId_idx" ON "OperationalZone" ("marketplaceAreaId");
-- Create index "OperationalZone_marketplaceAreaId_name_active_key" to table: "OperationalZone"
CREATE UNIQUE INDEX "OperationalZone_marketplaceAreaId_name_active_key" ON "OperationalZone" ("marketplaceAreaId", "name") WHERE ("retiredAt" IS NULL);
