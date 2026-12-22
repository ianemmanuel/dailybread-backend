-- The review engine (merchant PLAN 2.2-2.4), shared by merchant and outlet
-- applications. ReviewSubmission, ReviewDecision, ReviewRevisionItem and
-- ReviewAssignment are append-only: this file has no UPDATE or DELETE of them.

-- name: CaseOfMerchantApplication :one
SELECT * FROM "ReviewCase" WHERE "merchantApplicationId" = @application_id::text;

-- name: CaseOfOutletApplication :one
SELECT * FROM "ReviewCase" WHERE "outletApplicationId" = @application_id::text;

-- name: InsertReviewCase :one
INSERT INTO "ReviewCase" ("merchantApplicationId", "outletApplicationId", "countryId", "createdAt", "updatedAt")
VALUES (sqlc.narg(merchant_application_id), sqlc.narg(outlet_application_id), @country_id, @now, @now)
RETURNING *;

-- name: AssignCase :execrows
-- Conditional on who holds it now: a concurrent claim matches no row.
UPDATE "ReviewCase" SET "assignedReviewerId" = sqlc.narg(to_admin), "assignedAt" = sqlc.narg(assigned_at), "updatedAt" = @now
WHERE "id" = @id AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(from_admin)::text;

-- name: EscalateCase :execrows
UPDATE "ReviewCase"
SET "assignedReviewerId" = sqlc.narg(to_admin), "assignedAt" = sqlc.narg(assigned_at), "escalatedAt" = @now,
    "escalatedByAdminId" = @by_admin::text, "escalationReason" = @reason::text, "updatedAt" = @now
WHERE "id" = @id AND "escalatedByAdminId" IS NULL AND "assignedReviewerId" IS NOT DISTINCT FROM sqlc.narg(from_admin)::text;

-- name: SetCaseRisk :exec
-- Risk only rises: a level is never lowered once a reason was found.
UPDATE "ReviewCase"
SET "riskLevel" = 'HIGH', "riskReasons" = @reasons::text[],
    "riskFlaggedByAdminId" = COALESCE(sqlc.narg(by_admin), "riskFlaggedByAdminId"),
    "riskNote" = COALESCE(sqlc.narg(note), "riskNote"), "updatedAt" = @now
WHERE "id" = @id;

-- name: InsertReviewAssignment :exec
INSERT INTO "ReviewAssignment" ("caseId", "appealId", "action", "fromAdminId", "toAdminId", "byAdminId", "reason", "createdAt")
VALUES (sqlc.narg(case_id), sqlc.narg(appeal_id), @action, sqlc.narg(from_admin), sqlc.narg(to_admin), sqlc.narg(by_admin), sqlc.narg(reason), @now);

-- name: InsertReviewSubmission :one
INSERT INTO "ReviewSubmission" ("caseId", "round", "submittedAt", "submittedByMerchantUserId", "snapshot", "documents", "riskMatches", "termsVersion", "createdAt")
SELECT @case_id::text, COALESCE(max("round"), 0) + 1, @now, @merchant_user_id, @snapshot, @documents, @risk_matches, sqlc.narg(terms_version), @now
FROM "ReviewSubmission" WHERE "caseId" = @case_id::text
RETURNING "id", "round";

-- name: InsertReviewDecision :one
INSERT INTO "ReviewDecision" ("caseId", "submissionId", "kind", "decidedByAdminId", "decidedAt", "reasonCode", "message",
    "internalNote", "riskLevel", "firstApproverAdminId", "overrides", "createdAt")
VALUES (@case_id, @submission_id, @kind, @admin_id, @now, sqlc.narg(reason_code), sqlc.narg(message),
    sqlc.narg(internal_note), @risk_level, sqlc.narg(first_approver), @overrides, @now)
RETURNING "id";

-- name: InsertRevisionItem :exec
INSERT INTO "ReviewRevisionItem" ("decisionId", "position", "target", "field", "documentTypeId", "message", "createdAt")
VALUES (@decision_id, @position, @target, sqlc.narg(field), sqlc.narg(document_type_id), @message, @now);

-- name: CaseSubmissions :many
SELECT * FROM "ReviewSubmission" WHERE "caseId" = @case_id ORDER BY "round";

-- name: CaseDecisions :many
SELECT * FROM "ReviewDecision" WHERE "caseId" = @case_id ORDER BY "decidedAt", "id";

-- name: CaseRevisionItems :many
SELECT i.*, t."name" AS "documentTypeName"
FROM "ReviewRevisionItem" i
JOIN "ReviewDecision" d ON d."id" = i."decisionId"
LEFT JOIN "DocumentTypeConfig" t ON t."id" = i."documentTypeId"
WHERE d."caseId" = @case_id
ORDER BY d."decidedAt", i."decisionId", i."position";

-- name: CaseAssignments :many
SELECT * FROM "ReviewAssignment" WHERE "caseId" = @case_id::text ORDER BY "createdAt", "id";

-- name: AppealAssignments :many
SELECT * FROM "ReviewAssignment" WHERE "appealId" = @appeal_id::text ORDER BY "createdAt", "id";

-- name: ActionReasonByCode :one
-- A controlled reason for an action: the country's own row, else the global one.
SELECT "code", "label", "description", COALESCE("appliesTo", '{}')::text[] AS "appliesTo"
FROM "AdminActionReason"
WHERE "code" = @code AND "isActive" AND ("countryId" IS NULL OR "countryId" = @country_id::text)
ORDER BY ("countryId" IS NOT NULL) DESC
LIMIT 1;

-- name: DocumentTypeInCountry :one
SELECT EXISTS (SELECT 1 FROM "DocumentTypeConfig" WHERE "id" = @id AND "countryId" = @country_id);
