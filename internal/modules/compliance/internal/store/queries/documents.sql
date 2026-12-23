-- Merchant and outlet documents: the same queries over the two tables (the
-- outlet half mirrors the merchant half; keep them alike). A document is in
-- force (APPROVED, EXPIRED, INVALIDATED) or waiting (PENDING, REJECTED) until
-- it is superseded; the partial unique indexes allow one of each.

-- name: MerchantDocuments :many
-- The merchant's live documents.
SELECT d."id", d."merchantId" AS "ownerId", d."applicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."uploadedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."merchantId" = @owner_id::text AND d."supersededAt" IS NULL AND d."status" NOT IN ('WITHDRAWN', 'SUPERSEDED') AND d."payoutAccountId" IS NULL
ORDER BY d."uploadedAt", d."id";

-- name: MerchantApplicationDocuments :many
-- An application's live documents.
SELECT d."id", d."merchantId" AS "ownerId", d."applicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."uploadedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."applicationId" = @application_id::text AND d."supersededAt" IS NULL AND d."status" NOT IN ('WITHDRAWN', 'SUPERSEDED') AND d."payoutAccountId" IS NULL
ORDER BY d."uploadedAt", d."id";

-- name: MerchantDocumentByID :one
SELECT d."id", d."merchantId" AS "ownerId", d."applicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."uploadedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."id" = @id AND d."payoutAccountId" IS NULL;

-- name: LockMerchantDocument :one
SELECT d."id" FROM "MerchantDocument" d WHERE d."id" = @id AND d."payoutAccountId" IS NULL FOR UPDATE;

-- name: MerchantDocumentVersions :many
-- Every version of one type, for its owner or its application, newest first.
SELECT d."id", d."merchantId" AS "ownerId", d."applicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."uploadedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."documentTypeId" = @document_type_id AND (d."merchantId" = sqlc.narg(owner_id)::text OR d."applicationId" = sqlc.narg(application_id)::text) AND d."payoutAccountId" IS NULL
ORDER BY d."version" DESC, d."uploadedAt" DESC, d."id"
LIMIT 100;

-- name: InsertMerchantDocument :one
INSERT INTO "MerchantDocument" ("merchantId", "applicationId", "documentTypeId", "documentNumber", "storageKey", "documentName", "fileSize", "mimeType", "issueDate", "expiryDate", "uploadedAt",
  "version", "submittedByMerchantUserId", "uploadId", "contentSha256", "contentEtag", "hashedAt", "sealedAt", "createdAt", "updatedAt")
VALUES (sqlc.narg(owner_id), sqlc.narg(application_id), @document_type_id, sqlc.narg(document_number), @storage_key, sqlc.narg(document_name), @file_size::int, @mime_type::text,
  sqlc.narg(issue_date), sqlc.narg(expiry_date), @now, @version, @merchant_user_id::text, @upload_id::text, @content_sha256::text, @content_etag::text, @now, @now, @now, @now)
RETURNING "id";

-- name: SupersedeMerchantDocument :execrows
UPDATE "MerchantDocument" SET "status" = 'SUPERSEDED', "supersededAt" = @now, "supersededBy" = sqlc.narg(by_id), "updatedAt" = @now
WHERE "id" = @id AND "supersededAt" IS NULL;

-- name: NameMerchantDocumentSuccessor :exec
UPDATE "MerchantDocument" SET "supersededBy" = @by_id::text, "updatedAt" = @now WHERE "id" = @id;

-- name: WithdrawMerchantDocument :execrows
UPDATE "MerchantDocument" SET "status" = 'WITHDRAWN', "supersededAt" = @now, "updatedAt" = @now WHERE "id" = @id AND "supersededAt" IS NULL;

-- name: DeleteMerchantDraftDocument :execrows
-- Only a document no reviewer was ever sent: the caller knows its application
-- was never submitted.
DELETE FROM "MerchantDocument" d WHERE d."id" = @id AND d."merchantId" IS NULL
  AND NOT EXISTS (SELECT 1 FROM "DocumentDecision" x WHERE x."merchantDocumentId" = d."id");

