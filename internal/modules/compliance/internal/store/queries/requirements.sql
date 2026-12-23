-- Document types and the versioned requirements (architecture §5.2).

-- name: RequirementVersions :many
-- The versions a country and scope have had up to @at, of ACTIVE types: the ones
-- in force decide, the ended ones say since when. The rules of a type put back
-- to use did not apply before that ("activatedAt").
SELECT r."id", r."ruleId", r."version", r."documentTypeId", d."name", d."description", d."instructions", d."sampleUrl",
       r."cityId", r."merchantTypeId", r."operatingFormatId", r."isRequired", r."legallyMandatory", r."requiresExpiry",
       r."verificationMethod"::text AS "verificationMethod", r."severity"::text AS "severity", r."enforcementAction"::text AS "enforcementAction",
       r."expiryWarningDays", r."gracePeriodDays", r."effectiveFrom", r."effectiveTo", r."createdAt",
       d."activatedAt"
FROM "DocumentRequirement" r
JOIN "DocumentTypeConfig" d ON d."id" = r."documentTypeId"
WHERE r."countryId" = @country_id AND r."scope" = CAST(@scope::text AS "DocumentScope") AND d."status" = 'ACTIVE'
  AND r."effectiveFrom" <= @at AND (r."effectiveTo" IS NULL OR r."effectiveTo" > r."effectiveFrom");

-- name: DocumentTypeRow :one
SELECT * FROM "DocumentTypeConfig" WHERE "id" = @id;

-- name: LockDocumentType :one
SELECT * FROM "DocumentTypeConfig" WHERE "id" = @id FOR UPDATE;

-- name: DocumentTypeCodes :many
SELECT "code" FROM "DocumentTypeConfig" WHERE "countryId" = @country_id;

-- name: LockCountryDocumentTypes :exec
-- Two creations in one country derive their codes one after the other.
SELECT pg_advisory_xact_lock(hashtext('document-type-code:' || @country_id::text));

-- name: InsertDocumentType :one
-- The legacy rule columns keep their defaults: the rules are in
-- DocumentRequirement, and nothing reads the columns any more.
INSERT INTO "DocumentTypeConfig" ("name", "code", "description", "scope", "countryId", "instructions", "sampleUrl", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@name, @code, sqlc.narg(description), CAST(@scope::text AS "DocumentScope"), @country_id, sqlc.narg(instructions), sqlc.narg(sample_url), @admin_id::text, @now, @now)
RETURNING *;

-- name: UpdateDocumentType :one
UPDATE "DocumentTypeConfig"
SET "name" = @name, "description" = sqlc.narg(description), "instructions" = sqlc.narg(instructions), "sampleUrl" = sqlc.narg(sample_url), "updatedAt" = @now
WHERE "id" = @id RETURNING *;

-- name: SetDocumentTypeStatus :one
UPDATE "DocumentTypeConfig"
SET "status" = CAST(@status::text AS "DocumentTypeStatus"), "activatedAt" = COALESCE(sqlc.narg(activated_at), "activatedAt"), "deactivatedAt" = sqlc.narg(deactivated_at), "deactivatedByAdminId" = sqlc.narg(admin_id),
    "deactivationReason" = sqlc.narg(reason), "updatedAt" = @now
WHERE "id" = @id RETURNING *;

-- name: SetDocumentTypeScope :one
UPDATE "DocumentTypeConfig" SET "scope" = CAST(@scope::text AS "DocumentScope"), "cityId" = NULL, "updatedAt" = @now WHERE "id" = @id RETURNING *;

-- name: DocumentTypeUsage :one
SELECT ((SELECT count(*) FROM "MerchantDocument" m WHERE m."documentTypeId" = @id)
      + (SELECT count(*) FROM "OutletDocument" o WHERE o."documentTypeId" = @id)
      + (SELECT count(*) FROM "PayoutAccountProof" p WHERE p."documentTypeId" = @id AND NOT EXISTS (SELECT 1 FROM "MerchantDocument" m WHERE m."id" = p."id")))::int AS "documents";

-- name: DocumentTypes :many
SELECT d.*, ((SELECT count(*) FROM "MerchantDocument" m WHERE m."documentTypeId" = d."id")
           + (SELECT count(*) FROM "OutletDocument" o WHERE o."documentTypeId" = d."id"))::int AS "documents"
