-- What an admin reads of customers. Who they may see is the same condition in every
-- query, before anything is searched, counted or paged: everywhere (GLOBAL), or a
-- customer with an address in one of the countries, a chosen market among the areas,
-- or an address placed in the admin's market (placed). Only a market the customer chose
-- themselves counts ("chosenAt"): looking at a city page shows them to nobody. A
-- deleted account is only GLOBAL's.

-- name: Customers :many
SELECT a."id", a."email", a."firstName", a."lastName", a."fullName", a."phone", a."status"::text AS "status", a."suspendedAt", a."createdAt",
  count(*) OVER () AS "total"
FROM "ConsumerAccount" a
WHERE (@everywhere::boolean
    OR EXISTS (SELECT 1 FROM "ConsumerAddress" d WHERE d."consumerAccountId" = a."id" AND d."countryId" = ANY(@countries::text[]))
    OR EXISTS (SELECT 1 FROM "ConsumerMarket" k WHERE k."consumerAccountId" = a."id" AND k."chosenAt" IS NOT NULL AND k."marketplaceAreaId" = ANY(@areas::text[]))
    OR a."id" = ANY(@placed::text[]))
  AND (@everywhere OR a."status" <> 'DELETED')
  AND CASE @status::text WHEN '' THEN a."status" <> 'DELETED' WHEN 'all' THEN true ELSE a."status"::text = @status END
  AND (NOT @incomplete::boolean OR a."status" <> 'DELETED' AND (a."firstName" IS NULL OR a."lastName" IS NULL))
  AND (@search::text = '' OR a."email" ILIKE @search OR a."phone" ILIKE @search OR a."fullName" ILIKE @search
    OR concat_ws(' ', a."firstName", a."lastName") ILIKE @search)
ORDER BY a."createdAt" DESC, a."id" LIMIT @page_size OFFSET @page_offset;

-- name: Customer :one
SELECT a.* FROM "ConsumerAccount" a
WHERE (@everywhere::boolean
    OR EXISTS (SELECT 1 FROM "ConsumerAddress" d WHERE d."consumerAccountId" = a."id" AND d."countryId" = ANY(@countries::text[]))
    OR EXISTS (SELECT 1 FROM "ConsumerMarket" k WHERE k."consumerAccountId" = a."id" AND k."chosenAt" IS NOT NULL AND k."marketplaceAreaId" = ANY(@areas::text[]))
    OR a."id" = ANY(@placed::text[]))
  AND (@everywhere OR a."status" <> 'DELETED')
  AND a."id" = @id;

-- name: CustomerCounts :one
SELECT count(*) FILTER (WHERE a."status" = 'ACTIVE') AS "active", count(*) FILTER (WHERE a."status" = 'SUSPENDED') AS "suspended",
  count(*) FILTER (WHERE a."firstName" IS NULL OR a."lastName" IS NULL) AS "nameIncomplete",
  count(*) FILTER (WHERE a."createdAt" >= CURRENT_TIMESTAMP - interval '30 days') AS "joinedLast30Days"
FROM "ConsumerAccount" a
WHERE (@everywhere::boolean
    OR EXISTS (SELECT 1 FROM "ConsumerAddress" d WHERE d."consumerAccountId" = a."id" AND d."countryId" = ANY(@countries::text[]))
    OR EXISTS (SELECT 1 FROM "ConsumerMarket" k WHERE k."consumerAccountId" = a."id" AND k."chosenAt" IS NOT NULL AND k."marketplaceAreaId" = ANY(@areas::text[]))
    OR a."id" = ANY(@placed::text[]))
  AND (@everywhere OR a."status" <> 'DELETED')
  AND a."status" <> 'DELETED';

-- name: AddressesWithoutMarket :many
-- Addresses in the country whose customer has not chosen the market: only where the
-- pin lies can say whether they are in it.
SELECT d."consumerAccountId" AS "accountId", d."latitude", d."longitude" FROM "ConsumerAddress" d
WHERE d."countryId" = @country_id AND (@account_id::text = '' OR d."consumerAccountId" = @account_id)
  AND NOT EXISTS (SELECT 1 FROM "ConsumerMarket" k WHERE k."consumerAccountId" = d."consumerAccountId" AND k."chosenAt" IS NOT NULL AND k."marketplaceAreaId" = ANY(@areas::text[]));

-- name: ChosenMarkets :many
SELECT "marketplaceAreaId" FROM "ConsumerMarket" WHERE "consumerAccountId" = @id AND "chosenAt" IS NOT NULL AND (@everywhere::boolean OR "marketplaceAreaId" = ANY(@areas::text[]))
ORDER BY "lastSelectedAt" DESC, "id";

-- name: AddressPlaces :many
-- Where the customer's addresses are, of those in the countries: no more of an address
-- than that leaves the database for an admin.
SELECT "latitude", "longitude" FROM "ConsumerAddress" WHERE "consumerAccountId" = @id AND (@everywhere::boolean OR "countryId" = ANY(@countries::text[]))
ORDER BY "createdAt" DESC, "id";

-- name: RecreatedAccounts :many
SELECT "id", "status"::text AS "status", "createdAt" FROM "ConsumerAccount" WHERE "recreatedFromId" = @id OR "id" = sqlc.narg(recreated_from_id)
ORDER BY "createdAt", "id";

-- name: LookupByEmail :many
SELECT * FROM "ConsumerAccount" WHERE "email" = @email::text AND "status" <> 'DELETED' LIMIT 5;

-- name: LookupByPhone :many
-- Not unique: nobody has verified whose it is.
SELECT * FROM "ConsumerAccount" WHERE "phone" = @phone::text AND "status" <> 'DELETED' ORDER BY "createdAt" DESC, "id" LIMIT 5;

-- name: ClosureRecord :one
-- Who closed the account and why. None for one closed before this was recorded.
SELECT COALESCE(r."adminUserId", '')::text AS "adminId", r."metadata" FROM (
  SELECT l."adminUserId", l."metadata", l."createdAt" FROM "AuditLog" l
  WHERE l."entityType" = 'ConsumerAccount' AND l."entityId" = @id::text AND l."action" = 'customer_account.closed'
  UNION ALL
  SELECT v."adminUserId", v."metadata", v."createdAt" FROM "AuditLogArchive" v
  WHERE v."entityType" = 'ConsumerAccount' AND v."entityId" = @id::text AND v."action" = 'customer_account.closed'
) r ORDER BY r."createdAt" DESC LIMIT 1;

-- name: AccountHistory :many
SELECT r."id", COALESCE(r."adminUserId", '')::text AS "adminId", COALESCE(r."consumerAccountId", '')::text AS "customerId", r."action", r."changes", r."metadata", r."createdAt",
  count(*) OVER () AS "total"
FROM (
  SELECT l."id", l."adminUserId", l."consumerAccountId", l."action", l."changes", l."metadata", l."createdAt" FROM "AuditLog" l
  WHERE l."entityType" = 'ConsumerAccount' AND l."entityId" = @id::text
  UNION ALL
  SELECT v."id", v."adminUserId", v."consumerAccountId", v."action", v."changes", v."metadata", v."createdAt" FROM "AuditLogArchive" v
  WHERE v."entityType" = 'ConsumerAccount' AND v."entityId" = @id::text
) r ORDER BY r."createdAt" DESC, r."id" LIMIT @page_size OFFSET @page_offset;
