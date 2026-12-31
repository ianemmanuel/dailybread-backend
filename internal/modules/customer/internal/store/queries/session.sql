-- Read-only queries behind the customer session (Go ADR-0002 §3.1). The address
-- and market ones are the statements Prisma sends for the Express read, without
-- an ORDER BY where Express has none: the order of rows decides tie-breaks
-- in the markets rule, so it must be the order Express sees.

-- name: CustomerProfile :one
SELECT "id", "email", "firstName", "lastName", "fullName", "phone", "countryId", "status"::text, "updatedAt"
FROM "ConsumerAccount"
WHERE "id" = $1;

-- name: AddressRows :many
-- loadAddressBook (customer.address.service.ts).
SELECT "id", "label", "addressLine1", "addressLine2", "city", "postalCode", "countryId",
       "latitude", "longitude", "createdAt"
FROM "ConsumerAddress"
WHERE "consumerAccountId" = $1
ORDER BY "createdAt" DESC;

-- name: MarketRows :many
SELECT "id", "marketplaceAreaId", "isDefault", "defaultAddressId", "lastSelectedAt"
FROM "ConsumerMarket"
WHERE "consumerAccountId" = $1;

-- name: AddressPin :one
-- One address of a customer's own book.
SELECT "latitude", "longitude" FROM "ConsumerAddress" WHERE "id" = @id AND "consumerAccountId" = @customer_id;
