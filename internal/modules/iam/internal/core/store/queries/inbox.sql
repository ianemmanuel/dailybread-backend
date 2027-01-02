-- Realm-agnostic (core/store): the Clerk webhook inbox and system AuditLog
-- entries (Go ADR-0002 §2.8–2.10, §3.2). Each realm's principal writes are in
-- its own file (merchant.sql, customer.sql).
--
-- COLUMN OWNERSHIP (ADR-0004 §2 exception, docs/table-ownership.md). These
-- are the ONLY statements by which the Go backend writes "MerchantUser" and
-- "ConsumerAccount", and they touch only IAM's columns:
--   MerchantUser:    externalAuthId, email, isDeleted, clerkUpdatedAt (+ updatedAt)
--   ConsumerAccount: externalAuthId, email, emailVerified,
--                    firstName + lastName + phone (INSERT only),
--                    clerkUpdatedAt (+ updatedAt)
--   AuditLog:        INSERT only, system entries (adminUserId = the system user)
-- TestGoWritesOnlyItsColumns parses this file and fails on any other column.

-- name: InsertWebhookEvent :exec
-- Once per svix-id: a redelivery inserts nothing. One of a realm whose payloads are not
-- kept ('{}') empties what an earlier version stored of it, before the row is locked and
-- processed: ForgetCustomerEvents relies on that.
INSERT INTO "ClerkWebhookEvent" ("svixId", "realm", "type", "clerkUserId", "eventAt", "payload")
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT ("svixId") DO UPDATE SET "payload" = EXCLUDED."payload", "updatedAt" = CURRENT_TIMESTAMP
WHERE EXCLUDED."payload" = '{}' AND "ClerkWebhookEvent"."payload" <> '{}';

-- name: LockWebhookEvent :one
-- Serialises concurrent deliveries of one svix-id.
SELECT "status", "attempts" FROM "ClerkWebhookEvent" WHERE "svixId" = $1 FOR UPDATE;

-- name: MarkWebhookProcessed :exec
UPDATE "ClerkWebhookEvent"
SET "status" = 'processed', "attempts" = "attempts" + 1, "processedAt" = CURRENT_TIMESTAMP,
    "lastError" = NULL, "updatedAt" = CURRENT_TIMESTAMP
WHERE "svixId" = $1;

-- name: MarkWebhookAttemptFailed :exec
-- status 'received' = transient (Svix retries and the retry reprocesses it);
-- 'failed' = permanent (answered 200, never retried).
UPDATE "ClerkWebhookEvent"
SET "status" = $2, "attempts" = "attempts" + 1, "lastError" = $3, "updatedAt" = CURRENT_TIMESTAMP
WHERE "svixId" = $1;

-- name: WebhookHealth :many
SELECT "realm",
       max("receivedAt")::timestamp(3)                                             AS last_received,
       max("processedAt")::timestamp(3)                                            AS last_processed,
       count(*) FILTER (WHERE "status" = 'failed' AND "receivedAt" > @since::timestamp(3)) AS failures,
       min("receivedAt") FILTER (WHERE "status" = 'received')::timestamp(3)         AS oldest_unprocessed
FROM "ClerkWebhookEvent"
GROUP BY "realm";

-- ─── AuditLog ───────────────────────────────────────────────────────────────

-- name: InsertSystemAuditLog :exec
-- Append-only system entry (no admin acted): an orphaned principal's email
-- released (Go ADR-0002 §5, 8E as built). Express writes the admin entries.
-- adminUserId is the seeded system user, SYSTEM_USER_ID in @repo/db, as for
-- Express's jobs; NULL where that row is not seeded (CI), never an FK failure.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
VALUES ((SELECT "id" FROM "AdminUser" WHERE "id" = '00000000-0000-0000-0000-000000000001'), $1, $2, $3, $4, $5);
