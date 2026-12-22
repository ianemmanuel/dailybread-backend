-- Read-only queries behind the merchant and admin sessions (Go ADR-0002 §3.1).
-- Each mirrors one Prisma query in the Express backend, named beside it.

-- name: AccountByID :one
-- The merchant the session's principal acts for (its ACTIVE membership,
-- merchant PLAN 1.2); not deleted.
SELECT "id", "status", "countryId", "merchantTypeId", "legalBusinessName",
       "suspensionReason", "suspendedAt", "suspensionUntil"
FROM "MerchantAccount"
WHERE "id" = $1 AND "deletedAt" IS NULL;

-- name: ApplicationForUser :one
-- loadMerchantContext stage 2: the login's open application, else its latest
-- (Part 2: a finished one stays as history beside the next).
-- identityReleased: the ban of the merchant it created was overturned.
SELECT a."id", a."status", a."countryId", a."merchantTypeId", a."submittedAt", a."reviewedAt",
       a."approvedAt", a."rejectionReason", a."revisionNotes", a."reasonCode",
       EXISTS (SELECT 1 FROM "MerchantAccount" m WHERE m."applicationId" = a."id" AND m."identityReleasedAt" IS NOT NULL) AS "identityReleased"
FROM "MerchantApplication" a
WHERE a."userId" = $1
ORDER BY (a."status" IN ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')) DESC, a."createdAt" DESC, a."id"
LIMIT 1;

-- name: VerifiedPayoutAccountCount :one
-- getMerchantGoLiveStatus (merchant.profile.service.ts) from here down.
SELECT count(*) FROM "MerchantPayoutAccount"
WHERE "merchantId" = $1 AND "isActive" AND "deletedAt" IS NULL AND "verificationStatus" = 'VERIFIED';

-- name: CurrentPayoutAccountState :one
-- The default account, else the most recently added active one. Prisma's
-- ORDER BY, with its tie left to Postgres as Express leaves it.
SELECT "verificationStatus"::text
FROM "MerchantPayoutAccount"
WHERE "merchantId" = $1 AND "isActive" AND "deletedAt" IS NULL
ORDER BY "isDefault" DESC, "createdAt" DESC
LIMIT 1;

-- name: SellingOutletCount :one
-- An outlet that counts towards going live; notTemporarilyClosedWhere at @now.
SELECT count(*) FROM "Outlet"
WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND "merchantDisabledAt" IS NULL
  AND "status" = 'ACTIVE' AND "adminStatus" = 'ACTIVE' AND "clearanceStatus" = 'CLEARED' AND "reviewStatus" <> 'MANUALLY_REJECTED'
  AND ("temporarilyClosedUntil" IS NULL OR "temporarilyClosedUntil" <= @now);

-- name: ProfileForAccount :one
SELECT "isPublished", "reviewStatus"::text FROM "MerchantProfile" WHERE "merchantAccountId" = $1;

-- name: HasOpenComplianceCase :one
-- hasOpenComplianceIssuesForCountries (admin.merchant.compliance.service.ts).
SELECT EXISTS (
  SELECT 1 FROM "MerchantComplianceCase" c
  JOIN "MerchantAccount" m ON m."id" = c."merchantId"
  WHERE c."status" IN ('OPEN', 'ESCALATED') AND m."countryId" = ANY(@country_ids::text[])
);

-- name: HasOpenAppeal :one
-- hasOpenAppealIssuesForCountries (admin.merchant.appeal.service.ts): the
-- application's country or the merchant's.
SELECT EXISTS (
  SELECT 1 FROM "MerchantAppeal" a
  LEFT JOIN "MerchantApplication" ap ON ap."id" = a."applicationId"
  LEFT JOIN "MerchantAccount" m ON m."id" = a."merchantId"
  WHERE a."status" IN ('OPEN', 'ESCALATED')
    AND (ap."countryId" = ANY(@country_ids::text[]) OR m."countryId" = ANY(@country_ids::text[]))
);

-- name: HasFlaggedProfile :one
-- hasFlaggedProfilesForCountries (admin.merchantProfile.service.ts).
SELECT EXISTS (
  SELECT 1 FROM "MerchantProfile" p
  JOIN "MerchantAccount" m ON m."id" = p."merchantAccountId"
  WHERE p."reviewStatus" = 'FLAGGED' AND m."deletedAt" IS NULL AND m."countryId" = ANY(@country_ids::text[])
);

-- name: OpenApplicationCounts :many
-- The caseload half of listUnavailableReviewersWithCaseload
-- (admin.reviewerAvailability.service.ts): open applications per assigned
-- reviewer, merchant and outlet ones (ReviewCase holds the assignment). A
-- reviewer with none has no row.
SELECT k."assignedReviewerId"::text AS reviewer_id, count(*)::int AS open_count
FROM "ReviewCase" k
LEFT JOIN "MerchantApplication" a ON a."id" = k."merchantApplicationId"
LEFT JOIN "OutletApplication" o ON o."id" = k."outletApplicationId"
WHERE k."assignedReviewerId" = ANY(@reviewer_ids::text[])
  AND COALESCE(a."status"::text, o."status"::text) IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')
GROUP BY k."assignedReviewerId";
