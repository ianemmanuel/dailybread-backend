# Table ownership

Go ADR-0001 rule 5: every table has exactly one owning module. Other modules
read or change it only through the owner's root package (`internal/modules/<owner>`).
ADR-0004 adds the shared-database rule: one writer per table, so Go writes a
table only after its capability is cut over from the Express backend.

Today the Express backend writes all 79 tables; Go reads the ones below and
writes none. Add a row when a module claims a table; change "Writer today" at
its cutover.

| Table | Owning Go module | Writer today | Since |
|---|---|---|---|
| `AdminUser`, `AdminRole`, `AdminPermission`, `AdminRolePermission`, `AdminUserPermission`, `AdminUserScope` | iam | Express | 8C (read) |
| `MerchantUser` | iam (principal; see the exception below) | Express | 8C (read) |
| `ConsumerAccount` | iam (principal; `fullName`, `phone`, `countryId` are Customer's, see below) | Express | 8C (read) |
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
| `AdminUser` | nothing until 8F | everything | The admin webhook moves with 8F, when Go becomes the only writer |