-- name: DecideMerchantDocument :execrows
UPDATE "MerchantDocument"
SET "status" = CAST(@status::text AS "DocumentStatus"), "reviewedAt" = @now, "updatedAt" = @now,
    "approvedAt" = CASE WHEN @status::text = 'APPROVED' THEN @now ELSE "approvedAt" END,
    "rejectedAt" = CASE WHEN @status::text = 'REJECTED' THEN @now ELSE NULL END,
    "invalidatedAt" = CASE WHEN @status::text = 'INVALIDATED' THEN @now ELSE NULL END,
    "rejectionReason" = sqlc.narg(rejection_reason), "revisionNotes" = sqlc.narg(revision_notes)
WHERE "id" = @id AND "supersededAt" IS NULL AND "version" = @version AND "status"::text = @was::text;

-- name: ExpireMerchantDocument :execrows
UPDATE "MerchantDocument" SET "status" = 'EXPIRED', "updatedAt" = @now WHERE "id" = @id AND "status" = 'APPROVED' AND "supersededAt" IS NULL;

-- name: MarkMerchantReminder :exec
UPDATE "MerchantDocument" SET "lastExpiryReminderDaysOut" = @days::int, "updatedAt" = @now WHERE "id" = @id;

-- name: SupersedeMerchantDocumentsOnApproval :execrows
-- An approved application's documents replace the merchant's of the same type.
-- A verified one replaces both kinds; one not verified (approved over, or
-- optional) replaces only what was waiting: it takes nothing out of force.
UPDATE "MerchantDocument" o
SET "status" = 'SUPERSEDED', "supersededAt" = @now, "supersededBy" = n."id", "updatedAt" = @now
FROM "MerchantDocument" n
WHERE o."merchantId" = @owner_id::text AND o."supersededAt" IS NULL
  AND n."applicationId" = @application_id::text AND n."merchantId" IS NULL AND n."supersededAt" IS NULL
  AND n."documentTypeId" = o."documentTypeId"
  AND (n."status" = 'APPROVED' OR (n."status" = 'PENDING' AND o."status" IN ('PENDING', 'REJECTED')));

-- name: AttachMerchantDocuments :execrows
-- Approval: what is verified or still waiting becomes the merchant's.
UPDATE "MerchantDocument" SET "merchantId" = @owner_id::text, "updatedAt" = @now
WHERE "applicationId" = @application_id::text AND "merchantId" IS NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'PENDING');

-- name: MerchantDocumentDecisions :many
SELECT x."id", x."merchantDocumentId" AS "documentId", x."documentVersion", x."contentSha256", x."kind"::text AS "kind", x."previousStatus"::text AS "previousStatus",
       x."reasonCode", x."message", x."internalNote", x."decidedByAdminId", x."decidedAt"
FROM "DocumentDecision" x WHERE x."merchantDocumentId" = ANY(@ids::text[])
ORDER BY x."decidedAt" DESC, x."id";

-- name: UnhashedMerchantDocuments :many
-- Files stored before they were hashed on arrival, for the backfill.
SELECT "id", "storageKey" FROM "MerchantDocument" d WHERE d."contentSha256" IS NULL AND d."id" > @after_id AND d."payoutAccountId" IS NULL ORDER BY d."id" LIMIT @page_size;

-- name: HashMerchantDocument :execrows
-- "sealedAt" stays NULL: this file's integrity is only known from now on.
UPDATE "MerchantDocument" SET "contentSha256" = @content_sha256::text, "contentEtag" = @content_etag::text, "hashedAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "contentSha256" IS NULL;

-- name: OutletDocuments :many
-- The outlet's live documents.
SELECT d."id", d."outletId" AS "ownerId", d."outletApplicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."submittedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."outletId" = @owner_id::text AND d."supersededAt" IS NULL AND d."status" NOT IN ('WITHDRAWN', 'SUPERSEDED')
ORDER BY d."submittedAt", d."id";

-- name: OutletApplicationDocuments :many
-- An application's live documents.
SELECT d."id", d."outletId" AS "ownerId", d."outletApplicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."submittedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."outletApplicationId" = @application_id::text AND d."supersededAt" IS NULL AND d."status" NOT IN ('WITHDRAWN', 'SUPERSEDED')
ORDER BY d."submittedAt", d."id";

-- name: OutletDocumentByID :one
SELECT d."id", d."outletId" AS "ownerId", d."outletApplicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."submittedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."id" = @id;

-- name: LockOutletDocument :one
SELECT d."id" FROM "OutletDocument" d WHERE d."id" = @id FOR UPDATE;

