-- The customer realm's principal, "ConsumerAccount" (realms/customer).
-- Read: the principal by Clerk user id (Go ADR-0002 §2.2). Writes: IAM's
-- columns only, under the column-disjoint exception (ADR-0004 §2,
-- docs/table-ownership.md, header of inbox.sql); TestGoWritesOnlyItsColumns
-- parses every file here.

-- name: CustomerByExternalAuthID :one
SELECT "id", COALESCE("email", '')::text AS "email", "status", "deletedAt"
FROM "ConsumerAccount"
WHERE "externalAuthId" = $1;

-- ─── ConsumerAccount ────────────────────────────────────────────────────────

-- name: ConsumerAccountState :one
SELECT "id", "status", "clerkUpdatedAt" FROM "ConsumerAccount" WHERE "externalAuthId" = $1;

-- name: InsertConsumerAccount :one
-- Names and phone come from Clerk only here, at creation; afterwards the
-- Customer module owns them (PATCH /me, ADR-0002 §3.2c). "fullName" is only what
-- was kept before there were two names: nothing writes it. "createdAt" is now and not
-- when the transaction began: it may have waited for a suspension of the same email
-- (HoldCustomerEmails), and must not look older than that.
INSERT INTO "ConsumerAccount" ("externalAuthId", "email", "emailVerified", "firstName", "lastName", "phone", "clerkUpdatedAt", "createdAt")
VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())
ON CONFLICT ("externalAuthId") DO NOTHING
RETURNING "id";

-- name: UpdateConsumerAccountFromClerk :one
-- The email and whether it is verified, only. Clerk bans are not mirrored into
-- status (ADR-0002 §3.2c).
UPDATE "ConsumerAccount"
SET "email" = $2, "emailVerified" = $3, "clerkUpdatedAt" = $4, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND "status" <> 'DELETED'
  AND ("clerkUpdatedAt" IS NULL OR "clerkUpdatedAt" < $4)
RETURNING "id";

-- name: ConfirmConsumerEmailVerified :one
-- For an account from before "emailVerified" was kept (cmd/customernames).
UPDATE "ConsumerAccount"
SET "emailVerified" = true, "updatedAt" = CURRENT_TIMESTAMP
WHERE "externalAuthId" = $1 AND "email" = $2 AND NOT "emailVerified" AND "status" <> 'DELETED'
RETURNING "id";

-- name: ClerkNamesInEvents :many
-- The names Clerk sent for a customer over time, as it sent them.
SELECT DISTINCT COALESCE("payload"#>>'{data,first_name}', '')::text AS "first", COALESCE("payload"#>>'{data,last_name}', '')::text AS "last"
FROM "ClerkWebhookEvent"
WHERE "realm" = 'customer' AND "clerkUserId" = $1 AND "type" IN ('user.created', 'user.updated');

-- Closing an account is the Customer module's (customer.Closure): nothing here does it.

-- name: ForgetCustomerEvents :exec
-- What Clerk sent of a customer whose account is closed. Newer deliveries are stored
-- without it (webhook.Handler.Forgetful), so this only ever finds older ones. It waits for
-- none of them: the caller holds the account, and a delivery being processed holds its event
-- and then wants the account. That event was emptied before it was locked (InsertWebhookEvent).
UPDATE "ClerkWebhookEvent" SET "payload" = '{}', "updatedAt" = CURRENT_TIMESTAMP
WHERE "realm" = 'customer' AND "svixId" IN (SELECT e."svixId" FROM "ClerkWebhookEvent" e
  WHERE e."realm" = 'customer' AND e."clerkUserId" = $1 AND e."payload" <> '{}' FOR UPDATE SKIP LOCKED);

-- name: LiveConsumerAccountByEmail :one
SELECT "id", "externalAuthId" FROM "ConsumerAccount" WHERE "email" = $1 AND "status" <> 'DELETED';
