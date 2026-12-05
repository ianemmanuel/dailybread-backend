# Slice 8F: admin identity management. Plan

**Status:** Approved 2026-12-05 with the decisions in §9. 8F-1 is being built.
**Inputs:** Go ADR-0002 (§2.5 MFA, §3.3, §3.4 catalog, §3.5 `lastSeenAt`, §5 8F), ADR-0004 (§2 one writer, §7 catalog), ADR-0006, and the Express backend source as of DailyBread `main` (2026-12-04).

**Principles (from the brief):**
- **Port behaviour exactly first.** Every bug, oddity or improvement found in Express's admin logic goes in §8 with file:line and is **not** fixed during the port. Improvements become separate small PRs after 8F.
- **8F-1 = reads.** They can switch early, because Go may read while Express writes.
- **8F-2 = every write**, plus the admin webhook, the permission-catalog move and the super-admin CLI, in **one cutover**. Afterwards Go is the single writer of `AdminUser`, `AdminUserScope`, `AdminUserPermission` and `AdminPermissionSetup`.

All Express paths below are relative to `DailyBread/apps/backend/src/` unless stated otherwise. `svc` = `modules/admin/services/admin.user.service.ts`, `ctl` = `modules/admin/controllers/admin.user.controller.ts`, `policy` = `lib/delegation/delegation-policy.ts`.

---

## 1. Inventory

### 1.1 Identity routes: `/api/admin/v1/users` (`modules/admin/routes/v1/admin.user.routes.ts`)

Every route passes the admin auth chain first: Clerk JWT → `loadAdmin` → `checkIsActive` (status refusals; writes `lastSeenAt`, §1.6) → `loadPermissions`.

**Abbreviations used in the tables below:**
- **Permission keys** are written as `X` for `admin_users:X`: `profiles:read`, `permissions:manage` (MANAGE), `permissions:recover` (RECOVER), `accounts:create`, `invitations:send`, `roles:assign`, `profiles:update`, `accounts:suspend`, `accounts:reinstate`, `accounts:deactivate`, `accounts:manage_availability`.
- **Tables:** U = `AdminUser`, S = `AdminUserScope`, P = `AdminUserPermission`, PS = `AdminPermissionSetup`, R = `AdminRole`, RP = `AdminRolePermission`, AP = `AdminPermission`, Geo = `Country`/`City`, AL = `AuditLog`.

**Reads (8F-1):**

| # | Method · path | Permission | Tables read | Express |
|---|---|---|---|---|
| R1 | `GET /meta/roles` | `profiles:read` | R, RP, AP | `ctl` → `svc` `listRoles` (1100: excludes `system`, adds `allowedScopes` from `lib/permissions/scope-rules.ts`, adds `assignable` from policy) |
| R2 | `GET /meta/roles/:roleId/pool` | `profiles:read` | R, RP, AP | `svc` `getRolePermissionPool` (1085; ordered by `module` asc) |
| R3 | `GET /delegable` | any of MANAGE, RECOVER | U, S, Geo, P, AP, RP, PS | `svc` `listDelegableAdmins` (1205; filtered in memory) |
| R4 | `GET /permission-setup` | any of MANAGE, RECOVER | PS, U, S, Geo, P, RP, AP | `admin.permissionSetup.service.ts` (lanes from `lib/delegation/setup-audience.ts`) |
| R5 | `GET /permission-setup/summary` | any of MANAGE, RECOVER | as R4 | same (`{total, attention}`) |
| R6 | `GET /:id/permission-options` | any of MANAGE, RECOVER | U, S, Geo, R, RP, AP, P, PS | `svc` `getPermissionOptions` (`OPTIONS_INCLUDE`, `summaryOf`, `optionsFor`) |
| R7 | `GET /` | `profiles:read` | U, R, S, Geo, PS | `svc` `listAdminUsers` (1040; filters, paging, `statusCounts` by groupBy) |
| R8 | `GET /:id` | `profiles:read` | U, R, S, Geo, P, AP, RP, PS | `svc` `getAdminUser` (1000; full row + role + `isSelf` + `capabilities`, 11 flags) |

**Writes (8F-2).** Every write audits to AL, with the action named in the table.