-- name: OutletDocumentVersions :many
-- Every version of one type, for its owner or its application, newest first.
SELECT d."id", d."outletId" AS "ownerId", d."outletApplicationId" AS "applicationId", d."documentTypeId", t."name" AS "documentTypeName", d."documentNumber",
       d."storageKey", d."documentName", d."fileSize", d."mimeType", d."status"::text AS "status", d."issueDate", d."expiryDate", d."submittedAt" AS "uploadedAt",
       d."reviewedAt", d."rejectionReason", d."revisionNotes", d."supersededBy", d."supersededAt", d."version", d."contentSha256", d."sealedAt", d."hashedAt",
       d."invalidatedAt", d."lastExpiryReminderDaysOut"
FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId"
WHERE d."documentTypeId" = @document_type_id AND (d."outletId" = sqlc.narg(owner_id)::text OR d."outletApplicationId" = sqlc.narg(application_id)::text)
ORDER BY d."version" DESC, d."submittedAt" DESC, d."id"
LIMIT 100;

-- name: InsertOutletDocument :one
INSERT INTO "OutletDocument" ("outletId", "outletApplicationId", "documentTypeId", "documentNumber", "storageKey", "documentName", "fileSize", "mimeType", "issueDate", "expiryDate", "submittedAt",
  "version", "submittedByMerchantUserId", "uploadId", "contentSha256", "contentEtag", "hashedAt", "sealedAt", "createdAt", "updatedAt")
VALUES (sqlc.narg(owner_id), sqlc.narg(application_id), @document_type_id, sqlc.narg(document_number), @storage_key, sqlc.narg(document_name), @file_size::int, @mime_type::text,
  sqlc.narg(issue_date), sqlc.narg(expiry_date), @now, @version, @merchant_user_id::text, @upload_id::text, @content_sha256::text, @content_etag::text, @now, @now, @now, @now)
RETURNING "id";

-- name: SupersedeOutletDocument :execrows
UPDATE "OutletDocument" SET "status" = 'SUPERSEDED', "supersededAt" = @now, "supersededBy" = sqlc.narg(by_id), "updatedAt" = @now
WHERE "id" = @id AND "supersededAt" IS NULL;

-- name: NameOutletDocumentSuccessor :exec
UPDATE "OutletDocument" SET "supersededBy" = @by_id::text, "updatedAt" = @now WHERE "id" = @id;

-- name: WithdrawOutletDocument :execrows
UPDATE "OutletDocument" SET "status" = 'WITHDRAWN', "supersededAt" = @now, "updatedAt" = @now WHERE "id" = @id AND "supersededAt" IS NULL;

-- name: DeleteOutletDraftDocument :execrows
-- Only a document no reviewer was ever sent: the caller knows its application
-- was never submitted.
DELETE FROM "OutletDocument" d WHERE d."id" = @id AND d."outletId" IS NULL
  AND NOT EXISTS (SELECT 1 FROM "DocumentDecision" x WHERE x."outletDocumentId" = d."id");

-- name: DecideOutletDocument :execrows
UPDATE "OutletDocument"
SET "status" = CAST(@status::text AS "DocumentStatus"), "reviewedAt" = @now, "updatedAt" = @now,
    "approvedAt" = CASE WHEN @status::text = 'APPROVED' THEN @now ELSE "approvedAt" END,
    "rejectedAt" = CASE WHEN @status::text = 'REJECTED' THEN @now ELSE NULL END,
    "invalidatedAt" = CASE WHEN @status::text = 'INVALIDATED' THEN @now ELSE NULL END,
    "rejectionReason" = sqlc.narg(rejection_reason), "revisionNotes" = sqlc.narg(revision_notes)
WHERE "id" = @id AND "supersededAt" IS NULL AND "version" = @version AND "status"::text = @was::text;

-- name: ExpireOutletDocument :execrows
UPDATE "OutletDocument" SET "status" = 'EXPIRED', "updatedAt" = @now WHERE "id" = @id AND "status" = 'APPROVED' AND "supersededAt" IS NULL;

-- name: MarkOutletReminder :exec
UPDATE "OutletDocument" SET "lastExpiryReminderDaysOut" = @days::int, "updatedAt" = @now WHERE "id" = @id;

