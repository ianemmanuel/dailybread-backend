-- Customer Part 2, the second of two: applied only once no running Go or Express reads or
-- writes "ConsumerAccount"."countryId", and Express no longer deletes addresses. A
-- customer is one account in every country; the country is each address's own.
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" DROP COLUMN "countryId";
-- Modify "ConsumerMarket" table
ALTER TABLE "ConsumerMarket" DROP CONSTRAINT "ConsumerMarket_defaultAddressId_fkey";
