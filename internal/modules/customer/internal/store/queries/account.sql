-- Writes of "ConsumerAccount" (docs/table-ownership.md): the customer's names and
-- phone, and everything about suspension. The email, the identity and deletion are
-- IAM's; "countryId" is Express's until Part 2.

-- name: InsertAudit :exec
INSERT INTO "AuditLog" ("adminUserId", "consumerAccountId", "action", "entityType", "entityId", "changes", "metadata")
VALUES (@admin_user_id, @consumer_account_id, @action, 'ConsumerAccount', @entity_id, @changes, @metadata);

-- name: LockAccount :one
SELECT * FROM "ConsumerAccount" WHERE "id" = @id FOR UPDATE;

-- name: UpdateProfile :exec
UPDATE "ConsumerAccount" SET "firstName" = @first_name, "lastName" = @last_name, "phone" = @phone,
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- ─── Suspension ──────────────────────────────────────────────────────────────

-- name: HoldEmail :exec
-- Held to the end of the transaction by whoever suspends, reinstates or admits an
-- account with this email, and always taken before any row: a new account can then
-- not slip past a suspension being made, nor be held back by one being lifted.
SELECT pg_advisory_xact_lock(hashtext('customer-email:' || @email::text));

-- name: Suspend :exec
UPDATE "ConsumerAccount" SET "status" = 'SUSPENDED', "suspendedAt" = CURRENT_TIMESTAMP, "suspensionReason" = @reason,
  "suspendedEmail" = @email, "suspendedEmailVerified" = @email_verified, "recreatedFromId" = COALESCE(sqlc.narg(recreated_from_id), "recreatedFromId"),
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: Reactivate :exec
UPDATE "ConsumerAccount" SET "status" = 'ACTIVE', "suspendedAt" = NULL, "suspensionReason" = NULL,
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id;

-- name: SuspendedEmailVerified :execrows
UPDATE "ConsumerAccount" SET "suspendedEmailVerified" = true,
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id AND NOT "suspendedEmailVerified" AND "suspendedEmail" = ANY(@verified::text[]);

-- name: SuspendedWithEmail :one
-- The suspended account a new one comes back from. Only one made after that
-- suspension counts: an account that was already there is somebody's own.
SELECT p."id", p."suspendedEmail"::text AS "email" FROM "ConsumerAccount" p
WHERE p."suspendedEmail" = ANY(@verified::text[]) AND p."suspendedEmailVerified" AND p."status" IN ('SUSPENDED', 'DELETED')
  AND p."id" <> @id AND p."suspendedAt" <= @created_at
ORDER BY p."suspendedAt" DESC, p."id" LIMIT 1;

-- name: Restrictions :many
-- The accounts whose recorded email goes when @id is reinstated: its own, those it
-- came back from, and any other that holds one of the same emails.
WITH RECURSIVE line AS (
  SELECT a."id", a."recreatedFromId", a."suspendedEmail" FROM "ConsumerAccount" a WHERE a."id" = @id
  UNION
  SELECT p."id", p."recreatedFromId", p."suspendedEmail" FROM "ConsumerAccount" p JOIN line l ON p."id" = l."recreatedFromId"
)
SELECT r."id", r."suspendedEmail"::text AS "email" FROM "ConsumerAccount" r
WHERE r."suspendedEmail" IS NOT NULL AND (r."id" IN (SELECT "id" FROM line) OR r."suspendedEmail" IN (SELECT "suspendedEmail" FROM line))
ORDER BY r."id";

-- name: ClearRestrictions :exec
UPDATE "ConsumerAccount" SET "suspendedEmail" = NULL, "suspendedEmailVerified" = false,
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = ANY(@ids::text[]);

-- ─── Names kept as one string (cmd/customernames) ────────────────────────────

-- name: NamesToSplit :many
SELECT "id", "externalAuthId", COALESCE("fullName", '')::text AS "fullName", ("firstName" IS NULL AND "lastName" IS NULL)::boolean AS "empty"
FROM "ConsumerAccount" WHERE "status" <> 'DELETED' AND "id" > @after::text ORDER BY "id" LIMIT 200;

-- name: SplitName :execrows
UPDATE "ConsumerAccount" SET "firstName" = sqlc.narg(first_name), "lastName" = sqlc.narg(last_name),
  "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
WHERE "id" = @id AND "firstName" IS NULL AND "lastName" IS NULL AND "fullName" = @full_name;

-- name: AccountEmail :one
SELECT "email" FROM "ConsumerAccount" WHERE "id" = @id;
