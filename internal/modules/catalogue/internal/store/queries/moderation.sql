-- name: ActionReasonByCode :one
-- A controlled reason for an action: the country's own row, else the global one.
SELECT "id", "code", "label", COALESCE("description", '')::text AS "description", COALESCE("appliesTo", '{}')::text[] AS "appliesTo" FROM "AdminActionReason"
WHERE "code" = @code AND "isActive" AND ("countryId" IS NULL OR "countryId" = @country_id::text)
ORDER BY ("countryId" IS NOT NULL) DESC LIMIT 1;

-- name: SetItemVerdict :exec
UPDATE "MenuItem" SET "reviewStatus" = @review_status, "rejectionReason" = sqlc.narg(rejection_reason), "reviewedAt" = @now, "reviewedByAdminId" = @admin_id::text,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetGroupVerdict :exec
UPDATE "ModifierGroup" SET "reviewStatus" = @review_status, "rejectionReason" = sqlc.narg(rejection_reason), "reviewedAt" = @now, "reviewedByAdminId" = @admin_id::text,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetAddOnVerdict :exec
UPDATE "AddOn" SET "reviewStatus" = @review_status, "rejectionReason" = sqlc.narg(rejection_reason), "reviewedAt" = @now, "reviewedByAdminId" = @admin_id::text,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetItemSanction :exec
-- A ban supersedes a suspension, and lifting either clears both marks.
UPDATE "MenuItem" SET "adminStatus" = @admin_status::"MealStatus",
  "adminSuspendedAt" = CASE WHEN @admin_status::"MealStatus" = 'SUSPENDED' THEN @now::timestamp END,
  "adminBannedAt" = CASE WHEN @admin_status::"MealStatus" = 'BANNED' THEN @now::timestamp END,
  "updatedAt" = GREATEST(@now::timestamp, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: OfferingForControl :one
SELECT l.* FROM "Meal" l WHERE l."id" = @id FOR UPDATE;

-- name: SetOfferingControl :exec
-- The platform's columns only: never what the merchant set.
UPDATE "Meal" SET "adminStatus" = @admin_status, "adminSuspendedAt" = sqlc.narg(suspended_at), "adminHiddenAt" = sqlc.narg(hidden_at), "updatedAt" = @now WHERE "id" = @id;
