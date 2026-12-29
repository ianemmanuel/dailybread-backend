-- name: ReasonFor :one
-- The reason a code names in a country: the country's own row, else the platform's.
SELECT "id", "code", "label", COALESCE("description", '')::text AS "description", COALESCE("appliesTo", '{}')::text[] AS "appliesTo"
FROM "AdminActionReason"
WHERE "code" = @code AND "isActive" AND ("countryId" IS NULL OR "countryId" = @country_id::text)
ORDER BY ("countryId" IS NOT NULL) DESC
LIMIT 1;

-- name: ReasonsFor :many
-- What may be chosen for an action in a country: ReasonFor of every code, so a
-- country's switched-off version uncovers the platform's.
SELECT DISTINCT ON (r."code") r."id", r."code", r."label", COALESCE(r."description", '')::text AS "description", COALESCE(r."appliesTo", '{}')::text[] AS "appliesTo", r."countryId"
FROM "AdminActionReason" r
WHERE r."isActive" AND (r."countryId" IS NULL OR r."countryId" = @country_id::text)
ORDER BY r."code", (r."countryId" IS NOT NULL) DESC;

-- name: Library :many
-- countries NULL is every country; '{}' only the platform's reasons. A platform
-- reason and its country versions stand together, the platform's first.
SELECT sqlc.embed(r), count(*) OVER () AS "total" FROM "AdminActionReason" r
WHERE r."appliesTo" && @actions::text[]
  AND (sqlc.narg(countries)::text[] IS NULL OR r."countryId" IS NULL OR r."countryId" = ANY(sqlc.narg(countries)::text[]))
  AND (@country_id::text = '' OR r."countryId" IS NULL OR r."countryId" = @country_id)
  AND (@action::text = '' OR @action = ANY(r."appliesTo"))
  AND (@search::text = '' OR r."label" ILIKE '%' || @search || '%' OR r."description" ILIKE '%' || @search || '%')
ORDER BY r."label", r."code", r."countryId" NULLS FIRST, r."id"
LIMIT @page_size OFFSET @page_offset;

-- name: SharingCodes :many
SELECT "id", "code", "countryId", "label", "description" FROM "AdminActionReason" WHERE "code" = ANY(@codes::text[]) ORDER BY "countryId" NULLS FIRST, "id";

-- name: ReasonByID :one
SELECT * FROM "AdminActionReason" WHERE "id" = @id;

-- name: ReasonForUpdate :one
SELECT * FROM "AdminActionReason" WHERE "id" = @id FOR UPDATE;

-- name: LockCodes :exec
-- One new reason at a time: its code is the first that is free.
SELECT pg_advisory_xact_lock(hashtext('reasons:codes'));

-- name: CodesFrom :many
SELECT DISTINCT "code" FROM "AdminActionReason" WHERE starts_with("code", @prefix::text);

-- name: InsertReason :one
INSERT INTO "AdminActionReason" ("code", "label", "description", "appliesTo", "countryId", "createdAt", "updatedAt")
VALUES (@code, @label, @description, @applies_to::text[], sqlc.narg(country_id), @now, @now) RETURNING *;

-- name: UpdateReason :one
UPDATE "AdminActionReason" SET "label" = @label, "description" = @description, "appliesTo" = @applies_to::text[], "isActive" = @is_active,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond')
WHERE "id" = @id RETURNING *;

-- name: InsertAudit :exec
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "createdAt")
VALUES (@admin_user_id, @action, 'AdminActionReason', @entity_id, @changes, @created_at);
