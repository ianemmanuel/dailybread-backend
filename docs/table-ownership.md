# Table ownership

Go ADR-0001 rule 5: every table has exactly one owning module. Other modules
read or change it only through the owner's root package (`internal/modules/<owner>`).
ADR-0004 adds the shared-database rule: one writer per table, so Go writes a
table only after its capability is cut over from the Express backend.

Go reads the tables below. Since slice 8E it writes its own
`ClerkWebhookEvent` and, under the exception below, IAM's columns of
`MerchantUser` and `ConsumerAccount` (from the 8E cutover, when the gateway
routes the merchant and customer webhooks to Go). Since the 8F-2 cutover
(2026-12-05) it is the sole writer of the admin identity tables and the
permission catalog. Express writes everything else. Add a row when a module claims a table; change "Writer today" at its
cutover.

| Table | Owning Go module | Writer today | Since |
|---|---|---|---|
| `AdminUser`, `AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup` | iam | **Go (iam), sole writer** (below) | 8F-2 cutover |
| `AdminPermission`, `AdminRole`, `AdminRolePermission` (+ the super admins' grants, the system `AdminUser`) | iam (catalog) | **Go (iam), sole writer**: `cmd/admincatalog sync -apply` | 8F-2 cutover |
| `MerchantUser` | iam (principal; see the exception below) | Express | 8C (read) |
| `ConsumerAccount` | iam (principal; `fullName`, `phone`, `countryId` are Customer's, see below) | Express | 8C (read) |
| `ClerkWebhookEvent` | iam (the webhook inbox) | Go only | 8E |
| `OutboxMessage` | platform/outbox (generic; each module owns its topics; iam: the admin Clerk revocations) | Go only | recon 05 PR B |
| `AuditLog` | (audit; Express) | Express; **Go appends system entries only** (below) | 8E |
| `MerchantAccount`, `MerchantApplication`, `MerchantProfile`, `Outlet`, `MerchantPayoutAccount`, `MerchantComplianceCase`, `MerchantAppeal` | merchant | Express | 8C/8D (read) |
| `MenuItem` | meals | Express | 8D (read) |
| `Country`, `City`, `Zone` | geography | Express | 8D (read) |
| `ConsumerAddress`, `ConsumerMarket` | customer | Express | 8D (read) |

Removed in geography slice 2 (Go ADR-0003 D4, D5; migration
`retire_region_service_area_delivery_zone`): `Region`, `ServiceArea`,
`DeliveryZone`, `Country.regionId` and `MealPlanBatchZone.deliveryZoneId`.
`Country` gained `updatedAt`; its writer is still Express, which sets it
through Prisma.

## Exception: column-disjoint writers on principal tables (Go ADR-0002 §3.2)

During the IAM transition, a principal table may have two writers **only on
disjoint columns**. Each writer updates only its own columns plus
`"updatedAt"`, and no column appears in both lists. The exception starts at the
8E cutover (merchant and customer webhooks in Go) and ends when the remaining
Express writes move.

| Table | Go writes (IAM, from 8E) | Express keeps writing | Notes |
|---|---|---|---|
| `MerchantUser` | create; `externalAuthId`, `email`, `isDeleted`, `clerkUpdatedAt` | `isBanned`, `banReason`, `bannedAt`, `isActive` (ERP ban/unban) | Go's `user.deleted` sets `isDeleted`, never `isActive` |
| `ConsumerAccount` | create (incl. initial `fullName`, `phone`); `externalAuthId`, `email`, `deletedAt`, `clerkUpdatedAt`; `status` **only** to `DELETED`, conditionally (`WHERE status <> 'DELETED'`) | `fullName`, `phone` (`PATCH /me`), `countryId`, `suspendedAt`, `suspensionReason`; `status` only between `ACTIVE` and `SUSPENDED`, conditionally on the status read | `status` is the one shared column. The conditional updates on both sides are the guard |

## Go only: the admin identity tables and the catalog (8F-2 cutover, 2026-12-05)

Go (`iam/internal/realms/admin`) is the only writer of `AdminUser`,
`AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup`, and of the
catalog (`AdminPermission`, `AdminRole`, `AdminRolePermission`, the super
admins' grants, the system user). The routes that write them are Go's alone
behind the gateway:

- W1-W13 and R1-R8: every method under `/api/admin/v1/users` and `/api/admin/v1/users/*`;
- A1-A3: `/api/admin/v1/merchant-reviewers` and `/api/admin/v1/merchant-reviewers/*`;
- the admin Clerk webhook `POST /webhooks/clerk/admin` (`user.created`, `user.deleted`), through the 8E inbox;
- `AdminUser.lastSeenAt` (throttled, never `updatedAt`; `IAM_ADMIN_LAST_SEEN=true`);
- the catalog sync (`cmd/admincatalog`) and the super-admin bootstrap (`cmd/superadmin`).

**Enforced:** `TestGoIsTheSoleWriterOf` (`iam/internal/archtest`) fails if a
write to these tables appears in Go outside `iam/internal/realms/admin`
(harness fixtures under `cmd/` excepted); DailyBread's guard test fails if an
Express or `packages/database` source writes them. Express's code for these
routes is deleted the same day once the runbook's same-day verification passes
(`docs/plans/8F-2-cutover.md` §8, §10).

`AuditLog` keeps two insert-only writers (Go and Express) until Express's
other admin modules move; Go's identity writes audit in their own transaction.

`AuditLog` is append-only for Go: IAM inserts one system entry
(`adminUserId` = the seeded system user `SYSTEM_USER_ID`, NULL where it is
not seeded; `action` `merchant_user.orphan_released` /
`consumer_account.orphan_released`) when it releases an orphaned principal's
email, in the same transaction as the release. It never updates or deletes an
entry, and Express's archive job treats these rows like any other
(`TestAuditLogIsAppendOnly`).

**Enforced:** Go's only statements that write these tables are in
`internal/modules/iam/internal/core/store/queries/` (`merchant.sql`,
`customer.sql`; the inbox and AuditLog in `inbox.sql`).
`TestGoWritesOnlyItsColumns` parses every IAM query file and fails on any
column outside the "Go writes" lists, and `TestConsumerAccountSharedRules`
fails if an UPDATE sets `fullName` or `phone`, or sets `status` to anything
but `DELETED`, or deletes without `WHERE status <> 'DELETED'`. The Express
side's conditional suspend and reinstate are in `admin.customer.service.ts`
(DailyBread#56).