FROM "DocumentTypeConfig" d
WHERE d."countryId" = @country_id
  AND (sqlc.narg(scope)::text IS NULL OR d."scope"::text = sqlc.narg(scope)::text)
  AND (sqlc.narg(status)::text IS NULL OR d."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR d."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR d."code" ILIKE '%' || sqlc.narg(search)::text || '%')
  AND (sqlc.narg(is_required)::bool IS NULL OR sqlc.narg(is_required)::bool = EXISTS (
        SELECT 1 FROM "DocumentRequirement" r WHERE r."documentTypeId" = d."id" AND r."effectiveTo" IS NULL AND r."isRequired"))
ORDER BY d."name", d."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountDocumentTypes :one
SELECT count(*)::int FROM "DocumentTypeConfig" d
WHERE d."countryId" = @country_id
  AND (sqlc.narg(scope)::text IS NULL OR d."scope"::text = sqlc.narg(scope)::text)
  AND (sqlc.narg(status)::text IS NULL OR d."status"::text = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR d."name" ILIKE '%' || sqlc.narg(search)::text || '%' OR d."code" ILIKE '%' || sqlc.narg(search)::text || '%')
  AND (sqlc.narg(is_required)::bool IS NULL OR sqlc.narg(is_required)::bool = EXISTS (
        SELECT 1 FROM "DocumentRequirement" r WHERE r."documentTypeId" = d."id" AND r."effectiveTo" IS NULL AND r."isRequired"));

-- name: RulesOfTypes :many
-- Every version of the types' rules, the open one last in each rule.
SELECT r."id", r."ruleId", r."version", r."documentTypeId", r."scope"::text AS "scope", r."countryId",
       r."cityId", ci."name" AS "cityName", r."merchantTypeId", mt."name" AS "merchantTypeName", r."operatingFormatId", f."name" AS "operatingFormatName",
       r."isRequired", r."legallyMandatory", r."verificationMethod"::text AS "verificationMethod", r."severity"::text AS "severity",
       r."requiresExpiry", r."expiryWarningDays", r."gracePeriodDays", r."enforcementAction"::text AS "enforcementAction",
       r."effectiveFrom", r."effectiveTo", r."createdByAdminId", r."changeReason", r."createdAt"
FROM "DocumentRequirement" r
LEFT JOIN "City" ci ON ci."id" = r."cityId"
LEFT JOIN "MerchantType" mt ON mt."id" = r."merchantTypeId"
LEFT JOIN "OperatingFormat" f ON f."id" = r."operatingFormatId"
WHERE r."documentTypeId" = ANY(@type_ids::text[])
ORDER BY r."documentTypeId", r."ruleId", r."version";

-- name: LatestRuleVersion :one
SELECT * FROM "DocumentRequirement" WHERE "ruleId" = @rule_id ORDER BY "version" DESC LIMIT 1;

-- name: RuleEndFor :one
-- When the closed rules of the same applicability end: a new one starts no
-- earlier, so no two are ever in force together.
SELECT max("effectiveTo")::timestamp(3) AS "end" FROM "DocumentRequirement"
WHERE "documentTypeId" = @document_type_id AND "effectiveTo" IS NOT NULL AND "effectiveTo" > "effectiveFrom"
  AND "cityId" IS NOT DISTINCT FROM sqlc.narg(city_id) AND "merchantTypeId" IS NOT DISTINCT FROM sqlc.narg(merchant_type_id)
  AND "operatingFormatId" IS NOT DISTINCT FROM sqlc.narg(operating_format_id);

-- name: InsertRequirement :one
INSERT INTO "DocumentRequirement" ("ruleId", "version", "documentTypeId", "scope", "countryId", "cityId", "merchantTypeId", "operatingFormatId", "isRequired",
  "legallyMandatory", "verificationMethod", "severity", "requiresExpiry", "expiryWarningDays", "gracePeriodDays", "enforcementAction", "effectiveFrom",
  "createdByAdminId", "changeReason", "createdAt", "updatedAt")
VALUES (COALESCE(sqlc.narg(rule_id)::text, (gen_random_uuid())::text), @version, @document_type_id, CAST(@scope::text AS "DocumentScope"), @country_id, sqlc.narg(city_id), sqlc.narg(merchant_type_id),
  sqlc.narg(operating_format_id), @is_required, @legally_mandatory, CAST(@verification_method::text AS "DocumentVerificationMethod"), CAST(@severity::text AS "DocumentComplianceSeverity"),
  @requires_expiry, @expiry_warning_days, @grace_period_days, CAST(@enforcement_action::text AS "RequirementEnforcementAction"), @effective_from,
  @admin_id::text, sqlc.narg(change_reason), @now, @now)
