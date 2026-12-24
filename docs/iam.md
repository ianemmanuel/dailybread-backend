# IAM module (`internal/modules/iam`)

Module reference for IAM in the Go backend. The repository-wide rules (module boundary, audiences, policies, schema) are in `../CLAUDE.md`; decisions in `docs/adr/0002-iam.md`; history in `docs/recon/04-iam-recon.md`, `docs/recon/05-iam-hardening.md`, `docs/plans/8F-plan.md`, `docs/plans/8F-2-cutover.md` and `../DailyBread/docs/architecture/PROGRESS.md`. The admin delegation and identity-directory contract the ERP relies on is `../DailyBread/docs/iam.md`.

## Layout

**Root** (contract and wiring only):
- `contract.go`: `Actor`, `iam.ActorFrom`, `iam.AdminAuthorityOf`, `iam.MerchantIdentityOf`, `iam.ActingMerchant`, `Scope`, `PermissionSet`, `Directory`, `TenantResolver`, session contributors. These are aliases of the internal types.
- `policy.go`.
- `iam.go`: `New`, routes, `WebhookHealth`. Names no realm.
- `realms.go`: **all realm wiring** (`realmDefs`, `NewPostgresDirectory`).

**Internal**, in two parts (**realm separation**, enforced by `TestRealmIsolation` in `internal/archtest`: the core imports no realm, no realm imports another):
- **`internal/core`** (realm-agnostic):
  - `core`: `Actor` with a realm-specific `Authority`; `Realm` (token verification + a realm's `Resolver`); `FirstRequest`.
  - `token`: JWT/JWKS.
  - `clerkapi`: the Clerk Backend API (`GET /users/{id}`).
  - `store`: the inbox and the system audit. It is IAM's one sqlc package (`queries/{admin,merchant,customer,inbox}.sql`).
  - `provision`: **the one upsert**, `ApplyUser`, shared by the webhook and the first request, over a realm's `Principals`.
  - `webhook`: Svix verification, inbox processing, the old-path alias, the unmatched path.
- **`internal/realms/<realm>`** (`admin`, `merchant`, `customer`): each realm's principal, authority, refusals, `Resolver`, Postgres reads, `Principals` writes, and session handler. The admin realm adds scope, permissions and policies. The admin identity rules are `realms/admin/identity` (`policy.go`), and the permission catalog is `realms/admin/catalog` (ADR-0002 §3.4).
- `iamtest`: fake Clerk instances and Svix-signed deliveries for tests.

A new realm (courier) needs a package under `realms/`, a `queries/<realm>.sql`, its `CLERK_<REALM>_*` config, and its entries in `realms.go` and `contract.go`. No core file changes.

## What IAM serves

- Routed to Go by the gateway's `@go` matcher (`deploy/local/Caddyfile`):
  - sessions;
  - every Clerk webhook (admin, merchant, customer);
  - since the 8F-2 cutover, the admin identity routes (`/api/admin/v1/users*`) and reviewer availability (`/api/admin/v1/merchant-reviewers*`).
- First-request provisioning: a verified token with no row is provisioned on the request itself.
- `AdminUser.lastSeenAt`. This is the documented `updatedAt` exception (`admin.TouchLastSeenSQL`, ADR-0002 §3.5).
- Column-disjoint writes on `MerchantUser` and `ConsumerAccount` (ADR-0004 §2), checked by `TestGoWritesOnlyItsColumns`.
- Outbox handlers (`internal/platform/outbox`): the admin Clerk ban, delete and invitation revokes.

## Commands

- `cmd/admincatalog` (`task admincatalog -- sync [-apply [-confirm-removals]]`): makes `AdminPermission`, `AdminRole`, `AdminRolePermission`, the super admins' grants and the system user equal to the Go catalog. Dry run by default. A new permission key is added to the catalog first, then synced with `-apply`, which also grants new keys to every super admin.
- `cmd/superadmin` (`task superadmin -- -email … -name "First Last"`): the super-admin bootstrap, a Go port of `create-super-admin.ts` with 8F plan fixes #25-#27. It also holds the break-glass `-lock` / `-unlock <email> -reason "…"`, for any admin including super admins (recon 05 PR B).
- `cmd/livecheck` (`task live-check`): the same-day verification from the 8F-2 cutover. It runs the admin flows through the gateway on the dev database, with the real development Clerk and the real admin webhook: super-admin CLI, invite, re-invite, accept, grants, assignment, availability and lifecycle. Each step is checked in the response, rows, audit and Clerk, and cleanup is verified to zero. Runbook: `docs/plans/8F-2-cutover.md` §8.4.
- `cmd/dualrun` (`task dual-run`): the write-parity harness, whose IAM scenarios date from 8F-2. They retire once Express's route manifest has lost `/users`.
