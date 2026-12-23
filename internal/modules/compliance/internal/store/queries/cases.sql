-- Compliance cases and waivers. A case is one unresolved issue of a merchant
-- or an outlet for one document type; its kind follows the issue. Its history
-- is its AuditLog trail.

-- name: UnresolvedCases :many
SELECT "id", "documentTypeId", "issueType"::text AS "issueType", "severity"::text AS "severity", "status"::text AS "status", "assignedReviewerId", "escalatedByAdminId", "escalatedAt"
FROM "MerchantComplianceCase"
WHERE "merchantId" = @merchant_id AND "outletId" IS NOT DISTINCT FROM sqlc.narg(outlet_id) AND "status" <> 'RESOLVED'
FOR UPDATE;

-- name: InsertCase :one
INSERT INTO "MerchantComplianceCase" ("merchantId", "outletId", "documentTypeId", "issueType", "severity", "status", "createdAt", "updatedAt")
VALUES (@merchant_id, sqlc.narg(outlet_id), @document_type_id, CAST(@issue_type::text AS "ComplianceIssueKind"), CAST(@severity::text AS "DocumentComplianceSeverity"),
  CAST(@status::text AS "ComplianceCaseStatus"), @now, @now)
RETURNING "id";

-- name: UpdateCaseIssue :exec
UPDATE "MerchantComplianceCase"
SET "issueType" = CAST(@issue_type::text AS "ComplianceIssueKind"), "severity" = CAST(@severity::text AS "DocumentComplianceSeverity"), "status" = CAST(@status::text AS "ComplianceCaseStatus"), "updatedAt" = @now
WHERE "id" = @id;

-- name: ResolveCase :exec
UPDATE "MerchantComplianceCase"
SET "status" = 'RESOLVED', "resolvedAt" = @now, "resolvedByAdminId" = sqlc.narg(admin_id), "resolutionNote" = @note::text, "updatedAt" = @now
WHERE "id" = @id;

-- name: CaseSubject :one
SELECT "merchantId", "outletId" FROM "MerchantComplianceCase" WHERE "id" = @id;

-- name: HasOpenCases :one
-- The ERP's compliance dot: a case nobody has taken, or one escalated.
SELECT EXISTS (SELECT 1 FROM "MerchantComplianceCase" c JOIN "MerchantAccount" m ON m."id" = c."merchantId"
  WHERE c."status" IN ('OPEN', 'ESCALATED') AND m."deletedAt" IS NULL AND m."countryId" = ANY(@country_ids::text[]))::bool;

-- name: CaseForUpdate :one
SELECT * FROM "MerchantComplianceCase" WHERE "id" = @id FOR UPDATE;

-- name: AssignCase :execrows
UPDATE "MerchantComplianceCase"
SET "status" = 'CLAIMED', "assignedReviewerId" = @admin_id::text, "assignedAt" = @now, "claimedFromEscalation" = @from_escalation, "updatedAt" = @now
WHERE "id" = @id AND "status"::text = @was::text AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(was_assignee);

-- name: EscalateCase :execrows
UPDATE "MerchantComplianceCase"
SET "status" = CASE WHEN sqlc.narg(target_id)::text IS NULL THEN 'ESCALATED'::"ComplianceCaseStatus" ELSE 'CLAIMED'::"ComplianceCaseStatus" END,
    "assignedReviewerId" = sqlc.narg(target_id), "assignedAt" = CASE WHEN sqlc.narg(target_id)::text IS NULL THEN NULL ELSE @now END,
    "claimedFromEscalation" = sqlc.narg(target_id)::text IS NOT NULL,
    "escalatedByAdminId" = sqlc.narg(by_id), "escalatedAt" = @now, "escalationReason" = @reason::text, "updatedAt" = @now
WHERE "id" = @id AND "status"::text = @was::text AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(was_assignee);

-- name: EscalateOverdueCase :execrows
-- A review about to outlast its protection. Whoever has taken the case keeps
-- it, and may still escalate it themself.
UPDATE "MerchantComplianceCase"
SET "status" = CASE WHEN "assignedReviewerId" IS NULL THEN 'ESCALATED'::"ComplianceCaseStatus" ELSE "status" END,
    "escalatedAt" = @now, "escalationReason" = @reason::text, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('OPEN', 'CLAIMED', 'ESCALATED');

-- name: MarkCaseNotified :exec
UPDATE "MerchantComplianceCase" SET "notifiedCount" = "notifiedCount" + 1, "lastNotifiedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: Cases :many
SELECT c."id", c."merchantId", c."outletId", o."name" AS "outletName", m."legalBusinessName", m."countryId", co."name" AS "countryName", m."status"::text AS "merchantStatus",
       c."documentTypeId", d."name" AS "documentTypeName", c."issueType"::text AS "issueType", c."severity"::text AS "severity", c."status"::text AS "status",
       c."assignedReviewerId", c."assignedAt", c."escalatedByAdminId", c."escalatedAt", c."escalationReason", c."claimedFromEscalation",
       c."resolvedAt", c."resolutionNote", c."notifiedCount", c."lastNotifiedAt", c."createdAt",
       COALESCE(w."id", '')::text AS "waiverId", COALESCE(w."reason", '')::text AS "waiverReason", w."expiresAt" AS "waiverExpiresAt", COALESCE(w."grantedByAdminId", '')::text AS "waiverGrantedBy", w."createdAt" AS "waiverCreatedAt"
