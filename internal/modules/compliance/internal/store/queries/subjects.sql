-- An outlet's clearance: the two columns of Merchant Management's table that
-- are Compliance's own (docs/table-ownership.md). Everything else about a
-- merchant or an outlet comes from ports.Merchants.

-- name: OutletClearance :one
SELECT "clearanceStatus"::text FROM "Outlet" WHERE "id" = @outlet_id;

-- name: SetOutletClearance :exec
UPDATE "Outlet"
SET "clearanceStatus" = @status::"OutletClearanceStatus", "clearanceUpdatedAt" = @now, "updatedAt" = @now
WHERE "id" = @outlet_id;