| # | Method · path | Permission | Tables written | Clerk | Express (`svc` line) |
|---|---|---|---|---|---|
| W1 | `POST /` | `accounts:create` | U (`pending`), S | none | `createAdminUser` 262; audit `admin_user.created` |
| W2 | `POST /:id/invite` | `invitations:send` | U (`invited`, `invitationSent*`, `invitationExpiresAt`), PS (open) | `createInvitation` (30 days, `ignoreExisting`, then revokes the address's other pending invitations) | `inviteAdminUser` 337; audit `admin_user.invited` (fire-and-forget) |
| W3 | `PUT /:id/permissions` | MANAGE | P (replace), PS (complete) | none | `updatePermissions` 452 (`mode=ordinary`); audit `admin_user.permissions_updated` |
| W4 | `PUT /:id/permissions/recovery` | RECOVER | P, PS | none | same, `mode=recovery` |
| W5 | `PATCH /:id/role` | `roles:assign` | U.roleId, P (cleared), PS (reopen) | none | 525; audit `admin_user.role_updated` |
| W6 | `PATCH /:id/scopes` | `roles:assign` | S (replace) | none | 596; audit `admin_user.scopes_updated` |
| W7 | `PUT /:id/assignment` | `roles:assign` | U.roleId, S, P, PS | none | 744; audit `admin_user.assignment_updated` |
| W8 | `PATCH /:id/profile` | `profiles:update` | U (names, `employeeId`) | none | 685; audit `admin_user.profile_updated` |
| W9 | `POST /:id/suspend` | `accounts:suspend` | U (`suspended`, `deactivationReason`) | `banUser` | 815; audit fire-and-forget |
| W10 | `POST /:id/reinstate` | `accounts:reinstate` | U (`active`) | `unbanUser` | 834 |
| W11 | `POST /:id/reactivate` | `accounts:reinstate` | U (→ `pending`, identity link and invitation cleared), P (deleted), PS (reset) | none | 856; audit `admin_user.reactivated` |
| W12 | `POST /:id/deactivate` | `accounts:deactivate` | U (`deactivated`), P (deleted), PS (cancel) | `deleteUser`, best-effort | 894; audit `admin_user.deactivated` |
| W13 | `PATCH /:id/availability` | `accounts:manage_availability` | U (`reviewAvailability`, `unavailable*`) | none | `setAdminUserAvailability` → `applyAvailabilityChange` (§1.2) |

The 409s on concurrent change come from `lockVersions` (`svc` 223-234, actor and target `updatedAt` in id order) and `assertVersion` (660-668).

**Setup lifecycle helpers** (`admin.permissionSetup.lifecycle.ts`): `open` (only if no grants; CANCELLED → PENDING), `complete`, `reopen`, `cancel` and `reset` (deleteMany). W2, W3/W4, W5, W7, W11 and W12 call them inside their transactions.

**Session:** `GET /api/admin/v1/auth/session` is already served by Go (8D) and is not part of 8F.

### 1.2 Reviewer availability: `/api/admin/v1/merchant-reviewers` (`admin.reviewerAvailability.routes.ts`)

This is not identity management, but it **writes `AdminUser`**, so it must move with 8F-2.

| # | Method · path | Permission | Tables | Express |
|---|---|---|---|---|
| A1 | `PATCH /me/availability` | none (self) | U (availability columns), AL | `setOwnAvailability` → `applyAvailabilityChange` (service 28-75) |
| A2 | `PATCH /:adminUserId/availability` | `merchants:reviewers:manage_availability` | U, AL | `setReviewerAvailability` 81-104 (scope check on the target's `AdminUserScope` only) |
| A3 | `GET /unavailable` | `merchants:reviewers:manage_availability` | U, S, plus the merchant applications' caseload groupBy | `listUnavailableReviewersWithCaseload` 113 |

### 1.3 Policy libraries (ported as pure Go, unit-tested against the TS tests' cases)

- **`lib/delegation/delegation-policy.ts`** (354 lines) has three authorities:
  - **Provisioning and lifecycle:**
    - `assertCanProvision` → `PROVISIONER_SCOPE_REQUIRED`;
    - `assertAssignableRoleAndScope` → `INVALID_ROLE` / `INVALID_SCOPE_FOR_ROLE`;
    - `assertProvisioningScope` → `SCOPE_FORBIDDEN`;
    - `assertCanManageTarget` checks, in order, `SELF_ACTION_FORBIDDEN`, `SUPER_ADMIN_PROTECTED`, `PROVISIONER_SCOPE_REQUIRED`, `SCOPE_FORBIDDEN`.
  - **Ordinary delegation (ownership):**
    - `assertCanAssignTo` → `GRANTOR_SCOPE_REQUIRED`, `NO_ROLE` (400), `ROLE_NOT_MANAGEABLE`, `RECOVERY_ROLE_PROTECTED`, `TARGET_SCOPE_INVALID`;
    - `canMoveKey`;
    - `assertCanAssignPermissions` → `PERMISSIONS_OUT_OF_POOL` / `PERMISSION_NOT_HELD`;
    - `assignmentOptions` (`movable` sorted).
  - **Recovery:** the same functions in `mode=recovery`.
  - **Helpers:**
    - `resolvedScopeFrom`, `scopeContains`, `sameScope`, `poolCovers`, `targetInScope`;
    - `assertActorHolds` → 403 `FORBIDDEN`;
    - `parsePermissionKeys`: regex `^[a-z_]+:[a-z_]+:[a-z_]+$`, at most 500 keys, `DUPLICATE_PERMISSION_KEYS`.
- **`lib/delegation/setup-audience.ts`** (87 lines): `isDepartmentPlacement`, `isDepartmentDelegate`, `departmentStaffed`, `classifySetup` (lanes department / recovery / oversight, plus attention rules).
- **`lib/permissions/scope-rules.ts`** (`ROLE_SCOPE_RULES`):
  - `super_admin`: GLOBAL;
  - `identity_admin`: GLOBAL or COUNTRY;
  - every other role: ANY.
- **`lib/permissions/effective.ts`:** `resolveAdminScope`, `rolePoolKeys`, `effectivePermissionKeys` (grants ∩ active pool ∩ `isActive`), `effectivelyHoldsWhere`. **Go already has these** in `realms/admin` (8C); 8F reuses them.

### 1.4 Admin Clerk webhook: `POST /webhooks/clerk/admin`

Files: `modules/integrations/clerk/webhooks/admin/admin.clerk.webhook.{routes,controller,service}.ts`. Svix verification uses `CLERK_ADMIN_WEBHOOK_SECRET`. The controller returns 200 on handled events and 400 on any throw.

- **`user.created`** looks up the admin by the normalised primary email.
  - **Refused:** the Clerk user is deleted best-effort and a security audit is written (`auditService.security`, adminUserId = `SYSTEM_USER_ID`) when any of these holds, checked in this order:
    1. no row → `security.unauthorized_admin_signup`;
    2. status not `invited` → `security.ineligible_activation_attempt`;
    3. `invitationExpiresAt` has passed → `security.expired_invitation_activation_attempt`;
    4. the primary email is not verified → `security.unverified_email_activation_attempt` (the S-4 fix).
  - **Already `active`:** skipped silently.
  - **Otherwise:** `updateMany WHERE id, status=invited, externalAuthId IS NULL` → `externalAuthId`, `active`, `isActive=true`. Zero rows is the "concurrent activation" no-op. Audit `admin_user.activated`.
- **`user.deleted`:** `updateMany WHERE externalAuthId, status IN (active, suspended)` → `externalAuthId=null`, `deactivated`, `isActive=false`, `deactivatedAt`, `deactivationReason='clerk_user_deleted'`. Then audit `admin_user.deactivated` (see §8 #20).
- **Other event types:** ignored.
- **Tables:** U, AL. **Clerk:** `deleteUser`.

### 1.5 Super-admin CLI (`packages/database/src/commands/create-super-admin.ts`, `pnpm db:super-admin`)

**Environment:**
- requires `DATABASE_URL` and `CLERK_ADMIN_SECRET_KEY`;
- `CLERK_ADMIN_INVITE_REDIRECT_URL` defaults to `http://localhost:3002/sign-up`;
- prints the database URL with the password masked.

**Arguments and checks:**
- `--email` (regex-checked, otherwise prompted).
- The name is `--name "First [Middle…] Last"` (wins), or `--first` / `--middle` / `--last`, otherwise prompted.
- Requires the `super_admin` role, with a non-empty pool.
- If the email exists:
  - `active` → exit 1;
  - any other status → confirm, then **resend**: a new Clerk invitation, then `status=invited`, `invitationSentAt=now`, `invitationSentById=null`, `invitationSentCount+1`.

**New account:**
1. Prints a summary and asks for confirmation.
2. In one transaction:
   - creates U (`pending`, `isActive=false`, `createdById=null`) with a GLOBAL S;
   - grants every pool permission, self-granted;
   - writes AL `admin_user.bootstrap_created` with `adminUserId=null` and metadata `{role, scope, via, createdEmail}`.
3. Sends the Clerk invitation (`notify: true`, publicMetadata `{adminUserId, role, roleDisplayName, displayName, inviteMessage}`, no `expiresInDays`). Then `status=invited`, `invitationSentCount=1`, `invitationSentAt`.
4. **If Clerk fails:** deletes the AL row, then the U row (cascading to S and P), and exits 1.

Tables: U, S, P, AL (reads R, RP).

### 1.6 `lastSeenAt` and other writers of the four tables

| Writer | Writes | Fate in 8F-2 |
|---|---|---|
| `modules/admin/middleware/checkIsActive.ts:54-57`: `lastSeenAt=now`, fire-and-forget, on **every** Express admin request; Prisma `@updatedAt` also bumps `updatedAt` | U | Removed from Express. Go writes it throttled (§3.5, amended 2026-12-05: **without** `updatedAt`): `UPDATE … SET "lastSeenAt"=now WHERE id=$1 AND ("lastSeenAt" IS NULL OR "lastSeenAt" < now - 5 min)` (`admin.TouchLastSeen`), from the admin `Resolver`, best-effort, after the response is decided. The ERP's server components fetch the session (Go) on page renders (`apps/erp/lib/auth/session.ts:29-31`; Next's fetch cache is keyed by the bearer token and revalidates at 300 s), so the value stays within minutes of current even while most admin modules are still in Express. |
| `admin.reviewerAvailability.service.ts` | U | Moves (§1.2) |
| `packages/database/src/seed/admin/sync-super-admin-permissions.seed.ts` | P | Becomes part of the Go catalog sync (§4) |
| `packages/database/src/seed/system/system-user.seed.ts` (upserts the `SYSTEM_USER_ID` row; the update is empty) | U | Becomes part of the Go catalog sync (§4). Decided (§9). |
| `create-super-admin.ts` | U, S, P, AL | Replaced by `cmd/superadmin` (§5) |
| Dev smoke scripts (raw SQL) | various | Dev-only, outside the rule; listed in `docs/table-ownership.md` as such |

**Jobs:** no Express scheduled job reads or writes the admin identity tables. The jobs are `jobs/audit-archive.job.ts`, which touches AL only, and four merchant jobs. Neither the webhook's "cron will clean up" comment nor `unavailableUntil` has a job behind it (§8 #21, #22).

**Readers that stay in Express:** the audit routes (`admin.audit.service.ts:58,121`) call `getManageableAdminUserIds` (`svc` 1117). They only read, which stays allowed. The function moves to Go when the audit module moves, not in 8F.

### 1.7 ERP callers (`DailyBread/apps/erp`)

The ERP calls every R and W route above except W5/W6, which have no ERP caller today (assignment W7 is the ERP path). It calls none of A1-A3. Nothing in the ERP changes for 8F except §6.

---

## 2. The split

### 8F-1: reads (R1-R8)

- **Go:**
  - the admin directory queries (`queries/admin.sql`);
  - the ported delegation policy and setup audience (pure functions; the capability flags of R8 and the options of R6 need them);
  - the 8 handlers, registered on the admin group with the same `requirePermission` / `AnyPermission` as Express.
- **Switch:** add `GET` on `/api/admin/v1/users` and `/api/admin/v1/users/*` to `@go` (a Caddy `method GET` + `path` matcher). Every `PUT`/`PATCH`/`POST` still reaches Express.
- **Safe early:** Go only reads. Express remains the only writer.
- **Not routed:** A3 (`GET /merchant-reviewers/unavailable`) reads Merchant Management's caseload. It moves with A1/A2 in 8F-2, so the reviewer router moves in one piece.

### 8F-2: every write, one cutover

Contents:
- W1-W13 and A1-A3;
- the admin webhook;
- the throttled `lastSeenAt`;
- the catalog sync (§4), with the super-admin pool sync and the system user;
- `cmd/superadmin` (§5);
- the ERP MFA notice (§6).

**Does 8F-2 need splitting further?** Build it in several PRs. Cut it over once.

- **Building:** the work is too large for one reviewable PR. Proposed sequence, all merged dark (code on `main`, not routed by Caddy, the webhook not pointed, the sync not run):
  1. **8F-2a** Provisioning and assignment: W1, W5-W8, W13 and the setup lifecycle helpers.
  2. **8F-2b** Grants: W3, W4.
  3. **8F-2c** Lifecycle with Clerk: W2, W9-W12, and Clerk Backend API mutations in `core/clerkapi` (invitations, ban/unban, delete).
  4. **8F-2d** The admin webhook, reviewer availability A1-A3 and `lastSeenAt`.
  5. **8F-2e** The catalog sync and `cmd/superadmin`.
  - Each PR comes with its dual-run scenarios green (§3.2).
- **Cutting over** (**done 2026-12-05**, runbook `docs/plans/8F-2-cutover.md`): the cutover is one PR pair, Go and DailyBread, switched in one step. The routes cannot cut over separately: every write route and the webhook write the same four tables, so any partial cutover is two writers.
  - **Go cutover PR:**
    - the Caddyfile routes `/api/admin/v1/users` (all methods), `/api/admin/v1/merchant-reviewers` and `/webhooks/clerk/admin` to Go;
    - `IAM_ADMIN_LAST_SEEN=true` in every environment's Go configuration, switched together with the DailyBread PR's removal of Express's `lastSeenAt` write (one writer of the column);
    - the Go-only routes go into `docs/table-ownership.md`;
    - `TestGoWritesOnlyItsColumns` is replaced for these four tables by "Go is the sole writer".
  - **DailyBread cutover PR:**
    - removes the `lastSeenAt` write (`checkIsActive.ts:54-57`);
    - removes `seedRoles`, `seedPermissions`, `seedRolePermissions`, `syncSuperAdminPermissions` and `seedSystemUser` from `pnpm db:seed`;
    - removes `db:super-admin`;
    - adds the guard test (§7);
    - adds the ERP notice.
  - The Express routes and webhook stay in the code, unrouted, until the cutover is verified. They are then deleted in a follow-up (ADR-0002 §5).

---

## 3. Verification

### 3.1 Reads: extend `cmd/sessiondiff`

The harness already does what reads need. It signs in real `+clerk_test` admins in the development instance, sends the same token to Express and Go, compares status and bytes, manifests everything, and cleans up with a count. It gains:

- **Paths:** R1-R8, with query variants:
  - R7: `status` for each value plus an invalid one (→ `INVALID_STATUS_FILTER`), `search` by name, email and `employeeId`, `page`/`pageSize` (defaults, max 100, over max, `0`, `abc`);
  - R3: `search`, `page=abc` (§8 #4);
  - R4: each `lane`, paging;
  - R6/R8: every target below;
  - R2: each role id plus an unknown one.
- **Actors (signed in):**
  - `super_admin` GLOBAL;
  - `identity_admin` GLOBAL with MANAGE and RECOVER;
  - `identity_admin` COUNTRY with MANAGE only;
  - `identity_admin` COUNTRY with RECOVER only;
  - a department head (`merchant_ops` COUNTRY with MANAGE) for the department lane;
  - CITY;
  - CITY of an inactive city;
  - holds only `profiles:read`;
  - no role;
  - suspended → refused before the route.
- **Targets (rows only, no Clerk user):**
  - one in each status (`pending`, `invited` live and expired, `active`, `suspended`, `deactivated`);
  - the `SYSTEM_USER_ID` row (excluded from lists);
  - self;
  - in scope / in another country / in another city;
  - role-less, scope-less, `super_admin`;
  - with stale grants (a key since removed from the pool, and an inactive key);
  - one with a permission setup in each status and each lane;
  - an unknown id;
  - `/:id` as a non-UUID string.
- **Ordering hazards** are seeded on purpose and asserted equal, not avoided:
  - two targets with the same `createdAt` (§8 #13);
  - permission keys whose ICU and bytewise orders differ (§8 #16);
  - pool modules with several keys each (§8 #15).
  - A DIFF here means the Go port reproduces the order by the same rule. Go cannot rely on Postgres collation, so it sorts in code with the same comparison, and §8 records the rule.
- **Fixture tables** gain `AdminUserPermission` and `AdminPermissionSetup`. The manifest and the count verification already cover rows by table.
- **Shadow mode** (`sessiondiff shadow`) is extended to the `/users` prefix, so a reviewer using the ERP's Identity pages also diffs real traffic before the switch.

**Exit criterion for switching 8F-1:** 0 DIFF over the whole matrix, run twice, and cleanup at 0/0.

### 3.2 Writes: a dual-run harness (`cmd/dualrun`)

**Goal:** the same action, executed by Express against database copy A and by Go against copy B (both cloned from one snapshot), produces equal response bytes, equal resulting rows in every touched table, and equal calls to Clerk.

**Setup:**
1. **Snapshot.**
   - The harness inserts its fixtures into the dev database (as session-diff does), signs in its actor users, and records everything in its manifest.
   - It then dumps the dev database (`pg_dump` from the `db` container) into a new database `dualrun_seed_<marker>`.
   - `dualrun_a_<marker>` and `dualrun_b_<marker>` are created with `CREATE DATABASE … TEMPLATE dualrun_seed_<marker>`. The template has no connections, so it is byte-identical and fast.
   - The actors' rows must also exist in the dev database. The admin webhook (Express on :8000 until the cutover; Go in the rehearsal) sees their Clerk users being created and deletes any user whose row it cannot find.
2. **Servers.** Dedicated instances, never :8000/:8001:
   - Express on **:8012** with `DATABASE_URL=…/dualrun_a_<marker>`;
   - Go on **:8011** with `…/dualrun_b_<marker>`;
   - the same Clerk publishable and secret keys (development, `sk_test_` only, checked in code as session-diff does).
3. **Clerk.** Both servers point their Clerk Backend API at the harness's **recording Clerk proxy** on 127.0.0.1.
   - The proxy **answers mutations itself** with canned, Clerk-shaped responses and records them:
     - invitations (create, list, revoke);
     - `users/{id}/ban`, `unban`, `DELETE users/{id}`.
   - It **forwards reads** that authentication needs (JWKS, `GET /users/{id}`) to the real development instance.
   - Why both servers must use it:
     - **No shared state:** two real runs against one Clerk instance would interfere. Express's invite revokes the address's other pending invitations, so run B's invite would revoke run A's.
     - **No real email:** a real ban or invitation would be noisy, even for `+clerk_test` addresses.
     - **Comparable calls:** the proxy makes the Clerk calls a compared artifact.
   - **Go** already takes the Clerk API base URL from config (`core/clerkapi`; `iamtest` uses it).
   - **Express:** `@clerk/backend` 2.29.5 defaults `apiUrl` to `https://api.clerk.com` and `getClerkClient` (`lib/clerk/clerkMetadata.ts:20-28`) does not pass one.
     - **Decided (§9):** an explicit Express option, `CLERK_API_URL`, passed as `apiUrl` in `getClerkClient` and in `create-super-admin.ts`. Unset (the default) means real Clerk; only the harness sets it. It lands in the first 8F-2 DailyBread PR, with `.env.example` documenting it as harness-only.
4. **Webhook deliveries.** For the webhook scenarios, the harness signs Svix deliveries itself with a dedicated test secret, as `iamtest` does. It posts them to `POST :8012/webhooks/clerk/admin` and `POST :8011/webhooks/clerk/admin`, with the same payload to both.

**Scenarios** are scripts of steps. One A/B pair runs a whole script in order, so both copies stay in step and later steps see the state earlier steps made. A divergence fails the scenario and stops the run: after one difference, every later comparison means nothing. Coverage:
- **Every write route and every error code** listed in §1. Each 409 is forced deterministically with a stale `expectedUpdatedAt` / `expectedGrants`.
- **The lifecycles:**
  - create → invite → re-invite → `user.created` (activate) → grants → role change (clears grants, reopens setup) → assignment → suspend → reinstate → deactivate → reactivate → invite;
  - every refusal of the webhook;
  - `user.deleted` from `active` and from `invited`.
- **Each authority:** provisioner, owner delegate, recovery delegate, self, super-admin target, out-of-scope target, inactive-city actor.
- **Body edge cases:** no body, unknown fields (`UNSUPPORTED_FIELD`), wrong types, over-long names, empty `middleName`.
- **The CLI** (§5), where the TS CLI can be driven non-interactively. To try: `@inquirer/prompts` with piped stdin. Fallback: one manual dual run, recorded in the PR.

**Comparison, per step:**
1. **Response:** status, then bytes after normalisation.
2. **Rows:** each touched table (U, S, P, PS, AL; plus any table the step names) is dumped from A and B ordered by a natural key, and compared after normalisation:
   - U by `email`;
   - S by `(adminUserId, scopeType, countryId, cityId)`;
   - P by `(adminUserId, permission key)`;
   - PS by `adminUserId`;
   - AL by `(createdAt rank, action, entityId)`, rows created by this step only.
3. **Clerk calls:** the proxy's log for this step, compared as `(method, path, body)` after normalisation.
4. **Quiescence:** Express writes some audits fire-and-forget. Before dumping, the harness waits until the AL count on both sides has been stable for 500 ms, with a 5 s limit, over which the step fails.

**Normalisation rules.** They are written once, in one file, so that each rule can be reviewed:
- **Generated ids** (new rows' `id`, Clerk invitation ids from the proxy) are replaced by symbols in order of first appearance per side (`#1`, `#2`, …). Ids that existed in the snapshot are kept literally. A mismatch in the symbol sequence is a DIFF: it means a different row is referenced.
- **Timestamps** written by the step (`createdAt`, `updatedAt`, `invitationSentAt`, `deactivatedAt`, `lastSeenAt`, `openedAt`/`completedAt`, …) are replaced by `NOW` when they fall inside the step's window `[start, end]`. Otherwise they are kept literally. `invitationExpiresAt` becomes `NOW+30d` within the window. A NULL against a non-NULL, or a changed against an unchanged `updatedAt`, is still a DIFF.
- **JSON** in AL `changes`/`metadata` is compared semantically (`cmd/sessiondiff/jsondiff.go`, reused), with ids and timestamps normalised as above. **Response bytes** are compared byte for byte after normalisation, because the ERP sees key order.
- Nothing else is normalised. A new rule needs a reason in the PR.

**Safety (in code, like session-diff):**
- **Databases:** only databases named `dualrun_*_<marker>` on localhost are created or dropped, and only by the harness that created them. The dev database is only read (`pg_dump`) and receives only manifested fixture rows, removed at cleanup. **I will ask before the first run that creates and drops these databases.**
- **Clerk:** only `+clerk_test` users with the run's marker, only in the development instances. No `sk_live_`.
- **Manifest and cleanup:** everything goes into a manifest before use. Cleanup runs even when a comparison fails:
  - drop the three `dualrun_*` databases;
  - delete the fixture rows and the Clerk users;
  - verify by count (0 rows, 0 Clerk users, 0 `dualrun_` databases).
  - `dualrun cleanup -manifest …` finishes a run that died.
- **Output:** no token, key or body is printed. A DIFF names the table, the row key and the column, or the JSON path. Bodies go to `OUT`, outside the repository.

**As built (8F-2a, `cmd/dualrun`).** Differences from the text above, each with its reason:
- **Timestamps of earlier steps.** The two sides run a step at different instants, so a value an earlier step wrote (an `updatedAt`) can never be equal literally. A timestamp inside step *n*'s window becomes `STEP<n>` (the current step's stays `NOW`), so it must still have been written by the same step on both sides.
- **Actors' own rows** (rule 4 in `normalise.go`): their `lastSeenAt` and `updatedAt` are ignored, in rows and bodies, because Express writes them fire-and-forget on every request (§8 #1). Go gains that write in 8F-2d.
- **The §8 #1 race, retried.** That same write races `lockVersions` inside Express's own request: Express answers a spurious 409 `CONCURRENT_MODIFICATION`: about half the attempts on some steps, 17 to 40 retries per full run of 120 steps. A cap of 5 was once exhausted, by six spurious 409s in a row. When Express answers it and Go does not, the harness re-sends to Express, at most 20 times with a short pause. The 409 rolls back, so the state is unchanged. Each step's retries and the total are printed. A real 409 divergence (Go answers 409, or Express answers 409 on all 21 attempts) still fails.
- **AuditLog** rows are compared only for entityType `AdminUser`/`SecurityEvent`: Express's scheduled jobs run against copy A.
- **Clerk reads** that the fake forwards (JWKS, `GET /users/{id}`) are authentication plumbing and are not compared. Mutations are.
- **Go runs first** in each step, then Express, so the retry rule can see Go's answer.
- **Rate limit:** the development Frontend API answers 429 to a burst of sign-ins. The shared Clerk client (`cmd/internal/harness`) waits it out, at most 8 times with backoff capped at 60 s; a run can still stop on a long limit, and is simply re-run later.
- **Webhook side effects:** the actors are inserted invited and activated by the admin webhook, and the harness waits for it. The webhook's `admin_user.activated` audit rows join the manifest, because `AuditLog.adminUserId` is ON DELETE SET NULL. Late-delivery strays from a run made while the tunnel was down are swept by the next run (`harness.SweepStrays`).
- **Step outcomes:** every run writes each step's status and error code (no body) to `steps-<marker>.txt` in `OUT`. A reviewer can then check that each step reached the outcome it was written for, not merely the same one on both sides.
- **8F-2b (W3/W4):** `UNKNOWN_PERMISSION` is unreachable through the API, in Express and Go alike. The pool excludes inactive definitions, so an inactive key is refused first as `PERMISSIONS_OUT_OF_POOL`, or `PERMISSION_NOT_HELD` in delegation. The code is ported as defence in depth and not scripted.
- **8F-2c (W2, W9-W12): three declared divergences, approved 2026-12-05.**
  1. **`CLERK_API_URL` means what it means to Express:** the host, without the API version (the Express SDK adds `/v1`). Go now adds `/v1` itself (`internal/app` `clerkBackendURL`). Before, Go's Clerk client would have called the fake Clerk at unversioned paths; nothing in 8F-2a exercised it.
  2. **The audit row is written in the change's own transaction, for every admin-identity write (W1-W13):** the change and its audit commit together or not at all, and a failed audit insert fails the write (as 8E's orphan release does). Express writes these rows fire-and-forget after the change. The stored rows are identical, so the dual run is unaffected. W13 (availability, from 8F-2a) had written its update and audit outside any transaction; both are now one transaction. `TestAuditFailureRollsBackTheWrite` runs each of the 13 writes with an audit insert that really fails in Postgres (a foreign-key violation) and requires every row unchanged, then with the real audit and requires a change. Its guard DB fails the test if any non-SELECT statement escapes the write's transaction (a mutation moving W9's status update out of it was caught).
  3. **Production configuration:** the Go backend refuses to start in production without `CLERK_ADMIN_SECRET_KEY` (invitations, bans, deletions) and `CLERK_ADMIN_INVITE_REDIRECT_URL` (Express requires the latter too). Locally they stay optional; without the URL an invite answers 500 `INVITE_NOT_CONFIGURED`, as in Express.
  - The harness gives Go the admin key and redirect URL from the Express backend's `.env`, so both sides' Clerk calls can be equal. The key reaches only the fake Clerk.
  - Clerk error messages: Go reproduces the SDK's `error.message` (the HTTP status text, or `fetch failed` with no answer) and the invite's reason (`long_message` ?? `message`). The fake Clerk never fails, so these paths are not scripted.
- **Mutation check:** with the Go W5 audit action deliberately misspelt, the run stopped at the first W5 step that writes an audit, naming `AuditLog … (columns: action)`.
- **8F-2d (the admin webhook, A1-A3, `lastSeenAt`):** 250 dual-run steps equal, twice (57 and 35 §8 #1 retries).
  - **Webhook.** `identity.Webhook` is the admin realm's `webhook.Processor`, run by the 8E core inside its inbox transaction. It ports `admin.clerk.webhook.service.ts` branch for branch, and its audit rows go in that transaction (divergence 2 above). `/webhooks/clerk/admin` is registered in Go and stays dark: the gateway's `@expressWebhooks` sends it to Express until the cutover.
  - **Accepted inbox differences, not scripted:** a bad signature (Express 400, Go 401), a payload without id or email (Express 400 and a Svix retry, Go 200 and a Permanent failure on the inbox row), and a redelivery (Express reprocesses, Go's inbox makes it a no-op). They are proven by the Go tests (`TestAdminWebhook`, the 8E webhook tests).
  - **Deliveries in the dual run:** both servers get the run's own signing secret (`CLERK_ADMIN_WEBHOOK_SECRET`, made per run), and the harness posts one signed event to each. The deliveries cover every refusal (security audit + Clerk delete), the no-ops, activation with a normalised address, and `user.deleted` from active, suspended and just-activated rows.
  - **"Express invites, Go activates"** (§7 risks) is realised as an invite-then-accept flow: each side invites with its own W2 (the step proves the invited rows equal), then the delivery activates both. Go thus activates a row equal to one Express invited, with the real 30-day expiry.
  - **#20 is a named rule** (`expectations.go`, `fix20:<fixture>`): the Express side must store no `admin_user.deactivated` row (its FK failure drops it); the Go side exactly one, for that fixture, by the system user, with Express's intended changes and metadata. The rule removes that row and everything else must be equal. It is the only declared difference.
  - **Actor activation** went through the real admin webhook (ngrok → gateway → Express :8000) in every 8F-2d run: no "NOT delivering" warning.
  - **A1-A3** are ported with the service's own scope rule (COUNTRY rows in the actor's countries, CITY rows in its cities), so a COUNTRY admin does not reach a CITY admin of its country, as in Express. The caseload comes from Merchant Management (`merchant.Module.OpenApplicationCounts`, the `iam.ReviewerCaseload` contract). The harness assigns one reviewer applications in all six statuses (three open) and another one open application.
  - **`lastSeenAt`** is written by the admin Resolver (`Resolver.WithLastSeen`): throttled, off the request's path, never fails a request, never sets `updatedAt` (`TestResolverWritesLastSeen`, `TestLastSeenNeverCausesAVersionConflict`). It is off unless `IAM_ADMIN_LAST_SEEN=true`, because Express writes the column on every request until the cutover. The dual run turns it on for Go (:8011) in every run, where a spurious Go 409 would be a DIFF (the retry rule re-sends only to Express); none occurred. The retries the run still counts are Express's own §8 #1 race, which ends when the cutover removes Express's write.
  - **`TestSweepStrays`** now sweeps the dev database's real strays inside its own rolled-back transaction first. Late Svix retries from runs made while the tunnel was down arrived during 8F-2d and made its counts depend on the database.
- **8F-2e (catalog, `cmd/superadmin`):**
  - **Catalog:** `realms/admin/catalog` (Go data, generated once from the TS files; the TS data holds **98** keys, not the 99 §4 says), `catalog.Sync` and `cmd/admincatalog` as §4 describes. `TestCatalogEqualsTheTSSeed` compares every field and the order with the TS data through the Express backend's `tsx` (a mutated description was caught). `TestSync` repairs each kind of drift in a rolled-back transaction and proves a dry run and a refused apply write nothing. **A dry run against the dev database reports 0 changes** (2026-12-05): the cutover precondition already holds.
  - The sync is **not applied** before the cutover. The TS seed stays the catalog's one writer (ADR-0004 §2); a dry run only reads (its transaction is rolled back).
  - **`cmd/superadmin`** (`identity.SuperAdmins`, reached through the IAM root's operator wiring `iam/admintools.go`) ports the script step for step with fixes #25-#27. Prompts read lines from a terminal or a pipe.
  - **Dual run:** a `cli` step runs `create-super-admin.ts` (tsx, copy A, `CLERK_API_URL` = fake A, the option added in 8F-2a) and `cmd/superadmin` (copy B) with the same arguments, answering each prompt once its text appears (inquirer closes a prompt whose input arrived early). The exit code is the step's status; the rows and Clerk calls are compared, not the console text.
  - **#25, #26, #27 are named rules** in `expectations.go`, each asserting Go's corrected result and Express's old one. #25 then reads Go's spelling of that address as Express's; #26 strips exactly Go's added fields and calls; #27 sets the account aside. Rows that stay different (#25's address, #26's `invitationExpiresAt`) are checked again in every later step, so one declared difference cannot hide another. A mutated `via` in Go's bootstrap audit stopped the run at the first creation, naming `AuditLog (columns: metadata)`.
  - **Result:** the full run, **262 steps equal, twice** (12 of them the CLI; §8 #1 retries 29/23), cleanup verified 0/0/0.
  - **Found while porting (#26's other half):** the fake Clerk accepts a second pending invitation for an address, but real Clerk refuses it (`duplicate_record`). So against real Clerk the Express CLI's re-invitation fails whenever a pending invitation exists. Go's #26 (`ignore_existing`, then revoke the others) avoids it, as W2 does.

**Exit criterion for the 8F-2 cutover:** every scenario green twice, the session-diff read matrix still green (now against Go-written rows as well), and a rehearsal of the cutover on the dev stack (§7) green.

---

## 4. Permission catalog move (ADR-0002 §3.4, superseding ADR-0004 §7)

**Today:**
- The catalog is TS seed data in `packages/database/src/seed/admin/data/`:
  - `permissions.data.ts`: 99 keys with `module` and `description`;
  - `roles.data.ts`: 7 roles;
  - `role-permissions.data.ts`: pools; `super_admin` = all keys.
- The upserts only ever add (§8 #23, #24).
- Code checks keys through `AdminPermissions` in `packages/types/src/enums/admin.ts`, used by Express and the ERP.
- Go declares the keys it checks in `realms/admin/permissions.go`, with `TestEveryGoPermissionKeyIsSeeded`.

**Design:**
- **One source.** `internal/modules/iam/internal/realms/admin/catalog` holds the permissions (key, module, description), the roles (name, displayName, description) and the pools as Go data.
  - **Initial content is generated once** from the TS files by a throwaway script, and a review checks the generated file against the TS data.
  - **Until the cutover**, a test reads the TS data files (via `../DailyBread` when present, otherwise skipped with a note) and fails on any difference, so neither side drifts during the build.
- **The sync** is `go run ./cmd/admincatalog sync [-apply]`. Without `-apply` it is a dry run that prints the planned changes. It runs in one transaction under `pg_advisory_xact_lock(hashtext('job:admin-catalog-sync'))`:
  1. **Permissions:**
     - upsert by `key`: `module` and `description` from code, `isActive=true`;
     - a key in the database but not in code gets `isActive=false`, **never deleted**: grants hold FKs with `ON DELETE CASCADE`, and a deleted key would silently drop every grant of it.
  2. **Roles:** upsert by `name` (displayName, description). A role missing from code is reported, not changed; removing a role is a reviewed migration of its holders.
  3. **Pools:** insert the missing `AdminRolePermission` rows, and **delete** the rows whose (role, key) is not in code (ADR-0002 §3.4). `effectivePermissionKeys` drops a key that leaves the pool at once. The grant stays and shows as a stale grant (R6), as Express shows today.
  4. **Super-admin sync:** every `AdminUser` with the `super_admin` role gets each key of its pool it does not hold, `grantedById = self`. This is a port of `sync-super-admin-permissions.seed.ts` exactly, except that the pool is read from the database after step 3, which by then equals code.
  5. **System user:** ensure the `SYSTEM_USER_ID` row as `system-user.seed.ts` does (insert if absent; never update).
  6. **Reporting:** report the counts per step. An `-apply` that would deactivate a key or delete a pool row prints those changes and requires `-confirm-removals`.
- **The Go key constants** (`GoPermissionKeys`) become references into the catalog. `TestEveryGoPermissionKeyIsSeeded` becomes a compile-time property plus a test that every constant is in the catalog and active.

**How Express and the ERP keep working:**
- **During the build:** nothing changes. The TS seed stays authoritative, and the equality test keeps the Go copy identical.
- **At the cutover:**
  - first, `admincatalog sync` (dry run) against the live dev database must report **zero changes**. That proves Go's catalog equals what the TS seed produced. Only then is it applied.
  - the DailyBread PR removes the catalog and super-admin/system steps from `pnpm db:seed` (action reasons stay) and deletes the three data files.
- **After:**
  - `AdminPermissions` in `@repo/types` stays: it is the consumers' set of constants, not the catalog.
  - A DailyBread test checks that every `AdminPermissions` value is an **active** key in the database that CI builds. DailyBread's CI builds the database from Go `main` with `atlas migrate apply`, then runs `go run ./cmd/admincatalog sync -apply` (the workflow gets a Go toolchain step) instead of the admin seed.
  - A key added for an Express route is therefore a Go catalog PR first, then the Express PR, the same order as schema changes.
  - The ERP reads descriptions and pools from R2/R6, so it follows the database with no change.
- **Rollback of the catalog:** re-add the seed steps. Because the first Go sync was a proven no-op, the TS seed and the Go catalog describe the same rows at the cutover point.

ADR-0004 §7 is superseded by an amendment in ADR-0002 (§3.4 → "Done in 8F"), written in the 8F-2e PR.

---

## 5. `cmd/superadmin`: parity with `create-super-admin.ts`

**Exactly as §1.5:**
- the same flags (`-email`, `-name`, `-first`, `-middle`, `-last`, in Go's `flag` style plus the `--` spellings) and the `--name` split rule;
- the same prompts when a flag is missing (`bufio` on stdin; no new dependency);
- the same environment checks and masked URL echo, and the same redirect default;
- the same refusals (no role, empty pool, an active duplicate);
- the same resend branch;
- the same transaction (U `pending`, `isActive=false`, `createdById=null`, GLOBAL S, self-granted pool, AL `admin_user.bootstrap_created` with `adminUserId=null` and the same metadata, including `via: "create-super-admin script"`);
- the same Clerk invitation body (`notify: true`, the same publicMetadata and `inviteMessage` texts, no `expiresInDays`);
- the same status update;
- the same rollback on Clerk failure (delete the AL row, then U);
- the same exit codes.
- The console text is kept close but is not compared; the rows and the Clerk call are compared.

**Additions:**
- Confirmations accept piped `y`/`n` when stdin is not a terminal, so the dual-run harness can drive it. With a terminal, behaviour is unchanged.
- It uses the Clerk Backend API client added in 8F-2c, so the dual run sees its calls through the same proxy.
- It is run as `go run ./cmd/superadmin` with `.env` loaded, plus a Taskfile entry `task superadmin -- -email …`.

**Fixed during the port (§9 exceptions):** email case (§8 #25), invitations without expiry (#26), and resend for any non-active status (#27). The dual run expects these as declared divergences.

---

## 6. ERP invite-screen MFA notice (ADR-0002 §2.5)

**Where the invite happens:** the ERP creates a user at `/identity/new` ("You'll review and send the invitation on the next screen"). The invitation is then sent from the account page by `AccountActions` → `run("invite")`, with **no confirmation step** (`apps/erp/components/identity/lifecycle/AccountActions.tsx:35`, `lifecycle-actions.ts:6` `ConfirmedAction = Exclude<LifecycleAction, "invite">`).

**Change** (DailyBread, ERP only, no API change):
1. `lifecycle-actions.ts`: give `invite` a `confirm` block, and make `ConfirmedAction` = `LifecycleAction`.
   - **Title:** "Send an invitation to {name}?"
   - **Description:** "Multi-factor authentication is not yet required for ERP sign-in. Until it is turned on, this administrator will sign in with a password only. Inviting a second administrator before MFA is enforced is a known, accepted exception (ADR-0002 §2.5)."
   - **Buttons:** confirm "Send invitation", pending "Sending…".
   - "Resend invitation" uses the same dialog.
2. `AccountActions.tsx`: `start("invite")` opens the dialog like the other actions, instead of running directly.
3. `LifecycleConfirmDialog` renders the description in a warning callout when the action is `invite` (the dialog component exists; this adds one variant prop).
4. A component test: the invite button opens the dialog, the notice text is present, and the call happens only on confirm.

**Removal:** the launch-gate PR that enables MFA in Clerk and sets `IAM_ADMIN_REQUIRE_MFA=true` removes the notice; the dialog can stay. ADR-0002 §2.5 carries this as a launch-checklist line (added with this approval).

The notice is fixed text in the ERP, not server-driven (§9).

The ERP has no `MFA_REQUIRED` (401) handling on sign-in yet. That belongs to the launch-gate work, not to 8F; it is listed in §8 #28.

---

## 7. Risks and rollback

### 8F-1 (reads)

| Risk | Mitigation |
|---|---|
| Byte drift on an untested combination | The §3.1 matrix and shadow mode before the switch |
| Ordering differences (ICU `localeCompare`, ties on `createdAt`) | Seeded on purpose in §3.1; Go sorts in code by Express's rule |
| A read now served by Go sees a row Express is mid-way through writing | Same database and the same transaction isolation as Express's own reads; no new risk |
| `lastSeenAt` slightly staler, because GETs to `/users` no longer pass Express's `checkIsActive` | Accepted; the session (Go) has not bumped it since 8D either. Fixed for good in 8F-2 |

**Rollback:** remove the `GET /api/admin/v1/users*` matcher line and `docker compose restart gateway`. There is no data to reconcile, because Go wrote nothing.

### 8F-2 (writes, webhook, catalog, CLI)

| Risk | Mitigation |
|---|---|
| Behaviour difference in a write | Dual-run scenarios per build PR (§3.2), green twice before the cutover |
| A forgotten Express writer of the four tables | §1.6 lists them. The DailyBread cutover PR adds a test that fails if any Express or `packages/database` source contains a Prisma write (`create`/`update`/`upsert`/`delete`/`*Many`) on `adminUser`, `adminUserScope`, `adminUserPermission` or `adminPermissionSetup`, or a raw `INSERT`/`UPDATE`/`DELETE` on them (dev smoke scripts excepted by path) |
| Admin webhook delivered to the wrong backend, or lost during the switch | The path moves in the same Caddy change. Svix retries failed deliveries. Go's inbox (8E core) records every delivery, so a replay from the Clerk dashboard is idempotent |
| The admin webhook in Go goes through the 8E inbox (dedupe), which Express does not have | A deliberate, behaviour-neutral difference: every Express admin handler is already idempotent through its conditional updates. Recorded in the PR |
| An invitation sent by Express just before the switch is accepted after it | The row is `invited` with the same publicMetadata. Go's `user.created` activates it exactly as Express would (dual-run scenario "Express invites, Go activates") |
| The catalog sync changes something unexpected | The first sync must be a proven no-op dry run; removals need `-confirm-removals` |
| DailyBread CI cannot build the database's catalog | Its workflow gains a Go step; the cutover pair is merged Go first, as for migrations |
| ~~`lastSeenAt` still bumps `updatedAt`, so spurious 409s remain~~ | **Resolved 2026-12-05:** Go's write does not bump `updatedAt` (ADR-0002 §3.5 amended). `TestLastSeenNeverCausesAVersionConflict` proves it can never cause a version-conflict 409. Express's write keeps bumping until the cutover removes it, so the dual-run's §8 #1 retry rule stays until then |
| AuditLog has two insert-only writers until Express's other admin modules move | Already the case since 8E; recorded in `docs/table-ownership.md` |

**Cutover steps:**
1. Rehearse on the dev stack with a fresh `pg_dump` taken first.
2. Merge the Go cutover PR; set `IAM_ADMIN_LAST_SEEN=true` and restart the Go backend.
3. Run `admincatalog sync` dry-run (expect 0), then `-apply`.
4. Merge the DailyBread PR and restart Express.
5. Restart the gateway.
6. Smoke test with `+clerk_test` users: create → invite → accept (webhook) → grants → suspend → reinstate → deactivate.
7. Run the session-diff read matrix against the new state, then clean up and verify the counts.

**Rollback:** revert the Caddy lines (users, merchant-reviewers, `/webhooks/clerk/admin`). That alone works:
- **The Express code is still there**, unrouted, and reads the same rows. Go wrote them by Express's own rules, as the dual run proves row equality.
- **The DailyBread cutover PR is reverted** to restore the `lastSeenAt` write and the seed steps (the catalog rows are unchanged, see §4), and `IAM_ADMIN_LAST_SEEN` goes back to false, so the column keeps one writer.
- **There is no data migration either way**, because no schema changes in 8F (ADR-0002 §5).
- **Clerk state is shared.** Invitations, bans and deletions made by Go are what Express would have made.
- **Rollback stays cheap until the follow-up deletes the Express code.** That follow-up waits for the soak in §7.1.

### 7.1 Soak (8F-2)

> **Superseded 2026-12-05 (owner):** replaced by the same-day verification checklist of the cutover runbook (`8F-2-cutover.md` §8) and same-day removal of the Express code (§10). Kept below for the record.

**7 days, counted only with active use.** A day counts when at least one item below was exercised through the ERP against Go that day, and every item has been exercised at least once before the soak ends. The owner does these:

- [ ] Invite a test admin (`+clerk_test`), accept the invitation, and see the account become active (webhook in Go).
- [ ] Resend an invitation to a pending admin.
- [ ] Change a scope (country → city, or the reverse) and the role (via assignment).
- [ ] Grant a permission, then revoke it (ordinary delegation); once through recovery as well.
- [ ] Work the setup queue: a new admin appears, is completed, and leaves the queue.
- [ ] Edit a profile (name or employee id).
- [ ] Set reviewer availability (own, and another admin's).
- [ ] Suspend, reinstate, deactivate and reactivate the test admin.
- [ ] Check after each action: the AuditLog entry exists, and Express's logs show no write to the four tables.

At the end: delete the test admin's Clerk user and rows (counted to zero), then open the follow-up that deletes the Express code.

---

## 8. Found, not fixed (so far)

Recorded per the brief, and **ported as they are**, except the four fix-during-port exceptions in §9 (#20, #25, #26, #27). Paths are relative to `DailyBread/apps/backend/src/`, except where marked `packages/` or `apps/erp/`.

1. **`lastSeenAt` bumps `updatedAt`:** `modules/admin/middleware/checkIsActive.ts:54-57` writes `lastSeenAt` on every request. Prisma `@updatedAt` also bumps `AdminUser.updatedAt`, which races `lockVersions` (`svc` 223-234) and `assertVersion` (660-668). The result is spurious `CONCURRENT_MODIFICATION` / `ACCOUNT_CHANGED` errors. ~~ADR-0002 §3.5 keeps the bump, throttled.~~ **Fixed in Go (2026-12-05):** Go's throttled write does not set `updatedAt`. This is a declared divergence from Express, which the cutover removes.
2. **Reviewer availability is an `AdminUser` writer outside identity management** (`admin.reviewerAvailability.service.ts:28-75`), with:
   - no lock;
   - no status check (a deactivated admin can be marked available);
   - a 404 code `NOT_FOUND` where identity routes use `USER_NOT_FOUND` (:38);
   - an out-of-scope existing target answered 403 `SCOPE_FORBIDDEN` (:87-100), which reveals that it exists.
3. **A missing body may give a 500:** `ctl` 86, 232, 261 destructure `req.body` without `?? {}`. The expected answer is a 400.
4. **`GET /delegable?page=abc`:** gives `NaN` and an empty page with `page: null` (`ctl` 145-146, `svc` 1211-1212).
5. **Create validation** (`svc` 263-310):
   - names are not type-checked;
   - an empty `middleName` is stored as `""`;
   - a `DUPLICATE_EMAIL` race relies on the generic P2002 mapping.
6. **Invite** (`svc` 356-402):
   - the Clerk invitation is created **before** the conditional DB transition, so a 409 `STATUS_CHANGED` leaves a live invitation;
   - authorisation runs outside the transaction with no actor lock;
   - the audit is fire-and-forget.
7. **Grants** (`svc` 480-495):
   - the order comes from `findMany` without `orderBy`;
   - a suspended target accepts permission edits;
   - the deactivated check comes after the policy check, so the error code depends on the order.
8. **`PATCH /:id/role`** has no deactivated-status check, unlike assignment and profile (`svc` 525-581).
9. **A role-less target accepts any scope** in `PATCH /:id/scopes` (`svc` 609).
10. **Suspend and reinstate** (`svc` 815-845):
    - the Clerk ban/unban happens before the conditional DB transition, so a 409 leaves Clerk and the DB out of step;
    - no `lockVersions`;
    - the suspension reason is stored in `deactivationReason`.
11. **Deactivate** (`svc` 894-922):
    - the Clerk delete is best-effort (suspend's ban is not);
    - pending Clerk invitations are not revoked, here or in reactivate (856-892);
    - the transition starts from a status read outside the transaction;
    - no actor lock.
12. **`GET /:id` returns the full row** (`svc` 1005-1011), including `externalAuthId`, `deactivationReason` and the availability columns.
13. **List** (`svc` 1078):
    - `orderBy createdAt desc` has no tiebreak, so paging is unstable on ties;
    - the list's search covers `employeeId`, but delegable's (1219-1224) does not;
    - `totalPages` is 0 when empty for the list and delegable, but 1 for setups (`admin.permissionSetup.service.ts:149`).
14. **Delegable loads every candidate into memory** before paging (`svc` 1226).
15. **The pool is ordered by `module` only** (`svc` 1090), so the order within a module is unspecified.
16. **`localeCompare` (ICU) ordering** (`svc` 1185) differs from bytewise order (e.g. `_` against `:`). It is a port hazard: Go reproduces the rule in code.
17. **The setup queue silently truncates at 500** (`MAX_PENDING`, `admin.permissionSetup.service.ts:79`).
18. **Existence leaks against the 404 invariant:**
    - `policy` 189-201 answers an out-of-scope existing target with 403 `SCOPE_FORBIDDEN`;
    - `SUPER_ADMIN_PROTECTED` is checked before scope;
    - the same pattern is in `assertCanAssignTo` (221-253).
19. **AuditLog has two insert-only writers** (Go and Express) until Express's other admin modules move.
20. **Webhook `user.deleted` audit** (`modules/integrations/clerk/webhooks/admin/admin.clerk.webhook.service.ts:199`):
    - it writes the **Clerk user id** into `AuditLog.adminUserId`, a foreign key to `AdminUser.id`. The insert should fail the FK, and the async audit queue then drops it, so the deactivation is probably never audited. To confirm in the dual run.
    - `entityId` is `null`, although the row id is knowable before the update.
21. **"cron will clean up"** (`admin.clerk.webhook.service.ts:218`): no such job exists. A failed Clerk delete of a refused sign-up is never retried.
22. **`unavailableUntil` never expires:** no job resets availability.
23. **The permission seed never reactivates a key** (`packages/database/src/seed/admin/permissions.seed.ts:8`: the update branch omits `isActive`).
24. **The role-permission seed never removes a pool entry** dropped from the data (`packages/database/src/seed/admin/role-permissions.seed.ts:23-27`). §4's sync fixes this by design (ADR-0002 §3.4); it is listed because it changes what a run of the seed does.
25. **Super-admin CLI email case:** the CLI does not normalise the email (`packages/database/src/commands/create-super-admin.ts:72-87, 234, 282`), while the app's create does (`svc` 276) and the webhook looks the email up normalised. A super admin created with a mixed-case address can never activate.
26. **Super-admin CLI invitations do not expire:** they omit `expiresInDays` and never set `invitationExpiresAt` (`create-super-admin.ts:167-187, 344-366`). They also do not revoke earlier pending invitations. The webhook's expiry guard therefore never applies to a CLI-created admin.
27. **Super-admin CLI resend applies to any non-active status** (`create-super-admin.ts:239-258`), including `suspended` and `deactivated`. It resets such a row to `invited` while keeping its grants, bypassing reactivation's rules (ADR-0002 §3.3). On a Clerk failure after the create, it deletes an audit row (376-378).
28. **The ERP has no handling for `MFA_REQUIRED`** (401) on sign-in. It is needed for the §2.5 launch gate, not for 8F.
29. **Derived state stored twice:** `AdminUser.isActive` duplicates `status` (written together by every transition), against the "derive state" invariant.
30. **An availability window may end before it starts:** `applyAvailabilityChange` (`services/admin.reviewerAvailability.service.ts` 28-75) stores `unavailableUntil` earlier than `unavailableFrom` without complaint (the controllers, e.g. `controllers/admin.reviewerAvailability.controller.ts` 13-27, parse each date alone). W13 and A1 both answer 200; found in 8F-2d, ported as is.

---

## 9. Decisions (review, 2026-12-05)

1. **System user:** moves into the Go catalog sync (§4).
2. **Fake Clerk for Express:** the explicit `CLERK_API_URL` option (default real Clerk, only the harness sets it), not a startup redirect (§3.2).
3. **MFA notice:** fixed text in the ERP invite dialog. "Remove the notice" is a line in ADR-0002 §2.5's launch checklist (§6).
4. **Soak:** ~~7 days, counted only with active use, with the checklist in §7.1.~~ Replaced 2026-12-05 by the same-day verification in `8F-2-cutover.md` §8 (automated live flows + ERP click-through), then same-day deletion of the Express code (§10).
5. **Dual-run databases:** the harness may create and drop its own `dualrun_*` databases (never the main dev database) and must verify by count that none remain.

**Fix-during-port exceptions.** Declared, tested, and expected by the dual-run harness as known divergences (each one a named rule in its expectations file, asserting Go's corrected result and Express's old one):

| § 8 | Fix in Go |
|---|---|
| #20 | The `user.deleted` audit writes `adminUserId = SYSTEM_USER_ID` (NULL where unseeded, as in 8E) and `entityId` = the deactivated row's id, so the entry is actually stored |
| #25 | `cmd/superadmin` lowercases and trims the email, as the app's create does |
| #26 | CLI invitations expire like the app's: 30 days, `invitationExpiresAt` set, other pending invitations for the address revoked |
| #27 | The CLI's resend applies only to `pending` and `invited`. A `suspended` or `deactivated` account is refused with a pointer to reinstate/reactivate, so its permissions are never revived |

Everything else in §8 stays found, not fixed, until after 8F.