-- name: SupersedeOutletDocumentsOnApproval :execrows
-- An approved application's documents replace the outlet's of the same type.
-- A verified one replaces both kinds; one not verified (approved over, or
-- optional) replaces only what was waiting: it takes nothing out of force.
UPDATE "OutletDocument" o
SET "status" = 'SUPERSEDED', "supersededAt" = @now, "supersededBy" = n."id", "updatedAt" = @now
FROM "OutletDocument" n
WHERE o."outletId" = @owner_id::text AND o."supersededAt" IS NULL
  AND n."outletApplicationId" = @application_id::text AND n."outletId" IS NULL AND n."supersededAt" IS NULL
  AND n."documentTypeId" = o."documentTypeId"
  AND (n."status" = 'APPROVED' OR (n."status" = 'PENDING' AND o."status" IN ('PENDING', 'REJECTED')));

-- name: AttachOutletDocuments :execrows
-- Approval: what is verified or still waiting becomes the outlet's.
UPDATE "OutletDocument" SET "outletId" = @owner_id::text, "updatedAt" = @now
WHERE "outletApplicationId" = @application_id::text AND "outletId" IS NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'PENDING');

-- name: OutletDocumentDecisions :many
SELECT x."id", x."outletDocumentId" AS "documentId", x."documentVersion", x."contentSha256", x."kind"::text AS "kind", x."previousStatus"::text AS "previousStatus",
       x."reasonCode", x."message", x."internalNote", x."decidedByAdminId", x."decidedAt"
FROM "DocumentDecision" x WHERE x."outletDocumentId" = ANY(@ids::text[])
ORDER BY x."decidedAt" DESC, x."id";

-- name: UnhashedOutletDocuments :many
-- Files stored before they were hashed on arrival, for the backfill.
SELECT "id", "storageKey" FROM "OutletDocument" d WHERE d."contentSha256" IS NULL AND d."id" > @after_id ORDER BY d."id" LIMIT @page_size;

-- name: HashOutletDocument :execrows
-- "sealedAt" stays NULL: this file's integrity is only known from now on.
UPDATE "OutletDocument" SET "contentSha256" = @content_sha256::text, "contentEtag" = @content_etag::text, "hashedAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "contentSha256" IS NULL;

-- name: DeleteDraftMerchantDocuments :many
-- A draft changed country or merchant type: its documents answered other
-- requirements. The caller (Merchant) knows it was never submitted.
DELETE FROM "MerchantDocument"
WHERE "applicationId" = @application_id::text AND "merchantId" IS NULL AND "payoutAccountId" IS NULL
RETURNING "storageKey";

-- name: InsertDocumentDecision :one
INSERT INTO "DocumentDecision" ("merchantDocumentId", "outletDocumentId", "documentVersion", "contentSha256", "kind", "previousStatus", "reasonCode", "message", "internalNote",
  "reviewSubmissionId", "decidedByAdminId", "decidedAt", "createdAt")
VALUES (sqlc.narg(merchant_document_id), sqlc.narg(outlet_document_id), @document_version, sqlc.narg(content_sha256), CAST(@kind::text AS "DocumentDecisionKind"), CAST(@previous_status::text AS "DocumentStatus"),
  sqlc.narg(reason_code), sqlc.narg(message), sqlc.narg(internal_note), sqlc.narg(review_submission_id), @admin_id, @now, @now)
RETURNING "id";

-- name: ApplicationDocumentCounts :many
SELECT "applicationId"::text AS "applicationId", count(*)::int AS "documents" FROM "MerchantDocument"
WHERE "applicationId" = ANY(@application_ids::text[]) AND "supersededAt" IS NULL AND "payoutAccountId" IS NULL GROUP BY "applicationId"
UNION ALL
SELECT "outletApplicationId"::text, count(*)::int FROM "OutletDocument"
WHERE "outletApplicationId" = ANY(@application_ids::text[]) AND "supersededAt" IS NULL GROUP BY "outletApplicationId";

-- name: DocumentQueue :many
-- The ERP's documents of merchants and outlets, waiting ones first by age.
-- Application documents are decided in their application.
SELECT q."subject"::text AS "subject", q."id"::text AS "id", q."documentTypeId"::text AS "documentTypeId", q."documentTypeName"::text AS "documentTypeName",
       q."merchantId"::text AS "merchantId", q."merchantName"::text AS "merchantName", q."countryId"::text AS "countryId", q."countryName"::text AS "countryName",
       q."outletId"::text AS "outletId", q."outletName"::text AS "outletName", q."documentName", q."status"::text AS "status", q."expiryDate",
       q."uploadedAt"::timestamp(3) AS "uploadedAt", q."version"::int AS "version", q."renewal"::bool AS "renewal"
