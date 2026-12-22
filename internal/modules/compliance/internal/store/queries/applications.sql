-- Documents of applications (merchant PLAN 2.2-2.5): what an applicant must
-- provide, where each document stands, and giving an approved application's
-- documents to the merchant or outlet it created. Uploads and document
-- decisions are still the Express backend's; here only the owner columns and
-- the supersession of what an approved reassessment replaces are written.

-- name: MerchantRequirements :many
-- The MERCHANT document types that apply to a merchant type in a country. A
-- type linked to no merchant type applies to all.
SELECT d."id", d."name", d."description", d."instructions", d."requiresExpiry",
       COALESCE(l."isRequired", d."isRequired")::bool AS "isRequired", d."complianceSeverity"::text AS "severity"
FROM "DocumentTypeConfig" d
LEFT JOIN "DocumentTypeMerchantType" l ON l."documentTypeId" = d."id" AND l."merchantTypeId" = @merchant_type_id
WHERE d."countryId" = @country_id AND d."scope" = 'MERCHANT' AND d."status" = 'ACTIVE'
  AND (l."id" IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM "DocumentTypeMerchantType" x WHERE x."documentTypeId" = d."id"))
ORDER BY d."name", d."id";

-- name: OutletApplicationRequirements :many
-- The OUTLET document types that apply in a country and city; a type enforced
-- from a later date is not required yet (the clearance rule's reading).
SELECT d."id", d."name", d."description", d."instructions", d."requiresExpiry",
       (COALESCE(l."isRequired", d."isRequired") AND (d."enforcedFrom" IS NULL OR d."enforcedFrom" <= @now))::bool AS "isRequired",
       d."complianceSeverity"::text AS "severity"
FROM "DocumentTypeConfig" d
LEFT JOIN "DocumentTypeMerchantType" l ON l."documentTypeId" = d."id" AND l."merchantTypeId" = @merchant_type_id
WHERE d."countryId" = @country_id AND d."scope" = 'OUTLET' AND d."status" = 'ACTIVE'
  AND (d."cityId" IS NULL OR d."cityId" = @city_id::text)
  AND (l."id" IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM "DocumentTypeMerchantType" x WHERE x."documentTypeId" = d."id"))
ORDER BY d."name", d."id";

-- name: MerchantApplicationDocuments :many
SELECT "id", "documentTypeId", "documentNumber", "storageKey", "documentName", "fileSize", "mimeType", "status"::text AS "status",
       "issueDate", "expiryDate", "uploadedAt", "reviewedAt", "rejectionReason", "revisionNotes", "version"
FROM "MerchantDocument"
WHERE "applicationId" = @application_id::text AND "supersededAt" IS NULL AND "status" NOT IN ('WITHDRAWN', 'SUPERSEDED')
ORDER BY "uploadedAt", "id";

-- name: OutletApplicationDocuments :many
-- The application's own current documents, and for a reassessment the outlet's
-- current ones (first, so the application's win).
SELECT "id", "documentTypeId", "documentNumber", "storageKey", "documentName", "fileSize", "mimeType", "status"::text AS "status",
       "issueDate", "expiryDate", "submittedAt" AS "uploadedAt", "reviewedAt", "rejectionReason", "revisionNotes", "version"
FROM "OutletDocument"
WHERE "supersededAt" IS NULL AND "status" NOT IN ('WITHDRAWN', 'SUPERSEDED')
  AND ("outletApplicationId" = @outlet_application_id::text OR "outletId" = sqlc.narg(outlet_id)::text)
ORDER BY ("outletApplicationId" IS NOT DISTINCT FROM @outlet_application_id::text), "submittedAt", "id";

-- name: AttachMerchantDocuments :execrows
-- Approval: what is approved or still pending becomes the merchant's.
UPDATE "MerchantDocument" SET "merchantId" = @merchant_id::text, "updatedAt" = @now
WHERE "applicationId" = @application_id::text AND "merchantId" IS NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'PENDING');

-- name: SupersedeOutletDocuments :execrows
-- A reassessment's documents replace the outlet's current ones of the same type.
UPDATE "OutletDocument" o
SET "status" = 'SUPERSEDED', "supersededAt" = @now, "supersededBy" = n."id", "updatedAt" = @now
FROM "OutletDocument" n
WHERE o."outletId" = @outlet_id::text AND o."supersededAt" IS NULL
  AND n."outletApplicationId" = @outlet_application_id::text AND n."outletId" IS NULL AND n."supersededAt" IS NULL
  AND n."status" IN ('APPROVED', 'PENDING') AND n."documentTypeId" = o."documentTypeId";

-- name: AttachOutletDocuments :execrows
UPDATE "OutletDocument" SET "outletId" = @outlet_id::text, "updatedAt" = @now
WHERE "outletApplicationId" = @outlet_application_id::text AND "outletId" IS NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'PENDING');

-- name: DeleteDraftMerchantDocuments :many
-- A draft changed country or merchant type: its documents answered other
-- requirements. The caller (Merchant) knows it was never submitted.
DELETE FROM "MerchantDocument"
WHERE "applicationId" = @application_id::text AND "merchantId" IS NULL
RETURNING "storageKey";
