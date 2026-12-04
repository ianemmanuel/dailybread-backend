-- Slice 8E (Go ADR-0002 §2.8–2.10, §3.2): the Clerk webhook inbox and IAM's
-- writes to the principal tables.
--
-- COLUMN OWNERSHIP (ADR-0004 §2 exception, docs/table-ownership.md). These
-- are the ONLY statements by which the Go backend writes "MerchantUser" and
-- "ConsumerAccount", and they touch only IAM's columns:
--   MerchantUser:    externalAuthId, email, isDeleted, clerkUpdatedAt (+ updatedAt)
--   ConsumerAccount: externalAuthId, email, fullName + phone (INSERT only),
--                    status (only to DELETED), deletedAt, clerkUpdatedAt (+ updatedAt)
--   AuditLog:        INSERT only, system entries (adminUserId = the system user)
-- TestGoWritesOnlyItsColumns parses this file and fails on any other column.

-- name: InsertWebhookEvent :execrows
-- Once per svix-id: a redelivery inserts nothing.
INSERT INTO "ClerkWebhookEvent" ("svixId", "realm", "type", "clerkUserId", "eventAt", "payload")
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT ("svixId") DO NOTHING;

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

-- ─── MerchantUser ───────────────────────────────────────────────────────────

-- name: MerchantUserState :one
SELECT "id", "isDeleted", "clerkUpdatedAt" FROM "MerchantUser" WHERE "externalAuthId" = $1;

-- name: InsertMerchantUser :one
-- A new principal. A conflict on externalAuthId (a concurrent provisioning of
-- the same Clerk user) returns no row; one on the email raises 23505
-- MerchantUser_email_active_key.
INSERT INTO "MerchantUser" ("externalAuthId", "email", "clerkUpdatedAt")
VALUES ($1, $2, $3)
ON CONFLICT ("externalAuthId") DO NOTHING
RETURNING "id";

-- name: UpdateMerchantUserFromClerk :execrows
-- Out-of-order guard: only an event newer than the last one applied.
UPDATE "MerchantUser"
SET "email" = $2, "clerkUpdatedAt" = $3, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND NOT "isDeleted"
  AND ("clerkUpdatedAt" IS NULL OR "clerkUpdatedAt" < $3);

-- name: DeleteMerchantUser :execrows
-- user.deleted sets isDeleted (ADR-0002 §3.2b); isActive is Express's (bans).
UPDATE "MerchantUser"
SET "isDeleted" = true, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND NOT "isDeleted";

-- name: LiveMerchantUserByEmail :one
SELECT "id", "externalAuthId" FROM "MerchantUser" WHERE "email" = $1 AND NOT "isDeleted";

-- ─── ConsumerAccount ────────────────────────────────────────────────────────

-- name: ConsumerAccountState :one
SELECT "id", "status", "clerkUpdatedAt" FROM "ConsumerAccount" WHERE "externalAuthId" = $1;

-- name: InsertConsumerAccount :one
-- Name and phone come from Clerk only here, at creation; afterwards the
-- Customer module owns them (PATCH /me, ADR-0002 §3.2c).
INSERT INTO "ConsumerAccount" ("externalAuthId", "email", "fullName", "phone", "clerkUpdatedAt")
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT ("externalAuthId") DO NOTHING
RETURNING "id";

-- name: UpdateConsumerAccountFromClerk :execrows
-- Email only. Clerk bans are not mirrored into status (ADR-0002 §3.2c).
UPDATE "ConsumerAccount"
SET "email" = $2, "clerkUpdatedAt" = $3, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND "status" <> 'DELETED'
  AND ("clerkUpdatedAt" IS NULL OR "clerkUpdatedAt" < $3);

-- name: DeleteConsumerAccount :execrows
-- Conditional, so it never overwrites a status Express wrote after reading.
UPDATE "ConsumerAccount"
SET "status" = 'DELETED', "deletedAt" = CURRENT_TIMESTAMP, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND "status" <> 'DELETED';

-- name: LiveConsumerAccountByEmail :one
SELECT "id", "externalAuthId" FROM "ConsumerAccount" WHERE "email" = $1 AND "status" <> 'DELETED';

-- ─── AuditLog ───────────────────────────────────────────────────────────────

-- name: InsertSystemAuditLog :exec
-- Append-only system entry (no admin acted): an orphaned principal's email
-- released (Go ADR-0002 §5, 8E as built). Express writes the admin entries.
-- adminUserId is the seeded system user, SYSTEM_USER_ID in @repo/db, as for
-- Express's jobs; NULL where that row is not seeded (CI), never an FK failure.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
VALUES ((SELECT "id" FROM "AdminUser" WHERE "id" = '00000000-0000-0000-0000-000000000001'), $1, $2, $3, $4, $5);
