-- The merchants and outlets Compliance judges. They are Merchant Management's
-- rows: read here for what the rules depend on (and to serialise judgements of
-- one subject), never written, except the outlet's clearance, which is
-- Compliance's column (docs/table-ownership.md).

-- name: MerchantSubject :one
SELECT m."id", m."applicationId", m."legalBusinessName", m."businessEmail", m."countryId", m."merchantTypeId", m."status"::text AS "status", m."createdAt",
       COALESCE(c."timezones"[1], 'UTC')::text AS "zone"
FROM "MerchantAccount" m JOIN "Country" c ON c."id" = m."countryId"
WHERE m."id" = @id AND m."deletedAt" IS NULL;

-- name: LockMerchantSubject :one
SELECT "id" FROM "MerchantAccount" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: OutletSubject :one
SELECT o."id", o."name", o."merchantId", o."cityId", o."operatingFormatId", o."status"::text AS "status", o."createdAt",
       o."clearanceStatus"::text AS "clearanceStatus", o."clearanceUpdatedAt",
       m."legalBusinessName", m."countryId", m."merchantTypeId", m."status"::text AS "merchantStatus", m."createdAt" AS "merchantCreatedAt",
       COALESCE(c."timezones"[1], 'UTC')::text AS "zone", c."outletInspectionPolicy"::text AS "inspectionPolicy"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
JOIN "Country" c ON c."id" = m."countryId"
WHERE o."id" = @id AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL;

-- name: ShareOutletMerchant :one
-- Taken before the outlet's row: what a settlement writes refers to the
-- merchant, so without it an outlet's and its merchant's could wait on each
-- other.
SELECT m."id" FROM "MerchantAccount" m WHERE m."id" = (SELECT o."merchantId" FROM "Outlet" o WHERE o."id" = @outlet_id) FOR KEY SHARE;

-- name: LockOutletSubject :one
SELECT "id" FROM "Outlet" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: OutletIDsOfMerchant :many
SELECT "id" FROM "Outlet" WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL ORDER BY "id";

-- name: MerchantSubjectPage :many
SELECT "id" FROM "MerchantAccount" WHERE "deletedAt" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: OutletSubjectPage :many
SELECT "id" FROM "Outlet" WHERE "deletedAt" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: SetOutletClearance :exec
UPDATE "Outlet"
SET "clearanceStatus" = @status::"OutletClearanceStatus", "clearanceUpdatedAt" = @now, "updatedAt" = @now
WHERE "id" = @outlet_id;
