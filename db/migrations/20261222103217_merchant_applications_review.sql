-- Add value to enum type: "MerchantApplicationStatus"
ALTER TYPE "MerchantApplicationStatus" ADD VALUE 'WITHDRAWN';
-- Create enum type "OutletApplicationStatus"
CREATE TYPE "OutletApplicationStatus" AS ENUM ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'APPROVED', 'REJECTED', 'NEEDS_REVISION', 'WITHDRAWN');
-- Create enum type "OutletApplicationKind"
CREATE TYPE "OutletApplicationKind" AS ENUM ('NEW_OUTLET', 'REASSESSMENT');
-- Create enum type "ReviewRiskLevel"
CREATE TYPE "ReviewRiskLevel" AS ENUM ('STANDARD', 'HIGH');
-- Create enum type "ReviewAssignmentAction"
CREATE TYPE "ReviewAssignmentAction" AS ENUM ('CLAIMED', 'REASSIGNED', 'ESCALATED', 'RECOMMENDED', 'MIGRATED');
-- Create enum type "ReviewDecisionKind"
CREATE TYPE "ReviewDecisionKind" AS ENUM ('APPROVAL_RECOMMENDED', 'APPROVED', 'REJECTED', 'REVISION_REQUESTED');
-- Create enum type "ReviewItemTarget"
CREATE TYPE "ReviewItemTarget" AS ENUM ('FIELD', 'DOCUMENT', 'GENERAL');
-- Modify "MerchantAccount" table
ALTER TABLE "MerchantAccount" ADD CONSTRAINT "MerchantAccount_identity_released_check" CHECK (("identityReleasedAt" IS NULL) OR ((status)::text = 'BANNED'::text)), ADD COLUMN "identityReleasedAt" timestamp(3) NULL;
-- Drop index "MerchantAccount_businessEmail_key" from table: "MerchantAccount"
DROP INDEX "MerchantAccount_businessEmail_key";
-- Create index "MerchantAccount_businessEmail_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_businessEmail_key" ON "MerchantAccount" ("businessEmail") WHERE ("identityReleasedAt" IS NULL);
-- Drop index "MerchantAccount_businessPhone_countryId_key" from table: "MerchantAccount"
DROP INDEX "MerchantAccount_businessPhone_countryId_key";
-- Create index "MerchantAccount_businessPhone_countryId_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_businessPhone_countryId_key" ON "MerchantAccount" ("businessPhone", "countryId") WHERE ("identityReleasedAt" IS NULL);
-- Drop index "MerchantAccount_userId_key" from table: "MerchantAccount"
DROP INDEX "MerchantAccount_userId_key";
-- Create index "MerchantAccount_userId_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_userId_key" ON "MerchantAccount" ("userId") WHERE ("identityReleasedAt" IS NULL);
-- Modify "MerchantAppeal" table
ALTER TABLE "MerchantAppeal" DROP CONSTRAINT "MerchantAppeal_applicationId_fkey", DROP CONSTRAINT "MerchantAppeal_merchantId_fkey", ADD CONSTRAINT "MerchantAppeal_subject_check" CHECK ((("subjectType" = 'APPLICATION_REJECTION'::"AppealSubjectType") = ("applicationId" IS NOT NULL)) AND (("subjectType" = 'APPLICATION_REJECTION'::"AppealSubjectType") = ("merchantId" IS NULL))), ADD COLUMN "originalDecisionByAdminId" text NULL, ADD COLUMN "sameReviewerJustification" text NULL, ADD CONSTRAINT "MerchantAppeal_applicationId_fkey" FOREIGN KEY ("applicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantAppeal_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "MerchantAppeal_applicationId_open_key" to table: "MerchantAppeal"
CREATE UNIQUE INDEX "MerchantAppeal_applicationId_open_key" ON "MerchantAppeal" ("applicationId") WHERE (status = ANY (ARRAY['OPEN'::"AppealStatus", 'UNDER_REVIEW'::"AppealStatus", 'ESCALATED'::"AppealStatus"]));
-- Create index "MerchantAppeal_merchantId_subjectType_open_key" to table: "MerchantAppeal"
CREATE UNIQUE INDEX "MerchantAppeal_merchantId_subjectType_open_key" ON "MerchantAppeal" ("merchantId", "subjectType") WHERE (status = ANY (ARRAY['OPEN'::"AppealStatus", 'UNDER_REVIEW'::"AppealStatus", 'ESCALATED'::"AppealStatus"]));
-- Drop index "MerchantApplication_userId_key" from table: "MerchantApplication"
DROP INDEX "MerchantApplication_userId_key";
-- Modify "MerchantApplication" table
ALTER TABLE "MerchantApplication" ADD CONSTRAINT "MerchantApplication_withdrawn_check" CHECK (((status)::text = 'WITHDRAWN'::text) = ("withdrawnAt" IS NOT NULL)), ADD COLUMN "withdrawnAt" timestamp(3) NULL, ADD COLUMN "previousApplicationId" text NULL, ADD COLUMN "appealId" text NULL;
-- Create index "MerchantApplication_appealId_key" to table: "MerchantApplication"
CREATE UNIQUE INDEX "MerchantApplication_appealId_key" ON "MerchantApplication" ("appealId");
-- Create index "MerchantApplication_id_countryId_key" to table: "MerchantApplication"
CREATE UNIQUE INDEX "MerchantApplication_id_countryId_key" ON "MerchantApplication" ("id", "countryId");
-- Create index "MerchantApplication_previousApplicationId_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_previousApplicationId_idx" ON "MerchantApplication" ("previousApplicationId");
-- Create index "MerchantApplication_userId_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_userId_idx" ON "MerchantApplication" ("userId");
-- Create index "MerchantApplication_userId_open_key" to table: "MerchantApplication"
CREATE UNIQUE INDEX "MerchantApplication_userId_open_key" ON "MerchantApplication" ("userId") WHERE (status = ANY (ARRAY['DRAFT'::"MerchantApplicationStatus", 'SUBMITTED'::"MerchantApplicationStatus", 'UNDER_REVIEW'::"MerchantApplicationStatus", 'NEEDS_REVISION'::"MerchantApplicationStatus"]));
-- Modify "OutletDocument" table
ALTER TABLE "OutletDocument" ADD CONSTRAINT "OutletDocument_owner_check" CHECK (("outletId" IS NOT NULL) OR ("outletApplicationId" IS NOT NULL)), ALTER COLUMN "outletId" DROP NOT NULL, ADD COLUMN "outletApplicationId" text NULL;
-- Create index "OutletDocument_outletApplicationId_documentTypeId_current_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_outletApplicationId_documentTypeId_current_key" ON "OutletDocument" ("outletApplicationId", "documentTypeId") WHERE (("supersededAt" IS NULL) AND ("outletId" IS NULL));
-- Create index "OutletDocument_outletApplicationId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_outletApplicationId_idx" ON "OutletDocument" ("outletApplicationId");
-- Create "OutletApplication" table
CREATE TABLE "OutletApplication" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "countryId" text NOT NULL,
  "kind" "OutletApplicationKind" NOT NULL DEFAULT 'NEW_OUTLET',
  "outletId" text NULL,
  "status" "OutletApplicationStatus" NOT NULL DEFAULT 'DRAFT',
  "operatingFormatId" text NULL,
  "cityId" text NULL,
  "name" text NULL,
  "addressLine1" text NULL,
  "addressLine2" text NULL,
  "neighborhood" text NULL,
  "postalCode" text NULL,
  "latitude" double precision NULL,
  "longitude" double precision NULL,
  "phone" text NULL,
  "email" text NULL,
  "bio" text NULL,
  "deliveryRadius" double precision NULL,
  "deliveryFeeMinor" integer NULL,
  "minimumOrderMinor" integer NULL,
  "revisionCount" integer NOT NULL DEFAULT 0,
  "submittedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "withdrawnAt" timestamp(3) NULL,
  "createdByMerchantUserId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletApplication_complete_check" CHECK ((status = ANY (ARRAY['DRAFT'::"OutletApplicationStatus", 'NEEDS_REVISION'::"OutletApplicationStatus", 'WITHDRAWN'::"OutletApplicationStatus"])) OR (("operatingFormatId" IS NOT NULL) AND ("cityId" IS NOT NULL) AND (name IS NOT NULL) AND ("addressLine1" IS NOT NULL) AND (latitude IS NOT NULL) AND (longitude IS NOT NULL) AND ("submittedAt" IS NOT NULL))),
  CONSTRAINT "OutletApplication_outlet_check" CHECK (((kind = 'REASSESSMENT'::"OutletApplicationKind") AND ("outletId" IS NOT NULL)) OR ((kind = 'NEW_OUTLET'::"OutletApplicationKind") AND (("outletId" IS NOT NULL) = (status = 'APPROVED'::"OutletApplicationStatus")))),
  CONSTRAINT "OutletApplication_withdrawn_check" CHECK ((status = 'WITHDRAWN'::"OutletApplicationStatus") = ("withdrawnAt" IS NOT NULL))
);
-- Create index "OutletApplication_countryId_status_idx" to table: "OutletApplication"
CREATE INDEX "OutletApplication_countryId_status_idx" ON "OutletApplication" ("countryId", "status");
-- Create index "OutletApplication_id_countryId_key" to table: "OutletApplication"
CREATE UNIQUE INDEX "OutletApplication_id_countryId_key" ON "OutletApplication" ("id", "countryId");
-- Create index "OutletApplication_merchantId_status_idx" to table: "OutletApplication"
CREATE INDEX "OutletApplication_merchantId_status_idx" ON "OutletApplication" ("merchantId", "status");
-- Create index "OutletApplication_outletId_new_key" to table: "OutletApplication"
CREATE UNIQUE INDEX "OutletApplication_outletId_new_key" ON "OutletApplication" ("outletId") WHERE (kind = 'NEW_OUTLET'::"OutletApplicationKind");
-- Create index "OutletApplication_outletId_open_key" to table: "OutletApplication"
CREATE UNIQUE INDEX "OutletApplication_outletId_open_key" ON "OutletApplication" ("outletId") WHERE ((kind = 'REASSESSMENT'::"OutletApplicationKind") AND (status = ANY (ARRAY['DRAFT'::"OutletApplicationStatus", 'SUBMITTED'::"OutletApplicationStatus", 'UNDER_REVIEW'::"OutletApplicationStatus", 'NEEDS_REVISION'::"OutletApplicationStatus"])));
-- Create "ReviewAssignment" table
CREATE TABLE "ReviewAssignment" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NULL,
  "appealId" text NULL,
  "action" "ReviewAssignmentAction" NOT NULL,
  "fromAdminId" text NULL,
  "toAdminId" text NULL,
  "byAdminId" text NULL,
  "reason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewAssignment_subject_check" CHECK (("caseId" IS NULL) <> ("appealId" IS NULL))
);
-- Create index "ReviewAssignment_appealId_createdAt_idx" to table: "ReviewAssignment"
CREATE INDEX "ReviewAssignment_appealId_createdAt_idx" ON "ReviewAssignment" ("appealId", "createdAt");
-- Create index "ReviewAssignment_caseId_createdAt_idx" to table: "ReviewAssignment"
CREATE INDEX "ReviewAssignment_caseId_createdAt_idx" ON "ReviewAssignment" ("caseId", "createdAt");
-- Create "ReviewCase" table
CREATE TABLE "ReviewCase" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantApplicationId" text NULL,
  "outletApplicationId" text NULL,
  "countryId" text NOT NULL,
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalatedByAdminId" text NULL,
  "escalationReason" text NULL,
  "riskLevel" "ReviewRiskLevel" NOT NULL DEFAULT 'STANDARD',
  "riskReasons" text[] NOT NULL DEFAULT '{}',
  "riskFlaggedByAdminId" text NULL,
  "riskNote" text NULL,
  "migratedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewCase_subject_check" CHECK (("merchantApplicationId" IS NULL) <> ("outletApplicationId" IS NULL))
);
-- Create index "ReviewCase_assignedReviewerId_idx" to table: "ReviewCase"
CREATE INDEX "ReviewCase_assignedReviewerId_idx" ON "ReviewCase" ("assignedReviewerId");
-- Create index "ReviewCase_countryId_idx" to table: "ReviewCase"
CREATE INDEX "ReviewCase_countryId_idx" ON "ReviewCase" ("countryId");
-- Create index "ReviewCase_merchantApplicationId_key" to table: "ReviewCase"
CREATE UNIQUE INDEX "ReviewCase_merchantApplicationId_key" ON "ReviewCase" ("merchantApplicationId");
-- Create index "ReviewCase_outletApplicationId_key" to table: "ReviewCase"
CREATE UNIQUE INDEX "ReviewCase_outletApplicationId_key" ON "ReviewCase" ("outletApplicationId");
-- Create "ReviewDecision" table
CREATE TABLE "ReviewDecision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NOT NULL,
  "submissionId" text NULL,
  "kind" "ReviewDecisionKind" NOT NULL,
  "decidedByAdminId" text NULL,
  "decidedAt" timestamp(3) NOT NULL,
  "reasonCode" text NULL,
  "message" text NULL,
  "internalNote" text NULL,
  "riskLevel" "ReviewRiskLevel" NOT NULL DEFAULT 'STANDARD',
  "firstApproverAdminId" text NULL,
  "overrides" jsonb NOT NULL DEFAULT '[]',
  "migrated" boolean NOT NULL DEFAULT false,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewDecision_reason_check" CHECK (migrated OR (kind = ANY (ARRAY['APPROVAL_RECOMMENDED'::"ReviewDecisionKind", 'APPROVED'::"ReviewDecisionKind"])) OR (("reasonCode" IS NOT NULL) AND (message IS NOT NULL))),
  CONSTRAINT "ReviewDecision_recorded_check" CHECK (migrated OR (("submissionId" IS NOT NULL) AND ("decidedByAdminId" IS NOT NULL))),
  CONSTRAINT "ReviewDecision_two_person_check" CHECK (migrated OR (kind <> 'APPROVED'::"ReviewDecisionKind") OR ("riskLevel" = 'STANDARD'::"ReviewRiskLevel") OR (("firstApproverAdminId" IS NOT NULL) AND ("firstApproverAdminId" <> "decidedByAdminId")))
);
-- Create index "ReviewDecision_caseId_decidedAt_idx" to table: "ReviewDecision"
CREATE INDEX "ReviewDecision_caseId_decidedAt_idx" ON "ReviewDecision" ("caseId", "decidedAt");
-- Create index "ReviewDecision_caseId_terminal_key" to table: "ReviewDecision"
CREATE UNIQUE INDEX "ReviewDecision_caseId_terminal_key" ON "ReviewDecision" ("caseId") WHERE (kind = ANY (ARRAY['APPROVED'::"ReviewDecisionKind", 'REJECTED'::"ReviewDecisionKind"]));
-- Create index "ReviewDecision_submissionId_outcome_key" to table: "ReviewDecision"
CREATE UNIQUE INDEX "ReviewDecision_submissionId_outcome_key" ON "ReviewDecision" ("submissionId") WHERE (kind <> 'APPROVAL_RECOMMENDED'::"ReviewDecisionKind");
-- Create index "ReviewDecision_submissionId_recommended_key" to table: "ReviewDecision"
CREATE UNIQUE INDEX "ReviewDecision_submissionId_recommended_key" ON "ReviewDecision" ("submissionId") WHERE (kind = 'APPROVAL_RECOMMENDED'::"ReviewDecisionKind");
-- Create "ReviewRevisionItem" table
CREATE TABLE "ReviewRevisionItem" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "decisionId" text NOT NULL,
  "position" integer NOT NULL,
  "target" "ReviewItemTarget" NOT NULL,
  "field" text NULL,
  "documentTypeId" text NULL,
  "message" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewRevisionItem_target_check" CHECK (((target = 'FIELD'::"ReviewItemTarget") = (field IS NOT NULL)) AND ((target = 'DOCUMENT'::"ReviewItemTarget") = ("documentTypeId" IS NOT NULL)))
);
-- Create index "ReviewRevisionItem_decisionId_position_key" to table: "ReviewRevisionItem"
CREATE UNIQUE INDEX "ReviewRevisionItem_decisionId_position_key" ON "ReviewRevisionItem" ("decisionId", "position");
-- Create "ReviewSubmission" table
CREATE TABLE "ReviewSubmission" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NOT NULL,
  "round" integer NOT NULL,
  "submittedAt" timestamp(3) NOT NULL,
  "submittedByMerchantUserId" text NULL,
  "snapshot" jsonb NOT NULL,
  "documents" jsonb NOT NULL,
  "riskMatches" jsonb NOT NULL DEFAULT '[]',
  "termsVersion" text NULL,
  "migrated" boolean NOT NULL DEFAULT false,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewSubmission_round_check" CHECK (round >= 1)
);
-- Create index "ReviewSubmission_caseId_round_key" to table: "ReviewSubmission"
CREATE UNIQUE INDEX "ReviewSubmission_caseId_round_key" ON "ReviewSubmission" ("caseId", "round");
-- Create index "ReviewSubmission_id_caseId_key" to table: "ReviewSubmission"
CREATE UNIQUE INDEX "ReviewSubmission_id_caseId_key" ON "ReviewSubmission" ("id", "caseId");
-- Modify "MerchantApplication" table
ALTER TABLE "MerchantApplication" ADD CONSTRAINT "MerchantApplication_appealId_fkey" FOREIGN KEY ("appealId") REFERENCES "MerchantAppeal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MerchantApplication_previousApplicationId_fkey" FOREIGN KEY ("previousApplicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletDocument" table
ALTER TABLE "OutletDocument" ADD CONSTRAINT "OutletDocument_outletApplicationId_fkey" FOREIGN KEY ("outletApplicationId") REFERENCES "OutletApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletApplication" table
ALTER TABLE "OutletApplication" ADD CONSTRAINT "OutletApplication_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletApplication_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletApplication_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "OutletApplication_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletApplication_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletApplication_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ReviewAssignment" table
ALTER TABLE "ReviewAssignment" ADD CONSTRAINT "ReviewAssignment_appealId_fkey" FOREIGN KEY ("appealId") REFERENCES "MerchantAppeal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewAssignment_byAdminId_fkey" FOREIGN KEY ("byAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "ReviewAssignment_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewAssignment_fromAdminId_fkey" FOREIGN KEY ("fromAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "ReviewAssignment_toAdminId_fkey" FOREIGN KEY ("toAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Modify "ReviewCase" table
ALTER TABLE "ReviewCase" ADD CONSTRAINT "ReviewCase_assignedReviewerId_fkey" FOREIGN KEY ("assignedReviewerId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "ReviewCase_escalatedByAdminId_fkey" FOREIGN KEY ("escalatedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL, ADD CONSTRAINT "ReviewCase_merchantApplicationId_countryId_fkey" FOREIGN KEY ("merchantApplicationId", "countryId") REFERENCES "MerchantApplication" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewCase_outletApplicationId_countryId_fkey" FOREIGN KEY ("outletApplicationId", "countryId") REFERENCES "OutletApplication" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewCase_riskFlaggedByAdminId_fkey" FOREIGN KEY ("riskFlaggedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Modify "ReviewDecision" table
ALTER TABLE "ReviewDecision" ADD CONSTRAINT "ReviewDecision_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewDecision_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewDecision_firstApproverAdminId_fkey" FOREIGN KEY ("firstApproverAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewDecision_submissionId_caseId_fkey" FOREIGN KEY ("submissionId", "caseId") REFERENCES "ReviewSubmission" ("id", "caseId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ReviewRevisionItem" table
ALTER TABLE "ReviewRevisionItem" ADD CONSTRAINT "ReviewRevisionItem_decisionId_fkey" FOREIGN KEY ("decisionId") REFERENCES "ReviewDecision" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewRevisionItem_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ReviewSubmission" table
ALTER TABLE "ReviewSubmission" ADD CONSTRAINT "ReviewSubmission_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "ReviewSubmission_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- ─── Backfill (hand-written; merchant PLAN Part 2) ──────────────────────────
-- Only what Express recorded is carried over, marked migrated. Earlier rounds
-- and earlier reviewers were overwritten by Express and are not reconstructed.
-- 1. A review case per application that has ever been submitted. A reviewer id
--    that names no AdminUser is dropped (those columns had no foreign key).
INSERT INTO "ReviewCase" ("merchantApplicationId", "countryId", "assignedReviewerId", "assignedAt", "escalatedAt", "escalatedByAdminId", "escalationReason", "migratedAt", "createdAt", "updatedAt")
SELECT a."id", a."countryId", r."id", CASE WHEN r."id" IS NOT NULL THEN a."assignedAt" END,
       a."escalatedAt", e."id", a."escalationReason", CURRENT_TIMESTAMP, COALESCE(a."submittedAt", a."createdAt"), CURRENT_TIMESTAMP
FROM "MerchantApplication" a
LEFT JOIN "AdminUser" r ON r."id" = a."assignedReviewerId"
LEFT JOIN "AdminUser" e ON e."id" = a."escalatedByAdminId"
WHERE a."status" <> 'DRAFT' OR a."submittedAt" IS NOT NULL;
-- 2. The latest submission, as the application stands now. Not for a DRAFT:
--    it was edited since, so what had been submitted is gone.
INSERT INTO "ReviewSubmission" ("caseId", "round", "submittedAt", "submittedByMerchantUserId", "snapshot", "documents", "termsVersion", "migrated")
SELECT c."id", 1, a."submittedAt", a."userId",
       jsonb_build_object('countryId', a."countryId", 'merchantTypeId', a."merchantTypeId", 'otherMerchantType', a."otherMerchantType",
         'legalBusinessName', a."legalBusinessName", 'registrationNumber', a."registrationNumber", 'taxId', a."taxId",
         'businessEmail', a."businessEmail", 'businessPhone', a."businessPhone", 'ownerFirstName', a."ownerFirstName",
         'ownerLastName', a."ownerLastName", 'ownerPhone', a."ownerPhone", 'ownerEmail', a."ownerEmail",
         'businessAddress', a."businessAddress", 'addressLine2', a."addressLine2", 'postalCode', a."postalCode"),
       COALESCE((SELECT jsonb_agg(jsonb_build_object('documentId', d."id", 'documentTypeId', d."documentTypeId", 'name', y."name", 'storageKey', d."storageKey",
                   'documentName', d."documentName", 'mimeType', d."mimeType", 'documentNumber', d."documentNumber", 'version', d."version", 'status', d."status"::text)
                   ORDER BY d."uploadedAt", d."id")
                 FROM "MerchantDocument" d JOIN "DocumentTypeConfig" y ON y."id" = d."documentTypeId"
                 WHERE d."applicationId" = a."id" AND d."supersededAt" IS NULL AND d."status"::text NOT IN ('WITHDRAWN', 'SUPERSEDED')), '[]'::jsonb),
       a."termsVersion", true
FROM "MerchantApplication" a JOIN "ReviewCase" c ON c."merchantApplicationId" = a."id"
WHERE a."status" <> 'DRAFT' AND a."submittedAt" IS NOT NULL;
-- 3. The latest decision.
INSERT INTO "ReviewDecision" ("caseId", "submissionId", "kind", "decidedByAdminId", "decidedAt", "reasonCode", "message", "migrated")
SELECT c."id", s."id",
       (CASE a."status" WHEN 'APPROVED' THEN 'APPROVED' WHEN 'REJECTED' THEN 'REJECTED' ELSE 'REVISION_REQUESTED' END)::"ReviewDecisionKind",
       r."id", COALESCE(a."approvedAt", a."reviewedAt"), a."reasonCode",
       CASE a."status" WHEN 'REJECTED' THEN a."rejectionReason" WHEN 'NEEDS_REVISION' THEN a."revisionNotes" END, true
FROM "MerchantApplication" a
JOIN "ReviewCase" c ON c."merchantApplicationId" = a."id"
LEFT JOIN "ReviewSubmission" s ON s."caseId" = c."id"
LEFT JOIN "AdminUser" r ON r."id" = a."reviewedById"
WHERE a."status" IN ('APPROVED', 'REJECTED', 'NEEDS_REVISION') AND COALESCE(a."approvedAt", a."reviewedAt") IS NOT NULL;
-- 4. The assignment that stands (applications and appeals).
INSERT INTO "ReviewAssignment" ("caseId", "action", "toAdminId", "createdAt")
SELECT "id", 'MIGRATED', "assignedReviewerId", COALESCE("assignedAt", "createdAt") FROM "ReviewCase" WHERE "assignedReviewerId" IS NOT NULL;
INSERT INTO "ReviewAssignment" ("appealId", "action", "toAdminId", "createdAt")
SELECT p."id", 'MIGRATED', r."id", COALESCE(p."assignedAt", p."createdAt")
FROM "MerchantAppeal" p JOIN "AdminUser" r ON r."id" = p."assignedReviewerId";
-- 5. The applicant of an account Express approved, still without any member,
--    becomes its MERCHANT_ADMIN: the rule Part 1 applied at the first session
--    (PLAN G-1(a)), which ends here.
WITH added AS (
  INSERT INTO "MerchantMember" ("merchantId", "merchantUserId", "role", "status", "outletScope", "joinedAt")
  SELECT a."id", u."id", 'MERCHANT_ADMIN', 'ACTIVE', 'ALL', CURRENT_TIMESTAMP
  FROM "MerchantAccount" a JOIN "MerchantUser" u ON u."id" = a."userId"
  WHERE a."deletedAt" IS NULL AND NOT u."isDeleted"
    AND NOT EXISTS (SELECT 1 FROM "MerchantMember" m WHERE m."merchantId" = a."id")
    AND NOT EXISTS (SELECT 1 FROM "MerchantMember" m WHERE m."merchantUserId" = u."id" AND m."status" = 'ACTIVE')
  RETURNING "id", "merchantId", "merchantUserId")
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "changes", "metadata")
SELECT 'merchant_member.reconciled', 'MerchantMember', "id",
       jsonb_build_object('after', jsonb_build_object('role', 'MERCHANT_ADMIN', 'status', 'ACTIVE', 'outletScope', 'ALL', 'merchantUserId', "merchantUserId")),
       jsonb_build_object('merchantId', "merchantId", 'reason', 'applicant of an approved application (Part 2 migration)')
FROM added;
-- 6. Who took the decision an existing appeal disputes: the review's own
--    decision or the suspension record, else the audit trail (its archive and
--    its Vendor-era names included). The latest entry before the appeal must be
--    the decision itself, so an entry that was lost never credits an older one,
--    and must name an existing admin. Otherwise the column stays NULL, and
--    whoever resolves the appeal must justify it.
WITH trail AS (
  SELECT "adminUserId", "action", "entityId", "createdAt", "id" FROM "AuditLog" WHERE "entityType" IN ('MerchantApplication', 'VendorApplication', 'MerchantAccount', 'VendorAccount')
  UNION ALL
  SELECT "adminUserId", "action", "entityId", "createdAt", "id" FROM "AuditLogArchive" WHERE "entityType" IN ('MerchantApplication', 'VendorApplication', 'MerchantAccount', 'VendorAccount')
), found AS (
  SELECT p."id",
         COALESCE(
           CASE p."subjectType"
             WHEN 'APPLICATION_REJECTION' THEN (
               SELECT d."decidedByAdminId" FROM "ReviewDecision" d JOIN "ReviewCase" c ON c."id" = d."caseId"
               WHERE c."merchantApplicationId" = p."applicationId" AND d."kind" = 'REJECTED' AND d."decidedAt" <= p."createdAt")
             WHEN 'ACCOUNT_SUSPENSION' THEN (
               SELECT s."createdByAdminId" FROM "MerchantSuspension" s
               WHERE s."merchantId" = p."merchantId" AND s."source" = 'PLATFORM' AND s."startsAt" <= p."createdAt" AND (s."liftedAt" IS NULL OR s."liftedAt" >= p."createdAt")
               ORDER BY s."startsAt" DESC, s."id" LIMIT 1)
           END,
           (SELECT CASE WHEN t."action" ~ (CASE p."subjectType" WHEN 'APPLICATION_REJECTION' THEN '_application\.rejected$'
                WHEN 'ACCOUNT_SUSPENSION' THEN '_account\.suspended$' ELSE '_account\.banned$' END) THEN t."adminUserId" END
            FROM trail t
            WHERE t."entityId" = COALESCE(p."applicationId", p."merchantId") AND t."createdAt" <= p."createdAt"
              AND t."action" ~ (CASE p."subjectType"
                WHEN 'APPLICATION_REJECTION' THEN '^(merchant|vendor)_application\.(approved|rejected|needs_revision|submitted|resubmitted)$'
                WHEN 'ACCOUNT_SUSPENSION' THEN '^(merchant|vendor)_account\.(suspended|reinstated|suspension_expired|banned)$'
                ELSE '^(merchant|vendor)_account\.(banned|unbanned)$' END)
            ORDER BY t."createdAt" DESC, t."id" LIMIT 1)) AS "by"
  FROM "MerchantAppeal" p
)
UPDATE "MerchantAppeal" p SET "originalDecisionByAdminId" = a."id", "updatedAt" = CURRENT_TIMESTAMP
FROM found f JOIN "AdminUser" a ON a."id" = f."by"
WHERE f."id" = p."id";
-- 7. A ban already overturned on appeal gets what overturning one now does: the
--    account stays BANNED, its login, email and phone may be used to apply
--    again, and its memberships end (merchant PLAN Part 2).
WITH overturned AS (
  SELECT DISTINCT ON (p."merchantId") p."merchantId", p."id" AS "appealId", p."status", p."createdAt", p."resolvedAt", r."id" AS "adminId"
  FROM "MerchantAppeal" p LEFT JOIN "AdminUser" r ON r."id" = p."resolvedByAdminId"
  WHERE p."subjectType" = 'ACCOUNT_BAN'
  ORDER BY p."merchantId", p."createdAt" DESC, p."id"
), released AS (
  UPDATE "MerchantAccount" a SET "identityReleasedAt" = COALESCE(o."resolvedAt", CURRENT_TIMESTAMP), "updatedAt" = CURRENT_TIMESTAMP
  FROM overturned o
  WHERE o."merchantId" = a."id" AND o."status" = 'OVERTURNED' AND a."status" = 'BANNED' AND o."createdAt" >= a."bannedAt"
  RETURNING a."id", o."appealId", o."adminId"
), ended AS (
  UPDATE "MerchantMember" m SET "status" = 'REMOVED', "removedAt" = CURRENT_TIMESTAMP, "removedByAdminId" = r."adminId", "updatedAt" = CURRENT_TIMESTAMP
  FROM released r WHERE m."merchantId" = r."id" AND m."status" = 'ACTIVE'
  RETURNING m."id", m."merchantId", m."role", r."appealId"
)
INSERT INTO "AuditLog" ("action", "entityType", "entityId", "changes", "metadata")
SELECT 'merchant_account.identity_released', 'MerchantAccount', "id", NULL::jsonb,
       jsonb_build_object('appealId', "appealId", 'resolvedByAdminId', "adminId", 'reason', 'ban overturned on appeal (Part 2 migration)')
FROM released
UNION ALL
SELECT 'merchant_member.removed', 'MerchantMember', "id",
       jsonb_build_object('before', jsonb_build_object('status', 'ACTIVE', 'role', "role"), 'after', jsonb_build_object('status', 'REMOVED')),
       jsonb_build_object('merchantId', "merchantId", 'appealId', "appealId", 'reason', 'ban overturned on appeal (Part 2 migration)')
FROM ended;
