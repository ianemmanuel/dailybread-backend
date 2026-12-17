-- name: DocumentTypeConfigCounts :many
-- Per country: every DocumentTypeConfig row (Prisma's Country._count of
-- documentTypes) and the ACTIVE ones (the launch checklist's count).
SELECT "countryId", count(*)::int AS "total",
       (count(*) FILTER (WHERE "status" = 'ACTIVE'))::int AS "active"
FROM "DocumentTypeConfig"
WHERE "countryId" = ANY(@country_ids::text[])
GROUP BY "countryId";

-- name: DocumentTypeConfigCountForCity :one
-- The DocumentTypeConfig rows scoped to one city (the ERP's city snapshot).
SELECT count(*)::int AS "total" FROM "DocumentTypeConfig" WHERE "cityId" = @city_id;
