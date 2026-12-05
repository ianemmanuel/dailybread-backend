# Table ownership

Go ADR-0001 rule 5: every table has exactly one owning module. Other modules
read or change it only through the owner's root package (`internal/modules/<owner>`).
ADR-0004 adds the shared-database rule: one writer per table, so Go writes a
table only after its capability is cut over from the Express backend.

Go reads the tables below. Since slice 8E it writes its own
`ClerkWebhookEvent` and, under the exception below, IAM's columns of
`MerchantUser` and `ConsumerAccount` (from the 8E cutover, when the gateway
routes the merchant and customer webhooks to Go). Express writes everything
else. Add a row when a module claims a table; change "Writer today" at its
cutover.

| Table | Owning Go module | Writer today | Since |
|---|---|---|---|
| `AdminUser`, `AdminRole`, `AdminPermission`, `AdminRolePermission`, `AdminUserPermission`, `AdminUserScope` | iam | Express | 8C (read) |
| `MerchantUser` | iam (principal; see the exception below) | Express | 8C (read) |
| `ConsumerAccount` | iam (principal; `fullName`, `phone`, `countryId` are Customer's, see below) | Express | 8C (read) |
| `ClerkWebhookEvent` | iam (the webhook inbox) | Go only | 8E |
| `AuditLog` | (audit; Express) | Express; **Go appends system entries only** (below) | 8E |
| `MerchantAccount`, `MerchantApplication`, `MerchantProfile`, `Outlet`, `MerchantPayoutAccount`, `MerchantComplianceCase`, `MerchantAppeal` | merchant | Express | 8C/8D (read) |
| `MenuItem` | meals | Express | 8D (read) |
| `Country`, `City`, `Zone` | geography | Express | 8D (read) |
| `ConsumerAddress`, `ConsumerMarket` | customer | Express | 8D (read) |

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
| `AdminUser` | nothing until 8F | everything | The admin webhook moves with 8F, when Go becomes the only writer. From 8F-2a, Go **has the code** for the admin-identity writes (`iam/internal/realms/admin/identity`, inline SQL; W1-W13 (all of 8F-2's identity writes), A1-A3 (reviewer availability) and the admin webhook (8F-2d)) on `AdminUser`, `AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup` and their `AuditLog` rows, registered but **unrouted**: the gateway sends every non-GET under `/api/admin/v1/users` to Express, `/api/admin/v1/merchant-reviewers` and `/webhooks/clerk/admin` are Express's too, and Go's `lastSeenAt` write is off (`IAM_ADMIN_LAST_SEEN`), so Express stays the only writer until the one-step 8F-2 cutover |
| `AdminPermission`, `AdminRole`, `AdminRolePermission` (+ super admins' `AdminUserPermission` rows, the system `AdminUser`) | nothing until the 8F-2 cutover | the TS seed (`pnpm db:seed`) | From 8F-2e Go **has** the catalog and its sync (`realms/admin/catalog`, `cmd/admincatalog`; ADR-0002 §3.4) and the super-admin bootstrap (`cmd/superadmin`), **not applied**: a dry run only reads. At the cutover the first `admincatalog sync -apply` (after a 0-change dry run) and the seed's removal make Go the catalog's one writer |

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
