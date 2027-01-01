-- Writes of "ConsumerAddress" and "ConsumerMarket", of which this module is the only
-- writer. Every one is made on an account the transaction has locked (LockAccount): that
-- is what keeps the limit, the defaults and what is the same address true of requests
-- that arrive together.

-- name: InsertAddress :one
INSERT INTO "ConsumerAddress" ("consumerAccountId", "label", "addressLine1", "addressLine2", "city", "postalCode", "countryId", "latitude", "longitude", "deliveryInstructions")
VALUES (@account_id, @label, @address_line1, @address_line2, @city, @postal_code, @country_id, @latitude, @longitude, @delivery_instructions)
RETURNING "id";

-- name: UpdateAddress :exec
UPDATE "ConsumerAddress" SET "label" = @label, "addressLine1" = @address_line1, "addressLine2" = @address_line2, "city" = @city, "postalCode" = @postal_code,
  "countryId" = @country_id, "latitude" = @latitude, "longitude" = @longitude, "deliveryInstructions" = @delivery_instructions,
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id AND "consumerAccountId" = @account_id;

-- name: DeleteAddress :exec
DELETE FROM "ConsumerAddress" WHERE "id" = @id AND "consumerAccountId" = @account_id;

-- name: EnterMarket :exec
-- An address was saved in the market: the last one they used, and its default when it
-- has none. Nobody chose anything.
INSERT INTO "ConsumerMarket" ("consumerAccountId", "marketplaceAreaId", "defaultAddressId", "lastSelectedAt")
VALUES (@account_id, @area_id, @address_id, clock_timestamp())
ON CONFLICT ("consumerAccountId", "marketplaceAreaId") DO UPDATE SET "lastSelectedAt" = clock_timestamp(),
  "defaultAddressId" = COALESCE("ConsumerMarket"."defaultAddressId", EXCLUDED."defaultAddressId"), "updatedAt" = CURRENT_TIMESTAMP;

-- name: SetMarketAddress :exec
-- The market's default address. It says nothing of which market they use.
INSERT INTO "ConsumerMarket" ("consumerAccountId", "marketplaceAreaId", "defaultAddressId") VALUES (@account_id, @area_id, @address_id)
ON CONFLICT ("consumerAccountId", "marketplaceAreaId") DO UPDATE SET "defaultAddressId" = EXCLUDED."defaultAddressId", "updatedAt" = CURRENT_TIMESTAMP;

-- name: ClearMarketAddress :exec
-- Before an address is deleted or leaves a market, so that none is left pointing at it.
UPDATE "ConsumerMarket" SET "defaultAddressId" = NULL, "updatedAt" = CURRENT_TIMESTAMP
WHERE "consumerAccountId" = @account_id AND "defaultAddressId" = @address_id::text AND "marketplaceAreaId" <> @except_area::text;

-- name: ChooseMarket :one
INSERT INTO "ConsumerMarket" ("consumerAccountId", "marketplaceAreaId", "isDefault", "lastSelectedAt", "chosenAt")
VALUES (@account_id, @area_id, @is_default, clock_timestamp(), CURRENT_TIMESTAMP)
ON CONFLICT ("consumerAccountId", "marketplaceAreaId") DO UPDATE SET "isDefault" = "ConsumerMarket"."isDefault" OR EXCLUDED."isDefault",
  "lastSelectedAt" = clock_timestamp(), "chosenAt" = COALESCE("ConsumerMarket"."chosenAt", EXCLUDED."chosenAt"), "updatedAt" = CURRENT_TIMESTAMP
RETURNING "id";

-- name: ClearDefaultMarket :exec
-- Before another becomes the default: a customer has one at most.
UPDATE "ConsumerMarket" SET "isDefault" = false, "updatedAt" = CURRENT_TIMESTAMP
WHERE "consumerAccountId" = @account_id AND "isDefault" AND "marketplaceAreaId" <> @except_area::text;

-- name: RemoveMarket :exec
DELETE FROM "ConsumerMarket" WHERE "consumerAccountId" = @account_id AND "marketplaceAreaId" = @area_id;

-- name: RemoveUnchosenMarket :exec
-- Its last address is gone, and that is all it was here for.
DELETE FROM "ConsumerMarket" WHERE "consumerAccountId" = @account_id AND "marketplaceAreaId" = @area_id AND "chosenAt" IS NULL;
