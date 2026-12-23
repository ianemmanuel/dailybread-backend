-- Add value to enum type: "DocumentStatus"
ALTER TYPE "DocumentStatus" ADD VALUE 'INVALIDATED';
-- Add value to enum type: "ComplianceIssueKind"
ALTER TYPE "ComplianceIssueKind" ADD VALUE 'INVALIDATED';
-- Add value to enum type: "MerchantNotificationType"
ALTER TYPE "MerchantNotificationType" ADD VALUE 'DOCUMENT_APPROVED';
-- Add value to enum type: "MerchantNotificationType"
ALTER TYPE "MerchantNotificationType" ADD VALUE 'DOCUMENT_SENT_BACK';
-- Add value to enum type: "MerchantNotificationType"
ALTER TYPE "MerchantNotificationType" ADD VALUE 'DOCUMENT_INVALIDATED';
-- Add value to enum type: "MerchantNotificationType"
ALTER TYPE "MerchantNotificationType" ADD VALUE 'MERCHANT_SUSPENDED_COMPLIANCE';
-- Add value to enum type: "MerchantNotificationType"
ALTER TYPE "MerchantNotificationType" ADD VALUE 'COMPLIANCE_REQUIREMENT_CHANGED';
-- Create enum type "DocumentVerificationMethod"
CREATE TYPE "DocumentVerificationMethod" AS ENUM ('MANUAL', 'EXTERNAL', 'HYBRID');
-- Create enum type "RequirementEnforcementAction"
CREATE TYPE "RequirementEnforcementAction" AS ENUM ('WARN', 'RESTRICT_ORDERS', 'SUSPEND_OUTLET', 'SUSPEND_MERCHANT');
-- Create enum type "RequirementSetReason"
CREATE TYPE "RequirementSetReason" AS ENUM ('SUBMISSION', 'SCOPE_CHANGED', 'REEVALUATION', 'BACKFILL');
-- Create enum type "DocumentDecisionKind"
CREATE TYPE "DocumentDecisionKind" AS ENUM ('VERIFIED', 'SENT_BACK', 'INVALIDATED');
-- Modify "DocumentTypeConfig" table
ALTER TABLE "DocumentTypeConfig" ADD COLUMN "activatedAt" timestamp(3) NULL;
-- Create "ApplicationRequirementSet" table
CREATE TABLE "ApplicationRequirementSet" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantApplicationId" text NULL,
  "outletApplicationId" text NULL,
  "revision" integer NOT NULL,
  "reason" "RequirementSetReason" NOT NULL,
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "merchantTypeId" text NOT NULL,
  "operatingFormatId" text NULL,
  "requirements" jsonb NOT NULL,
  "resolvedAt" timestamp(3) NOT NULL,
  "createdByAdminId" text NULL,
  "createdByMerchantUserId" text NULL,
  "justification" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ApplicationRequirementSet_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_merchantApplicationId_fkey" FOREIGN KEY ("merchantApplicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_outletApplicationId_fkey" FOREIGN KEY ("outletApplicationId") REFERENCES "OutletApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_owner_check" CHECK (("merchantApplicationId" IS NULL) <> ("outletApplicationId" IS NULL)),
  CONSTRAINT "ApplicationRequirementSet_reevaluation_check" CHECK ((reason <> 'REEVALUATION'::"RequirementSetReason") OR (("createdByAdminId" IS NOT NULL) AND (justification IS NOT NULL))),
  CONSTRAINT "ApplicationRequirementSet_revision_check" CHECK (revision >= 1)
);
-- Create index "ApplicationRequirementSet_merchantApplicationId_revision_key" to table: "ApplicationRequirementSet"
CREATE UNIQUE INDEX "ApplicationRequirementSet_merchantApplicationId_revision_key" ON "ApplicationRequirementSet" ("merchantApplicationId", "revision");
-- Create index "ApplicationRequirementSet_outletApplicationId_revision_key" to table: "ApplicationRequirementSet"
CREATE UNIQUE INDEX "ApplicationRequirementSet_outletApplicationId_revision_key" ON "ApplicationRequirementSet" ("outletApplicationId", "revision");
-- Modify "MerchantDocument" table
ALTER TABLE "MerchantDocument" DROP CONSTRAINT "MerchantDocument_applicationId_fkey", DROP CONSTRAINT "MerchantDocument_merchantId_fkey", DROP CONSTRAINT "MerchantDocument_payoutAccountId_fkey", ADD CONSTRAINT "MerchantDocument_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND (("sealedAt" IS NULL) OR (("contentSha256" IS NOT NULL) AND ("contentEtag" IS NOT NULL)))), ADD COLUMN "lastExpiryReminderDaysOut" integer NULL, ADD COLUMN "submittedByMerchantUserId" text NULL, ADD COLUMN "uploadId" text NULL, ADD COLUMN "contentSha256" text NULL, ADD COLUMN "contentEtag" text NULL, ADD COLUMN "hashedAt" timestamp(3) NULL, ADD COLUMN "sealedAt" timestamp(3) NULL, ADD COLUMN "invalidatedAt" timestamp(3) NULL, ADD CONSTRAINT "MerchantDocument_applicationId_fkey" FOREIGN KEY ("applicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantDocument_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantDocument_payoutAccountId_fkey" FOREIGN KEY ("payoutAccountId") REFERENCES "MerchantPayoutAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantDocument_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Create index "MerchantDocument_uploadId_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_uploadId_key" ON "MerchantDocument" ("uploadId");
-- Drop index "OutletDocument_outletId_documentTypeId_supersededAt_key" from table: "OutletDocument"
DROP INDEX "OutletDocument_outletId_documentTypeId_supersededAt_key";
-- Modify "OutletDocument" table
ALTER TABLE "OutletDocument" DROP CONSTRAINT "OutletDocument_outletId_fkey", ADD CONSTRAINT "OutletDocument_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND (("sealedAt" IS NULL) OR (("contentSha256" IS NOT NULL) AND ("contentEtag" IS NOT NULL)))), ADD COLUMN "submittedByMerchantUserId" text NULL, ADD COLUMN "uploadId" text NULL, ADD COLUMN "contentSha256" text NULL, ADD COLUMN "contentEtag" text NULL, ADD COLUMN "hashedAt" timestamp(3) NULL, ADD COLUMN "sealedAt" timestamp(3) NULL, ADD COLUMN "invalidatedAt" timestamp(3) NULL, ADD CONSTRAINT "OutletDocument_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletDocument_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Create index "OutletDocument_outletId_documentTypeId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_outletId_documentTypeId_idx" ON "OutletDocument" ("outletId", "documentTypeId");
-- Create index "OutletDocument_uploadId_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_uploadId_key" ON "OutletDocument" ("uploadId");
-- Modify "ReviewSubmission" table
ALTER TABLE "ReviewSubmission" ADD COLUMN "requirementSetId" text NULL, ADD CONSTRAINT "ReviewSubmission_requirementSetId_fkey" FOREIGN KEY ("requirementSetId") REFERENCES "ApplicationRequirementSet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create "DocumentDecision" table
CREATE TABLE "DocumentDecision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantDocumentId" text NULL,
  "outletDocumentId" text NULL,
  "documentVersion" integer NOT NULL,
  "contentSha256" text NULL,
  "kind" "DocumentDecisionKind" NOT NULL,
  "previousStatus" "DocumentStatus" NOT NULL,
  "reasonCode" text NULL,
  "message" text NULL,
  "internalNote" text NULL,
  "reviewSubmissionId" text NULL,
  "decidedByAdminId" text NOT NULL,
  "decidedAt" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentDecision_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_merchantDocumentId_fkey" FOREIGN KEY ("merchantDocumentId") REFERENCES "MerchantDocument" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_outletDocumentId_fkey" FOREIGN KEY ("outletDocumentId") REFERENCES "OutletDocument" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_reviewSubmissionId_fkey" FOREIGN KEY ("reviewSubmissionId") REFERENCES "ReviewSubmission" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_document_check" CHECK (("merchantDocumentId" IS NULL) <> ("outletDocumentId" IS NULL)),
  CONSTRAINT "DocumentDecision_reason_check" CHECK ((kind = 'VERIFIED'::"DocumentDecisionKind") OR (("reasonCode" IS NOT NULL) AND (message IS NOT NULL)))
);
-- Create index "DocumentDecision_merchantDocumentId_idx" to table: "DocumentDecision"
CREATE INDEX "DocumentDecision_merchantDocumentId_idx" ON "DocumentDecision" ("merchantDocumentId");
-- Create index "DocumentDecision_outletDocumentId_idx" to table: "DocumentDecision"
CREATE INDEX "DocumentDecision_outletDocumentId_idx" ON "DocumentDecision" ("outletDocumentId");
-- Create "DocumentRequirement" table
CREATE TABLE "DocumentRequirement" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "ruleId" text NOT NULL,
  "version" integer NOT NULL,
  "documentTypeId" text NOT NULL,
  "scope" "DocumentScope" NOT NULL,
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "merchantTypeId" text NULL,
  "operatingFormatId" text NULL,
  "isRequired" boolean NOT NULL,
  "legallyMandatory" boolean NOT NULL DEFAULT false,
  "verificationMethod" "DocumentVerificationMethod" NOT NULL DEFAULT 'MANUAL',
  "severity" "DocumentComplianceSeverity" NOT NULL,
  "requiresExpiry" boolean NOT NULL,
  "expiryWarningDays" integer NOT NULL,
  "gracePeriodDays" integer NOT NULL,
  "enforcementAction" "RequirementEnforcementAction" NOT NULL,
  "effectiveFrom" timestamp(3) NOT NULL,
  "effectiveTo" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "changeReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentRequirement_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "DocumentRequirement_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_action_check" CHECK ((("enforcementAction" <> 'SUSPEND_OUTLET'::"RequirementEnforcementAction") OR (scope = 'OUTLET'::"DocumentScope")) AND (("enforcementAction" <> 'SUSPEND_MERCHANT'::"RequirementEnforcementAction") OR (scope = 'MERCHANT'::"DocumentScope"))),
  CONSTRAINT "DocumentRequirement_legal_check" CHECK ("isRequired" OR (NOT "legallyMandatory")),
  CONSTRAINT "DocumentRequirement_legal_grace_check" CHECK (("gracePeriodDays" = 0) OR (NOT "legallyMandatory")),
  CONSTRAINT "DocumentRequirement_period_check" CHECK (("effectiveTo" IS NULL) OR ("effectiveTo" >= "effectiveFrom")),
  CONSTRAINT "DocumentRequirement_scope_check" CHECK ((scope = ANY (ARRAY['MERCHANT'::"DocumentScope", 'OUTLET'::"DocumentScope"])) AND ((scope = 'OUTLET'::"DocumentScope") OR (("cityId" IS NULL) AND ("operatingFormatId" IS NULL)))),
  CONSTRAINT "DocumentRequirement_values_check" CHECK ((version >= 1) AND (("expiryWarningDays" >= 0) AND ("expiryWarningDays" <= 365)) AND (("gracePeriodDays" >= 0) AND ("gracePeriodDays" <= 365)))
);
-- Create index "DocumentRequirement_cityId_idx" to table: "DocumentRequirement"
CREATE INDEX "DocumentRequirement_cityId_idx" ON "DocumentRequirement" ("cityId");
-- Create index "DocumentRequirement_countryId_scope_idx" to table: "DocumentRequirement"
CREATE INDEX "DocumentRequirement_countryId_scope_idx" ON "DocumentRequirement" ("countryId", "scope");
-- Hand-written: these columns had no foreign key; an id that names no admin is dropped.
UPDATE "OutletInspection" i SET "scheduledByAdminId" = (SELECT a."id" FROM "AdminUser" a WHERE a."id" = i."scheduledByAdminId"), "inspectorAdminId" = (SELECT a."id" FROM "AdminUser" a WHERE a."id" = i."inspectorAdminId"), "updatedAt" = CURRENT_TIMESTAMP
WHERE (i."scheduledByAdminId" IS NOT NULL AND NOT EXISTS (SELECT 1 FROM "AdminUser" a WHERE a."id" = i."scheduledByAdminId"))
   OR (i."inspectorAdminId" IS NOT NULL AND NOT EXISTS (SELECT 1 FROM "AdminUser" a WHERE a."id" = i."inspectorAdminId"));
