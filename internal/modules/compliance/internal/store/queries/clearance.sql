-- Outlet clearance (merchant PLAN 1.8): Compliance's decision about whether an
-- outlet may trade, from its documents. Compliance is the only writer of
-- Outlet.clearanceStatus and clearanceUpdatedAt.

-- name: OutletForClearance :one
-- The outlet with what its requirements depend on, locked for the decision.
SELECT o."id", o."cityId", m."countryId", m."merchantTypeId",
       o."clearanceStatus"::text AS "clearanceStatus", o."clearanceUpdatedAt"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = @outlet_id AND o."deletedAt" IS NULL
FOR UPDATE OF o;

-- name: OutletFacts :one
-- The same facts, unlocked, for a live answer that writes nothing. It must
-- never lock: Merchant asks while its own transaction holds the outlet's row
-- (activation), on another connection, and would wait for itself.
SELECT o."id", o."cityId", m."countryId", m."merchantTypeId"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = @outlet_id AND o."deletedAt" IS NULL;

-- name: OutletRequirements :many
-- The OUTLET document types that apply to an outlet in this country and city
-- for this merchant type. A type linked to no merchant type applies to all; a
-- linked type applies to the linked ones, with the link's isRequired.
SELECT d."id", d."name", d."isRequired", d."complianceSeverity"::text AS "severity", d."enforcedFrom",
       l."isRequired" AS "linkRequired"
FROM "DocumentTypeConfig" d
LEFT JOIN "DocumentTypeMerchantType" l ON l."documentTypeId" = d."id" AND l."merchantTypeId" = @merchant_type_id
WHERE d."countryId" = @country_id AND d."scope" = 'OUTLET' AND d."status" = 'ACTIVE'
  AND (d."cityId" IS NULL OR d."cityId" = @city_id)
  AND (l."id" IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM "DocumentTypeMerchantType" x WHERE x."documentTypeId" = d."id"))
ORDER BY d."name", d."id";

-- name: OutletCurrentDocuments :many
-- The outlet's current (not superseded) documents of the given types, the
-- latest submission last.
SELECT "documentTypeId", "status"::text AS "status", "expiryDate"
FROM "OutletDocument"
WHERE "outletId" = @outlet_id::text AND "documentTypeId" = ANY(@type_ids::text[]) AND "supersededAt" IS NULL
ORDER BY "submittedAt", "id";

-- name: SetOutletClearance :exec
UPDATE "Outlet"
SET "clearanceStatus" = @status::"OutletClearanceStatus", "clearanceUpdatedAt" = @now, "updatedAt" = @now
WHERE "id" = @outlet_id;

-- name: OutletsForReconcile :many
-- A page of outlets to re-decide, by id.
SELECT o."id", o."cityId", m."countryId", m."merchantTypeId",
       o."clearanceStatus"::text AS "clearanceStatus", o."clearanceUpdatedAt"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."deletedAt" IS NULL AND o."status" <> 'DECOMMISSIONED' AND o."id" > @after_id
ORDER BY o."id"
LIMIT @page_size;

-- name: TryJobLock :one
SELECT pg_try_advisory_xact_lock(hashtext(@name::text));

-- name: InsertAudit :exec
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@action, @entity_type, @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: OutletInspectionValid :one
-- Whether the outlet's latest completed inspection passed (or was waived) and
-- still holds. Inspections are written by the Express backend until Part 3.
SELECT COALESCE((
  SELECT i."status" IN ('PASSED', 'WAIVED') AND (i."validUntil" IS NULL OR i."validUntil" > @now)
  FROM "OutletInspection" i
  WHERE i."outletId" = @outlet_id AND i."status" IN ('PASSED', 'FAILED', 'WAIVED')
  ORDER BY COALESCE(i."completedAt", i."updatedAt") DESC, i."id" LIMIT 1), false)::bool;
