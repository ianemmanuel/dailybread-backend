-- The write path's shared rows (merchant PLAN 1.4): every merchant write
-- records its AuditLog row in its own transaction.

-- name: InsertAudit :exec
-- At most one actor (CHECK "AuditLog_one_actor_check"): an admin, a merchant
-- user, or neither for a system action (the reconciler, reconciliation).
INSERT INTO "AuditLog" ("adminUserId", "merchantUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (sqlc.narg(admin_user_id), sqlc.narg(merchant_user_id), @action, @entity_type, @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);

-- name: InsertMerchantNotification :exec
-- Go is a second, insert-only writer of MerchantNotification (PLAN G-1(c)).
INSERT INTO "MerchantNotification" ("merchantId", "type", "title", "message", "metadata", "createdAt")
VALUES (@merchant_id, @type, @title, @message, sqlc.narg(metadata), @created_at);
