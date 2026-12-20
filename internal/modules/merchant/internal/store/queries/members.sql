-- Membership and invitations (architecture §2.4; merchant PLAN 1.2, 1.5).
-- The Go merchant module is the only writer of MerchantMember,
-- MerchantMemberOutlet, MerchantInvitation and MerchantInvitationOutlet.

-- name: ActiveMembershipsOf :many
-- The merchants a merchant user may act for: its ACTIVE memberships of
-- merchants that are not deleted. A suspended or banned merchant is still
-- listed; the merchant's own state gate refuses its routes (PLAN 1.2).
SELECT m."id", m."merchantId", m."role", m."outletScope"
FROM "MerchantMember" m
JOIN "MerchantAccount" a ON a."id" = m."merchantId"
WHERE m."merchantUserId" = @merchant_user_id AND m."status" = 'ACTIVE' AND a."deletedAt" IS NULL
ORDER BY m."joinedAt", m."id";

-- name: MemberOutletIDs :many
SELECT "memberId", "outletId" FROM "MerchantMemberOutlet"
WHERE "memberId" = ANY(@member_ids::text[])
ORDER BY "memberId", "outletId";

-- name: UnreconciledAccountOf :many
-- An account Express approved for this user (MerchantAccount.userId) that has
-- no member at all yet: the applicant becomes its MERCHANT_ADMIN (PLAN G-1(a)).
-- A merchant with any member, removed ones included, is never reconciled again.
SELECT a."id" FROM "MerchantAccount" a
WHERE a."userId" = @merchant_user_id AND a."deletedAt" IS NULL
  AND NOT EXISTS (SELECT 1 FROM "MerchantMember" m WHERE m."merchantId" = a."id")
ORDER BY a."createdAt", a."id";

-- name: LockMerchantForMembers :one
-- Serialises membership changes of one merchant (the last-MERCHANT_ADMIN
-- rule must see every concurrent change).
SELECT "id", "status"::text AS "status" FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL FOR UPDATE;

-- name: InsertReconciledAdmin :one
INSERT INTO "MerchantMember" ("merchantId", "merchantUserId", "role", "status", "outletScope", "joinedAt", "createdAt", "updatedAt")
SELECT @merchant_id, @merchant_user_id, 'MERCHANT_ADMIN', 'ACTIVE', 'ALL', @now, @now, @now
WHERE NOT EXISTS (SELECT 1 FROM "MerchantMember" WHERE "merchantId" = @merchant_id)
  AND NOT EXISTS (SELECT 1 FROM "MerchantMember" WHERE "merchantUserId" = @merchant_user_id AND "status" = 'ACTIVE')
RETURNING "id";

-- name: ListMembers :many
-- A merchant's members that are not REMOVED, with the person's email (or the
-- invited email) and the open invitation's expiry.
SELECT m."id", m."merchantUserId", m."role", m."status", m."outletScope", m."joinedAt", m."createdAt", m."updatedAt",
       COALESCE(u."email", i."email", '')::text AS "email",
       i."id" AS "invitationId", i."expiresAt" AS "invitationExpiresAt"
FROM "MerchantMember" m
LEFT JOIN "MerchantUser" u ON u."id" = m."merchantUserId"
LEFT JOIN "MerchantInvitation" i ON i."memberId" = m."id" AND i."status" = 'PENDING'
WHERE m."merchantId" = @merchant_id AND m."status" <> 'REMOVED'
ORDER BY (m."role" = 'MERCHANT_ADMIN') DESC, m."createdAt", m."id";

-- name: MemberForUpdate :one
SELECT m."id", m."merchantId", m."merchantUserId", m."role", m."status", m."outletScope", m."updatedAt"
FROM "MerchantMember" m
WHERE m."id" = @id AND m."merchantId" = @merchant_id
FOR UPDATE;

-- name: MemberOfUser :one
SELECT m."id", m."merchantId", m."merchantUserId", m."role", m."status", m."outletScope", m."updatedAt"
FROM "MerchantMember" m
WHERE m."merchantId" = @merchant_id AND m."merchantUserId" = @merchant_user_id AND m."status" = 'ACTIVE'
FOR UPDATE;

-- name: CountActiveAdmins :one
SELECT count(*)::int FROM "MerchantMember"
WHERE "merchantId" = @merchant_id AND "status" = 'ACTIVE' AND "role" = 'MERCHANT_ADMIN';

-- name: InsertInvitedMember :one
INSERT INTO "MerchantMember" ("merchantId", "role", "status", "outletScope", "createdAt", "updatedAt")
VALUES (@merchant_id, @role, 'INVITED', @outlet_scope, @now, @now)
RETURNING "id";

-- name: SetMemberRoleScope :execrows
UPDATE "MerchantMember" SET "role" = @role, "outletScope" = @outlet_scope, "updatedAt" = @now
WHERE "id" = @id AND "merchantId" = @merchant_id AND "status" <> 'REMOVED';

-- name: ClearMemberOutlets :exec
DELETE FROM "MerchantMemberOutlet" WHERE "memberId" = @member_id;

