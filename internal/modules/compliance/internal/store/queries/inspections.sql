-- Premises inspections (architecture §5.5) and their evidence.

-- name: LatestOutcome :one
-- The one validity rule: the latest completed inspection speaks, not the
-- latest created.
SELECT "id", "status"::text AS "status", "validUntil", COALESCE("completedAt", "updatedAt")::timestamp(3) AS "completedAt"
FROM "OutletInspection"
WHERE "outletId" = @outlet_id AND "status" IN ('PASSED', 'FAILED', 'WAIVED')
ORDER BY COALESCE("completedAt", "updatedAt") DESC, "id" LIMIT 1;

-- name: ActiveInspection :one
SELECT "id", "status"::text AS "status", "scheduledFor" FROM "OutletInspection"
WHERE "outletId" = @outlet_id AND "status" IN ('SCHEDULED', 'IN_PROGRESS');

-- name: InspectionByID :one
SELECT i.*, o."name" AS "outletName", o."merchantId", o."addressLine1", ci."name" AS "cityName", m."legalBusinessName", m."countryId",
       (SELECT count(*) FROM "InspectionEvidence" e WHERE e."inspectionId" = i."id")::int AS "evidence"
FROM "OutletInspection" i
JOIN "Outlet" o ON o."id" = i."outletId"
JOIN "City" ci ON ci."id" = o."cityId"
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE i."id" = @id;

-- name: LockInspection :one
SELECT "id" FROM "OutletInspection" WHERE "id" = @id FOR UPDATE;

-- name: Inspections :many
-- Open visits first, then the finished ones, the latest finished first: the
-- order in which LatestOutcome lets them speak, not the day they were planned for.
SELECT i.*, o."name" AS "outletName", o."merchantId", o."addressLine1", ci."name" AS "cityName", m."legalBusinessName", m."countryId",
       (SELECT count(*) FROM "InspectionEvidence" e WHERE e."inspectionId" = i."id")::int AS "evidence"
FROM "OutletInspection" i
JOIN "Outlet" o ON o."id" = i."outletId"
JOIN "City" ci ON ci."id" = o."cityId"
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(merchant_id)::text IS NULL OR o."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(outlet_id)::text IS NULL OR i."outletId" = sqlc.narg(outlet_id)::text)
  AND (sqlc.narg(inspector_id)::text IS NULL OR i."inspectorAdminId" = sqlc.narg(inspector_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR i."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR o."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR m."legalBusinessName" ILIKE '%' || sqlc.narg(search)::text || '%')
ORDER BY (i."status" IN ('SCHEDULED', 'IN_PROGRESS')) DESC,
         CASE WHEN i."status" IN ('SCHEDULED', 'IN_PROGRESS') THEN COALESCE(i."scheduledFor", i."createdAt") ELSE COALESCE(i."completedAt", i."updatedAt") END DESC, i."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: InspectionCounts :one
SELECT count(*)::int AS "total",
       (count(*) FILTER (WHERE sqlc.narg(status)::text IS NULL OR i."status"::text = sqlc.narg(status)::text))::int AS "matching",
       (count(*) FILTER (WHERE i."status" = 'SCHEDULED'))::int AS "scheduled",
       (count(*) FILTER (WHERE i."status" = 'IN_PROGRESS'))::int AS "inProgress",
       (count(*) FILTER (WHERE i."status" = 'FAILED'))::int AS "failed"
FROM "OutletInspection" i JOIN "Outlet" o ON o."id" = i."outletId" JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR m."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(merchant_id)::text IS NULL OR o."merchantId" = sqlc.narg(merchant_id)::text)
  AND (sqlc.narg(inspector_id)::text IS NULL OR i."inspectorAdminId" = sqlc.narg(inspector_id)::text)
  AND (sqlc.narg(search)::text IS NULL OR o."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR m."legalBusinessName" ILIKE '%' || sqlc.narg(search)::text || '%');

-- name: InsertInspection :one
INSERT INTO "OutletInspection" ("outletId", "status", "scheduledFor", "scheduledByAdminId", "inspectorAdminId", "notes", "previousInspectionId", "waiveReason", "validUntil",
  "completedAt", "decidedByAdminId", "createdAt", "updatedAt")
VALUES (@outlet_id, CAST(@status::text AS "OutletInspectionStatus"), sqlc.narg(scheduled_for), sqlc.narg(scheduled_by), sqlc.narg(inspector_id), sqlc.narg(notes), sqlc.narg(previous_id),
  sqlc.narg(waive_reason), sqlc.narg(valid_until), sqlc.narg(completed_at), sqlc.narg(decided_by), @now, @now)
RETURNING "id";

-- name: StartInspection :execrows
UPDATE "OutletInspection" SET "status" = 'IN_PROGRESS', "startedAt" = @now, "inspectorAdminId" = @inspector_id::text, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'SCHEDULED';

-- name: ReassignInspection :execrows
UPDATE "OutletInspection" SET "inspectorAdminId" = @inspector_id::text, "scheduledFor" = sqlc.narg(scheduled_for), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'SCHEDULED';

-- name: CompleteInspection :execrows
UPDATE "OutletInspection"
SET "status" = CAST(@status::text AS "OutletInspectionStatus"), "completedAt" = @now, "validUntil" = sqlc.narg(valid_until), "findings" = sqlc.narg(findings),
    "failureReasons" = sqlc.narg(failure_reasons)::text[], "checklist" = sqlc.narg(checklist), "notes" = COALESCE(sqlc.narg(notes), "notes"),
    "remediationDueAt" = sqlc.narg(remediation_due_at), "decidedByAdminId" = @admin_id::text, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'IN_PROGRESS';

-- name: CancelInspection :execrows
UPDATE "OutletInspection" SET "status" = 'CANCELLED', "notes" = COALESCE(sqlc.narg(notes), "notes"), "decidedByAdminId" = @admin_id::text, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('SCHEDULED', 'IN_PROGRESS');

-- name: InspectionEvidence :many
SELECT "id", "storageKey", "mimeType", "fileSize", "contentSha256", "sealedAt", "uploadedByAdminId", "uploadedAt"
FROM "InspectionEvidence" WHERE "inspectionId" = @inspection_id ORDER BY "createdAt", "id";

-- name: InsertInspectionEvidence :one
INSERT INTO "InspectionEvidence" ("inspectionId", "storageKey", "mimeType", "fileSize", "uploadId", "contentSha256", "contentEtag", "hashedAt", "sealedAt", "uploadedByAdminId", "uploadedAt", "createdAt")
VALUES (@inspection_id, @storage_key, @mime_type::text, @file_size::int, @upload_id::text, @content_sha256::text, @content_etag::text, @now, @now, @admin_id::text, @now, @now)
RETURNING "id";

-- name: UnhashedInspectionEvidence :many
SELECT "id", "storageKey" FROM "InspectionEvidence" WHERE "contentSha256" IS NULL AND "id" > @after_id ORDER BY "id" LIMIT @page_size;

-- name: HashInspectionEvidence :execrows
UPDATE "InspectionEvidence" SET "contentSha256" = @content_sha256::text, "contentEtag" = @content_etag::text, "hashedAt" = @now
WHERE "id" = @id AND "contentSha256" IS NULL;
