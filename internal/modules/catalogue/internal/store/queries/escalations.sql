-- name: Escalations :many
SELECT sqlc.embed(e), i."name" AS "itemName", o."name" AS "outletName", n."name" AS "countryName"
FROM "MealEscalation" e JOIN "Meal" l ON l."id" = e."mealId" JOIN "MenuItem" i ON i."id" = l."menuItemId" JOIN "Outlet" o ON o."id" = l."outletId"
  JOIN "Country" n ON n."id" = e."countryId"
WHERE (sqlc.narg(countries)::text[] IS NULL OR e."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR e."outletId" = ANY(sqlc.narg(reach)::text[]))
  AND (@id::text = '' OR e."id" = @id)
  AND (@offering_id::text = '' OR e."mealId" = @offering_id)
  AND (@status::text = '' OR e."status"::text = @status)
ORDER BY (e."status" = 'PENDING') DESC, e."createdAt" DESC, e."id" LIMIT @most;

-- name: PendingEscalations :one
SELECT count(*)::int FROM "MealEscalation"
WHERE "status" = 'PENDING' AND (sqlc.narg(countries)::text[] IS NULL OR "countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (sqlc.narg(reach)::text[] IS NULL OR "outletId" = ANY(sqlc.narg(reach)::text[]));

-- name: HasPendingEscalation :one
SELECT EXISTS (SELECT 1 FROM "MealEscalation" WHERE "mealId" = @offering_id AND "status" = 'PENDING');

-- name: InsertEscalation :one
INSERT INTO "MealEscalation" ("mealId", "menuItemId", "outletId", "countryId", "requestedAction", "note", "createdById", "assignedToId", "createdAt", "updatedAt")
VALUES (@offering_id, @item_id, @outlet_id, @country_id, sqlc.narg(requested_action), @note, @created_by, @assigned_to, @now, @now) RETURNING "id";

-- name: ResolveEscalation :execrows
UPDATE "MealEscalation" SET "status" = 'RESOLVED', "resolvedById" = @admin_id::text, "resolvedAt" = @now, "resolutionNote" = sqlc.narg(note), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'PENDING';