FROM "MerchantComplianceCase" c
JOIN "MerchantAccount" m ON m."id" = c."merchantId"
JOIN "Country" co ON co."id" = m."countryId"
JOIN "DocumentTypeConfig" d ON d."id" = c."documentTypeId"
LEFT JOIN "Outlet" o ON o."id" = c."outletId"
LEFT JOIN LATERAL (
  SELECT x."id", x."reason", x."expiresAt", x."grantedByAdminId", x."createdAt" FROM "MerchantComplianceWaiver" x
  WHERE x."merchantId" = c."merchantId" AND x."outletId" IS NOT DISTINCT FROM c."outletId" AND x."documentTypeId" = c."documentTypeId"
    AND x."revokedAt" IS NULL AND x."expiresAt" > @now
  ORDER BY x."createdAt" DESC, x."id" LIMIT 1) w ON true
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(id)::text IS NULL OR c."id" = sqlc.narg(id)::text)
  AND (sqlc.narg(merchant_id)::text IS NULL OR c."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(document_type_id)::text IS NULL OR c."documentTypeId" = sqlc.narg(document_type_id)::text)
  AND (@resolved::bool OR c."status" <> 'RESOLVED')
  AND (sqlc.narg(issue)::text IS NULL OR (CASE WHEN c."status" = 'WAIVED' THEN 'WAIVED' ELSE c."issueType"::text END) = sqlc.narg(issue)::text)
  AND (sqlc.narg(queue)::text IS NULL OR CASE sqlc.narg(queue)::text
        WHEN 'mine' THEN c."assignedReviewerId" = @actor_id::text AND c."status" = 'CLAIMED'
        WHEN 'unclaimed' THEN c."status" = 'OPEN'
        WHEN 'escalated' THEN c."escalatedAt" IS NOT NULL
        WHEN 'escalated_unclaimed' THEN c."status" = 'ESCALATED'
        ELSE false END)
  AND (sqlc.narg(search)::text IS NULL OR m."legalBusinessName" ILIKE '%' || sqlc.narg(search)::text || '%' OR o."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR d."name" ILIKE '%' || sqlc.narg(search)::text || '%')
ORDER BY array_position(ARRAY['CRITICAL', 'MEDIUM', 'LOW'], c."severity"::text), c."createdAt", c."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CaseCounts :one
-- The totals of the same filter, by what the merchant's page shows.
SELECT count(*)::int AS "total",
       (count(*) FILTER (WHERE c."status" <> 'WAIVED' AND c."issueType" = 'MISSING'))::int AS "missing",
       (count(*) FILTER (WHERE c."status" <> 'WAIVED' AND c."issueType" = 'EXPIRED'))::int AS "expired",
       (count(*) FILTER (WHERE c."status" <> 'WAIVED' AND c."issueType" = 'EXPIRING_SOON'))::int AS "expiring",
       (count(*) FILTER (WHERE c."status" <> 'WAIVED' AND c."issueType"::text = 'INVALIDATED'))::int AS "invalidated",
       (count(*) FILTER (WHERE c."status" = 'WAIVED'))::int AS "waived",
       count(DISTINCT c."merchantId")::int AS "merchants"
FROM "MerchantComplianceCase" c
JOIN "MerchantAccount" m ON m."id" = c."merchantId"
JOIN "DocumentTypeConfig" d ON d."id" = c."documentTypeId"
LEFT JOIN "Outlet" o ON o."id" = c."outletId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(document_type_id)::text IS NULL OR c."documentTypeId" = sqlc.narg(document_type_id)::text)
  AND c."status" <> 'RESOLVED'
  AND (sqlc.narg(issue)::text IS NULL OR (CASE WHEN c."status" = 'WAIVED' THEN 'WAIVED' ELSE c."issueType"::text END) = sqlc.narg(issue)::text)
  AND (sqlc.narg(queue)::text IS NULL OR CASE sqlc.narg(queue)::text
        WHEN 'mine' THEN c."assignedReviewerId" = @actor_id::text AND c."status" = 'CLAIMED'
        WHEN 'unclaimed' THEN c."status" = 'OPEN'
        WHEN 'escalated' THEN c."escalatedAt" IS NOT NULL
        WHEN 'escalated_unclaimed' THEN c."status" = 'ESCALATED'
        ELSE false END)
  AND (sqlc.narg(search)::text IS NULL OR m."legalBusinessName" ILIKE '%' || sqlc.narg(search)::text || '%' OR o."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR d."name" ILIKE '%' || sqlc.narg(search)::text || '%');

-- name: CaseMerchants :many
-- The same cases by merchant, the worst first.
SELECT m."id", m."legalBusinessName", m."countryId", co."name" AS "countryName", m."status"::text AS "status", count(*)::int AS "issues",
       (min(array_position(ARRAY['CRITICAL', 'MEDIUM', 'LOW'], c."severity"::text)))::int AS "worst",
       bool_or(c."status" = 'ESCALATED')::bool AS "hasEscalated", bool_or(c."status" = 'OPEN')::bool AS "hasUnclaimed"
FROM "MerchantComplianceCase" c
JOIN "MerchantAccount" m ON m."id" = c."merchantId"
JOIN "Country" co ON co."id" = m."countryId"
JOIN "DocumentTypeConfig" d ON d."id" = c."documentTypeId"
LEFT JOIN "Outlet" o ON o."id" = c."outletId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(document_type_id)::text IS NULL OR c."documentTypeId" = sqlc.narg(document_type_id)::text)
  AND c."status" <> 'RESOLVED'
  AND (sqlc.narg(issue)::text IS NULL OR (CASE WHEN c."status" = 'WAIVED' THEN 'WAIVED' ELSE c."issueType"::text END) = sqlc.narg(issue)::text)
  AND (sqlc.narg(queue)::text IS NULL OR CASE sqlc.narg(queue)::text
        WHEN 'mine' THEN c."assignedReviewerId" = @actor_id::text AND c."status" = 'CLAIMED'
        WHEN 'unclaimed' THEN c."status" = 'OPEN'
        WHEN 'escalated' THEN c."escalatedAt" IS NOT NULL
        WHEN 'escalated_unclaimed' THEN c."status" = 'ESCALATED'
        ELSE false END)
  AND (sqlc.narg(search)::text IS NULL OR m."legalBusinessName" ILIKE '%' || sqlc.narg(search)::text || '%' OR o."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR d."name" ILIKE '%' || sqlc.narg(search)::text || '%')
GROUP BY m."id", co."name"
ORDER BY "worst", "issues" DESC, m."legalBusinessName", m."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: HasOpenCase :one
-- An unattended issue in the countries (the ERP's nav dot).
SELECT EXISTS (
  SELECT 1 FROM "MerchantComplianceCase" c JOIN "MerchantAccount" m ON m."id" = c."merchantId"
  WHERE c."status" IN ('OPEN', 'ESCALATED') AND m."countryId" = ANY(@country_ids::text[]))::bool;

-- name: StaleCases :many
-- Unclaimed since before @before and not alerted yet, or since before
-- @escalate_before.
SELECT c."id", c."merchantId", c."outletId", c."createdAt", c."staleNotifiedAt", m."countryId", m."legalBusinessName", d."name" AS "documentTypeName"
FROM "MerchantComplianceCase" c
JOIN "MerchantAccount" m ON m."id" = c."merchantId"
JOIN "DocumentTypeConfig" d ON d."id" = c."documentTypeId"
WHERE c."status" = 'OPEN' AND m."deletedAt" IS NULL
  AND ((c."staleNotifiedAt" IS NULL AND c."createdAt" <= @before) OR c."createdAt" <= @escalate_before)
ORDER BY c."createdAt", c."id" LIMIT 200
FOR UPDATE OF c SKIP LOCKED;

-- name: MarkCaseStale :exec
UPDATE "MerchantComplianceCase" SET "staleNotifiedAt" = @now, "updatedAt" = @now WHERE "id" = @id;

-- name: ActiveWaivers :many
SELECT "id", "documentTypeId", "expiresAt" FROM "MerchantComplianceWaiver"
WHERE "merchantId" = @merchant_id AND "outletId" IS NOT DISTINCT FROM sqlc.narg(outlet_id) AND "revokedAt" IS NULL AND "expiresAt" > @now
ORDER BY "expiresAt", "id";

-- name: InsertWaiver :one
INSERT INTO "MerchantComplianceWaiver" ("merchantId", "outletId", "documentTypeId", "reason", "expiresAt", "grantedByAdminId", "createdAt", "updatedAt")
VALUES (@merchant_id, sqlc.narg(outlet_id), @document_type_id, @reason, @expires_at, @admin_id, @now, @now) RETURNING "id";

-- name: WaiverByID :one
SELECT w.*, m."countryId" FROM "MerchantComplianceWaiver" w JOIN "MerchantAccount" m ON m."id" = w."merchantId" WHERE w."id" = @id;

-- name: RevokeWaiver :execrows
UPDATE "MerchantComplianceWaiver" SET "revokedAt" = @now, "revokedByAdminId" = @admin_id::text, "revokedReason" = @reason::text, "updatedAt" = @now
WHERE "id" = @id AND "revokedAt" IS NULL;

-- name: MerchantWaivers :many
SELECT w."id", w."outletId", o."name" AS "outletName", w."documentTypeId", d."name" AS "documentTypeName", w."reason", w."expiresAt", w."grantedByAdminId", w."createdAt",
       w."revokedAt", w."revokedByAdminId", w."revokedReason"
FROM "MerchantComplianceWaiver" w JOIN "DocumentTypeConfig" d ON d."id" = w."documentTypeId" LEFT JOIN "Outlet" o ON o."id" = w."outletId"
WHERE w."merchantId" = @merchant_id ORDER BY w."createdAt" DESC, w."id" LIMIT 100;
