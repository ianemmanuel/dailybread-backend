-- The outlet lifecycle (merchant PLAN 1.8; architecture §2.3):
-- PENDING_ACTIVATION → ACTIVE (by itself or by an admin, gated by readiness);
-- ACTIVE ⇄ SUSPENDED (OutletSuspension records); any → DECOMMISSIONED
-- (terminal, never deleted). merchantId is never written after create.
-- adminStatus is legacy and written by nobody (Compliance suspends through an
-- OutletSuspension record, source COMPLIANCE). adminSuspendedAt/
-- adminSuspendUntil/adminSuspensionReason are the open suspensions' summary,
-- kept in step.

-- name: OutletForAdminUpdate :one
SELECT o."id", o."merchantId", m."countryId", o."status"::text AS "status", o."adminStatus"::text AS "adminStatus",
       o."reviewStatus"::text AS "reviewStatus", o."clearanceStatus"::text AS "clearanceStatus",
       o."latitude", o."longitude", o."name"
FROM "Outlet" o
JOIN "MerchantAccount" m ON m."id" = o."merchantId"
WHERE o."id" = @id AND o."deletedAt" IS NULL
FOR UPDATE OF o;

-- name: OpenOutletSuspensions :many
SELECT "id", "source"::text AS "source", "reason", "startsAt", "endsAt"
FROM "OutletSuspension"
WHERE "outletId" = @outlet_id AND "liftedAt" IS NULL
ORDER BY "startsAt", "id";

-- name: InsertOutletSuspension :one
INSERT INTO "OutletSuspension" ("outletId", "merchantId", "source", "reason", "startsAt", "endsAt", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@outlet_id, @merchant_id, @source, @reason, @now, sqlc.narg(ends_at), sqlc.narg(admin_id), @now, @now)
RETURNING "id";

-- name: LiftOutletSuspension :execrows
UPDATE "OutletSuspension"
SET "liftedAt" = @now, "liftedByAdminId" = sqlc.narg(admin_id), "liftReason" = @lift_reason, "updatedAt" = @now
WHERE "id" = @id AND "liftedAt" IS NULL;

-- name: LiftAllOutletSuspensions :execrows
UPDATE "OutletSuspension"
SET "liftedAt" = @now, "liftedByAdminId" = sqlc.narg(admin_id), "liftReason" = 'superseded by decommission', "updatedAt" = @now
WHERE "outletId" = @outlet_id AND "liftedAt" IS NULL;

-- name: RecomputeOutletStatus :execrows
-- ACTIVE ⇄ SUSPENDED from the open records; PENDING_ACTIVATION and
-- DECOMMISSIONED are left alone (a suspension of a pending outlet is
-- recorded and applies once it is activated).
UPDATE "Outlet" o
SET "status" = (CASE
                  WHEN o."status" IN ('PENDING_ACTIVATION', 'DECOMMISSIONED') THEN o."status"::text
                  WHEN s."open" > 0 THEN 'SUSPENDED'
                  ELSE 'ACTIVE'
                END)::"OutletStatus",
    "adminSuspensionReason" = s."reason",
    "adminSuspendedAt" = s."started",
    "adminSuspendUntil" = s."until",
    "updatedAt" = @now
FROM (
  SELECT count(*)::int AS "open",
         (array_agg("reason" ORDER BY "startsAt" DESC, "id" DESC))[1] AS "reason",
         min("startsAt") AS "started",
         CASE WHEN bool_or("endsAt" IS NULL) THEN NULL ELSE max("endsAt") END AS "until"
  FROM "OutletSuspension"
  WHERE "outletId" = @id AND "liftedAt" IS NULL
) s
WHERE o."id" = @id AND o."status" <> 'DECOMMISSIONED';

-- name: ActivateOutlet :execrows
-- No admin: the outlet activated by itself.
UPDATE "Outlet"
SET "status" = (CASE WHEN EXISTS (
                  SELECT 1 FROM "OutletSuspension" s WHERE s."outletId" = @id AND s."liftedAt" IS NULL
                ) THEN 'SUSPENDED' ELSE 'ACTIVE' END)::"OutletStatus",
    "activatedAt" = @now, "activatedByAdminId" = @admin_id, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'PENDING_ACTIVATION';

-- name: DecommissionOutlet :execrows
-- Terminal. The outlet's listings, dishes and meal plans are kept; they are
-- hidden by status, never cascaded away. A decommissioned main outlet stops
-- being the main one.
UPDATE "Outlet"
SET "status" = 'DECOMMISSIONED', "decommissionedAt" = @now, "decommissionReason" = @reason,
    "decommissionedByAdminId" = @admin_id, "isMainOutlet" = false,
    "adminSuspendedAt" = NULL, "adminSuspendUntil" = NULL, "adminSuspensionReason" = NULL,
    "updatedAt" = @now
WHERE "id" = @id AND "status" <> 'DECOMMISSIONED';

-- name: DueOutletSuspensions :many
SELECT "id", "outletId", "merchantId", "endsAt"
FROM "OutletSuspension"
WHERE "liftedAt" IS NULL AND "endsAt" IS NOT NULL AND "endsAt" <= @now
ORDER BY "endsAt", "id"
LIMIT 200;