-- Modify "OutletInspection" table
ALTER TABLE "OutletInspection" DROP CONSTRAINT "OutletInspection_outletId_fkey", ADD COLUMN "decidedByAdminId" text NULL, ADD COLUMN "remediationDueAt" timestamp(3) NULL, ADD COLUMN "previousInspectionId" text NULL, ADD CONSTRAINT "OutletInspection_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletInspection_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "OutletInspection_inspectorAdminId_fkey" FOREIGN KEY ("inspectorAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "OutletInspection_previousInspectionId_fkey" FOREIGN KEY ("previousInspectionId") REFERENCES "OutletInspection" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletInspection_scheduledByAdminId_fkey" FOREIGN KEY ("scheduledByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Create "InspectionEvidence" table
CREATE TABLE "InspectionEvidence" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "inspectionId" text NOT NULL,
  "storageKey" text NOT NULL,
  "mimeType" text NULL,
  "fileSize" integer NULL,
  "uploadId" text NULL,
  "contentSha256" text NULL,
  "contentEtag" text NULL,
  "hashedAt" timestamp(3) NULL,
  "sealedAt" timestamp(3) NULL,
  "uploadedByAdminId" text NULL,
  "uploadedAt" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "InspectionEvidence_inspectionId_fkey" FOREIGN KEY ("inspectionId") REFERENCES "OutletInspection" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "InspectionEvidence_uploadedByAdminId_fkey" FOREIGN KEY ("uploadedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "InspectionEvidence_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND (("sealedAt" IS NULL) OR (("contentSha256" IS NOT NULL) AND ("contentEtag" IS NOT NULL))))
);
-- Create index "InspectionEvidence_inspectionId_storageKey_key" to table: "InspectionEvidence"
CREATE UNIQUE INDEX "InspectionEvidence_inspectionId_storageKey_key" ON "InspectionEvidence" ("inspectionId", "storageKey");
-- Create index "InspectionEvidence_uploadId_key" to table: "InspectionEvidence"
CREATE UNIQUE INDEX "InspectionEvidence_uploadId_key" ON "InspectionEvidence" ("uploadId");
-- Modify "MerchantComplianceCase" table
ALTER TABLE "MerchantComplianceCase" DROP CONSTRAINT "MerchantComplianceCase_documentTypeId_fkey", DROP CONSTRAINT "MerchantComplianceCase_merchantId_fkey", ADD COLUMN "outletId" text NULL, ADD CONSTRAINT "MerchantComplianceCase_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantComplianceCase_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantComplianceCase_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "MerchantComplianceCase_outletId_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_outletId_idx" ON "MerchantComplianceCase" ("outletId");
-- Modify "MerchantComplianceWaiver" table
ALTER TABLE "MerchantComplianceWaiver" DROP CONSTRAINT "MerchantComplianceWaiver_documentTypeId_fkey", DROP CONSTRAINT "MerchantComplianceWaiver_merchantId_fkey", ADD COLUMN "outletId" text NULL, ADD CONSTRAINT "MerchantComplianceWaiver_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantComplianceWaiver_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantComplianceWaiver_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "MerchantComplianceWaiver_outletId_idx" to table: "MerchantComplianceWaiver"
CREATE INDEX "MerchantComplianceWaiver_outletId_idx" ON "MerchantComplianceWaiver" ("outletId");
-- Create "PayoutAccountProof" table
CREATE TABLE "PayoutAccountProof" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "payoutAccountId" text NOT NULL,
  "documentTypeId" text NOT NULL,
  "storageKey" text NOT NULL,
  "documentName" text NULL,
  "fileSize" integer NULL,
  "mimeType" text NULL,
  "status" "DocumentStatus" NOT NULL DEFAULT 'PENDING',
  "uploadedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "PayoutAccountProof_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "PayoutAccountProof_payoutAccountId_fkey" FOREIGN KEY ("payoutAccountId") REFERENCES "MerchantPayoutAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "PayoutAccountProof_payoutAccountId_idx" to table: "PayoutAccountProof"
