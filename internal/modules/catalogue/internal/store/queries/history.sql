-- What an admin reads of the past (PLAN.md §21): everything there was, removed or
-- not, and the AuditLog rows about it. "kind" is items, menus, modifier-groups,
-- add-ons or offerings. countries and reach are as in admin.sql; a market sees what
-- one of its outlets has, or had: links that went with a deleted group do not count.

-- name: HistorySubjects :many
WITH s AS (
  SELECT i."id", i."name", NULL::text AS "outletId", i."merchantId", i."status"::text AS "status", i."deletedAt" AS "goneAt", i."createdAt", i."updatedAt"
  FROM "MenuItem" i WHERE @kind::text = 'items' AND (@id::text = '' OR i."id" = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "Meal" l WHERE l."menuItemId" = i."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  UNION ALL
  SELECT l."id", i."name", l."outletId", i."merchantId", CASE WHEN l."isAvailable" THEN 'AVAILABLE' ELSE 'SOLD_OUT' END,
    LEAST(l."deletedAt", i."deletedAt", o."deletedAt"), l."createdAt", l."updatedAt"
  FROM "Meal" l JOIN "MenuItem" i ON i."id" = l."menuItemId" JOIN "Outlet" o ON o."id" = l."outletId" WHERE @kind = 'offerings' AND (@id = '' OR l."id" = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR l."outletId" = ANY(sqlc.narg(reach)::text[]))
  UNION ALL
  SELECT n."id", n."name", NULL, n."merchantId", n."status"::text, CASE WHEN n."status" = 'RETIRED' THEN n."updatedAt" END, n."createdAt", n."updatedAt"
  FROM "CatalogueMenu" n WHERE @kind = 'menus' AND (@id = '' OR n."id" = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" p WHERE p."menuId" = n."id" AND p."outletId" = ANY(sqlc.narg(reach)::text[])))
  UNION ALL
  SELECT g."id", g."name", NULL, g."merchantId", g."kind"::text, g."deletedAt", g."createdAt", g."updatedAt"
  FROM "ModifierGroup" g WHERE @kind = 'modifier-groups' AND (@id = '' OR g."id" = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "MenuItemModifierGroup" x JOIN "Meal" l ON l."menuItemId" = x."menuItemId"
      WHERE x."groupId" = g."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
  UNION ALL
  SELECT a."id", a."name", NULL, a."merchantId", CASE WHEN a."isAvailable" THEN 'AVAILABLE' ELSE 'SOLD_OUT' END, a."archivedAt", a."createdAt", a."updatedAt"
  FROM "AddOn" a WHERE @kind = 'add-ons' AND (@id = '' OR a."id" = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR EXISTS (SELECT 1 FROM "ModifierOption" o JOIN "MenuItemModifierGroup" x ON x."groupId" = o."groupId" JOIN "Meal" l ON l."menuItemId" = x."menuItemId"
      WHERE o."addOnId" = a."id" AND l."outletId" = ANY(sqlc.narg(reach)::text[])))
)
SELECT s."id"::text AS "id", s."name"::text AS "name", COALESCE(s."outletId", '')::text AS "outletId", COALESCE(o."name", '')::text AS "outletName", s."status"::text AS "status",
  s."goneAt"::timestamp AS "goneAt", s."createdAt"::timestamp AS "createdAt", s."updatedAt"::timestamp AS "updatedAt",
  m."id" AS "merchantId", m."legalBusinessName", m."countryId"::text AS "countryId", count(*) OVER () AS "total"
FROM s JOIN "MerchantAccount" m ON m."id" = s."merchantId" LEFT JOIN "Outlet" o ON o."id" = s."outletId"
WHERE (sqlc.narg(countries)::text[] IS NULL OR m."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (@country_id::text = '' OR m."countryId" = @country_id)
  AND (@merchant_id::text = '' OR m."id" = @merchant_id)
  AND CASE @state::text WHEN 'current' THEN s."goneAt" IS NULL WHEN 'removed' THEN s."goneAt" IS NOT NULL ELSE true END
  AND (@search::text = '' OR s."name" ILIKE '%' || @search || '%' OR m."legalBusinessName" ILIKE '%' || @search || '%' OR o."name" ILIKE '%' || @search || '%')
ORDER BY s."updatedAt" DESC, s."id" LIMIT @page_size OFFSET @page_offset;

-- name: History :many
-- "whole": every row about it belongs here. Otherwise only a row that names the
-- subject in its metadata: a shared group's change is in the history of the items
-- it reached. The archive holds the oldest rows.
WITH about("type", "of", "whole") AS (
  SELECT CASE @kind::text WHEN 'items' THEN 'MenuItem' WHEN 'menus' THEN 'CatalogueMenu' WHEN 'modifier-groups' THEN 'ModifierGroup' WHEN 'add-ons' THEN 'AddOn' ELSE 'Meal' END, @id::text, true
  UNION ALL SELECT 'Meal', l."id", true FROM "Meal" l
    WHERE @kind = 'items' AND l."menuItemId" = @id AND (sqlc.narg(reach)::text[] IS NULL OR l."outletId" = ANY(sqlc.narg(reach)::text[]))
  UNION ALL SELECT 'MealEscalation', e."id", true FROM "MealEscalation" e JOIN "Meal" l ON l."id" = e."mealId"
    WHERE (@kind = 'items' AND l."menuItemId" = @id OR @kind = 'offerings' AND l."id" = @id) AND (sqlc.narg(reach)::text[] IS NULL OR l."outletId" = ANY(sqlc.narg(reach)::text[]))
  UNION ALL SELECT 'CatalogueScheduledChange', x."id", true FROM "CatalogueScheduledChange" x
    WHERE (@kind = 'items' AND x."menuItemId" = @id OR @kind = 'menus' AND x."menuId" = @id
        OR @kind = 'offerings' AND EXISTS (SELECT 1 FROM "Meal" l WHERE l."id" = @id AND l."menuItemId" = x."menuItemId" AND l."outletId" = x."outletId"))
      AND (sqlc.narg(reach)::text[] IS NULL OR x."outletId" IS NULL OR x."outletId" = ANY(sqlc.narg(reach)::text[]))
  UNION ALL SELECT 'ModifierOption', o."id", true FROM "ModifierOption" o WHERE @kind = 'modifier-groups' AND o."groupId" = @id
  UNION ALL SELECT 'ModifierGroup', g."id", false FROM "ModifierGroup" g JOIN "MenuItem" i ON i."merchantId" = g."merchantId" WHERE @kind = 'items' AND i."id" = @id
  UNION ALL SELECT 'ModifierOption', o."id", false FROM "ModifierOption" o JOIN "ModifierGroup" g ON g."id" = o."groupId" JOIN "MenuItem" i ON i."merchantId" = g."merchantId"
    WHERE @kind = 'items' AND i."id" = @id
  UNION ALL SELECT 'AddOn', a."id", false FROM "AddOn" a JOIN "MenuItem" i ON i."merchantId" = a."merchantId" WHERE @kind = 'items' AND i."id" = @id
  UNION ALL SELECT 'Outlet', o."id", false FROM "Outlet" o JOIN "CatalogueMenu" n ON n."merchantId" = o."merchantId" WHERE @kind = 'menus' AND n."id" = @id
), found AS (
  SELECT r.*, count(*) OVER () AS "total" FROM about b JOIN LATERAL (
    SELECT l."id", l."adminUserId", l."merchantUserId", l."action", l."entityType", l."entityId", l."changes", l."metadata", l."createdAt"
    FROM "AuditLog" l WHERE l."entityType" = b."type" AND l."entityId" = b."of"
    UNION ALL
    SELECT v."id", v."adminUserId", v."merchantUserId", v."action", v."entityType", v."entityId", v."changes", v."metadata", v."createdAt"
    FROM "AuditLogArchive" v WHERE v."entityType" = b."type" AND v."entityId" = b."of") r ON true
  WHERE (b."whole" OR r."metadata"->'affectedItemIds' @> to_jsonb(@id::text) OR r."metadata"->'menuItemIds' @> to_jsonb(@id::text) OR r."metadata"->>'menuId' = @id)
    AND (sqlc.narg(reach)::text[] IS NULL OR r."metadata"->>'outletId' IS NULL OR r."metadata"->>'outletId' = ANY(sqlc.narg(reach)::text[]))
  ORDER BY r."createdAt" DESC, r."id" LIMIT @page_size OFFSET @page_offset
)
SELECT f."id", COALESCE(f."adminUserId", '')::text AS "adminId", COALESCE(f."merchantUserId", '')::text AS "merchantUserId", f."action", f."entityType",
  COALESCE(f."entityId", '')::text AS "entityId", f."changes", f."metadata", f."createdAt", f."total",
  COALESCE(i."name", n."name", g."name", c."name", a."name", '')::text AS "entityName", COALESCE(o."id", '')::text AS "outletId", COALESCE(o."name", '')::text AS "outletName"
FROM found f
  LEFT JOIN "Meal" l ON f."entityType" = 'Meal' AND l."id" = f."entityId"
  LEFT JOIN "MealEscalation" e ON f."entityType" = 'MealEscalation' AND e."id" = f."entityId"
  LEFT JOIN "CatalogueScheduledChange" x ON f."entityType" = 'CatalogueScheduledChange' AND x."id" = f."entityId"
  LEFT JOIN "MenuItem" i ON i."id" = CASE f."entityType" WHEN 'MenuItem' THEN f."entityId" ELSE COALESCE(l."menuItemId", x."menuItemId") END
  LEFT JOIN "CatalogueMenu" n ON n."id" = CASE f."entityType" WHEN 'CatalogueMenu' THEN f."entityId" ELSE x."menuId" END
  LEFT JOIN "ModifierGroup" g ON f."entityType" = 'ModifierGroup' AND g."id" = f."entityId"
  LEFT JOIN "ModifierOption" c ON f."entityType" = 'ModifierOption' AND c."id" = f."entityId"
  LEFT JOIN "AddOn" a ON f."entityType" = 'AddOn' AND a."id" = f."entityId"
  LEFT JOIN "Outlet" o ON o."id" = CASE f."entityType" WHEN 'Outlet' THEN f."entityId" ELSE COALESCE(l."outletId", e."outletId", x."outletId", f."metadata"->>'outletId') END
ORDER BY f."createdAt" DESC, f."id";
