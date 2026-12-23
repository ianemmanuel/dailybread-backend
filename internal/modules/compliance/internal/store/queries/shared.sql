-- The write path's shared rows: every write records its AuditLog row in its
-- own transaction, with whoever acted (merchant Part 3).

-- name: InsertAudit :exec
INSERT INTO "AuditLog" ("adminUserId", "merchantUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (sqlc.narg(admin_user_id), sqlc.narg(merchant_user_id), @action, @entity_type, @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: AuditTrail :many
-- What happened to one record, for its history.
SELECT "id", "action", "adminUserId", "merchantUserId", "changes", "metadata", "createdAt"
FROM "AuditLog" WHERE "entityType" = @entity_type AND "entityId" = @entity_id::text
ORDER BY "createdAt", "id" LIMIT 200;

-- name: InsertMerchantNotification :one
-- Insert only: the in-app list and its read marks are the Express backend's.
INSERT INTO "MerchantNotification" ("merchantId", "type", "title", "message", "metadata", "createdAt")
VALUES (@merchant_id, @type, @title, @message, sqlc.narg(metadata), @created_at)
RETURNING "id";

-- name: NotificationToEmail :one
-- What the email says is what the in-app notice says.
SELECT n."title", n."message", n."metadata", m."businessEmail" FROM "MerchantNotification" n JOIN "MerchantAccount" m ON m."id" = n."merchantId" WHERE n."id" = @id;

-- name: AnnouncedChanges :many
-- What a merchant (or one outlet) has been told of coming requirements, oldest
-- first: a settlement announces each once.
SELECT "metadata" FROM "MerchantNotification"
WHERE "merchantId" = @merchant_id AND "type" = 'COMPLIANCE_REQUIREMENT_CHANGED' AND "metadata"->>'outletId' IS NOT DISTINCT FROM sqlc.narg(outlet_id)::text
ORDER BY "createdAt", "id";

-- name: InsertAdminNotification :exec
-- Insert only, as above.
INSERT INTO "AdminNotification" ("adminUserId", "type", "title", "message", "metadata", "createdAt")
VALUES (@admin_user_id, @type, @title, @message, sqlc.narg(metadata), @created_at);

-- name: TryJobLock :one
SELECT pg_try_advisory_xact_lock(hashtext(@name::text));

-- name: CountryName :one
SELECT "id", "name", "slug", COALESCE("timezones"[1], 'UTC')::text AS "zone" FROM "Country" WHERE "id" = @id;

-- name: CountryIDBySlug :one
SELECT "id" FROM "Country" WHERE "slug" = @slug;