CREATE INDEX "PayoutAccountProof_payoutAccountId_idx" ON "PayoutAccountProof" ("payoutAccountId");
-- ─── Backfill (hand-written; merchant PLAN Part 3) ──────────────────────────
-- Everything changed here leaves an AuditLog row. The unique indexes come
-- after it: Express allowed the duplicates they refuse.
-- 1. A withdrawn or superseded document that was never closed is closed.
UPDATE "MerchantDocument" SET "supersededAt" = "updatedAt", "updatedAt" = CURRENT_TIMESTAMP WHERE "supersededAt" IS NULL AND "status" IN ('SUPERSEDED', 'WITHDRAWN');
UPDATE "OutletDocument" SET "supersededAt" = "updatedAt", "updatedAt" = CURRENT_TIMESTAMP WHERE "supersededAt" IS NULL AND "status" IN ('SUPERSEDED', 'WITHDRAWN');
-- 2. Finance's payout proofs get their own table, with their ids. The old
--    rows stay (dropping them is the contract migration's); nothing reads them.
INSERT INTO "PayoutAccountProof" ("id", "payoutAccountId", "documentTypeId", "storageKey", "documentName", "fileSize", "mimeType", "status", "uploadedAt", "createdAt", "updatedAt")
SELECT "id", "payoutAccountId", "documentTypeId", "storageKey", "documentName", "fileSize", "mimeType", "status", "uploadedAt", "createdAt", "updatedAt"
FROM "MerchantDocument" WHERE "payoutAccountId" IS NOT NULL;
-- 3. One document in force and one waiting per owner and type: an approved one
--    before an expired one, then the latest version.
WITH ranked AS (
  SELECT "id", "merchantId" AS "owner", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "MerchantDocument"
  WHERE "merchantId" IS NOT NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'EXPIRED') AND "payoutAccountId" IS NULL
  WINDOW w AS (PARTITION BY "merchantId", "documentTypeId" ORDER BY ("status" = 'APPROVED') DESC, "version" DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "MerchantDocument" d SET "status" = 'SUPERSEDED', "supersededAt" = CURRENT_TIMESTAMP, "supersededBy" = r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE d."id" = r."id" AND r."n" > 1
  RETURNING d."id", r."owner", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'merchant_document.superseded', 'MerchantDocument', "id",
       jsonb_build_object('merchantId', "owner", 'supersededBy', "keep", 'reason', 'duplicate current document (Part 3 migration)') FROM closed;
WITH ranked AS (
  SELECT "id", "merchantId" AS "owner", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "MerchantDocument"
  WHERE "merchantId" IS NOT NULL AND "supersededAt" IS NULL AND "status" IN ('PENDING', 'REJECTED') AND "payoutAccountId" IS NULL
  WINDOW w AS (PARTITION BY "merchantId", "documentTypeId" ORDER BY "version" DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "MerchantDocument" d SET "status" = 'SUPERSEDED', "supersededAt" = CURRENT_TIMESTAMP, "supersededBy" = r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE d."id" = r."id" AND r."n" > 1
  RETURNING d."id", r."owner", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'merchant_document.superseded', 'MerchantDocument', "id",
       jsonb_build_object('merchantId', "owner", 'supersededBy', "keep", 'reason', 'duplicate waiting document (Part 3 migration)') FROM closed;
WITH ranked AS (
  SELECT "id", "applicationId" AS "owner", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "MerchantDocument"
  WHERE "applicationId" IS NOT NULL AND "supersededAt" IS NULL AND "merchantId" IS NULL AND "payoutAccountId" IS NULL
  WINDOW w AS (PARTITION BY "applicationId", "documentTypeId" ORDER BY "version" DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "MerchantDocument" d SET "status" = 'SUPERSEDED', "supersededAt" = CURRENT_TIMESTAMP, "supersededBy" = r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE d."id" = r."id" AND r."n" > 1
  RETURNING d."id", r."owner", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'merchant_document.superseded', 'MerchantDocument', "id",
       jsonb_build_object('applicationId', "owner", 'supersededBy', "keep", 'reason', 'duplicate current document (Part 3 migration)') FROM closed;
WITH ranked AS (
  SELECT "id", "outletId" AS "owner", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "OutletDocument"
  WHERE "outletId" IS NOT NULL AND "supersededAt" IS NULL AND "status" IN ('APPROVED', 'EXPIRED')
  WINDOW w AS (PARTITION BY "outletId", "documentTypeId" ORDER BY ("status" = 'APPROVED') DESC, "version" DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "OutletDocument" d SET "status" = 'SUPERSEDED', "supersededAt" = CURRENT_TIMESTAMP, "supersededBy" = r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE d."id" = r."id" AND r."n" > 1
  RETURNING d."id", r."owner", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'outlet_document.superseded', 'OutletDocument', "id",
       jsonb_build_object('outletId', "owner", 'supersededBy', "keep", 'reason', 'duplicate current document (Part 3 migration)') FROM closed;
WITH ranked AS (
  SELECT "id", "outletId" AS "owner", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "OutletDocument"
  WHERE "outletId" IS NOT NULL AND "supersededAt" IS NULL AND "status" IN ('PENDING', 'REJECTED')
  WINDOW w AS (PARTITION BY "outletId", "documentTypeId" ORDER BY "version" DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "OutletDocument" d SET "status" = 'SUPERSEDED', "supersededAt" = CURRENT_TIMESTAMP, "supersededBy" = r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE d."id" = r."id" AND r."n" > 1
  RETURNING d."id", r."owner", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'outlet_document.superseded', 'OutletDocument', "id",
       jsonb_build_object('outletId', "owner", 'supersededBy', "keep", 'reason', 'duplicate waiting document (Part 3 migration)') FROM closed;
-- 4. One unresolved case per merchant and document type: Express opened one
--    per kind of issue. The one being worked on stays.
WITH ranked AS (
  SELECT "id", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "MerchantComplianceCase" WHERE "status" <> 'RESOLVED'
  WINDOW w AS (PARTITION BY "merchantId", "documentTypeId"
               ORDER BY array_position(ARRAY['ESCALATED', 'CLAIMED', 'OPEN', 'WAIVED'], "status"::text), "createdAt", "id")
), closed AS (
  UPDATE "MerchantComplianceCase" c SET "status" = 'RESOLVED', "resolvedAt" = CURRENT_TIMESTAMP, "resolutionNote" = 'Duplicate of case ' || r."keep", "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE c."id" = r."id" AND r."n" > 1
  RETURNING c."id", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'compliance_case.resolved', 'MerchantComplianceCase', "id", jsonb_build_object('duplicateOf', "keep", 'reason', 'duplicate case (Part 3 migration)') FROM closed;
-- 5. One inspection under way per outlet: the one started, else the latest.
WITH ranked AS (
  SELECT "id", first_value("id") OVER w AS "keep", row_number() OVER w AS "n"
  FROM "OutletInspection" WHERE "status" IN ('SCHEDULED', 'IN_PROGRESS')
  WINDOW w AS (PARTITION BY "outletId" ORDER BY ("status" = 'IN_PROGRESS') DESC, "createdAt" DESC, "id")
), closed AS (
  UPDATE "OutletInspection" i SET "status" = 'CANCELLED', "updatedAt" = CURRENT_TIMESTAMP
  FROM ranked r WHERE i."id" = r."id" AND r."n" > 1
  RETURNING i."id", r."keep"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'outlet_inspection.cancelled', 'OutletInspection', "id", jsonb_build_object('keptInspectionId', "keep", 'reason', 'duplicate active inspection (Part 3 migration)') FROM closed;
-- 6. Inspection photos become evidence rows. They were never hashed.
INSERT INTO "InspectionEvidence" ("inspectionId", "storageKey", "uploadedAt", "createdAt")
SELECT i."id", p."key", i."updatedAt", i."updatedAt" + make_interval(secs => min(p."n") * 0.001)
FROM "OutletInspection" i CROSS JOIN LATERAL unnest(i."photos") WITH ORDINALITY AS p("key", "n")
WHERE p."key" IS NOT NULL
GROUP BY i."id", p."key";
-- 7. Each document type's rule becomes version 1 of a requirement: one for all
--    business types, or one per linked business type with the link's own
--    isRequired. What it enforces is what Express enforced: a CRITICAL outlet
--    document suspends the outlet, the rest warn. Whether the law requires it
--    was never recorded, so none is marked legally mandatory. CITY types and
--    payout proofs get none, nor a merchant-level type tied to a city: the
--    AuditLog names them for an admin to decide.
INSERT INTO "DocumentRequirement" ("ruleId", "version", "documentTypeId", "scope", "countryId", "cityId", "merchantTypeId", "isRequired", "severity",
  "requiresExpiry", "expiryWarningDays", "gracePeriodDays", "enforcementAction", "effectiveFrom", "createdByAdminId", "changeReason")
SELECT d."id" || ':' || COALESCE(l."merchantTypeId", 'all'), 1, d."id", d."scope", d."countryId", d."cityId", l."merchantTypeId",
       COALESCE(l."isRequired", d."isRequired"), d."complianceSeverity", d."requiresExpiry", LEAST(GREATEST(d."expiryWarningDays", 0), 365),
       LEAST(GREATEST(d."gracePeriodDays", 0), 365),
       (CASE WHEN d."scope" = 'OUTLET' AND d."complianceSeverity" = 'CRITICAL' THEN 'SUSPEND_OUTLET' ELSE 'WARN' END)::"RequirementEnforcementAction",
       COALESCE(d."enforcedFrom", d."createdAt"), a."id", 'Part 3 migration'
FROM "DocumentTypeConfig" d
LEFT JOIN "DocumentTypeMerchantType" l ON l."documentTypeId" = d."id"
LEFT JOIN "AdminUser" a ON a."id" = d."createdByAdminId"
WHERE d."scope" = 'OUTLET' OR (d."scope" = 'MERCHANT' AND d."cityId" IS NULL);
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "metadata")
SELECT 'document_type.requirement_not_migrated', 'DocumentTypeConfig', "id",
       jsonb_build_object('scope', "scope"::text, 'cityId', "cityId", 'reason', 'a city is not a document scope: configure an outlet requirement for the city (Part 3 migration)')
FROM "DocumentTypeConfig" WHERE "scope" = 'CITY' OR ("scope" = 'MERCHANT' AND "cityId" IS NOT NULL);
-- 8. Express's compliance marker becomes Merchant's suspension record, and the
--    outlet's status follows it (merchant outlet_lifecycle.sql,
--    RecomputeOutletStatus). An outlet not yet activated only loses the
--    marker: clearance already keeps it closed.
WITH marked AS (
  SELECT "id", "merchantId", "status", "adminSuspendedAt" FROM "Outlet" WHERE "adminStatus" = 'SUSPENDED_COMPLIANCE'
), suspended AS (
  INSERT INTO "OutletSuspension" ("outletId", "merchantId", "source", "reason", "startsAt")
  SELECT "id", "merchantId", 'COMPLIANCE', 'A required document is missing or no longer valid', CURRENT_TIMESTAMP
  FROM marked WHERE "status" IN ('ACTIVE', 'SUSPENDED')
  RETURNING "id", "outletId"
), cleared AS (
  UPDATE "Outlet" o SET "adminStatus" = 'ACTIVE', "status" = CASE WHEN m."status" = 'ACTIVE' THEN 'SUSPENDED'::"OutletStatus" ELSE o."status" END,
         "adminSuspensionReason" = CASE WHEN m."status" = 'ACTIVE' THEN 'A required document is missing or no longer valid' ELSE o."adminSuspensionReason" END,
         "adminSuspendedAt" = CASE WHEN m."status" = 'ACTIVE' THEN CURRENT_TIMESTAMP ELSE o."adminSuspendedAt" END,
         "adminSuspendUntil" = CASE WHEN m."status" IN ('ACTIVE', 'SUSPENDED') THEN NULL ELSE o."adminSuspendUntil" END,
         "updatedAt" = CURRENT_TIMESTAMP
  FROM marked m WHERE o."id" = m."id"
  RETURNING o."id", m."status" AS "before", o."status" AS "after"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "changes", "metadata")
SELECT 'outlet.compliance_marker_migrated', 'Outlet', c."id",
       jsonb_build_object('before', jsonb_build_object('adminStatus', 'SUSPENDED_COMPLIANCE', 'status', c."before"::text), 'after', jsonb_build_object('adminStatus', 'ACTIVE', 'status', c."after"::text)),
       jsonb_build_object('suspensionId', s."id", 'reason', 'Part 3 migration')
FROM cleared c LEFT JOIN suspended s ON s."outletId" = c."id";
-- ─── The unique indexes ─────────────────────────────────────────────────────
-- Create index "MerchantSuspension_merchantId_compliance_open_key" to table: "MerchantSuspension"
CREATE UNIQUE INDEX "MerchantSuspension_merchantId_compliance_open_key" ON "MerchantSuspension" ("merchantId") WHERE (("liftedAt" IS NULL) AND (source = 'COMPLIANCE'::"SuspensionSource"));
-- Create index "OutletSuspension_outletId_compliance_open_key" to table: "OutletSuspension"
CREATE UNIQUE INDEX "OutletSuspension_outletId_compliance_open_key" ON "OutletSuspension" ("outletId") WHERE (("liftedAt" IS NULL) AND (source = 'COMPLIANCE'::"SuspensionSource"));
-- Create index "MerchantDocument_applicationId_documentTypeId_current_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_applicationId_documentTypeId_current_key" ON "MerchantDocument" ("applicationId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND ("merchantId" IS NULL) AND ("payoutAccountId" IS NULL));
-- Create index "MerchantDocument_merchantId_documentTypeId_current_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_merchantId_documentTypeId_current_key" ON "MerchantDocument" ("merchantId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND ("payoutAccountId" IS NULL) AND (status <> ALL (ARRAY['PENDING'::"DocumentStatus", 'REJECTED'::"DocumentStatus", 'SUPERSEDED'::"DocumentStatus", 'WITHDRAWN'::"DocumentStatus"])));
-- Create index "MerchantDocument_merchantId_documentTypeId_pending_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_merchantId_documentTypeId_pending_key" ON "MerchantDocument" ("merchantId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND ("payoutAccountId" IS NULL) AND (status = ANY (ARRAY['PENDING'::"DocumentStatus", 'REJECTED'::"DocumentStatus"])));
-- Create index "OutletDocument_outletId_documentTypeId_current_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_outletId_documentTypeId_current_key" ON "OutletDocument" ("outletId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND (status <> ALL (ARRAY['PENDING'::"DocumentStatus", 'REJECTED'::"DocumentStatus", 'SUPERSEDED'::"DocumentStatus", 'WITHDRAWN'::"DocumentStatus"])));
-- Create index "OutletDocument_outletId_documentTypeId_pending_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_outletId_documentTypeId_pending_key" ON "OutletDocument" ("outletId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND (status = ANY (ARRAY['PENDING'::"DocumentStatus", 'REJECTED'::"DocumentStatus"])));
-- Create index "DocumentRequirement_open_key" to table: "DocumentRequirement"
CREATE UNIQUE INDEX "DocumentRequirement_open_key" ON "DocumentRequirement" ("documentTypeId", (COALESCE("cityId", ''::text)), (COALESCE("merchantTypeId", ''::text)), (COALESCE("operatingFormatId", ''::text))) WHERE ("effectiveTo" IS NULL);
-- Create index "DocumentRequirement_ruleId_version_key" to table: "DocumentRequirement"
CREATE UNIQUE INDEX "DocumentRequirement_ruleId_version_key" ON "DocumentRequirement" ("ruleId", "version");
-- Create index "OutletInspection_outletId_active_key" to table: "OutletInspection"
CREATE UNIQUE INDEX "OutletInspection_outletId_active_key" ON "OutletInspection" ("outletId") WHERE (status = ANY (ARRAY['SCHEDULED'::"OutletInspectionStatus", 'IN_PROGRESS'::"OutletInspectionStatus"]));
-- Create index "MerchantComplianceCase_merchant_documentTypeId_open_key" to table: "MerchantComplianceCase"
CREATE UNIQUE INDEX "MerchantComplianceCase_merchant_documentTypeId_open_key" ON "MerchantComplianceCase" ("merchantId", "documentTypeId") WHERE (("outletId" IS NULL) AND (status <> 'RESOLVED'::"ComplianceCaseStatus"));
-- Create index "MerchantComplianceCase_outlet_documentTypeId_open_key" to table: "MerchantComplianceCase"
CREATE UNIQUE INDEX "MerchantComplianceCase_outlet_documentTypeId_open_key" ON "MerchantComplianceCase" ("outletId", "documentTypeId") WHERE (("outletId" IS NOT NULL) AND (status <> 'RESOLVED'::"ComplianceCaseStatus"));
-- ─── Append-only records ────────────────────────────────────────────────────
-- Hand-written, and only here: Atlas's community edition refuses functions in
-- db/schema, and no diff shows them. TestAppendOnlyRecords holds them. A
-- decision and a frozen set are written once: correcting one is another row.
-- OR REPLACE: Atlas leaves functions behind in its scratch database, and
-- replays this there.
CREATE OR REPLACE FUNCTION "refuse_change_append_only"() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '"%" is append-only: % is not allowed', TG_TABLE_NAME, TG_OP USING ERRCODE = 'restrict_violation';
END
$$;
CREATE TRIGGER "DocumentDecision_append_only" BEFORE UPDATE OR DELETE ON "DocumentDecision" FOR EACH ROW EXECUTE FUNCTION "refuse_change_append_only"();
CREATE TRIGGER "ApplicationRequirementSet_append_only" BEFORE UPDATE OR DELETE ON "ApplicationRequirementSet" FOR EACH ROW EXECUTE FUNCTION "refuse_change_append_only"();
