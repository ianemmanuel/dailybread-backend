-- The customer realm's principal, "ConsumerAccount" (realms/customer).
-- Read: the principal by Clerk user id (Go ADR-0002 §2.2). Writes: IAM's
-- columns only, under the column-disjoint exception (ADR-0004 §2,
-- docs/table-ownership.md, header of inbox.sql); TestGoWritesOnlyItsColumns
-- parses every file here.

-- name: CustomerByExternalAuthID :one
SELECT "id", "email", "status", "deletedAt", "suspensionReason"
FROM "ConsumerAccount"
WHERE "externalAuthId" = $1;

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
