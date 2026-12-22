-- Outlet registration and editing (merchant PLAN 1.8): Merchant is the writer
-- of the outlet's identity, location, delivery terms, review status and
-- primary flag. Not here: availability and hours (Express, column split), the
-- lifecycle (outlet_lifecycle.sql) and clearance (Compliance alone writes
-- clearanceStatus / clearanceUpdatedAt: an INSERT omits them, so a new outlet
-- is PENDING_DOCUMENTS until Compliance has decided).

-- name: MerchantLockForOutlets :one
-- Serialises a merchant's outlet creations, so the first outlet is the only main.
SELECT "id" FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: CityForOutlet :one
SELECT "id", "countryId", "status"::text AS "status" FROM "City" WHERE "id" = @id;

-- name: MerchantOutletCount :one
SELECT count(*) FROM "Outlet" WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL;

-- name: DuplicateOutletNameInCity :one
SELECT EXISTS (
    SELECT 1 FROM "Outlet"
    WHERE "merchantId" = @merchant_id AND "cityId" = @city_id AND lower("name") = lower(@name)
      AND "deletedAt" IS NULL AND (@exclude_id::text = '' OR "id" <> @exclude_id)
);

-- name: NearbyOutlet :one
SELECT EXISTS (
    SELECT 1 FROM "Outlet"
    WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND (@exclude_id::text = '' OR "id" <> @exclude_id)
      AND ABS("latitude" - CAST(@latitude AS float8)) <= CAST(@degrees AS float8)
      AND ABS("longitude" - CAST(@longitude AS float8)) <= CAST(@degrees AS float8)
);

-- name: InsertOutlet :one
INSERT INTO "Outlet" ("merchantId", "cityId", "operatingFormatId", "name", "addressLine1", "addressLine2", "neighborhood", "postalCode",
    "latitude", "longitude", "phone", "email", "bio", "deliveryRadius", "minimumOrderMinor", "deliveryFeeMinor",
    "isMainOutlet", "status", "adminStatus", "reviewStatus", "flagReasons", "flaggedAt", "createdAt", "updatedAt")
VALUES (@merchant_id, @city_id, sqlc.narg(operating_format_id), @name, @address_line1, @address_line2, @neighborhood, @postal_code,
    @latitude, @longitude, @phone, @email, @bio, @delivery_radius, @minimum_order_minor, @delivery_fee_minor,
    @is_main_outlet, 'PENDING_ACTIVATION', 'ACTIVE', @review_status::"OutletReviewStatus", @flag_reasons::text[], @flagged_at, @now, @now)
RETURNING *;

-- name: OutletOwnedForUpdate :one
-- The merchant's own outlet, locked; anyone else's is no row.
SELECT * FROM "Outlet" WHERE "id" = @id AND "merchantId" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: UpdateOutletDetails :one
UPDATE "Outlet"
SET "name" = @name, "addressLine1" = @address_line1, "addressLine2" = @address_line2, "neighborhood" = @neighborhood,
    "postalCode" = @postal_code, "phone" = @phone, "email" = @email, "bio" = @bio, "latitude" = @latitude,
    "longitude" = @longitude, "deliveryRadius" = @delivery_radius, "minimumOrderMinor" = @minimum_order_minor,
    "deliveryFeeMinor" = @delivery_fee_minor, "reviewStatus" = @review_status::"OutletReviewStatus",
    "flagReasons" = @flag_reasons::text[], "flaggedAt" = @flagged_at, "rejectionReason" = @rejection_reason,
    "merchantUpdatedAt" = @now, "updatedAt" = @now
WHERE "id" = @id
RETURNING *;

-- name: ClearMainOutlet :exec
UPDATE "Outlet" SET "isMainOutlet" = false, "updatedAt" = @now
WHERE "merchantId" = @merchant_id AND "deletedAt" IS NULL AND "isMainOutlet" AND "id" <> @id;

-- name: SetMainOutlet :exec
UPDATE "Outlet" SET "isMainOutlet" = true, "updatedAt" = @now WHERE "id" = @id;

-- name: ApproveOutletReview :one
UPDATE "Outlet"
SET "reviewStatus" = 'MANUALLY_APPROVED', "reviewedAt" = @now, "adminReviewedBy" = @admin_id, "rejectionReason" = NULL, "updatedAt" = @now
WHERE "id" = @id
RETURNING *;

-- name: RejectOutletReview :one
UPDATE "Outlet"
SET "reviewStatus" = 'MANUALLY_REJECTED', "reviewedAt" = @now, "adminReviewedBy" = @admin_id, "rejectionReason" = @reason, "updatedAt" = @now
WHERE "id" = @id
RETURNING *;