-- name: AddMemberOutlets :exec
INSERT INTO "MerchantMemberOutlet" ("memberId", "merchantId", "outletId", "createdAt")
SELECT @member_id, @merchant_id, unnest(@outlet_ids::text[]), @now;

-- name: RemoveMember :execrows
UPDATE "MerchantMember" SET "status" = 'REMOVED', "removedAt" = @now,
  "removedByMerchantUserId" = sqlc.narg(removed_by), "updatedAt" = @now
WHERE "id" = @id AND "merchantId" = @merchant_id AND "status" <> 'REMOVED';

-- name: ActivateMember :execrows
UPDATE "MerchantMember" SET "status" = 'ACTIVE', "merchantUserId" = @merchant_user_id, "joinedAt" = @now, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'INVITED';

-- name: HasActiveMembership :one
SELECT EXISTS (SELECT 1 FROM "MerchantMember" WHERE "merchantUserId" = @merchant_user_id AND "status" = 'ACTIVE');

-- name: InsertInvitation :one
INSERT INTO "MerchantInvitation" ("merchantId", "memberId", "email", "role", "outletScope", "tokenHash", "expiresAt",
  "invitedByMerchantUserId", "createdAt", "updatedAt")
VALUES (@merchant_id, @member_id, @email, @role, @outlet_scope, @token_hash, @expires_at, @invited_by, @now, @now)
RETURNING "id";

-- name: AddInvitationOutlets :exec
INSERT INTO "MerchantInvitationOutlet" ("invitationId", "merchantId", "outletId")
SELECT @invitation_id, @merchant_id, unnest(@outlet_ids::text[]);

-- name: PendingInvitationOfMember :one
SELECT "id", "email", "role", "outletScope", "expiresAt" FROM "MerchantInvitation"
WHERE "memberId" = @member_id AND "status" = 'PENDING'
FOR UPDATE;

-- name: InvitationOutletIDs :many
SELECT "outletId" FROM "MerchantInvitationOutlet" WHERE "invitationId" = @invitation_id ORDER BY "outletId";

-- name: RevokeInvitation :execrows
UPDATE "MerchantInvitation" SET "status" = 'REVOKED', "revokedAt" = @now, "revokedByMerchantUserId" = sqlc.narg(revoked_by), "updatedAt" = @now
WHERE "id" = @id AND "status" = 'PENDING';

-- name: InvitationByTokenHash :one
-- For acceptance; locks the invitation so two acceptances serialise.
SELECT i."id", i."merchantId", i."memberId", i."email", i."role", i."outletScope", i."expiresAt", i."status",
       a."legalBusinessName", COALESCE(p."displayName", a."legalBusinessName")::text AS "merchantName", a."status"::text AS "merchantStatus"
FROM "MerchantInvitation" i
JOIN "MerchantAccount" a ON a."id" = i."merchantId"
LEFT JOIN "MerchantProfile" p ON p."merchantAccountId" = a."id"
WHERE i."tokenHash" = @token_hash
FOR UPDATE OF i;

-- name: AcceptInvitation :execrows
UPDATE "MerchantInvitation" SET "status" = 'ACCEPTED', "acceptedAt" = @now, "acceptedByMerchantUserId" = @merchant_user_id, "updatedAt" = @now
WHERE "id" = @id AND "status" = 'PENDING';

-- name: MerchantUserEmail :one
-- IAM's principal email, read for invitation matching (MerchantUser is
-- IAM's table; this is a read, never a write).
SELECT "email" FROM "MerchantUser" WHERE "id" = @id AND NOT "isDeleted";

-- name: OutletsOfMerchant :many
-- Which of ids are the merchant's outlets and not decommissioned (a
-- membership scope may only name live outlets of its own merchant).
SELECT "id" FROM "Outlet"
WHERE "merchantId" = @merchant_id AND "id" = ANY(@ids::text[]) AND "deletedAt" IS NULL AND "status" <> 'DECOMMISSIONED';

-- name: MerchantDisplayName :one
SELECT COALESCE(p."displayName", a."legalBusinessName")::text
FROM "MerchantAccount" a LEFT JOIN "MerchantProfile" p ON p."merchantAccountId" = a."id"
WHERE a."id" = @merchant_id;

-- name: MerchantStatusOf :one
-- The merchant's stored lifecycle status.
SELECT "status"::text FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL;

-- name: EffectiveMerchantStatus :one
-- The status the route gate applies (merchant PLAN 1.2, I-4): a suspension
-- whose every open record has ended is over, even before the expiry job
-- records it (suspensionUntil is NULL while any open record is open-ended).
SELECT (CASE
          WHEN "status" = 'SUSPENDED' AND "suspensionUntil" IS NOT NULL AND "suspensionUntil" <= @now THEN 'ACTIVE'
          ELSE "status"::text
        END)::text
FROM "MerchantAccount" WHERE "id" = @merchant_id AND "deletedAt" IS NULL;

-- name: HasOpenApplication :one
-- A login with a non-terminal application may not accept an invitation
-- (architecture §2.4; PLAN A.4).
SELECT EXISTS (SELECT 1 FROM "MerchantApplication" WHERE "userId" = @merchant_user_id
  AND "status" IN ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'NEEDS_REVISION'));
