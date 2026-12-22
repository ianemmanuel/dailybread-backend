-- The merchant lifecycle in the ERP (merchant PLAN 1.6; architecture §2.1,
-- §2.2). MerchantAccount.status is derived: BANNED is terminal; otherwise
-- SUSPENDED while any suspension record is open, else ACTIVE. The summary
-- columns (suspensionReason, suspendedAt, suspensionUntil) are what the
-- Express session reads; RecomputeMerchantStatus keeps them in step.

-- name: AccountForAdminUpdate :one
SELECT "id", "countryId", "status"::text AS "status", "legalEntityId", "legalBusinessName", "updatedAt"
FROM "MerchantAccount"
WHERE "id" = @id AND "deletedAt" IS NULL
FOR UPDATE;

-- name: OpenMerchantSuspensions :many
SELECT "id", "source"::text AS "source", "reason", "startsAt", "endsAt", "createdByAdminId"
FROM "MerchantSuspension"
WHERE "merchantId" = @merchant_id AND "liftedAt" IS NULL
ORDER BY "startsAt", "id";

-- name: InsertMerchantSuspension :one
INSERT INTO "MerchantSuspension" ("merchantId", "source", "reason", "startsAt", "endsAt", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@merchant_id, @source, @reason, @now, sqlc.narg(ends_at), sqlc.narg(admin_id), @now, @now)
RETURNING "id";

-- name: LiftMerchantSuspension :execrows
UPDATE "MerchantSuspension"
SET "liftedAt" = @now, "liftedByAdminId" = sqlc.narg(admin_id), "liftReason" = @lift_reason, "updatedAt" = @now
WHERE "id" = @id AND "liftedAt" IS NULL;

-- name: RecomputeMerchantStatus :execrows
UPDATE "MerchantAccount" a
SET "status" = (CASE WHEN s."open" > 0 THEN 'SUSPENDED' ELSE 'ACTIVE' END)::"MerchantStatus",
    "suspensionReason" = s."reason",
    "suspendedAt" = s."started",
    "suspensionUntil" = s."until",
    "updatedAt" = @now
FROM (
  SELECT count(*)::int AS "open",
         (array_agg("reason" ORDER BY "startsAt" DESC, "id" DESC))[1] AS "reason",
         min("startsAt") AS "started",
         CASE WHEN bool_or("endsAt" IS NULL) THEN NULL ELSE max("endsAt") END AS "until"
  FROM "MerchantSuspension"
  WHERE "merchantId" = @id AND "liftedAt" IS NULL
) s
WHERE a."id" = @id AND a."status" <> 'BANNED';

-- name: BanMerchant :execrows
UPDATE "MerchantAccount"
SET "status" = 'BANNED', "bannedAt" = @now, "banReason" = @reason, "updatedAt" = @now
WHERE "id" = @id AND "status" <> 'BANNED';

-- name: ReleaseMerchantIdentity :execrows
-- The ban was overturned on appeal: the business may apply again with this
-- login, email and phone (the unique keys skip the row). It stays BANNED.
UPDATE "MerchantAccount" SET "identityReleasedAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'BANNED' AND "identityReleasedAt" IS NULL;

-- name: EndMembershipsOf :many
UPDATE "MerchantMember" SET "status" = 'REMOVED', "removedAt" = @now, "removedByAdminId" = @admin_id::text, "updatedAt" = @now
WHERE "merchantId" = @merchant_id AND "status" = 'ACTIVE'
RETURNING "id", "role"::text AS "role";

-- name: LiftAllMerchantSuspensions :execrows
-- Closing the records of a banned merchant: BANNED supersedes them.
UPDATE "MerchantSuspension"
SET "liftedAt" = @now, "liftedByAdminId" = sqlc.narg(admin_id), "liftReason" = 'superseded by ban', "updatedAt" = @now
WHERE "merchantId" = @merchant_id AND "liftedAt" IS NULL;

-- name: DueMerchantSuspensions :many
-- Timed suspensions whose end has passed (the expiry job, PLAN I-4).
SELECT "id", "merchantId", "endsAt"
FROM "MerchantSuspension"
WHERE "liftedAt" IS NULL AND "endsAt" IS NOT NULL AND "endsAt" <= @now
ORDER BY "endsAt", "id"
LIMIT 200;

-- name: TryJobLock :one
SELECT pg_try_advisory_xact_lock(hashtext(@name::text));

-- name: InsertLegalEntity :one
INSERT INTO "LegalEntity" ("legalName", "jurisdictionCountryId", "registrationNumber", "taxRegistrationNumber", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@legal_name, @country_id, sqlc.narg(registration_number), sqlc.narg(tax_registration_number), @admin_id, @now, @now)
RETURNING "id";

-- name: LegalEntityByID :one
SELECT "id", "legalName", "jurisdictionCountryId", "registrationNumber", "taxRegistrationNumber", "createdAt", "updatedAt"
FROM "LegalEntity" WHERE "id" = @id;

-- name: SetMerchantLegalEntity :execrows
UPDATE "MerchantAccount"
SET "legalEntityId" = sqlc.narg(legal_entity_id), "updatedAt" = @now
WHERE "id" = @id;

-- name: MerchantsOfLegalEntity :many
-- The merchants sharing a legal entity, inside the caller's countries
-- (nil = every country).
SELECT "id", "legalBusinessName", "countryId", "status"::text AS "status"
FROM "MerchantAccount"
WHERE "legalEntityId" = @legal_entity_id AND "deletedAt" IS NULL
  AND (sqlc.narg(country_ids)::text[] IS NULL OR "countryId" = ANY(sqlc.narg(country_ids)::text[]))
ORDER BY "legalBusinessName", "id";
