-- name: AdminByExternalAuthID :one
-- Principal lookups by Clerk user id (Go ADR-0002 §2.2). Read-only: Express
-- still writes these tables (ADR-0004 §2).
SELECT u."id", u."email", u."status", u."roleId", r."name" AS "roleName"
FROM "AdminUser" u
LEFT JOIN "AdminRole" r ON r."id" = u."roleId"
WHERE u."externalAuthId" = $1;

-- name: AdminRolePool :many
SELECT p."key", p."isActive"
FROM "AdminRolePermission" rp
JOIN "AdminPermission" p ON p."id" = rp."permissionId"
WHERE rp."roleId" = $1
ORDER BY p."key";

-- name: AdminGrants :many
-- Grant order: the order granted (Express includes without an ORDER BY,
-- which in practice is insertion order).
SELECT p."key", p."isActive"
FROM "AdminUserPermission" up
JOIN "AdminPermission" p ON p."id" = up."permissionId"
WHERE up."adminUserId" = $1
ORDER BY up."grantedAt", up."id";

-- name: AdminScopes :many
SELECT s."scopeType", s."countryId", s."cityId",
       c."countryId" AS "cityCountryId", c."status" AS "cityStatus"
FROM "AdminUserScope" s
LEFT JOIN "City" c ON c."id" = s."cityId"
WHERE s."adminUserId" = $1
ORDER BY s."id";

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