FROM (
  SELECT 'MERCHANT' AS "subject", d."id", d."documentTypeId", t."name" AS "documentTypeName", m."id" AS "merchantId", m."legalBusinessName" AS "merchantName",
         m."countryId", c."name" AS "countryName", '' AS "outletId", '' AS "outletName", d."documentName", d."status", d."expiryDate", d."uploadedAt", d."version",
         EXISTS (SELECT 1 FROM "MerchantDocument" x WHERE x."merchantId" = d."merchantId" AND x."documentTypeId" = d."documentTypeId" AND x."supersededAt" IS NULL AND x."id" <> d."id") AS "renewal"
  FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId" JOIN "MerchantAccount" m ON m."id" = d."merchantId" JOIN "Country" c ON c."id" = m."countryId"
  WHERE d."supersededAt" IS NULL AND d."payoutAccountId" IS NULL AND m."deletedAt" IS NULL
  UNION ALL
  SELECT 'OUTLET', d."id", d."documentTypeId", t."name", m."id", m."legalBusinessName", m."countryId", c."name", o."id", o."name", d."documentName", d."status", d."expiryDate", d."submittedAt", d."version",
         EXISTS (SELECT 1 FROM "OutletDocument" x WHERE x."outletId" = d."outletId" AND x."documentTypeId" = d."documentTypeId" AND x."supersededAt" IS NULL AND x."id" <> d."id")
  FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId" JOIN "Outlet" o ON o."id" = d."outletId" JOIN "MerchantAccount" m ON m."id" = o."merchantId" JOIN "Country" c ON c."id" = m."countryId"
  WHERE d."supersededAt" IS NULL AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL
) q
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR q."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR q."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR q."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(subject)::text IS NULL OR q."subject" = sqlc.narg(subject)::text)
  AND (sqlc.narg(merchant_id)::text IS NULL OR q."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(search)::text IS NULL OR q."merchantName" ILIKE '%' || sqlc.narg(search)::text || '%' OR q."outletName" ILIKE '%' || sqlc.narg(search)::text || '%' OR q."documentTypeName" ILIKE '%' || sqlc.narg(search)::text || '%')
ORDER BY (q."status"::text = 'PENDING') DESC, q."uploadedAt", q."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountDocumentQueue :one
SELECT count(*)::int FROM (
  SELECT 'MERCHANT' AS "subject", t."name" AS "documentTypeName", m."id" AS "merchantId", m."legalBusinessName" AS "merchantName", m."countryId", '' AS "outletName", d."status"
  FROM "MerchantDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId" JOIN "MerchantAccount" m ON m."id" = d."merchantId"
  WHERE d."supersededAt" IS NULL AND d."payoutAccountId" IS NULL AND m."deletedAt" IS NULL
  UNION ALL
  SELECT 'OUTLET', t."name", m."id", m."legalBusinessName", m."countryId", o."name", d."status"
  FROM "OutletDocument" d JOIN "DocumentTypeConfig" t ON t."id" = d."documentTypeId" JOIN "Outlet" o ON o."id" = d."outletId" JOIN "MerchantAccount" m ON m."id" = o."merchantId"
  WHERE d."supersededAt" IS NULL AND o."deletedAt" IS NULL AND m."deletedAt" IS NULL
) q
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR q."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR q."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR q."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(subject)::text IS NULL OR q."subject" = sqlc.narg(subject)::text)
  AND (sqlc.narg(merchant_id)::text IS NULL OR q."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(search)::text IS NULL OR q."merchantName" ILIKE '%' || sqlc.narg(search)::text || '%' OR q."outletName" ILIKE '%' || sqlc.narg(search)::text || '%' OR q."documentTypeName" ILIKE '%' || sqlc.narg(search)::text || '%');

-- name: CountUnhashedFiles :one
-- What the backfill still has to hash: the three lists it works through.
SELECT ((SELECT count(*) FROM "MerchantDocument" WHERE "contentSha256" IS NULL AND "payoutAccountId" IS NULL)
      + (SELECT count(*) FROM "OutletDocument" WHERE "contentSha256" IS NULL)
      + (SELECT count(*) FROM "InspectionEvidence" WHERE "contentSha256" IS NULL))::int;
