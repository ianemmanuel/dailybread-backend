-- The words over what customers are shown: a menu's name and description, and a
-- section's name (menu architecture §15). They are screened as an item's are, and
-- held by themselves: what is under them stays on sale under a neutral heading.

-- name: SetMenuReview :exec
UPDATE "CatalogueMenu" SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at), "rejectionReason" = NULL,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetSectionReview :exec
UPDATE "MenuSection" SET "reviewStatus" = @review_status, "flagReasons" = @flag_reasons, "flaggedAt" = sqlc.narg(flagged_at), "rejectionReason" = NULL,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetMenuVerdict :exec
UPDATE "CatalogueMenu" SET "reviewStatus" = @review_status, "rejectionReason" = sqlc.narg(rejection_reason), "reviewedAt" = @now, "reviewedByAdminId" = @admin_id::text,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetSectionVerdict :exec
UPDATE "MenuSection" SET "reviewStatus" = @review_status, "rejectionReason" = sqlc.narg(rejection_reason), "reviewedAt" = @now, "reviewedByAdminId" = @admin_id::text,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: UnresolvedLabels :many
-- The words an admin has not cleared: copying them does not undo a hold.
SELECT 'MENU'::text AS "kind", "id", "name", "description", "flagReasons" FROM "CatalogueMenu"
WHERE "CatalogueMenu"."merchantId" = @merchant_id AND "reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED')
UNION ALL
SELECT 'SECTION', "id", "name", NULL, "flagReasons" FROM "MenuSection"
WHERE "MenuSection"."merchantId" = @merchant_id AND "deletedAt" IS NULL AND "reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED');

-- name: AdminLabels :many
-- A menu is in the queue once it is published: until then no customer could be
-- shown it. A section has no draft.
WITH "label" AS (
  SELECT 'MENU'::text AS "kind", n."id", n."merchantId", n."name", n."description", n."reviewStatus", n."flagReasons", n."flaggedAt", n."rejectionReason", n."reviewedAt", n."updatedAt",
    ARRAY(SELECT o."outletId" FROM "CatalogueMenuOutlet" o WHERE o."menuId" = n."id")::text[] AS "outlets",
    (SELECT count(*) FROM "CatalogueMenuItem" x JOIN "MenuItem" i ON i."id" = x."menuItemId" WHERE x."menuId" = n."id" AND i."deletedAt" IS NULL)::int AS "items"
  FROM "CatalogueMenu" n WHERE n."status" = 'PUBLISHED'
  UNION ALL
  SELECT 'SECTION', s."id", s."merchantId", s."name", NULL, s."reviewStatus", s."flagReasons", s."flaggedAt", s."rejectionReason", s."reviewedAt", s."updatedAt",
    ARRAY(SELECT DISTINCT l."outletId" FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId"
      WHERE COALESCE(l."sectionId", i."sectionId") = s."id" AND l."deletedAt" IS NULL AND i."deletedAt" IS NULL)::text[],
    (SELECT count(*) FROM "MenuItem" i WHERE i."sectionId" = s."id" AND i."deletedAt" IS NULL)::int
  FROM "MenuSection" s WHERE s."deletedAt" IS NULL
)
SELECT x."kind", x."id", x."merchantId", x."name", x."description", x."reviewStatus", x."flagReasons", x."flaggedAt", x."rejectionReason", x."reviewedAt", x."updatedAt", x."items",
  COALESCE(cardinality(x."outlets"), 0)::int AS "outlets", m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM "label" x JOIN "MerchantAccount" m ON m."id" = x."merchantId"
WHERE m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR x."outlets" && sqlc.narg(reach)::text[])
  AND (@kind::text = '' OR x."kind" = @kind)
  AND (@id::text = '' OR x."id" = @id)
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND (@review_status::text = '' OR x."reviewStatus"::text = @review_status)
  AND (@search::text = '' OR x."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%')
ORDER BY x."flaggedAt" DESC NULLS LAST, x."updatedAt" DESC, x."id"
LIMIT @page_size OFFSET @page_offset;

-- name: AdminLabelCounts :one
SELECT count(*) FILTER (WHERE x."reviewStatus" = 'FLAGGED')::int AS "flagged", count(*) FILTER (WHERE x."reviewStatus" = 'MANUALLY_REJECTED')::int AS "rejected"
FROM (
  SELECT n."merchantId", n."reviewStatus", ARRAY(SELECT o."outletId" FROM "CatalogueMenuOutlet" o WHERE o."menuId" = n."id")::text[] AS "outlets"
  FROM "CatalogueMenu" n WHERE n."status" = 'PUBLISHED' AND n."reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED')
  UNION ALL
  SELECT s."merchantId", s."reviewStatus", ARRAY(SELECT l."outletId" FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId"
    WHERE COALESCE(l."sectionId", i."sectionId") = s."id" AND l."deletedAt" IS NULL AND i."deletedAt" IS NULL)::text[]
  FROM "MenuSection" s WHERE s."deletedAt" IS NULL AND s."reviewStatus" IN ('FLAGGED', 'MANUALLY_REJECTED')
) x JOIN "MerchantAccount" m ON m."id" = x."merchantId"
WHERE m."deletedAt" IS NULL
  AND (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR x."outlets" && sqlc.narg(reach)::text[])
  AND (@country_id::text = '' OR m."countryId" = @country_id);

-- name: UnscreenedLabels :many
-- Labels written before labels were screened: nobody has looked at them.
SELECT 'MENU'::text AS "kind", "id", "merchantId", "name", "description" FROM "CatalogueMenu" WHERE "reviewStatus" = 'AUTO_APPROVED' AND "flagReasons" IS NULL
UNION ALL
SELECT 'SECTION', "id", "merchantId", "name", NULL FROM "MenuSection" WHERE "deletedAt" IS NULL AND "reviewStatus" = 'AUTO_APPROVED' AND "flagReasons" IS NULL
ORDER BY 3, 1, 2;
