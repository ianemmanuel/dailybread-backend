-- What Merchant Management answers Compliance about its merchants and outlets
-- (package subjects; merchant PLAN 4, docs/table-ownership.md).

-- name: LockMerchantSubject :one
SELECT "id" FROM "MerchantAccount" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: ShareOutletMerchant :one
-- Taken before the outlet's row: what a settlement writes refers to the
-- merchant, so without it an outlet's and its merchant's could wait on each
-- other.
SELECT m."id" FROM "MerchantAccount" m WHERE m."id" = (SELECT o."merchantId" FROM "Outlet" o WHERE o."id" = @outlet_id) FOR KEY SHARE;

-- name: LockOutletSubject :one
SELECT "id" FROM "Outlet" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: MerchantSubjects :many
-- The merchants with these ids, in the countries (nil: every one).
SELECT m."id", m."applicationId", m."legalBusinessName", m."businessEmail", m."countryId", m."merchantTypeId", m."status"::text AS "status", m."createdAt"
FROM "MerchantAccount" m
WHERE m."id" = ANY(@ids::text[])
  AND (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (@deleted_too::bool OR m."deletedAt" IS NULL)
ORDER BY m."id";

-- name: OutletSubjects :many
-- The outlets with these ids, of merchants in the countries (nil: every one),
-- each with its merchant.
SELECT o."id", o."name", o."addressLine1", o."cityId", o."operatingFormatId", o."status"::text AS "status", o."createdAt",
       o."merchantId", m."applicationId", m."legalBusinessName", m."businessEmail", m."countryId", m."merchantTypeId", m."status"::text AS "merchantStatus", m."createdAt" AS "merchantCreatedAt"
FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = ANY(@ids::text[])
  AND (sqlc.narg(merchant_id)::text IS NULL OR o."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (@deleted_too::bool OR o."deletedAt" IS NULL AND m."deletedAt" IS NULL)
ORDER BY o."id";

-- name: OutletIDsOfMerchant :many
SELECT "id" FROM "Outlet" WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL ORDER BY "id";

-- name: ListedOutlets :many
-- The main outlet first, then by name: the order the merchant app lists them in.
SELECT "id", "name", concat_ws(', ', "addressLine1", "addressLine2")::text AS "address", "status"::text AS "status"
FROM "Outlet" WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL ORDER BY "isMainOutlet" DESC, "name", "id";

-- name: MerchantUserEmails :many
SELECT "id", "email" FROM "MerchantUser" WHERE "id" = ANY(@ids::text[]);

-- name: MerchantIDPage :many
SELECT "id" FROM "MerchantAccount" WHERE "deletedAt" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: OutletIDPage :many
SELECT "id" FROM "Outlet" WHERE "deletedAt" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: BusinessTypesByID :many
SELECT "id", "name", ("deletedAt" IS NULL)::bool AS "live" FROM "MerchantType" WHERE "id" = ANY(@ids::text[]);

-- name: OperatingFormatNames :many
SELECT "id", "name" FROM "OperatingFormat" WHERE "id" = ANY(@ids::text[]);
