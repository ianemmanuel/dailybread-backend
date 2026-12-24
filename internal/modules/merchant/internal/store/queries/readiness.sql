-- Readiness policies (package readiness; merchant PLAN 4.1): what a country, a
-- city, a business type or an operating format asks of an outlet before it may
-- trade. A policy is ended, never deleted.

-- name: MatchingReadinessPolicies :many
SELECT "activation", "finance", "catalogue", "inspection"
FROM "OutletReadinessPolicy"
WHERE "endedAt" IS NULL AND "countryId" = @country_id
  AND ("cityId" IS NULL OR "cityId" = @city_id)
  AND ("merchantTypeId" IS NULL OR "merchantTypeId" = @merchant_type_id)
  AND ("operatingFormatId" IS NULL OR "operatingFormatId" = sqlc.narg(operating_format_id))
ORDER BY "id";

-- name: ListReadinessPolicies :many
SELECT * FROM "OutletReadinessPolicy"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR "countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (@ended_too::bool OR "endedAt" IS NULL)
ORDER BY "endedAt" DESC NULLS FIRST, "countryId", "createdAt", "id"
LIMIT 500;

-- name: ReadinessPolicyForUpdate :one
SELECT * FROM "OutletReadinessPolicy" WHERE "id" = @id AND "endedAt" IS NULL FOR UPDATE;

-- name: InsertReadinessPolicy :one
INSERT INTO "OutletReadinessPolicy" ("countryId", "cityId", "merchantTypeId", "operatingFormatId", "activation", "finance", "catalogue", "inspection",
                                     "reason", "financeLegalBasis", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@country_id, @city_id, @merchant_type_id, @operating_format_id, @activation, @finance, @catalogue, @inspection, @reason, @finance_legal_basis, @admin_id, @now, @now)
RETURNING *;

-- name: UpdateReadinessPolicy :one
UPDATE "OutletReadinessPolicy"
SET "activation" = @activation, "finance" = @finance, "catalogue" = @catalogue, "inspection" = @inspection, "reason" = @reason,
    "financeLegalBasis" = @finance_legal_basis, "updatedByAdminId" = @admin_id, "updatedAt" = @now
WHERE "id" = @id
RETURNING *;

-- name: EndReadinessPolicy :execrows
UPDATE "OutletReadinessPolicy" SET "endedAt" = @now, "updatedByAdminId" = @admin_id, "updatedAt" = @now WHERE "id" = @id AND "endedAt" IS NULL;

-- name: ReadinessScopeExists :one
SELECT (sqlc.narg(merchant_type_id)::text IS NULL OR EXISTS (SELECT 1 FROM "MerchantType" WHERE "id" = sqlc.narg(merchant_type_id)::text AND "deletedAt" IS NULL))::bool AS "merchantType",
       (sqlc.narg(operating_format_id)::text IS NULL OR EXISTS (SELECT 1 FROM "OperatingFormat" WHERE "id" = sqlc.narg(operating_format_id)::text))::bool AS "operatingFormat";
