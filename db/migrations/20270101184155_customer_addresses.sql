-- Customer Part 2, the first of two: what the new Go and Express need, and nothing the
-- running ones cannot live with. "ConsumerAccount"."countryId" and the one-column key
-- of "defaultAddressId" go in customer_country_retired, once nothing uses them.
-- Modify "ConsumerAddress" table
ALTER TABLE "ConsumerAddress" ADD CONSTRAINT "ConsumerAddress_latitude_check" CHECK ((latitude >= ('-90'::integer)::double precision) AND (latitude <= (90)::double precision)), ADD CONSTRAINT "ConsumerAddress_longitude_check" CHECK ((longitude >= ('-180'::integer)::double precision) AND (longitude <= (180)::double precision)), ADD COLUMN "deliveryInstructions" text NULL, ADD CONSTRAINT "ConsumerAddress_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "ConsumerAddress_countryId_idx" to table: "ConsumerAddress"
CREATE INDEX "ConsumerAddress_countryId_idx" ON "ConsumerAddress" ("countryId");
-- Create index "ConsumerAddress_id_consumerAccountId_key" to table: "ConsumerAddress"
CREATE UNIQUE INDEX "ConsumerAddress_id_consumerAccountId_key" ON "ConsumerAddress" ("id", "consumerAccountId");
-- Modify "ConsumerMarket" table
ALTER TABLE "ConsumerMarket" ADD COLUMN "chosenAt" timestamp(3) NULL, ADD CONSTRAINT "ConsumerMarket_defaultAddressId_consumerAccountId_fkey" FOREIGN KEY ("defaultAddressId", "consumerAccountId") REFERENCES "ConsumerAddress" ("id", "consumerAccountId") ON UPDATE CASCADE ON DELETE NO ACTION;
-- Hand-written: a default market is one the customer chose. Of the other rows nobody can
-- say, because opening a city page made them too, so they give no admin sight of anybody.
UPDATE "ConsumerMarket" SET "chosenAt" = "lastSelectedAt", "updatedAt" = CURRENT_TIMESTAMP WHERE "isDefault";
