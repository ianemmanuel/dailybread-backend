-- name: AdminByExternalAuthID :one
-- Principal lookups by Clerk user id (Go ADR-0002 §2.2). Read-only: Express
-- still writes these tables (ADR-0004 §2).
--
-- The admin reads below are the statements Prisma sends for Express's
-- loadAdminUser include, column for column and without ORDER BY. That is
-- deliberate: Express returns grants and scope rows in the order Postgres
-- yields them for exactly these statements, and the session response must be
-- byte-equal to Express's (Go ADR-0002 §3.1). Same statement, same plan, same
-- order. Change them together with Express, never alone.
SELECT "id", "email", "firstName", "middleName", "lastName", "status", "roleId"
FROM "AdminUser"
WHERE "externalAuthId" = $1;

-- name: AdminRoleByID :one
SELECT "id", "name", "displayName" FROM "AdminRole" WHERE "id" = $1;

-- name: AdminRolePool :many
-- A set: its order never reaches a response.
SELECT p."key", p."isActive"
FROM "AdminRolePermission" rp
JOIN "AdminPermission" p ON p."id" = rp."permissionId"
WHERE rp."roleId" = $1;

-- name: AdminGrantRows :many
SELECT "id", "adminUserId", "permissionId", "grantedById", "grantedAt"
FROM "AdminUserPermission"
WHERE "adminUserId" = $1;

-- name: AdminPermissionsByID :many
SELECT "id", "key", "isActive" FROM "AdminPermission" WHERE "id" = ANY(@ids::text[]);

-- name: AdminScopeRows :many
SELECT "id", "adminUserId", "scopeType", "countryId", "cityId"
FROM "AdminUserScope"
WHERE "adminUserId" = $1;

-- name: CitiesByID :many
SELECT "id", "countryId", "status" FROM "City" WHERE "id" = ANY(@ids::text[]);

-- name: MerchantUserByExternalAuthID :one
SELECT "id", "email", "isActive", "isDeleted", "isBanned", "banReason", "bannedAt"
FROM "MerchantUser"
WHERE "externalAuthId" = $1;

-- name: CustomerByExternalAuthID :one
SELECT "id", "email", "status", "deletedAt", "suspensionReason"
FROM "ConsumerAccount"
WHERE "externalAuthId" = $1;

-- name: ActivePermissionKeys :many
SELECT "key" FROM "AdminPermission" WHERE "isActive" ORDER BY "key";
