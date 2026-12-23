-- Merchant applications (merchant PLAN 2.3, 2.4). The Go merchant module is
-- the only writer of MerchantApplication. A login has at most one open
-- application (MerchantApplication_userId_open_key); the earlier, finished
-- ones stay as history.

-- name: CurrentApplicationOf :one
-- The login's open application, else its latest.
SELECT * FROM "MerchantApplication"
WHERE "userId" = @merchant_user_id::text
ORDER BY ("status" IN ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')) DESC, "createdAt" DESC, "id"
LIMIT 1;

-- name: ApplicationByID :one
SELECT * FROM "MerchantApplication" WHERE "id" = @id;

-- name: OpenMerchantApplicationsPage :many
-- The applications under way, by id (Compliance's snapshot backfill).
SELECT * FROM "MerchantApplication"
WHERE "status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION') AND "id" > @after_id
ORDER BY "id" LIMIT @page_size;

-- name: ApplicationForUpdate :one
SELECT * FROM "MerchantApplication" WHERE "id" = @id FOR UPDATE;

-- name: InsertApplication :one
-- previous and appeal are set when this follows a finished application; the
-- business details are copied only when an appeal overturned what ended it.
INSERT INTO "MerchantApplication" ("userId", "countryId", "merchantTypeId", "otherMerchantType", "status", "previousApplicationId", "appealId",
    "legalBusinessName", "registrationNumber", "taxId", "businessEmail", "businessPhone", "ownerFirstName", "ownerLastName",
    "ownerPhone", "ownerEmail", "businessAddress", "addressLine2", "postalCode", "createdAt", "updatedAt")
VALUES (@merchant_user_id, @country_id, @merchant_type_id, sqlc.narg(other_merchant_type), 'DRAFT', sqlc.narg(previous_id), sqlc.narg(appeal_id),
    sqlc.narg(legal_business_name), sqlc.narg(registration_number), sqlc.narg(tax_id), sqlc.narg(business_email), sqlc.narg(business_phone),
    sqlc.narg(owner_first_name), sqlc.narg(owner_last_name), sqlc.narg(owner_phone), sqlc.narg(owner_email), sqlc.narg(business_address),
    sqlc.narg(address_line2), sqlc.narg(postal_code), @now, @now)
RETURNING *;

-- name: UpdateApplicationDetails :one
UPDATE "MerchantApplication"
SET "legalBusinessName" = sqlc.narg(legal_business_name), "registrationNumber" = sqlc.narg(registration_number), "taxId" = sqlc.narg(tax_id),
    "businessEmail" = sqlc.narg(business_email), "businessPhone" = sqlc.narg(business_phone), "ownerFirstName" = sqlc.narg(owner_first_name),
    "ownerLastName" = sqlc.narg(owner_last_name), "ownerPhone" = sqlc.narg(owner_phone), "ownerEmail" = sqlc.narg(owner_email),
    "businessAddress" = sqlc.narg(business_address), "addressLine2" = sqlc.narg(address_line2), "postalCode" = sqlc.narg(postal_code), "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('DRAFT', 'NEEDS_REVISION')
RETURNING *;

-- name: ChangeApplicationScope :one
UPDATE "MerchantApplication"
SET "countryId" = @country_id, "merchantTypeId" = @merchant_type_id, "otherMerchantType" = sqlc.narg(other_merchant_type), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'DRAFT'
RETURNING *;

-- name: SubmitApplication :one
-- The terms are recorded the first time a version is accepted.
UPDATE "MerchantApplication"
SET "status" = 'SUBMITTED', "submittedAt" = @now, "updatedAt" = @now,
    "termsAcceptedAt" = CASE WHEN "termsAcceptedAt" IS NULL AND sqlc.narg(terms_version)::text IS NOT NULL THEN @now ELSE "termsAcceptedAt" END,
    "termsVersion" = CASE WHEN "termsAcceptedAt" IS NULL THEN COALESCE(sqlc.narg(terms_version)::text, "termsVersion") ELSE "termsVersion" END
WHERE "id" = @id AND "status" IN ('DRAFT', 'NEEDS_REVISION')
RETURNING *;

-- name: WithdrawApplication :one
UPDATE "MerchantApplication" SET "status" = 'WITHDRAWN', "withdrawnAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('DRAFT', 'SUBMITTED')
RETURNING *;

-- name: MoveApplication :execrows
-- The latest decision, as a summary on the row: the history is ReviewDecision's.
UPDATE "MerchantApplication"
SET "status" = @status::"MerchantApplicationStatus", "reviewedAt" = @now, "reviewedById" = @admin_id::text,
    "approvedAt" = CASE WHEN @status::"MerchantApplicationStatus" = 'APPROVED' THEN @now ELSE "approvedAt" END,
    "reasonCode" = CASE WHEN @status::"MerchantApplicationStatus" = 'UNDER_REVIEW' THEN "reasonCode" ELSE sqlc.narg(reason_code)::text END,
    "rejectionReason" = CASE WHEN @status::"MerchantApplicationStatus" = 'UNDER_REVIEW' THEN "rejectionReason" ELSE sqlc.narg(rejection_reason)::text END,
    "revisionNotes" = CASE WHEN @status::"MerchantApplicationStatus" = 'UNDER_REVIEW' THEN "revisionNotes" ELSE sqlc.narg(revision_notes)::text END,
    "revisionCount" = "revisionCount" + CASE WHEN @status::"MerchantApplicationStatus" = 'NEEDS_REVISION' THEN 1 ELSE 0 END,
    "updatedAt" = @now
WHERE "id" = @id AND "status" = @from_status::"MerchantApplicationStatus";

-- name: MerchantTypeOffered :one
-- Whether a merchant type may be applied for in a country.
SELECT EXISTS (
  SELECT 1 FROM "MerchantTypeCountry" l JOIN "MerchantType" t ON t."id" = l."merchantTypeId"
  WHERE l."countryId" = @country_id AND l."merchantTypeId" = @merchant_type_id AND l."status" = 'ACTIVE'
    AND t."status" = 'ACTIVE' AND t."deletedAt" IS NULL);

-- name: CountryLabel :one
SELECT "id", "name", "code", "slug", "currency", "currencySymbol", "phoneCode" FROM "Country" WHERE "id" = @id;

-- name: MerchantTypeLabel :one
SELECT "id", "name", "slug", "description" FROM "MerchantType" WHERE "id" = @id;

-- name: OverturnedAppealOf :one
-- The overturned appeal, not yet used, of an application's rejection or of the
-- ban of the merchant it created.
SELECT p."id" FROM "MerchantAppeal" p
LEFT JOIN "MerchantAccount" m ON m."id" = p."merchantId" AND m."identityReleasedAt" IS NOT NULL
WHERE ((p."subjectType" = 'APPLICATION_REJECTION' AND p."applicationId" = @application_id::text)
    OR (p."subjectType" = 'ACCOUNT_BAN' AND m."applicationId" = @application_id::text))
  AND p."status" = 'OVERTURNED'
  AND NOT EXISTS (SELECT 1 FROM "MerchantApplication" x WHERE x."appealId" = p."id")
ORDER BY p."resolvedAt" DESC, p."id"
LIMIT 1;

-- name: Applicant :one
-- The person behind an application (IAM's row, read only).
SELECT "id", "email", "isActive", "isDeleted", "isBanned" FROM "MerchantUser" WHERE "id" = @id;

-- name: ContactHolders :many
-- Accounts already using the email (anywhere) or phone (in the country):
-- both are unique, whatever the account's status, except one whose ban was
-- overturned.
SELECT "id", "status"::text AS "status", (lower("businessEmail") = lower(@email::text))::bool AS "onEmail"
FROM "MerchantAccount"
WHERE "identityReleasedAt" IS NULL
  AND (lower("businessEmail") = lower(@email::text) OR ("businessPhone" = @phone::text AND "countryId" = @country_id));

-- name: RiskMerchants :many
-- Banned or suspended merchants the applicant has something in common with
-- (PLAN G-8). A number is compared without punctuation or case, inside the
-- country it was issued in; a phone by its last nine digits, in the country;
-- an email or login anywhere. A ban overturned on appeal is still listed, and
-- says so.
WITH app AS (
  SELECT a."id", a."userId", a."countryId",
         NULLIF(upper(regexp_replace(COALESCE(a."registrationNumber", ''), '[^A-Za-z0-9]', '', 'g')), '') AS reg,
         NULLIF(upper(regexp_replace(COALESCE(a."taxId", ''), '[^A-Za-z0-9]', '', 'g')), '') AS tax,
         ARRAY(SELECT DISTINCT lower(e) FROM unnest(ARRAY[a."businessEmail", a."ownerEmail", u."email"]) e WHERE e <> '') AS emails,
         ARRAY(SELECT DISTINCT right(d, 9) FROM (SELECT regexp_replace(p, '\D', '', 'g') AS d FROM unnest(ARRAY[a."businessPhone", a."ownerPhone"]) p) x WHERE length(d) >= 7) AS phones
  FROM "MerchantApplication" a LEFT JOIN "MerchantUser" u ON u."id" = a."userId"
  WHERE a."id" = @application_id
), hits AS (
  SELECT m."id", m."status"::text AS "status", m."legalBusinessName", m."countryId", m."identityReleasedAt" IS NOT NULL AS released,
         COALESCE(m."countryId" = app."countryId" AND app.reg IN (upper(regexp_replace(COALESCE(m."companyRegNumber", ''), '[^A-Za-z0-9]', '', 'g')),
                                                        upper(regexp_replace(COALESCE(l."registrationNumber", ''), '[^A-Za-z0-9]', '', 'g'))), false) AS on_reg,
         COALESCE(m."countryId" = app."countryId" AND app.tax IN (upper(regexp_replace(COALESCE(m."taxRegistrationNumber", ''), '[^A-Za-z0-9]', '', 'g')),
                                                        upper(regexp_replace(COALESCE(l."taxRegistrationNumber", ''), '[^A-Za-z0-9]', '', 'g'))), false) AS on_tax,
         COALESCE(lower(m."businessEmail") = ANY(app.emails) OR lower(m."ownerEmail") = ANY(app.emails) OR lower(mu."email") = ANY(app.emails), false) AS on_email,
         COALESCE(m."countryId" = app."countryId" AND (right(regexp_replace(m."businessPhone", '\D', '', 'g'), 9) = ANY(app.phones)
                                                       OR right(regexp_replace(COALESCE(m."ownerPhone", ''), '\D', '', 'g'), 9) = ANY(app.phones)), false) AS on_phone,
         COALESCE(m."userId" = app."userId" OR EXISTS (SELECT 1 FROM "MerchantMember" mm WHERE mm."merchantId" = m."id" AND mm."merchantUserId" = app."userId" AND mm."role" = 'MERCHANT_ADMIN'), false) AS on_login
  FROM app
  JOIN "MerchantAccount" m ON m."status" IN ('BANNED', 'SUSPENDED')
  LEFT JOIN "LegalEntity" l ON l."id" = m."legalEntityId"
  LEFT JOIN "MerchantUser" mu ON mu."id" = m."userId"
)
SELECT h."id", h."status", h."legalBusinessName", h."countryId", h.on_reg::bool AS "onReg", h.on_tax::bool AS "onTax", h.on_email::bool AS "onEmail",
       h.on_phone::bool AS "onPhone", h.on_login::bool AS "onLogin", h.released::bool AS "banOverturned"
FROM hits h
WHERE h.on_reg OR h.on_tax OR h.on_email OR h.on_phone OR h.on_login
ORDER BY (h."status" = 'BANNED') DESC, h."id";

-- name: RiskApplications :many
-- Rejected applications with something in common, the login's own included,
-- unless the rejection was overturned on appeal.
WITH app AS (
  SELECT a."id", a."userId", a."countryId",
         NULLIF(upper(regexp_replace(COALESCE(a."registrationNumber", ''), '[^A-Za-z0-9]', '', 'g')), '') AS reg,
         NULLIF(upper(regexp_replace(COALESCE(a."taxId", ''), '[^A-Za-z0-9]', '', 'g')), '') AS tax,
         ARRAY(SELECT DISTINCT lower(e) FROM unnest(ARRAY[a."businessEmail", a."ownerEmail", u."email"]) e WHERE e <> '') AS emails,
         ARRAY(SELECT DISTINCT right(d, 9) FROM (SELECT regexp_replace(p, '\D', '', 'g') AS d FROM unnest(ARRAY[a."businessPhone", a."ownerPhone"]) p) x WHERE length(d) >= 7) AS phones
  FROM "MerchantApplication" a LEFT JOIN "MerchantUser" u ON u."id" = a."userId"
  WHERE a."id" = @application_id
), hits AS (
  SELECT r."id", r."legalBusinessName", r."countryId",
         COALESCE(r."countryId" = app."countryId" AND app.reg = upper(regexp_replace(COALESCE(r."registrationNumber", ''), '[^A-Za-z0-9]', '', 'g')), false) AS on_reg,
         COALESCE(r."countryId" = app."countryId" AND app.tax = upper(regexp_replace(COALESCE(r."taxId", ''), '[^A-Za-z0-9]', '', 'g')), false) AS on_tax,
         COALESCE(lower(r."businessEmail") = ANY(app.emails) OR lower(r."ownerEmail") = ANY(app.emails), false) AS on_email,
         COALESCE(r."countryId" = app."countryId" AND (right(regexp_replace(COALESCE(r."businessPhone", ''), '\D', '', 'g'), 9) = ANY(app.phones)
                                                       OR right(regexp_replace(COALESCE(r."ownerPhone", ''), '\D', '', 'g'), 9) = ANY(app.phones)), false) AS on_phone,
         COALESCE(r."userId" = app."userId", false) AS on_login
  FROM app JOIN "MerchantApplication" r ON r."status" = 'REJECTED' AND r."id" <> app."id"
  WHERE NOT EXISTS (SELECT 1 FROM "MerchantAppeal" p WHERE p."applicationId" = r."id" AND p."status" = 'OVERTURNED')
)
SELECT h."id", COALESCE(h."legalBusinessName", '')::text AS "legalBusinessName", h."countryId", h.on_reg::bool AS "onReg", h.on_tax::bool AS "onTax",
       h.on_email::bool AS "onEmail", h.on_phone::bool AS "onPhone", h.on_login::bool AS "onLogin"
FROM hits h
WHERE h.on_reg OR h.on_tax OR h.on_email OR h.on_phone OR h.on_login
ORDER BY h."id"
LIMIT 50;

-- name: InsertApprovedMerchant :one
INSERT INTO "MerchantAccount" ("applicationId", "userId", "merchantTypeId", "otherMerchantType", "countryId", "legalBusinessName", "businessEmail",
    "businessPhone", "companyRegNumber", "taxRegistrationNumber", "ownerFirstName", "ownerLastName", "ownerPhone", "ownerEmail", "businessAddress",
    "addressLine2", "postalCode", "legalEntityId", "status", "createdAt", "updatedAt")
SELECT a."id", a."userId", a."merchantTypeId", a."otherMerchantType", a."countryId", a."legalBusinessName", a."businessEmail",
    a."businessPhone", a."registrationNumber", a."taxId", a."ownerFirstName", a."ownerLastName", a."ownerPhone", a."ownerEmail", a."businessAddress",
    a."addressLine2", a."postalCode", sqlc.narg(legal_entity_id), 'ACTIVE', @now, @now
FROM "MerchantApplication" a WHERE a."id" = @application_id
RETURNING "id";

-- name: InsertFirstAdmin :one
-- The applicant of an approved application is the merchant's MERCHANT_ADMIN.
INSERT INTO "MerchantMember" ("merchantId", "merchantUserId", "role", "status", "outletScope", "joinedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @merchant_user_id, 'MERCHANT_ADMIN', 'ACTIVE', 'ALL', @now, @now, @now)
RETURNING "id";

-- name: LegalEntitiesByNumber :many
SELECT "id", "registrationNumber", "taxRegistrationNumber" FROM "LegalEntity"
WHERE "jurisdictionCountryId" = @country_id
  AND ("registrationNumber" = sqlc.narg(registration_number)::text OR "taxRegistrationNumber" = sqlc.narg(tax_number)::text);

-- name: ListApplications :many
-- The ERP's queue: what was ever submitted. A draft is the applicant's own. Scope as ListMerchantAccounts:
-- NULL is every country, an empty list none.
SELECT a."id", a."userId", a."countryId", a."merchantTypeId", a."otherMerchantType", a."legalBusinessName", a."registrationNumber", a."taxId",
       a."businessEmail", a."businessPhone", a."ownerFirstName", a."ownerLastName", a."ownerPhone", a."ownerEmail", a."status"::text AS "status",
       a."submittedAt", a."reviewedAt", a."approvedAt", a."withdrawnAt", a."revisionCount", a."createdAt", a."updatedAt",
       c."name" AS "countryName", c."code" AS "countryCode", t."name" AS "merchantTypeName",
       k."id" AS "caseId", k."assignedReviewerId", k."assignedAt", k."escalatedByAdminId", k."escalatedAt", COALESCE(k."riskLevel"::text, 'STANDARD')::text AS "riskLevel"
FROM "MerchantApplication" a
JOIN "Country" c ON c."id" = a."countryId"
JOIN "MerchantType" t ON t."id" = a."merchantTypeId"
LEFT JOIN "ReviewCase" k ON k."merchantApplicationId" = a."id"
WHERE k."id" IS NOT NULL AND a."status" <> 'DRAFT'
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (@queue::text <> 'mine' OR k."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unassigned' OR (k."assignedReviewerId" IS NULL AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (@queue::text <> 'escalated' OR k."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'high_risk' OR (k."riskLevel" = 'HIGH' AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(COALESCE(a."legalBusinessName", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."businessEmail", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."ownerFirstName", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."ownerLastName", '')), lower(sqlc.narg(search)::text)) > 0)
ORDER BY CASE a."status" WHEN 'SUBMITTED' THEN 0 WHEN 'NEEDS_REVISION' THEN 0 WHEN 'UNDER_REVIEW' THEN 1 ELSE 2 END,
         a."submittedAt" ASC NULLS LAST, a."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountApplications :one
SELECT count(*)::int
FROM "MerchantApplication" a
LEFT JOIN "ReviewCase" k ON k."merchantApplicationId" = a."id"
WHERE k."id" IS NOT NULL AND a."status" <> 'DRAFT'
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (@queue::text <> 'mine' OR k."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unassigned' OR (k."assignedReviewerId" IS NULL AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (@queue::text <> 'escalated' OR k."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'high_risk' OR (k."riskLevel" = 'HIGH' AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(COALESCE(a."legalBusinessName", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."businessEmail", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."ownerFirstName", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(COALESCE(a."ownerLastName", '')), lower(sqlc.narg(search)::text)) > 0);

-- name: LockApplicant :exec
-- Serialises one login's application starts (a double click starts one).
SELECT pg_advisory_xact_lock(hashtext('merchant-application:' || @merchant_user_id::text));

-- name: ActiveMembershipExists :one
SELECT EXISTS (SELECT 1 FROM "MerchantMember" WHERE "merchantUserId" = @merchant_user_id::text AND "status" = 'ACTIVE');

-- name: MayReapplyAfterBan :one
-- The merchant this application created gave its identity back (its ban was
-- overturned), and the login has joined no other since.
SELECT (EXISTS (SELECT 1 FROM "MerchantAccount" m WHERE m."applicationId" = @application_id AND m."identityReleasedAt" IS NOT NULL)
   AND NOT EXISTS (SELECT 1 FROM "MerchantMember" x WHERE x."merchantUserId" = @merchant_user_id::text AND x."status" = 'ACTIVE'))::bool AS "may";

-- name: ApplicationNotice :one
-- What an applicant's email needs, read when it is sent.
SELECT u."email", a."status"::text AS "status", COALESCE(a."legalBusinessName", '')::text AS "name",
       COALESCE((SELECT d."message" FROM "ReviewDecision" d JOIN "ReviewCase" k ON k."id" = d."caseId"
                 WHERE k."merchantApplicationId" = a."id" AND d."kind" IN ('REJECTED', 'REVISION_REQUESTED')
                 ORDER BY d."decidedAt" DESC, d."id" LIMIT 1), '')::text AS "message"
FROM "MerchantApplication" a JOIN "MerchantUser" u ON u."id" = a."userId" AND NOT u."isDeleted"
WHERE a."id" = @id;

-- name: OutletApplicationNotice :many
-- The merchant's admins, for an outlet application's email.
SELECT u."email", COALESCE(o."name", '')::text AS "name",
       COALESCE((SELECT d."message" FROM "ReviewDecision" d JOIN "ReviewCase" k ON k."id" = d."caseId"
                 WHERE k."outletApplicationId" = o."id" AND d."kind" IN ('REJECTED', 'REVISION_REQUESTED')
                 ORDER BY d."decidedAt" DESC, d."id" LIMIT 1), '')::text AS "message"
FROM "OutletApplication" o
JOIN "MerchantMember" m ON m."merchantId" = o."merchantId" AND m."status" = 'ACTIVE' AND m."role" = 'MERCHANT_ADMIN'
JOIN "MerchantUser" u ON u."id" = m."merchantUserId" AND NOT u."isDeleted"
WHERE o."id" = @id
ORDER BY u."email";
