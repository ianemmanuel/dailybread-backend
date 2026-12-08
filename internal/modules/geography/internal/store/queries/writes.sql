-- The country writes C4-C10 (Go ADR-0003, geography slice 4): Geography is
-- the only writer of "Country" (docs/table-ownership.md). Each UPDATE is
-- conditional on the "updatedAt" the request read (ADR-0003 §2: 0 rows = 409)
-- and sets "updatedAt" itself, as every writer must.

-- name: ActivateCountry :execrows
UPDATE "Country"
SET "status" = 'ACTIVE', "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: DeactivateCountry :execrows
-- Deactivation reverses both go-live milestones (deactivateCountry).
UPDATE "Country"
SET "status" = 'INACTIVE',
    "readyForMerchantOnboarding" = false, "merchantOnboardingReadyAt" = NULL, "merchantOnboardingReadyById" = NULL,
    "readyForCustomerOperations" = false, "customerOperationsReadyAt" = NULL, "customerOperationsReadyById" = NULL,
    "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: SetMerchantOnboardingReadiness :execrows
UPDATE "Country"
SET "readyForMerchantOnboarding" = @ready, "merchantOnboardingReadyAt" = sqlc.narg(ready_at),
    "merchantOnboardingReadyById" = sqlc.narg(ready_by_id), "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: SetCustomerOperationsReadiness :execrows
UPDATE "Country"
SET "readyForCustomerOperations" = @ready, "customerOperationsReadyAt" = sqlc.narg(ready_at),
    "customerOperationsReadyById" = sqlc.narg(ready_by_id), "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: SetOutletInspectionPolicy :execrows
UPDATE "Country"
SET "outletInspectionPolicy" = (@policy::text)::"OutletInspectionPolicy", "updatedAt" = @now
WHERE "id" = @id AND "updatedAt" = @expected;

-- name: InsertCountryAudit :exec
-- The write's AuditLog row, in the write's transaction (G-11/G-26: an audit
-- failure rolls the write back). Same columns as Express's auditService.log.
INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
VALUES (@admin_user_id, @action, 'Country', @entity_id, sqlc.narg(changes), sqlc.narg(metadata), @created_at);
