-- The ERP's merchant account directory (merchant PLAN 1.6): list, export and
-- one account. Reads only. The country's name and code are Geography's; they
-- are read here to label a row, never decided here.

-- name: ListMerchantAccounts :many
-- Scope: country_ids NULL is every country (GLOBAL); an empty list matches
-- nothing (a MARKET scope has no merchant accounts). country_id narrows to
-- one (already resolved in scope). Search is a case-insensitive substring,
-- with no wildcard characters of its own. Filters are the CountMerchantAccounts
-- ones, line for line.
SELECT a."id", a."userId", a."merchantTypeId", a."otherMerchantType", a."status"::text AS "status",
       a."applicationId", a."countryId", a."legalBusinessName", a."businessEmail", a."businessPhone",
       a."companyRegNumber", a."taxRegistrationNumber", a."taxIdType", a."ownerFirstName", a."ownerLastName",
       a."ownerPhone", a."ownerEmail", a."businessAddress", a."addressLine2", a."postalCode", a."addressVerified",
       a."suspensionReason", a."deactivatedAt", a."deletedAt", a."suspendedAt", a."suspensionUntil",
       a."createdAt", a."updatedAt", a."nextPayoutDate", a."payoutSchedule"::text AS "payoutSchedule",
       a."payoutHoldPlacedAt", a."payoutHoldPlacedBy", a."payoutHoldReason", a."payoutHoldStatus"::text AS "payoutHoldStatus",
       a."commissionRateBps", a."legalEntityId", a."bannedAt", a."banReason",
       c."name" AS "countryName", c."code" AS "countryCode",
       t."name" AS "merchantTypeName",
       u."isBanned" AS "userIsBanned",
       (SELECT count(*) FROM "Outlet" o WHERE o."merchantId" = a."id")::int AS "outletCount"
FROM "MerchantAccount" a
JOIN "Country" c ON c."id" = a."countryId"
JOIN "MerchantType" t ON t."id" = a."merchantTypeId"
LEFT JOIN "MerchantUser" u ON u."id" = a."userId"
WHERE a."deletedAt" IS NULL
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(merchant_type_id)::text IS NULL OR a."merchantTypeId" = sqlc.narg(merchant_type_id)::text)
  AND (NOT @banned_only::bool OR a."status"::text = 'BANNED' OR u."isBanned" IS TRUE)
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(a."legalBusinessName"), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(a."businessEmail"), lower(sqlc.narg(search)::text)) > 0)
ORDER BY
  CASE WHEN @sort::text = 'legalBusinessName' AND @ascending::bool THEN a."legalBusinessName" END ASC,
  CASE WHEN @sort::text = 'legalBusinessName' AND NOT @ascending::bool THEN a."legalBusinessName" END DESC,
  CASE WHEN @sort::text = 'status' AND @ascending::bool THEN a."status" END ASC,
  CASE WHEN @sort::text = 'status' AND NOT @ascending::bool THEN a."status" END DESC,
  CASE WHEN @sort::text = 'createdAt' AND @ascending::bool THEN a."createdAt" END ASC,
  CASE WHEN @sort::text = 'createdAt' AND NOT @ascending::bool THEN a."createdAt" END DESC,
  a."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountMerchantAccounts :one
SELECT count(*)::int
FROM "MerchantAccount" a
LEFT JOIN "MerchantUser" u ON u."id" = a."userId"
WHERE a."deletedAt" IS NULL
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(merchant_type_id)::text IS NULL OR a."merchantTypeId" = sqlc.narg(merchant_type_id)::text)
  AND (NOT @banned_only::bool OR a."status"::text = 'BANNED' OR u."isBanned" IS TRUE)
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(a."legalBusinessName"), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(a."businessEmail"), lower(sqlc.narg(search)::text)) > 0)
;

-- name: CountryIDByRefInScope :one
-- A country reference (id or slug) inside the caller's countries; no row when
-- it is unknown or outside them (the same answer for both).
SELECT "id" FROM "Country"
WHERE ("id" = @ref::text OR "slug" = @ref::text)
  AND (sqlc.narg(country_ids)::text[] IS NULL OR "id" = ANY(sqlc.narg(country_ids)::text[]));

-- name: AccountForAdminRead :one
SELECT a."id", a."userId", a."merchantTypeId", a."otherMerchantType", a."status"::text AS "status",
       a."applicationId", a."countryId", a."legalBusinessName", a."businessEmail", a."businessPhone",
       a."companyRegNumber", a."taxRegistrationNumber", a."taxIdType", a."ownerFirstName", a."ownerLastName",
       a."ownerPhone", a."ownerEmail", a."businessAddress", a."addressLine2", a."postalCode", a."addressVerified",
       a."suspensionReason", a."deactivatedAt", a."deletedAt", a."suspendedAt", a."suspensionUntil",
       a."createdAt", a."updatedAt", a."nextPayoutDate", a."payoutSchedule"::text AS "payoutSchedule",
       a."payoutHoldPlacedAt", a."payoutHoldPlacedBy", a."payoutHoldReason", a."payoutHoldStatus"::text AS "payoutHoldStatus",
       a."commissionRateBps", a."legalEntityId", a."bannedAt", a."banReason", a."identityReleasedAt",
       c."name" AS "countryName", c."code" AS "countryCode", c."slug" AS "countrySlug",
       t."name" AS "merchantTypeName",
       ap."status"::text AS "applicationStatus",
       u."isBanned" AS "userIsBanned", u."banReason" AS "userBanReason", u."bannedAt" AS "userBannedAt",
       (SELECT count(*) FROM "Outlet" o WHERE o."merchantId" = a."id")::int AS "outletCount"
FROM "MerchantAccount" a
JOIN "Country" c ON c."id" = a."countryId"
JOIN "MerchantType" t ON t."id" = a."merchantTypeId"
JOIN "MerchantApplication" ap ON ap."id" = a."applicationId"
LEFT JOIN "MerchantUser" u ON u."id" = a."userId"
WHERE a."id" = @id AND a."deletedAt" IS NULL;

-- name: AccountOutletsForAdmin :many
SELECT o."id", o."name", o."adminStatus"::text AS "adminStatus", o."status"::text AS "status",
       o."reviewStatus"::text AS "reviewStatus", o."cityId", o."latitude", o."longitude",
       o."addressLine1", o."createdAt", ci."name" AS "cityName"
FROM "Outlet" o
LEFT JOIN "City" ci ON ci."id" = o."cityId"
WHERE o."merchantId" = @merchant_id AND o."deletedAt" IS NULL
ORDER BY o."createdAt", o."id";

-- name: OpenSuspensionsOfAccount :many
SELECT "id", "source"::text AS "source", "reason", "startsAt", "endsAt"
FROM "MerchantSuspension"
WHERE "merchantId" = @merchant_id AND "liftedAt" IS NULL
ORDER BY "startsAt", "id";
