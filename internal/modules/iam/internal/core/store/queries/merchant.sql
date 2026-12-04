-- The merchant realm's principal, "MerchantUser" (realms/merchant).
-- Read: the principal by Clerk user id (Go ADR-0002 §2.2). Writes: IAM's
-- columns only, under the column-disjoint exception (ADR-0004 §2,
-- docs/table-ownership.md, header of inbox.sql); TestGoWritesOnlyItsColumns
-- parses every file here.

-- name: MerchantUserByExternalAuthID :one
SELECT "id", "email", "isActive", "isDeleted", "isBanned", "banReason", "bannedAt"
FROM "MerchantUser"
WHERE "externalAuthId" = $1;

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
