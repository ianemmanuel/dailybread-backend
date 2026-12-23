-- Outlet applications (merchant PLAN 2.5). An outlet exists only once its
-- application is approved, and then waits for activation. The Go merchant
-- module is the only writer.

-- name: MerchantForOutletApplication :one
SELECT "id", "status"::text AS "status", "countryId", "merchantTypeId", "legalBusinessName"
FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL;

-- name: OutletApplicationByID :one
SELECT * FROM "OutletApplication" WHERE "id" = @id;

-- name: OpenOutletApplicationsPage :many
-- The applications under way, by id (Compliance's snapshot backfill).
SELECT * FROM "OutletApplication"
WHERE "status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION') AND "id" > @after_id
ORDER BY "id" LIMIT @page_size;

-- name: OutletApplicationForUpdate :one
SELECT * FROM "OutletApplication" WHERE "id" = @id FOR UPDATE;

-- name: MerchantOutletApplications :many
SELECT a.*, c."name" AS "cityName", f."name" AS "formatName"
FROM "OutletApplication" a
LEFT JOIN "City" c ON c."id" = a."cityId"
LEFT JOIN "OperatingFormat" f ON f."id" = a."operatingFormatId"
WHERE a."merchantId" = @merchant_id
ORDER BY (a."status" IN ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')) DESC, a."createdAt" DESC, a."id"
LIMIT 200;

-- name: OpenOutletApplicationCount :one
SELECT count(*)::int FROM "OutletApplication"
WHERE "merchantId" = @merchant_id AND "status" IN ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION');

-- name: InsertOutletApplication :one
INSERT INTO "OutletApplication" ("merchantId", "countryId", "kind", "outletId", "operatingFormatId", "cityId", "name", "addressLine1", "addressLine2",
    "neighborhood", "postalCode", "latitude", "longitude", "phone", "email", "bio", "deliveryRadius", "deliveryFeeMinor", "minimumOrderMinor",
    "createdByMerchantUserId", "createdAt", "updatedAt")
VALUES (@merchant_id, @country_id, @kind, sqlc.narg(outlet_id), sqlc.narg(operating_format_id), sqlc.narg(city_id), sqlc.narg(name), sqlc.narg(address_line1),
    sqlc.narg(address_line2), sqlc.narg(neighborhood), sqlc.narg(postal_code), sqlc.narg(latitude), sqlc.narg(longitude), sqlc.narg(phone), sqlc.narg(email),
    sqlc.narg(bio), sqlc.narg(delivery_radius), sqlc.narg(delivery_fee_minor), sqlc.narg(minimum_order_minor), @merchant_user_id, @now, @now)
RETURNING *;

-- name: UpdateOutletApplication :one
UPDATE "OutletApplication"
SET "operatingFormatId" = sqlc.narg(operating_format_id), "cityId" = sqlc.narg(city_id), "name" = sqlc.narg(name), "addressLine1" = sqlc.narg(address_line1),
    "addressLine2" = sqlc.narg(address_line2), "neighborhood" = sqlc.narg(neighborhood), "postalCode" = sqlc.narg(postal_code), "latitude" = sqlc.narg(latitude),
    "longitude" = sqlc.narg(longitude), "phone" = sqlc.narg(phone), "email" = sqlc.narg(email), "bio" = sqlc.narg(bio), "deliveryRadius" = sqlc.narg(delivery_radius),
    "deliveryFeeMinor" = sqlc.narg(delivery_fee_minor), "minimumOrderMinor" = sqlc.narg(minimum_order_minor), "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('DRAFT', 'NEEDS_REVISION')
RETURNING *;

-- name: SubmitOutletApplication :execrows
UPDATE "OutletApplication" SET "status" = 'SUBMITTED', "submittedAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('DRAFT', 'NEEDS_REVISION');

-- name: WithdrawOutletApplication :one
UPDATE "OutletApplication" SET "status" = 'WITHDRAWN', "withdrawnAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "status" IN ('DRAFT', 'SUBMITTED')
RETURNING *;

-- name: MoveOutletApplication :execrows
UPDATE "OutletApplication"
SET "status" = @status::"OutletApplicationStatus", "reviewedAt" = @now, "outletId" = COALESCE(sqlc.narg(outlet_id)::text, "outletId"),
    "revisionCount" = "revisionCount" + CASE WHEN @status::"OutletApplicationStatus" = 'NEEDS_REVISION' THEN 1 ELSE 0 END, "updatedAt" = @now
WHERE "id" = @id AND "status" = @from_status::"OutletApplicationStatus";

-- name: OutletRiskMatches :many
-- What the merchant closed or was refused that the application resembles
-- (merchant PLAN G-8): its decommissioned outlets and rejected outlet
-- applications, by place (@degrees of the pin, or the same address in the
-- city) or by name in the city. Text is compared without case, spaces or
-- punctuation. The outlet a reassessment is about is not a match of itself.
WITH app AS (
  SELECT a."id", a."merchantId", a."outletId", a."cityId", a."latitude", a."longitude",
         NULLIF(regexp_replace(lower(a."name"), '[[:space:][:punct:]]', '', 'g'), '') AS name_key,
         NULLIF(regexp_replace(lower(a."addressLine1"), '[[:space:][:punct:]]', '', 'g'), '') AS address_key
  FROM "OutletApplication" a WHERE a."id" = @application_id
), past AS (
  SELECT 'DECOMMISSIONED_OUTLET' AS kind, o."id", o."name", m."countryId", o."cityId", o."latitude", o."longitude", o."addressLine1"
  FROM app JOIN "Outlet" o ON o."merchantId" = app."merchantId" JOIN "MerchantAccount" m ON m."id" = o."merchantId"
  WHERE o."status" = 'DECOMMISSIONED' AND o."id" IS DISTINCT FROM app."outletId"
  UNION ALL
  SELECT 'REJECTED_OUTLET_APPLICATION', r."id", r."name", r."countryId", r."cityId", r."latitude", r."longitude", r."addressLine1"
  FROM app JOIN "OutletApplication" r ON r."merchantId" = app."merchantId"
  WHERE r."status" = 'REJECTED' AND r."id" <> app."id"
), hits AS (
  SELECT p.*,
         COALESCE(abs(p."latitude" - app."latitude") <= @degrees::float8
              AND abs(p."longitude" - app."longitude") * cos(radians(app."latitude")) <= @degrees::float8, false) AS on_location,
         COALESCE(p."cityId" = app."cityId" AND regexp_replace(lower(p."addressLine1"), '[[:space:][:punct:]]', '', 'g') = app.address_key, false) AS on_address,
         COALESCE(p."cityId" = app."cityId" AND regexp_replace(lower(p."name"), '[[:space:][:punct:]]', '', 'g') = app.name_key, false) AS on_name
  FROM app CROSS JOIN past p
)
SELECT h.kind::text AS "kind", h."id"::text AS "id", COALESCE(h."name", '')::text AS "name", h."countryId"::text AS "countryId",
       h.on_location::bool AS "onLocation", h.on_address::bool AS "onAddress", h.on_name::bool AS "onName"
FROM hits h
WHERE h.on_location OR h.on_address OR h.on_name
ORDER BY h.on_location DESC, h.kind, h."id"
LIMIT 50;

-- name: CityLabel :one
SELECT "id", "name", "countryId", "status"::text AS "status" FROM "City" WHERE "id" = @id;

-- name: HasMainOutlet :one
SELECT EXISTS (SELECT 1 FROM "Outlet" WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND "isMainOutlet");

-- name: ReopenOutlet :one
-- An approved reassessment: DECOMMISSIONED → PENDING_ACTIVATION, with the
-- details the application gave. It trades again only once it is activated.
UPDATE "Outlet"
SET "status" = 'PENDING_ACTIVATION', "decommissionedAt" = NULL, "decommissionReason" = NULL, "decommissionedByAdminId" = NULL,
    "activatedAt" = NULL, "activatedByAdminId" = NULL, "operatingFormatId" = @operating_format_id::text, "cityId" = @city_id, "name" = @name,
    "addressLine1" = @address_line1, "addressLine2" = @address_line2, "neighborhood" = @neighborhood, "postalCode" = @postal_code,
    "latitude" = @latitude, "longitude" = @longitude, "phone" = @phone, "email" = @email, "bio" = @bio, "deliveryRadius" = @delivery_radius,
    "minimumOrderMinor" = @minimum_order_minor, "deliveryFeeMinor" = @delivery_fee_minor, "isMainOutlet" = @is_main_outlet,
    "reviewStatus" = @review_status::"OutletReviewStatus", "flagReasons" = @flag_reasons::text[], "flaggedAt" = @flagged_at, "rejectionReason" = NULL, "updatedAt" = @now
WHERE "id" = @id AND "merchantId" = @merchant_id AND "status" = 'DECOMMISSIONED'
RETURNING *;

-- name: InspectionPolicyOf :one
SELECT "outletInspectionPolicy"::text FROM "Country" WHERE "id" = @country_id;

-- name: ListOutletApplications :many
-- The ERP's outlet queue; filters and scope as ListApplications.
SELECT a."id", a."merchantId", a."countryId", a."kind"::text AS "kind", a."outletId", a."name", a."addressLine1", a."status"::text AS "status",
       a."submittedAt", a."createdAt", a."revisionCount", m."legalBusinessName", m."status"::text AS "merchantStatus",
       c."name" AS "countryName", c."code" AS "countryCode", ci."name" AS "cityName", f."name" AS "formatName",
       k."assignedReviewerId", k."assignedAt", k."escalatedByAdminId", k."escalatedAt", k."riskLevel"::text AS "riskLevel"
FROM "OutletApplication" a
JOIN "ReviewCase" k ON k."outletApplicationId" = a."id"
JOIN "MerchantAccount" m ON m."id" = a."merchantId"
JOIN "Country" c ON c."id" = a."countryId"
LEFT JOIN "City" ci ON ci."id" = a."cityId"
LEFT JOIN "OperatingFormat" f ON f."id" = a."operatingFormatId"
WHERE a."status" <> 'DRAFT'
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (@queue::text <> 'mine' OR k."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unassigned' OR (k."assignedReviewerId" IS NULL AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (@queue::text <> 'escalated' OR k."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'high_risk' OR (k."riskLevel" = 'HIGH' AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(COALESCE(a."name", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(m."legalBusinessName"), lower(sqlc.narg(search)::text)) > 0)
ORDER BY CASE a."status" WHEN 'SUBMITTED' THEN 0 WHEN 'NEEDS_REVISION' THEN 0 WHEN 'UNDER_REVIEW' THEN 1 ELSE 2 END,
         a."submittedAt" ASC NULLS LAST, a."id"
LIMIT @row_limit OFFSET @row_offset;

-- name: CountOutletApplications :one
SELECT count(*)::int
FROM "OutletApplication" a
JOIN "ReviewCase" k ON k."outletApplicationId" = a."id"
JOIN "MerchantAccount" m ON m."id" = a."merchantId"
WHERE a."status" <> 'DRAFT'
  AND (sqlc.narg(country_ids)::text[] IS NULL OR a."countryId" = ANY(sqlc.narg(country_ids)::text[]))
  AND (sqlc.narg(country_id)::text IS NULL OR a."countryId" = sqlc.narg(country_id)::text)
  AND (sqlc.narg(status)::text IS NULL OR a."status"::text = sqlc.narg(status)::text)
  AND (@queue::text <> 'mine' OR k."assignedReviewerId" = @actor_id::text)
  AND (@queue::text <> 'unassigned' OR (k."assignedReviewerId" IS NULL AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (@queue::text <> 'escalated' OR k."escalatedByAdminId" IS NOT NULL)
  AND (@queue::text <> 'high_risk' OR (k."riskLevel" = 'HIGH' AND a."status" IN ('SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION')))
  AND (sqlc.narg(search)::text IS NULL
       OR strpos(lower(COALESCE(a."name", '')), lower(sqlc.narg(search)::text)) > 0
       OR strpos(lower(m."legalBusinessName"), lower(sqlc.narg(search)::text)) > 0);

-- Operating formats: how an outlet trades. A global catalog, enabled per
-- country; withdrawn by status, never deleted.

-- name: FormatInCountry :one
-- A format an application may choose in the country.
SELECT EXISTS (
  SELECT 1 FROM "OperatingFormat" f JOIN "OperatingFormatCountry" l ON l."operatingFormatId" = f."id"
  WHERE f."id" = @id AND l."countryId" = @country_id AND f."status" = 'ACTIVE' AND l."status" = 'ACTIVE');

-- name: FormatLabel :one
SELECT "id", "code", "name", "description" FROM "OperatingFormat" WHERE "id" = @id;

-- name: FormatsOfferedIn :many
SELECT f."id", f."code", f."name", f."description"
FROM "OperatingFormat" f JOIN "OperatingFormatCountry" l ON l."operatingFormatId" = f."id"
WHERE l."countryId" = @country_id AND f."status" = 'ACTIVE' AND l."status" = 'ACTIVE'
ORDER BY f."name", f."id";

-- name: ListFormats :many
SELECT f.*, (SELECT count(*) FROM "Outlet" o WHERE o."operatingFormatId" = f."id" AND o."deletedAt" IS NULL)::int AS "outletCount"
FROM "OperatingFormat" f ORDER BY f."name", f."id";

-- name: ListFormatCountries :many
SELECT l."operatingFormatId", l."countryId", l."status"::text AS "status", c."name" AS "countryName", c."code" AS "countryCode"
FROM "OperatingFormatCountry" l JOIN "Country" c ON c."id" = l."countryId"
WHERE (sqlc.narg(country_ids)::text[] IS NULL OR l."countryId" = ANY(sqlc.narg(country_ids)::text[]))
ORDER BY c."name", l."operatingFormatId";

-- name: FormatForUpdate :one
SELECT * FROM "OperatingFormat" WHERE "id" = @id FOR UPDATE;

-- name: InsertFormat :one
INSERT INTO "OperatingFormat" ("code", "name", "description", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@code, @name, sqlc.narg(description), @admin_id, @now, @now) RETURNING *;

-- name: UpdateFormat :one
UPDATE "OperatingFormat" SET "name" = @name, "description" = sqlc.narg(description), "status" = @status::"TaxonomyStatus", "updatedAt" = @now
WHERE "id" = @id RETURNING *;

-- name: SetFormatCountry :exec
INSERT INTO "OperatingFormatCountry" ("operatingFormatId", "countryId", "status", "createdAt", "updatedAt")
VALUES (@format_id, @country_id, @status, @now, @now)
ON CONFLICT ("operatingFormatId", "countryId") DO UPDATE SET "status" = EXCLUDED."status", "updatedAt" = EXCLUDED."updatedAt";

-- name: OutletApproval :one
-- What an outlet trades by: its latest approved application. Asked by
-- Compliance: nothing applied to the outlet before it.
SELECT "id", "reviewedAt" FROM "OutletApplication" WHERE "outletId" = @outlet_id AND "status" = 'APPROVED' AND "reviewedAt" IS NOT NULL
ORDER BY "reviewedAt" DESC, "id" DESC LIMIT 1;

-- name: CountReached :one
-- The live merchants and outlets with these facts, for the impact of a
-- requirement (Compliance asks).
SELECT count(DISTINCT m."id")::int AS "merchants", count(o."id")::int AS "outlets"
FROM "MerchantAccount" m
LEFT JOIN "Outlet" o ON o."merchantId" = m."id" AND o."deletedAt" IS NULL AND o."status" <> 'DECOMMISSIONED'
WHERE m."countryId" = @country_id AND m."deletedAt" IS NULL AND m."status" <> 'BANNED'
  AND (sqlc.narg(merchant_type_id)::text IS NULL OR m."merchantTypeId" = sqlc.narg(merchant_type_id)::text)
  AND (NOT @outlets::bool OR (o."id" IS NOT NULL
    AND (sqlc.narg(city_id)::text IS NULL OR o."cityId" = sqlc.narg(city_id)::text)
    AND (sqlc.narg(operating_format_id)::text IS NULL OR o."operatingFormatId" = sqlc.narg(operating_format_id)::text)));
