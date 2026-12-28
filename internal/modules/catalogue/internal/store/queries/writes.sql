-- What every catalogue write uses.

-- name: LockMerchant :exec
-- One author of a merchant's catalogue at a time: two saves could each pass the
-- price floor and break it together. Held to the end of the transaction.
SELECT pg_advisory_xact_lock(hashtext('catalogue:' || @merchant_id::text));

-- name: TryJobLock :one
SELECT pg_try_advisory_xact_lock(hashtext(@name::text));

-- name: InsertAudit :exec
-- At most one actor (CHECK "AuditLog_one_actor_check").
INSERT INTO "AuditLog" ("adminUserId", "merchantUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (sqlc.narg(admin_user_id), sqlc.narg(merchant_user_id), @action, @entity_type, @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: InsertMerchantNotification :exec
-- Insert only: the in-app list and its read marks are the Express backend's.
INSERT INTO "MerchantNotification" ("merchantId", "type", "title", "message", "metadata", "createdAt")
VALUES (@merchant_id, @type, @title, @message, sqlc.narg(metadata), @created_at);
