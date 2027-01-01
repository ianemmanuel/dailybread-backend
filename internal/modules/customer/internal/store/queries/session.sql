-- Read-only queries behind the customer session (Go ADR-0002 §3.1) and the address
-- book. The order of rows decides ties in the markets rule.

-- name: CustomerProfile :one
SELECT "id", "email", "firstName", "lastName", "fullName", "phone", "status"::text, "updatedAt"
FROM "ConsumerAccount"
WHERE "id" = $1;

-- name: AddressRows :many
SELECT "id", "label", "addressLine1", "addressLine2", "city", "postalCode", "countryId",
       "latitude", "longitude", "deliveryInstructions", "createdAt", "updatedAt"
FROM "ConsumerAddress"
WHERE "consumerAccountId" = $1
ORDER BY "createdAt" DESC, "id";

-- name: MarketRows :many
SELECT "id", "marketplaceAreaId", "isDefault", "defaultAddressId", "lastSelectedAt", "chosenAt"
FROM "ConsumerMarket"
WHERE "consumerAccountId" = $1
ORDER BY "createdAt", "id";

-- name: AddressPin :one
-- One address of a customer's own book.
SELECT "latitude", "longitude" FROM "ConsumerAddress" WHERE "id" = @id AND "consumerAccountId" = @customer_id;
