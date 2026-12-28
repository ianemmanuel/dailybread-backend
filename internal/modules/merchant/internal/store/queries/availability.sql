-- When outlets trade: weekly schedules and the merchant's overrides (package
-- availability; merchant PLAN 4.6, 4.7). A schedule is replaced, never edited:
-- the days it had stay as history, with when they ended.

-- name: OutletForAvailability :one
-- The caller's own outlet, locked, after its merchant (package subjects' order).
SELECT o."id", o."status"::text AS "status", o."inheritsOperatingHours", o."merchantDisabledAt", o."temporarilyClosedUntil"
FROM "Outlet" o
WHERE o."id" = @outlet_id AND o."merchantId" = @merchant_id AND o."deletedAt" IS NULL
FOR UPDATE;

-- name: ShareMerchant :one
SELECT "id" FROM "MerchantAccount" WHERE "id" = @id AND "deletedAt" IS NULL FOR KEY SHARE;

-- name: LockMerchantSchedule :one
-- The merchant's default week is one thing: two changes of it take turns, and
-- an outlet choosing to follow it waits for one under way.
SELECT "id" FROM "MerchantAccount" WHERE "id" = @id AND "deletedAt" IS NULL FOR NO KEY UPDATE;

-- name: EndOutletDays :execrows
UPDATE "OutletOperatingHours" SET "isActive" = false, "validUntil" = @now, "updatedAt" = @now
WHERE "outletId" = @outlet_id AND "isActive" AND "validFrom" IS NULL;

-- name: InsertOutletDays :exec
INSERT INTO "OutletOperatingHours" ("outletId", "dayOfWeek", "openTime", "closeTime", "isClosed", "createdAt", "updatedAt")
SELECT @outlet_id, unnest(@days::text[])::"DayOfWeek", unnest(@opens::text[]), unnest(@closes::text[]), unnest(@closed::bool[]), @now, @now;

-- name: SetOutletInheritsHours :execrows
UPDATE "Outlet" SET "inheritsOperatingHours" = @inherits, "updatedAt" = @now WHERE "id" = @id;

-- name: EndMerchantDays :execrows
UPDATE "MerchantOperatingHours" SET "isActive" = false, "validUntil" = @now, "updatedAt" = @now
WHERE "merchantId" = @merchant_id AND "isActive";

-- name: InsertMerchantDays :exec
INSERT INTO "MerchantOperatingHours" ("merchantId", "dayOfWeek", "openTime", "closeTime", "isClosed", "createdAt", "updatedAt")
SELECT @merchant_id, unnest(@days::text[])::"DayOfWeek", unnest(@opens::text[]), unnest(@closes::text[]), unnest(@closed::bool[]), @now, @now;

-- name: InheritingOutlets :many
-- Locked by id: what a change of the default week also changes.
SELECT "id" FROM "Outlet" WHERE "merchantId" = @merchant_id AND "inheritsOperatingHours" AND "deletedAt" IS NULL ORDER BY "id" FOR UPDATE;

-- name: EndOverride :execrows
-- An override that had already lapsed ends when it lapsed.
UPDATE "OutletAvailabilityOverride"
SET "endedAt" = GREATEST("startsAt", LEAST(@now::timestamp, "endsAt")), "endedByMerchantUserId" = CASE WHEN "endsAt" > @now::timestamp THEN sqlc.narg(merchant_user_id)::text END, "updatedAt" = @now::timestamp
WHERE "outletId" = @outlet_id AND "endedAt" IS NULL;

-- name: InsertOverride :exec
INSERT INTO "OutletAvailabilityOverride" ("outletId", "merchantId", "mode", "startsAt", "endsAt", "untilBoundary", "reason", "createdByMerchantUserId", "createdAt", "updatedAt")
VALUES (@outlet_id, @merchant_id, @mode, @now, @ends_at, @until_boundary, sqlc.narg(reason), @merchant_user_id, @now, @now);

-- name: MoveOverrideEnd :execrows
-- A changed schedule moves the boundary an override runs to.
UPDATE "OutletAvailabilityOverride" SET "endsAt" = @ends_at, "updatedAt" = @now
WHERE "outletId" = @outlet_id AND "endedAt" IS NULL AND "untilBoundary" AND "endsAt" > @now;

-- name: ClearLegacyPause :execrows
-- The closures of before overrides (a deactivated outlet, one closed until a
-- day): choosing any mode replaces them.
UPDATE "Outlet" SET "merchantDisabledAt" = NULL, "temporarilyClosedUntil" = NULL, "updatedAt" = @now
WHERE "id" = @id AND ("merchantDisabledAt" IS NOT NULL OR "temporarilyClosedUntil" IS NOT NULL);
