-- Appeals (merchant PLAN 2.6): a formal dispute of a rejection, a platform
-- suspension or a ban. The Go merchant module is the only writer; every
-- update names the holder and status it read, so a race changes no row.

-- name: AppealByID :one
SELECT sqlc.embed(p), COALESCE(a."legalBusinessName", m."legalBusinessName", '')::text AS "subjectName", COALESCE(a."countryId", m."countryId")::text AS "countryId"
FROM "MerchantAppeal" p
LEFT JOIN "MerchantApplication" a ON a."id" = p."applicationId"
LEFT JOIN "MerchantAccount" m ON m."id" = p."merchantId"
WHERE p."id" = @id;

-- name: AppealForUpdate :one
SELECT * FROM "MerchantAppeal" WHERE "id" = @id FOR UPDATE;

-- name: ListAppeals :many
SELECT sqlc.embed(p), COALESCE(a."legalBusinessName", m."legalBusinessName", '')::text AS "subjectName", COALESCE(a."countryId", m."countryId")::text AS "countryId"
FROM "MerchantAppeal" p
LEFT JOIN "MerchantApplication" a ON a."id" = p."applicationId"
LEFT JOIN "MerchantAccount" m ON m."id" = p."merchantId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR COALESCE(a."countryId", m."countryId") = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR COALESCE(a."countryId", m."countryId") = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR p."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(subject_type)::text IS NULL OR p."subjectType"::text = sqlc.narg(subject_type)::text)
  AND (@queue::text <> 'mine' OR p."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unclaimed' OR p."assignedReviewerId" IS NULL)
  AND (@queue::text <> 'escalated' OR p."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'escalated_unclaimed' OR p."status" = 'ESCALATED')
  AND (sqlc.narg(search)::text IS NULL OR strpos(lower(COALESCE(a."legalBusinessName", m."legalBusinessName", '')), lower(sqlc.narg(search)::text)) > 0)
ORDER BY p."createdAt" DESC, p."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountAppeals :one
SELECT count(*)::int
FROM "MerchantAppeal" p
LEFT JOIN "MerchantApplication" a ON a."id" = p."applicationId"
LEFT JOIN "MerchantAccount" m ON m."id" = p."merchantId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR COALESCE(a."countryId", m."countryId") = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR COALESCE(a."countryId", m."countryId") = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR p."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(subject_type)::text IS NULL OR p."subjectType"::text = sqlc.narg(subject_type)::text)
  AND (@queue::text <> 'mine' OR p."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unclaimed' OR p."assignedReviewerId" IS NULL)
  AND (@queue::text <> 'escalated' OR p."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'escalated_unclaimed' OR p."status" = 'ESCALATED')
  AND (sqlc.narg(search)::text IS NULL OR strpos(lower(COALESCE(a."legalBusinessName", m."legalBusinessName", '')), lower(sqlc.narg(search)::text)) > 0);

-- name: InsertAppeal :one
INSERT INTO "MerchantAppeal" ("subjectType", "applicationId", "merchantId", "reason", "createdByAdminId", "originalDecisionByAdminId", "createdAt", "updatedAt")
VALUES (@subject_type, sqlc.narg(application_id), sqlc.narg(merchant_id), @reason, @admin_id, sqlc.narg(original_decision_by), @now, @now)
RETURNING *;

-- name: LatestAppealStatus :one
SELECT "status"::text FROM "MerchantAppeal"
WHERE "subjectType" = @subject_type AND ("applicationId" = @subject_id::text OR "merchantId" = @subject_id::text)
ORDER BY "createdAt" DESC, "id" LIMIT 1;

-- name: AssignAppeal :execrows
UPDATE "MerchantAppeal"
SET "assignedReviewerId" = @to_admin::text, "assignedAt" = @now, "status" = 'UNDER_REVIEW', "claimedFromEscalation" = @from_escalation, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('OPEN', 'UNDER_REVIEW', 'ESCALATED') AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(from_admin)::text;

-- name: EscalateAppeal :execrows
UPDATE "MerchantAppeal"
SET "assignedReviewerId" = NULL, "assignedAt" = NULL, "status" = 'ESCALATED', "escalatedByAdminId" = @by_admin::text, "escalatedAt" = @now, "escalationReason" = @reason::text,
    "claimedFromEscalation" = false, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('OPEN', 'UNDER_REVIEW') AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(from_admin)::text;

-- name: ResolveAppeal :execrows
UPDATE "MerchantAppeal"
SET "status" = @outcome, "resolvedAt" = @now, "resolvedByAdminId" = @admin_id::text, "resolutionNote" = sqlc.narg(note),
    "sameReviewerJustification" = sqlc.narg(justification), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'UNDER_REVIEW' AND "assignedReviewerId" = @admin_id::text;

-- name: MarkAppealStale :exec
UPDATE "MerchantAppeal" SET "staleNotifiedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: StaleAppeals :many
-- Appeals nobody has claimed since @before, in countries that are live.
SELECT p."id", p."createdAt", p."staleNotifiedAt", COALESCE(a."countryId", m."countryId")::text AS "countryId",
       COALESCE(a."legalBusinessName", m."legalBusinessName", 'A merchant')::text AS "subjectName"
FROM "MerchantAppeal" p
LEFT JOIN "MerchantApplication" a ON a."id" = p."applicationId"
LEFT JOIN "MerchantAccount" m ON m."id" = p."merchantId"
JOIN "Country" c ON c."id" = COALESCE(a."countryId", m."countryId")
WHERE p."status" = 'OPEN' AND p."createdAt" < @before AND c."status" = 'ACTIVE'
  AND (p."staleNotifiedAt" IS NULL OR p."createdAt" < @escalate_before)
ORDER BY p."createdAt", p."id"
LIMIT 200
FOR UPDATE OF p SKIP LOCKED;

-- name: RejectedBy :one
-- Who rejected the application, from its own review.
SELECT d."decidedByAdminId"
FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id" = d."caseId"
WHERE c."merchantApplicationId" = @application_id::text AND d."kind" = 'REJECTED'
ORDER BY d."decidedAt" DESC, d."id" LIMIT 1;

-- name: SuspendedBy :one
SELECT "createdByAdminId" FROM "MerchantSuspension"
WHERE "merchantId" = @merchant_id AND "source" = 'PLATFORM' AND "liftedAt" IS NULL
ORDER BY "startsAt" DESC, "id" LIMIT 1;

-- name: BannedBy :one
-- The ban's own audit row (archived, or named Vendor, when it is old): the
-- account does not store who banned it. NULL when that admin is gone.
SELECT a."id" FROM (
  SELECT "id", "adminUserId", "createdAt" FROM "AuditLog"
  WHERE "entityId" = @merchant_id::text AND "entityType" IN ('MerchantAccount', 'VendorAccount') AND "action" IN ('merchant_account.banned', 'vendor_account.banned')
  UNION ALL
  SELECT "id", "adminUserId", "createdAt" FROM "AuditLogArchive"
  WHERE "entityId" = @merchant_id::text AND "entityType" IN ('MerchantAccount', 'VendorAccount') AND "action" IN ('merchant_account.banned', 'vendor_account.banned')
) l LEFT JOIN "AdminUser" a ON a."id" = l."adminUserId"
ORDER BY l."createdAt" DESC, l."id" LIMIT 1;