RETURNING *;

-- name: CloseRequirement :execrows
UPDATE "DocumentRequirement" SET "effectiveTo" = @effective_to, "updatedAt" = @now WHERE "id" = @id AND "effectiveTo" IS NULL;

-- name: MoveRequirementEnd :execrows
-- A scheduled version is replaced before it starts: the one before it runs to
-- the new start.
UPDATE "DocumentRequirement" SET "effectiveTo" = @effective_to, "updatedAt" = @now
WHERE "ruleId" = @rule_id AND "version" < @version AND "effectiveTo" = @was AND "effectiveFrom" < @was;

-- name: ApplicabilityOK :one
-- Whether the city, business type and format exist where the rule is for.
SELECT ((sqlc.narg(city_id)::text IS NULL OR EXISTS (SELECT 1 FROM "City" c WHERE c."id" = sqlc.narg(city_id)::text AND c."countryId" = @country_id::text)))::bool AS "city",
       ((sqlc.narg(merchant_type_id)::text IS NULL OR EXISTS (SELECT 1 FROM "MerchantType" t WHERE t."id" = sqlc.narg(merchant_type_id)::text AND t."deletedAt" IS NULL)))::bool AS "merchantType",
       ((sqlc.narg(operating_format_id)::text IS NULL OR EXISTS (SELECT 1 FROM "OperatingFormat" f WHERE f."id" = sqlc.narg(operating_format_id)::text)))::bool AS "format";

-- name: DocumentTypeConfigCounts :many
-- Per country: every DocumentTypeConfig row (Prisma's Country._count of
-- documentTypes) and the ACTIVE ones (the launch checklist's count).
SELECT "countryId", count(*)::int AS "total",
       (count(*) FILTER (WHERE "status" = 'ACTIVE'))::int AS "active"
FROM "DocumentTypeConfig"
WHERE "countryId" = ANY(@country_ids::text[])
GROUP BY "countryId";

-- name: RequirementCountForCity :one
-- The document types with a rule of the city's own (the ERP's city snapshot).
SELECT count(DISTINCT "documentTypeId")::int AS "total" FROM "DocumentRequirement"
WHERE "cityId" = @city_id AND "effectiveTo" IS NULL;

-- name: DocumentTypeInCountry :one
SELECT EXISTS (SELECT 1 FROM "DocumentTypeConfig" WHERE "id" = @id AND "countryId" = @country_id AND "scope" IN ('MERCHANT', 'OUTLET'))::bool;

-- name: DocumentTypeNames :many
SELECT "id", "name" FROM "DocumentTypeConfig" WHERE "id" = ANY(@ids::text[]);

-- name: LatestRequirementSet :one
SELECT * FROM "ApplicationRequirementSet"
WHERE "merchantApplicationId" = sqlc.narg(merchant_application_id)::text OR "outletApplicationId" = sqlc.narg(outlet_application_id)::text
ORDER BY "revision" DESC LIMIT 1;

-- name: RequirementSets :many
SELECT * FROM "ApplicationRequirementSet"
WHERE "merchantApplicationId" = sqlc.narg(merchant_application_id)::text OR "outletApplicationId" = sqlc.narg(outlet_application_id)::text
ORDER BY "revision" DESC;

-- name: InsertRequirementSet :one
INSERT INTO "ApplicationRequirementSet" ("merchantApplicationId", "outletApplicationId", "revision", "reason", "countryId", "cityId", "merchantTypeId",
  "operatingFormatId", "requirements", "resolvedAt", "createdByAdminId", "createdByMerchantUserId", "justification", "createdAt")
VALUES (sqlc.narg(merchant_application_id), sqlc.narg(outlet_application_id), @revision, CAST(@reason::text AS "RequirementSetReason"), @country_id, sqlc.narg(city_id), @merchant_type_id,
  sqlc.narg(operating_format_id), @requirements, @now, sqlc.narg(admin_id), sqlc.narg(merchant_user_id), sqlc.narg(justification), @now)
RETURNING *;
