-- Modify "CatalogueMenu" table
ALTER TABLE "CatalogueMenu" ADD COLUMN "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED', ADD COLUMN "flagReasons" text[] NULL, ADD COLUMN "flaggedAt" timestamp(3) NULL, ADD COLUMN "reviewedAt" timestamp(3) NULL, ADD COLUMN "reviewedByAdminId" text NULL, ADD COLUMN "rejectionReason" text NULL;
-- Create index "CatalogueMenu_reviewStatus_idx" to table: "CatalogueMenu"
CREATE INDEX "CatalogueMenu_reviewStatus_idx" ON "CatalogueMenu" ("reviewStatus");
-- Modify "MenuSection" table
ALTER TABLE "MenuSection" ADD COLUMN "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED', ADD COLUMN "flagReasons" text[] NULL, ADD COLUMN "flaggedAt" timestamp(3) NULL, ADD COLUMN "reviewedAt" timestamp(3) NULL, ADD COLUMN "reviewedByAdminId" text NULL, ADD COLUMN "rejectionReason" text NULL;
-- Create index "MenuSection_reviewStatus_idx" to table: "MenuSection"
CREATE INDEX "MenuSection_reviewStatus_idx" ON "MenuSection" ("reviewStatus");
-- Create "OutletCatalogue" table
CREATE TABLE "OutletCatalogue" (
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "menusSince" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId"),
  CONSTRAINT "OutletCatalogue_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Hand-written (ADR-0006 §6). From this release a published menu says what its
-- outlets sell: an outlet with one now is marked. A menu that was published and
-- retired before it never reached a customer, so it marks nothing.
INSERT INTO "OutletCatalogue" ("outletId", "merchantId", "menusSince")
SELECT DISTINCT o."outletId", o."merchantId", CURRENT_TIMESTAMP::timestamp(3)
FROM "CatalogueMenuOutlet" o JOIN "CatalogueMenu" m ON m."id" = o."menuId" WHERE m."status" = 'PUBLISHED';
