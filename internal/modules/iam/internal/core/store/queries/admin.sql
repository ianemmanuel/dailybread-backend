-- name: AdminByExternalAuthID :one
-- The admin realm's principal and authority (realms/admin), by Clerk user id
-- (Go ADR-0002 §2.2). Read-only: Express still writes these tables until 8F
-- (ADR-0004 §2).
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
SELECT "id", "adminUserId", "scopeType", "countryId", "marketplaceAreaId"
FROM "AdminUserScope"
WHERE "adminUserId" = $1;

-- The three facts of a MARKET scope's area that authorization needs (Go
-- ADR-0002 §2.4, slice 13): its country and whether it is authorized and not
-- retired. Read on every request, as Express reads the same three; nothing
-- else of Geography's table is read here.
-- name: ScopeAreasByID :many
SELECT "id", "countryId",
       ("authorizedAt" IS NOT NULL)::boolean AS "authorized",
       ("retiredAt" IS NOT NULL)::boolean AS "retired"
FROM "MarketplaceArea" WHERE "id" = ANY(@ids::text[]);

-- name: ActivePermissionKeys :many
SELECT "key" FROM "AdminPermission" WHERE "isActive" ORDER BY "key";

-- name: AdminByID :one
-- The same principal by its own id, for the review contract (eligible.go).
SELECT "id", "email", "firstName", "middleName", "lastName", "status", "roleId", "reviewAvailability"::text AS "reviewAvailability"
FROM "AdminUser"
WHERE "id" = $1;

-- name: AdminCandidateIDs :many
-- Admins who might be handed review work in a country: active, available, a
-- GLOBAL or that COUNTRY's scope, and a grant of the key. The caller decides
-- with EffectivePermissions; this only narrows the search.
SELECT u."id"
FROM "AdminUser" u
WHERE u."status" = 'active' AND u."reviewAvailability" = 'AVAILABLE'
  AND EXISTS (SELECT 1 FROM "AdminUserScope" s WHERE s."adminUserId" = u."id"
              AND (s."scopeType" = 'GLOBAL' OR (s."scopeType" = 'COUNTRY' AND s."countryId" = @country_id::text)))
  AND EXISTS (SELECT 1 FROM "AdminUserPermission" g JOIN "AdminPermission" p ON p."id" = g."permissionId"
              WHERE g."adminUserId" = u."id" AND p."key" = @permission_key::text AND p."isActive")
ORDER BY u."firstName", u."lastName", u."id";

-- name: AdminNames :many
SELECT "id", "firstName", "lastName" FROM "AdminUser" WHERE "id" = ANY(@ids::text[]);
