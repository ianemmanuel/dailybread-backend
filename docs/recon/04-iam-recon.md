# Stage 8A — IAM recon (read-only)

- **Date:** 2026-12-04
- **Scope:** the Express backend (`DailyBread/apps/backend`), `@repo/db` seeds and commands, `@repo/types`, the three Next.js apps, and the local ngrok inspector (for webhook delivery history). No code or data was changed.
- **Path shorthand:**

  | Shorthand | Path |
  |---|---|
  | `E/` | `DailyBread/apps/backend/src/` |
  | `DB/` | `DailyBread/packages/database/` |
  | `T/` | `DailyBread/packages/types/src/` |
  | `FE/` | `DailyBread/apps/` |

- **Target the findings are read against:**
  - Realms: admin, merchant, customer, and courier later. One Clerk instance each.
  - Tokens carry identity only; authorization is read from Postgres on every request.
  - Routes are secure by default.
  - Isolation has five layers: route, issuer/azp, active principal, policy, scoped data.
  - Webhooks are verified per realm (Svix) and land in an idempotency inbox.
  - Admins are invite-only.

---

## 1. Findings

### A. Express backend authentication

**Token verification** happens in one place for all four Clerk instances: `E/lib/clerk/verifyClerkJwt.ts`.
- It uses Clerk's *manual* verification path (`jsonwebtoken` + `jwks-rsa`), not `@clerk/express`, because one API trusts four instances.

| Check | How | Where |
|---|---|---|
| Issuer | **Exact string match** of `iss` against the four configured issuers. Env values are canonicalised (trailing `/` stripped) at load time. The matched issuer picks the realm (`app`). | `verifyClerkJwt.ts:115`, `E/env.ts` (`canonicalIssuer`), `E/lib/clerk/clerkProjects.ts` |
| Signature | JWKS per instance, chosen by `kid`. Keys are cached for 10 min, and key fetches are rate-limited to 10/min so a forged `kid` can't hammer Clerk. | `verifyClerkJwt.ts:59-68` |
| Algorithm | Pinned to `RS256`. | `verifyClerkJwt.ts:37` |
| exp / nbf | `jsonwebtoken` defaults. **No clock tolerance (0 s).** | `verifyWithKey`, `verifyClerkJwt.ts:78` |
| azp | Checked only **if** `CLERK_AUTHORIZED_PARTIES` is non-empty **and** the token carries `azp`. The setting is required when `NODE_ENV=production` (`env.ts`). It is **unset in the local `.env`**, so azp is not checked in development. | `verifyClerkJwt.ts:89-93`, `E/env.ts` (`CLERK_AUTHORIZED_PARTIES`) |
| Memoisation | One verification per request (WeakMap keyed by the request), shared by `identifyCaller` and the realm chain. | `E/lib/clerk/verifyRequestToken.ts` |
| Header parsing | `Authorization` must start with case-sensitive `"Bearer "`. An empty token counts as missing. | `E/lib/clerk/extractBearerToken.ts` |

**Middleware chain per audience.** The app-level order is in `E/bootstrap/app.ts`: request logger → CORS → helmet → cookies → `/health` and `/ready` → raw-body webhooks → JSON body parser → `identifyCaller` → rate limiters → `/api`.
- `identifyCaller` (`E/middleware/rateLimit/identifyCaller.ts`) verifies the token on a best-effort basis to choose the rate-limit key. It never refuses a request.

| Audience | Mount (`E/routes/index.ts`) | Chain |
|---|---|---|
| admin | `/api/admin` → `/v1` | `adminAuthChain` (`E/modules/admin/middleware/index.ts`): `verifyAdminToken` → `loadAdminUser` → `checkIsActive` → `buildScopeContext` → `loadPermissions`; then `requirePermission` / `requireAnyPermission` **per route** |
| merchant | `/api/merchant` → `/v1` | `merchantAuthChain` (`E/modules/merchant/middlewares/index.ts`): `verifyMerchantToken` → `loadMerchantContext`; then `requireMerchantState(...)` per router (§C) |
| merchant | `/api/meta` → `/v1` (countries, merchant-types) | `merchantAuthChain` only. No state gate, so a banned merchant passes (read-only reference data). |
| customer | `/api/customer` → `/v1` | **None at the mount.** `accountRouter` applies `customerAuthChain` (`verifyCustomerToken` → `loadCustomerContext`). The discovery routes apply `attachCustomerContext`, which attaches an identity when there is one and never refuses. Geo, catalog and marketing apply nothing. |
| courier | none | `CLERK_COURIER_*` is required in `env.ts` and its tokens verify, but no route accepts them. |
| — | `/api`, `/api/info` | Public service info. |
| — | `/webhooks/clerk/{admin,merchant,customer}`, `/webhooks/flutterwave` | Svix / HMAC signature (§E). |

- A generic `clerkAuthMiddleware` + `requireApp` exists in `E/middleware/auth/` but is **not used by any route**; it survives only in comments. Remove it.

**How principals are resolved.** Each case below is a fresh database read on every request, keyed by the token's `sub` against that realm's table (`externalAuthId @unique`):
- **Admin:** `AdminUser` with its role pool, grants and scope rows, in one Prisma query (`loadAdminUser.ts:27`). Missing → 401 `ADMIN_USER_NOT_FOUND`.
- **Merchant:** `MerchantUser` with its non-deleted `MerchantAccount`, plus the `MerchantApplication` when there is no account (`loadMerchantContext.ts`). Missing → **401** `MERCHANT_USER_NOT_FOUND`.
- **Customer:** `ConsumerAccount` (`loadCustomerContext.ts`). Missing → **503** `CUSTOMER_ACCOUNT_PENDING` ("still being set up").
- **Side effect:** `checkIsActive` writes `AdminUser.lastSeenAt` on **every** admin request, fire-and-forget (`checkIsActive.ts:55`).

**Where client-supplied ids are trusted for scoping.** Checked: the realm's own id (merchant account, customer, admin user) is always derived from the token, never from the request. Client ids are treated as follows:
- **Merchant:** `outletId`, `documentId` and `accountId` are looked up by id, then compared with the caller's `merchantId`:
  - `assertMerchantOwnsOutlet` (`E/modules/merchant/services/merchant.outlet.service.ts:176`) and `loadOwnedOutlet` (outlet documents) answer **404** for someone else's object.
  - `removePayoutAccount` (`E/modules/merchant/services/merchant.payout.service.ts:395`) answers **403 `FORBIDDEN`** for a foreign account, so an outsider can tell the id exists (finding S-10).
  - `decryptPayoutIdentifiers(accountId)` (`merchant.payout.service.ts:640`) takes **no owner parameter**. No route calls it today.
- **Customer:** address ids are checked against the caller (`assertOwned`, `E/modules/customer/services/customer.address.service.ts:272`, 404). Discovery with `addressId` requires a signed-in caller and filters by owner (`customer.discovery.service.ts`, 401 `AUTH_REQUIRED` / 404).
- **Admin:**
  - `countryRef`, `cityRef` and `merchantId` filters are layered **on top of** the admin's scope in the services I sampled. For example, `E/modules/admin/services/admin.outletInspection.service.ts:150` and `admin.discount.service.ts:166` both note "layered on top of the scope filter, never instead of it".
  - **Exception:** customer accounts (finding S-1).

**Error codes on authentication failures.**

| Status | Code | When |
|---|---|---|
| 401 | `MISSING_TOKEN` | Missing or malformed bearer header (all three `verify*Token`) |
| 401 | `INVALID_TOKEN` | Bad signature, issuer, expiry or azp, **or a token from another realm** |
| 401 | `ADMIN_USER_NOT_FOUND`, `MERCHANT_USER_NOT_FOUND`, `MISSING_CLERK_ID`, `MISSING_MERCHANT_CONTEXT`, `UNAUTHORIZED` | Verified token, no principal or context |
| 403 | `ACCOUNT_SUSPENDED`, `ACCOUNT_DEACTIVATED`, `ACCOUNT_NOT_ACTIVATED` | Admin status (`checkIsActive.ts`) |
| 403 | `MERCHANT_DELETED`, `MERCHANT_INACTIVE` | Merchant user flags |
| 403 | `INVALID_MERCHANT_STATE` | Lifecycle gate |
| 403 | `CUSTOMER_DELETED`, `CUSTOMER_SUSPENDED` (message = the suspension reason) | Customer status |
| 503 | `CUSTOMER_ACCOUNT_PENDING` | Verified customer with no row yet |
| 403 | `FORBIDDEN` | Missing permission (`requirePermission.ts`) |
| 403 | `SCOPE_FORBIDDEN` (62 sites), `FINANCE_SCOPE_FORBIDDEN`, `MARKETING_SCOPE_FORBIDDEN`, `TAX_SCOPE_FORBIDDEN` | Scope refusals inside services (most out-of-scope reads answer 404) |

The frontends branch on these codes: `FE/customer-app/lib/api/error-copy.ts`, `FE/customer-app/lib/data/account.ts:50`, `FE/merchant-dashboard/lib/merchant/guards.ts:29-32`.

### B. Admin authorization

**Model.** One admin has one role, many grants and one scope.
- **Role.** `AdminUser.roleId` points at one role. A role's permission pool is the **ceiling** of what it may be granted; it grants nothing by itself.
- **Seeded roles:** `super_admin`, `identity_admin`, `operations_admin`, `finance`, `merchant_ops`, `customer_care`, `courier_ops` (`T/enums/admin.ts`, `DB/src/seed/admin/data/roles.data.ts`).
- **Direct grants** (`AdminUserPermission`) are what an admin actually holds.
- **Effective permissions** = grants ∩ the role's current pool ∩ active permissions, and **nothing at all** unless the account is active with a valid scope (`E/lib/permissions/effective.ts:88`).
  - The same rule exists as a Prisma where-clause (`effectivelyHoldsWhere`) for "which admins hold X" queries: escalation targets, notifications, jobs.

**Permission catalog.** About 100 keys, named `module:submodule:action`, in `T/enums/admin.ts` (`AdminPermissions`).

| Area | Keys |
|---|---|
| merchants | 44 |
| finance | 16 |
| settings | 13 |
| admin_users | 11 |
| customers | 5 |
| couriers | 5 |
| marketing | 3 |
| audit_logs, orders | 1 each |

**How permissions are seeded.**
- `pnpm db:seed:admin` (`DB/src/seed/admin/index.ts`) runs in this order: roles and permissions (upsert), role pools (upsert, `role-permissions.data.ts`; super_admin = `ALL_PERMISSION_KEYS`), then grants every missing pool key to existing super admins (`sync-super-admin-permissions.seed.ts`), then action reasons.
- **Additive only.** A key removed from the catalog stays in the database `isActive` (`permissions.seed.ts` never deactivates anything), and a key removed from a pool stays in the pool.

**Scope** (GLOBAL / COUNTRY / CITY):
- Exactly **one** scope row per admin; the database enforces it (migration `admin_single_scope`). The shape rules are in `E/lib/permissions/single-scope.ts`.
- A CITY row's country is read from **the city**, never from the stored column or the request.
- Validation: `resolveAdminScope`. It fails closed to `NO_SCOPE` (and no permissions) when the scope is malformed, the admin has no role, the role doesn't allow that tier (`E/lib/permissions/scope-rules.ts`: super_admin GLOBAL only; identity_admin GLOBAL/COUNTRY; others any tier), or the scope's city is no longer ACTIVE.
- **Enforcement lives in each service**, which receives `adminScope` from the controller.
- **Known gap, stated in `scope-rules.ts:144`:** "Several modules still read only `countryIds`, which makes a CITY admin country-wide there". The Express code calls closing this "the geographic-scope phase". Finance refuses CITY admins for country configuration (`E/modules/finance/lib/scope.ts`).

**The chain** (A) loads the user, role pool, grants and scope rows in **one** query, then derives scope and permissions in memory.
- `route-manifest.test.ts` (`E/modules/admin/routes/v1/`) walks the **real** admin router and asserts:
  - every route has a permission gate, except a named allowlist of 6 routes that act only on the caller's own data (`SELF_SCOPED`: session, own notifications, own availability);
  - more than 250 routes, no duplicates;
  - admin-user routes use only `admin_users:*` / `audit_logs:*` keys.

  This is the Express precedent for Go's route-policy walker.

**Delegation and permission setup** (`E/modules/admin/lib/delegation/delegation-policy.ts`, pure and unit-tested):
- **Provisioning / lifecycle** (create, invite, role, scope, suspend, reinstate, deactivate, availability):
  - Gated by the matching `admin_users:*` key.
  - The actor must be GLOBAL or COUNTRY, and the target (and any scope it is given) must sit inside the actor's scope.
  - Never yourself; never a super_admin.
- **Ordinary delegation** (`admin_users:permissions:manage`): an actor may add or remove only keys they **effectively hold**, inside the target role's pool, for a role they may manage. "May manage" is decided by pools, not role names.
- **Recovery / bootstrap** (`admin_users:permissions:recover`): any key in the target's pool, held or not. It cannot reach roles whose pool contains the recovery key, so recovery cannot mint more recovery holders.
- **Permission setup queue:** one `AdminPermissionSetup` row per invited account (`admin.permissionSetup.service.ts`, `.lifecycle.ts`). It is updated in the same transaction as the write that causes it, using conditional transitions. Who sees a pending setup is derived live (`setup-audience.ts`: department, recovery and oversight lanes).
- **Routes:** `E/modules/admin/routes/v1/admin.user.routes.ts` (about 20 routes, one key each).

**Super-admin bootstrap** (`DB/src/commands/create-super-admin.ts`, `pnpm db:super-admin`):
- A CLI command, never an API.
- Steps: create `AdminUser` (pending) → grant every super_admin pool key → GLOBAL scope → audit row → Clerk invitation → status `invited`. The admin webhook activates the account on `user.created`.
- If the account exists but isn't activated, the command offers to resend.
- super_admin is never assignable in the app (`delegation-policy.ts`).

**Admin invitations** (`E/modules/admin/services/admin.user.service.ts:357`, `E/lib/clerk/clerkMetadata.ts:124`):
- Expire after 30 days (`INVITATION_EXPIRY_DAYS`), mirrored in `AdminUser.invitationExpiresAt`.
- `ignoreExisting` is set, and every other pending invitation for the same address is revoked.
- The invitation's `publicMetadata` carries `adminUserId`, `role`, `roleDisplayName` and display text. **Nothing reads it for authorization**, but `role` goes stale when the role changes.

**Escalation lockouts** (four-eyes workflow rules) apply in four review workflows: applications (`admin.merchant.service.ts`), compliance cases (`admin.merchant.compliance-case.service.ts`), appeals (`admin.merchant.appeal.service.ts`) and payout reviews (`admin.payoutReview.service.ts`).

| Code | Rule |
|---|---|
| `ESCALATED_BY_YOU` | You cannot claim something you escalated |
| `GLOBAL_CANNOT_CLAIM_ESCALATION` | Country-local escalation pools |
| `ESCALATION_RECEIVER_ONLY` | Only holders of `*:receive_escalation` |
| `NOT_ASSIGNED_REVIEWER`, `NOT_CLAIMED` | Act only on what you've claimed |
| `TERMINAL_ESCALATION` | |
| `REVIEWER_UNAVAILABLE` | Applications only |

These are **domain rules** of Merchant Management, Compliance and Finance, not IAM. IAM supplies "effectively holds X in scope Y" and the actor id.

### C. Merchant

**From request to merchant account.**
- Token `sub` → `MerchantUser.externalAuthId` → `MerchantUser.merchantAccount` (where `deletedAt` is null), using `MerchantAccount.userId String? @unique` (`DB/prisma/schema.prisma:1394`).
- **One login owns at most one merchant**, and there is no membership table.
- With no account yet, the `MerchantApplication` (by `userId`) gives the onboarding state.

**Onboarding states** (derived on every request, never stored; `deriveState` in `loadMerchantContext.ts`):
- With a merchant account: `ACTIVE`, or `SUSPENDED` if the account is suspended.
- Without one: `NOT_STARTED` (no application) → `DRAFT` → `PENDING_REVIEW` (SUBMITTED or UNDER_REVIEW) → `NEEDS_REVISION` / `REJECTED`.
- `BANNED` comes from the `MerchantUser.isBanned` flag, which short-circuits everything else.
- An APPROVED application with no account is logged as a data inconsistency.

**How states gate routes** (`E/modules/merchant/routes/v1/index.ts`):

| Routes | Allowed states |
|---|---|
| `/auth/session` | Every state, **including BANNED** (so the app can show the ban) |
| application, documents, outlets, cities, payouts | `NON_BANNED_STATES` |
| `/menu`, `/discounts`, `/profile`, `/account-documents` | `ACTIVE` only |
| `/api/meta` | No state gate |

SUSPENDED merchants pass the non-banned gate. What a suspended merchant may still change in outlets and payouts is decided inside those services; I didn't audit every one.

**ADR-0005** (`DailyBread/docs/architecture/adr/0005-module-ownership.md`):
- Modules are cut by capability.
- A merchant user's *identity* (Clerk link, ban state) belongs to **IAM**; the merchant *business* and its *membership rules* belong to **Merchant Management**.
- **Open:** merchant memberships. Today one login owns exactly one merchant; multi-brand or multi-country operators and outlet-scoped staff need a membership model. This is a product decision, and the ADR requires it before Go's Merchant module is designed (PROGRESS.md item 4, "deferred with IAM").

**Outlet-level access:** none. There is no staff concept; every merchant login is the owner of its merchant and sees all its outlets. Ownership checks are at merchant level (`outlet.merchantId === merchantId`).

### D. Customer

**Provisioning: webhook-only.**
- `user.created` → upsert `ConsumerAccount` by `externalAuthId` (`E/modules/integrations/clerk/webhooks/customer/customer.clerk.webhook.service.ts`).
- On an email collision with a **deleted** account, the old account is adopted, but only if Clerk reports the email **verified**. A collision with a live account is refused and retried.
- `user.updated` mirrors name, email and phone, and mirrors Clerk's `banned` flag onto ACTIVE ↔ SUSPENDED (deliberately not `locked`). An unknown id is treated as a create (self-healing for out-of-order delivery).
- **Gap:** with no row yet, a verified customer gets **503 `CUSTOMER_ACCOUNT_PENDING`** until the webhook lands. There is no first-request provisioning.

**Ownership checks:** addresses via `assertOwned` (404); markets by `citySlug` on the caller's own account; the `addressId` discovery input is checked against the owner. Everything under `/account` derives the account from the token.

**Public routes** (no identity needed; `E/modules/customer/routes/v1/`):

| File | Routes | Notes |
|---|---|---|
| `customer.marketing.routes.ts` | `GET /hero-promotion` | |
| `customer.geo.routes.ts` | `GET /geo/markets`, `GET /geo/cities/:citySlug` | |
| `customer.catalog.routes.ts` | `GET /catalog/cuisines`, `/catalog/cuisines/:slug` | |
| `customer.discovery.routes.ts` | `GET /discovery/serviceability`, `/discovery/outlets`, `/discovery/cities/:citySlug/outlets`, `/discovery/meals`, `/discovery/cities/:citySlug/meals`, `/outlets/:outletId`, `/meals/:mealId`, `POST /cart/price` | Attaches the customer if present; an invalid token falls back to anonymous (`resolveOptionalCustomerToken`) |
| `customer.account.routes.ts` | `GET /auth/session`, `PATCH /me`, `POST/PATCH/DELETE /addresses…`, `PUT /markets/:citySlug` | **Requires an account** (`customerAuthChain`) |

**Admin side of customers:** `GET/POST /api/admin/v1/customers/:customerId[/suspend|/reinstate]` (`admin.customer.routes.ts`) **ignore admin scope** (finding S-1).
- Suspending revokes the customer's Clerk sessions through `ClerkCustomerStateService.banUser`, which is optional; the service says so when the key is unset.

### E. Clerk webhooks

**Endpoints** (`E/modules/integrations/clerk/webhooks/index.ts`, mounted in `E/bootstrap/app.ts` before `express.json` with `express.raw`): `POST /webhooks/clerk/admin`, `/webhooks/clerk/merchant`, `/webhooks/clerk/customer`. Each has its own controller, service and secret.

**Signature verification:**
- The `svix` library's `Webhook.verify` runs over the raw body and the `svix-id`, `svix-timestamp` and `svix-signature` headers (`shared/clerk.webhook.utils.ts`). Svix rejects timestamps outside its tolerance window, which limits replays.
- Secrets: `CLERK_ADMIN_WEBHOOK_SECRET` and `CLERK_MERCHANT_WEBHOOK_SECRET` are required in `env.ts`; the customer secret is optional, and that handler throws per event when it's missing.

**Responses:**
- 200 `{received:true}` for anything handled, including no-ops.
- **Every failure answers 400**: a bad signature and a processing error alike. A 400 on a bad signature makes Svix retry something that will never succeed; a 5xx would better separate "retry" from "reject".

**Idempotency: no inbox.** `svix-id` is neither stored nor deduplicated. Handlers try to be idempotent by construction instead:

| Realm | How |
|---|---|
| Admin | Activation `updateMany … where status=invited AND externalAuthId IS NULL` |
| Merchant, customer | `upsert` on `externalAuthId` with `update:{}` |
| Customer delete | Conditional soft-delete |

**Events handled:**

| Realm | `user.created` | `user.updated` | `user.deleted` |
|---|---|---|---|
| admin (`admin.clerk.webhook.service.ts`) | Bind by **normalised email** to an `AdminUser` that is `invited` and not expired. Otherwise **delete the Clerk user** and write a security audit record: unauthorised sign-up, ineligible status, or expired invitation. | ignored | Active or suspended → `deactivated`, `externalAuthId` cleared. Invited or pending accounts are untouched. |
| merchant (`merchant.clerk.webhook.service.ts`) | Upsert `MerchantUser {externalAuthId, email}` | **ignored** (email changes and Clerk bans are not mirrored) | `isActive=false` only, **not** `isDeleted` |
| customer | Upsert, or adopt a deleted account (verified email only) | Name, email, phone; `banned` ↔ SUSPENDED | Soft delete (`DELETED`, `deletedAt`) |

**Ordering assumptions:**
- None are enforced. There's no event-timestamp or version check, so an older `user.updated` delivered late overwrites newer customer data.
- Only the customer handler tolerates `user.updated` arriving before `user.created`.
- The admin path assumes `user.created` arrives while the account is still `invited`; if it arrives after the invitation expires, the Clerk user is deleted.

**Defects:**
- **Admin email binding doesn't check verification.** Admin `user.created` binds by email **without** checking that Clerk verified it (`isPrimaryEmailVerified` exists and the customer path uses it). It relies on Clerk's instance configuration: invitation-only sign-up and verification of the email (S-4).
- **Wrong id in an audit record.** Admin `user.deleted` writes `clerkUserId` into the audit record's `adminUserId` (`admin.clerk.webhook.service.ts`, "best we can do"), even though the `AdminUser` id was available before the update.
- **A cleanup job that doesn't exist.** `safeDeleteClerkUser` logs "cron will clean up" on failure, but no job does this (`E/jobs/` has audit-archive and merchant jobs only). An unauthorised admin-instance Clerk user can therefore persist. It can't act: `loadAdminUser` refuses it.
- **Merchant re-sign-up lockout.**
  1. Clerk deletes the user; the row gets `isActive=false`.
  2. The same person signs up again with a new `sub`. The upsert tries to create, collides on `MerchantUser.email @unique` (`schema.prisma:1376`), and returns 400.
  3. Svix retries until it gives up, and the person is permanently `MERCHANT_USER_NOT_FOUND` (S-5).

**The pending "merchant webhook change" (PROGRESS.md items 2 and 35).** After the Vendor → Merchant rename (ADR-0001), the merchant Clerk app kept delivering to `/webhooks/clerk/vendor`, which Express no longer serves. ngrok's request log shows:

```
2026-12-03T23:06:35+03:00 POST /webhooks/clerk/vendor 404
2026-12-03T23:18:51+03:00 POST /webhooks/clerk/vendor 404
2026-12-04T01:30:31+03:00 POST /webhooks/clerk/vendor 404   (x2)
2026-12-04T01:36:27+03:00 POST /webhooks/clerk/vendor 502   (Express was down)
2026-12-04T01:41:50+03:00 POST /webhooks/clerk/merchant 200  <- endpoint fixed in Clerk
```

- Meanwhile, the merchant dashboard polled `GET /api/merchant/v1/auth/session` **26 times in 75 s** with a valid token, getting 401 each time (gateway log), and the sign-up looked stuck.
- **Nothing alerted.** The 404s appeared only as warn-level access-log lines among ordinary traffic. The admin and customer endpoints kept returning 200, so nothing looked broken overall.
- It was caught only because a person signed up and watched the result.

**How the Go design prevents this class of failure** (recommended; each item is cheap):
1. **Webhook-path 404s are errors, not noise.** Go's JSON 404 handler logs any unmatched `POST /webhooks/*` at **error** level, with the path and the `svix-id`. In production that log line alerts. An unknown realm path is always a misconfiguration.
2. **First-request provisioning**, recommended in §4 Q2, removes the dependency: a lost or misrouted `user.created` costs nothing, because the first verified request provisions the principal. Every principal created that way also increments `iam_principal_provisioned_without_webhook{realm}` and logs a warning. A non-zero count means webhooks aren't arriving, which detects the 404 class even when nobody watches the logs.
3. **A webhook inbox with a health view.** Every verified delivery is stored once (`svix-id` unique; realm, type, received/processed/failed, error) and processed from the inbox. A per-realm view, `GET /api/admin/v1/iam/webhooks/health` with an ERP tile, shows the last event received, the last processed, failures in the last 24 h, and the oldest unprocessed event.
   - Alert rule: **a realm with sign-ups (from item 2) but no webhook in N hours**, or any failed or stuck inbox row.
   - A "check" button in the ERP explains how to use Clerk's "Send test event" for each realm.
4. **The configured realms are logged at startup.** Go logs which realm paths it serves (`/webhooks/clerk/{admin,merchant,customer}`) and whether each realm's signing secret is set. Missing secrets fail startup in production.
   - The endpoint URL lives in Clerk's dashboard, and as far as I found, Clerk's Backend API offers no reliable way to list a Clerk-managed Svix endpoint. So the startup check covers our side, and items 1–3 cover Clerk's.
5. **Renames keep the old path for one release.** Renaming a webhook path ships with an alias that serves both paths and logs every hit on the old one, and the cutover checklist (ADR-0004 / PROGRESS) includes "Clerk endpoint updated and a test event received with 200".

### F. Frontends

| | customer-app (:3003) | erp (:3002) | merchant-dashboard (:3000) |
|---|---|---|---|
| Clerk middleware | `FE/customer-app/proxy.ts`: `clerkMiddleware`, protects only `/account(.*)` | `FE/erp/proxy.ts`: protects everything except `/sign-in`, `/sign-up` | `FE/merchant-dashboard/proxy.ts`: protects `/`, `/dashboard`, `/onboarding`, `/application`; `/api/*` handlers are not protected by the middleware (the backend refuses them) |
| Keys | `NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY` and `CLERK_SECRET_KEY` of the **customer** instance | the admin instance's | the merchant instance's |
| Authorized parties | Not configured in any frontend middleware. The backend's azp check depends on `CLERK_AUTHORIZED_PARTIES` (A). | same | same |
| Token to the API | Server-side `auth().getToken()`, then `Authorization: Bearer` (`lib/api/server.ts:93`). Also sends `x-db-internal-key` + `x-db-client-ip` for rate-limit attribution (`lib/api/forwarding*.ts`). | Server components and `app/api/*` route handlers forward the token (`lib/api/index.ts:36`, `lib/api/proxy.ts:30`, `lib/auth/session.ts:30`) | Server-side (`lib/api/server.ts:64`) |
| Backend URL | `BACKEND_API_URL` (server-only), now the gateway `:8080` | same | same |

- **No Clerk metadata or custom claims are used for any authorization decision.** Searched for `publicMetadata`, `privateMetadata`, `unsafeMetadata`, `sessionClaims`, `has({`, `orgRole` and `orgPermission` across all three apps: zero hits.
- **No frontend touches the database** (`@repo/db` is not a dependency of any app).
- **Frontend-only guards:**
  - The ERP hides actions by permission (for example `components/dashboard/sidebar/SidebarNav.tsx`, `components/merchants/*Actions.tsx`, `components/marketing/HeroPromotionActions.tsx`).
  - The merchant dashboard redirects by lifecycle state (`lib/merchant/guards.ts`: `requireSetupAccess`, `requireOperationalAccess`).
  - Every one I traced has a backend counterpart: `requirePermission` on each admin route (manifest test), and `requireMerchantState` on merchant routers. **I found no permission or state rule that exists only in a frontend.** I didn't trace every ERP button.

### G. Gaps

- **Cross-realm reach: none found.**
  - Every chain checks the realm the issuer maps to (`verified.app !== "<realm>"` → 401 `INVALID_TOKEN`). The optional customer resolver ignores tokens from other realms.
  - Courier tokens verify, but no route accepts them.
  - The `/api/meta` routes belong to the merchant realm (merchant chain).
- **Authorization only in the frontend: none found** (F).
- **Permission checks missing scope:**
  1. **Admin customer actions** (`E/modules/admin/services/admin.customer.service.ts:88-138`): get, suspend and reinstate take no scope. Any admin with `customers:profiles:read` or `customers:accounts:suspend` reaches **every country's** customers (S-1).
  2. **CITY-tier admins behave as country-wide** in modules that read only `countryIds` (stated in `scope-rules.ts:144`). For example, discount and outlet-inspection lists filter by `countryId in scope.countryIds` (S-2).
  3. `finance.readiness.service.ts` takes a `countryId` with no scope, but its callers (`admin.country.service` readiness setters) pass `adminScope` and check it first. **Not a gap**; recorded so the Go port keeps the check at the caller.
- **Queries not scoped:** `decryptPayoutIdentifiers(accountId)` has no owner parameter. It's latent, because no route calls it (S-11).
- **Recurring bug class (Express-specific).** Prisma where-objects built with spreads silently drop a scope key when two clauses set the same key. The code comments call it "recurring bug class #2" (`effective.ts:103`, `admin.discount.service.ts:161`). Go's hand-written SQL with explicit `AND` removes this class, but scoped queries still need tests.

---

## 2. Capability decisions for the Go IAM module

| Capability (today, file) | Decision | Reason |
|---|---|---|
| Manual multi-instance JWT verification: exact issuer, RS256 pinned, JWKS by `kid`, cached and rate-limited (`E/lib/clerk/verifyClerkJwt.ts`) | **KEEP** | Correct and minimal. Go: one verifier per realm, so the issuer *is* the realm and no realm lookup is needed. |
| azp check only when configured and present | **IMPROVE** | Required in every environment (dev lists localhost origins). Reject a missing `azp` for the browser realms (admin, merchant, customer); revisit when courier/native arrives. Add **5 s leeway** for exp/nbf. |
| Realm check by issuer inside each chain | **KEEP** (moves into the per-group Authenticator) | It's layer 2 of the five. |
| Per-request principal load from Postgres; the token carries identity only | **KEEP** | The core principle. One query per request, as Express does. |
| `lastSeenAt` write on every admin request (`checkIsActive.ts:55`) | **IMPROVE** | Throttle (at most once per N minutes, conditional `UPDATE … WHERE lastSeenAt < now()-N`) and set `updatedAt` (Go rule 7). |
| Admin effective-permission rule (`effective.ts`) and single-scope rule (`single-scope.ts`, `scope-rules.ts`) | **KEEP** (port verbatim, with the same tests) | Well-reasoned and fails closed. |
| `effectivelyHoldsWhere` (Prisma) | **KEEP** as a SQL fragment or view-like query in IAM's store, exposed as `iam.AdminsHolding(key, scope)` | Other modules (escalation targets, notifications) must ask IAM, not query its tables (Go rule 1). |
| `requirePermission` per route + the manifest test | **KEEP** | Go: the route policy becomes `auth.Required` plus a permission gate. Extend the policy walker to require a permission (or a `SelfScoped` reason) on every admin route, like `SELF_SCOPED`. |
| Scope enforcement scattered across services, CITY gaps | **IMPROVE** | IAM exports one `Scope` type with `Covers(countryID, cityID)` and SQL helpers. Every Go module filters through it, so CITY is honoured from the first ported module. |
| Delegation policy, permission-setup queue, recovery key (`lib/delegation/*`, `admin.permissionSetup.*`) | **KEEP** (port, with tests) | Pure, already reviewed. Belongs to IAM. |
| Escalation lockouts (`ESCALATED_BY_YOU` …) | **KEEP, not IAM** | Domain rules of the review workflows (Merchant Management, Compliance, Finance). IAM provides `EffectivelyHolds` and the actor id. |
| Permission catalog in `@repo/types` + additive seeds | **IMPROVE** | Go owns the catalog (one Go source of truth, also exported for the ERP). Seeding is a **declarative sync**: keys removed from the catalog become `isActive=false`, and pool entries removed from data are deleted, in a reviewed migration or seed with a diff. |
| Super-admin bootstrap CLI (`DB/src/commands/create-super-admin.ts`) | **KEEP** (port to `cmd/iam` or `task iam:super-admin`) | Never an API. Keep "resend if not activated". |
| Invitation `publicMetadata.role` | **REMOVE** (keep `adminUserId` only) | Goes stale when the role changes; never used for authorization. |
| Admin activation by `user.created`, email bind, delete unauthorised users | **IMPROVE** | Require the Clerk-verified email. Also activate on the first verified request (Q2). Replace the non-existent "cron will clean up" with an inbox retry. |
| Merchant `user.created` upsert, `user.deleted` → `isActive=false` | **IMPROVE** | Handle re-sign-up (same email, new `sub`) by an explicit, verified-email adoption like the customer path. `user.deleted` sets `isDeleted`. Mirror Clerk bans and email changes (`user.updated`). |
| Customer webhook (adoption on verified email, ban mirroring) | **KEEP**, plus ordering protection | Best of the three. Add an event-time guard (ignore an update older than the last applied one). |
| No webhook inbox; 400 on every failure | **NEW** (inbox) + **IMPROVE** (status codes) | Store `svix-id` once and process from the inbox. 401 on a bad signature, 200 on handled or duplicate, 5xx on transient failures (Svix retries those). Health view and alerts (§E). |
| Webhook-only provisioning (503 `CUSTOMER_ACCOUNT_PENDING`, 401 `MERCHANT_USER_NOT_FOUND`) | **NEW**: first-request provisioning | §4 Q2. |
| Generic `clerkAuthMiddleware` + `requireApp` (`E/middleware/auth/`) | **REMOVE** | Unused; superseded by the realm chains. |
| `identifyCaller` best-effort verification for rate-limit keys | **KEEP** (later, with the Go rate limiter) | It reuses the request's single verification. |
| Session endpoints: `GET /api/{admin,merchant,customer}/v1/auth/session` | **KEEP** (the first IAM routes to port) | The frontends' gate. Response shapes must match exactly (Go ADR-0001 rule 4). |
| Admin MFA | **NEW** | §4 Q4. |
| Customer realm in Express's `ConsumerAccount` handling | **KEEP** the table, **IMPROVE** ownership | The *identity* part (Clerk link, status sync) is IAM's per ADR-0005; the profile and addresses belong to the Customer module. |
| Courier realm | **NEW** (later) | Same pattern; no routes until the Courier module exists. |

---

## 3. Security findings, ranked

| # | Severity | Finding | Evidence | Fix in Go |
|---|---|---|---|---|
| S-1 | **High** | **Admin customer actions ignore geographic scope.** A COUNTRY- or CITY-scoped admin holding `customers:profiles:read` or `customers:accounts:suspend` can read, suspend (which revokes Clerk sessions) and reinstate any customer in any country. | `E/modules/admin/services/admin.customer.service.ts:88-138` (no scope parameter), `admin.customer.routes.ts:30-42` | Scope by `ConsumerAccount.countryId`. A customer with no country is reachable only by GLOBAL admins. Out of scope → 404. Consider a quick Express fix before the port. |
| S-2 | **Medium** | **CITY-tier admins act country-wide** in modules that read only `countryIds`. This is acknowledged in the code. | `E/lib/permissions/scope-rules.ts:144`; e.g. `admin.discount.service.ts:166`, `admin.outletInspection.service.ts:148` | IAM's `Scope.Covers` is used by every Go module; no `countryIds`-only filters. |
| S-3 | **Medium** | **No MFA for admins anywhere in code.** No `fva` (factor verification age) check, no reverification. Whether the Clerk admin instance requires MFA can't be seen from code. | Searches for `mfa`, `twoFactor`, `fva`, `reverif`, `totp` across backend, ERP and packages: no hits | Require MFA in the Clerk admin instance, **and** have Go refuse admin tokens whose second factor isn't verified. |
| S-4 | **Medium** (Low if the Clerk admin instance is invitation-only with email verification) | **Admin activation binds by email without checking that Clerk verified it.** Whoever creates a Clerk admin-instance user with an invited address first gets that admin account. | `admin.clerk.webhook.service.ts` `handleUserCreated` (no `isPrimaryEmailVerified`) | Require the verified primary email (from the payload, or Clerk's API on first-request activation). Confirm the admin instance is in Restricted (invitation-only) mode. |
| S-5 | **Medium** (availability) | **Merchant re-sign-up after a Clerk deletion is a permanent lockout.** `user.created` collides on `MerchantUser.email @unique`, returns 400, and Svix retries until it gives up; the user stays `MERCHANT_USER_NOT_FOUND`. | `merchant.clerk.webhook.service.ts` (upsert by `externalAuthId` only), `schema.prisma:1376` | Explicit verified-email adoption of an inactive or deleted row, like the customer path. Plus first-request provisioning. |
| S-6 | **Medium** (operational) | **Silent webhook failure.** The merchant endpoint 404'd for hours with no alert (§E). With webhook-only provisioning, a broken endpoint blocks every new merchant or customer. | ngrok log in §E; the gateway log shows 26×401 | §E items 1–5. |
| S-7 | **Low** | **azp is not enforced in development, or when a token has no `azp`.** It is required only in production. | `verifyClerkJwt.ts:89`, local `.env` has no `CLERK_AUTHORIZED_PARTIES` | Required in every environment; missing `azp` rejected for browser realms. |
| S-8 | **Low** | **Webhooks have no dedupe or ordering guard.** A late `user.updated` can overwrite newer customer data, including ban status. | `customer.clerk.webhook.service.ts` `handleCustomerUserUpdated` | Inbox (`svix-id` unique) plus an event-time guard. |
| S-9 | **Low** | **Failed deletion of an unauthorised admin-instance Clerk user is never retried.** The log says "cron will clean up", but no such job exists. Mitigated: such users can't act (`loadAdminUser` → 401). | `admin.clerk.webhook.service.ts` `safeDeleteClerkUser`; `E/jobs/` | The inbox retries the deletion as a step. |
| S-10 | **Low** | **Foreign payout account → 403, not 404**, so an outsider can tell the id exists. This contradicts the 404 rule in the workspace `CLAUDE.md`. | `merchant.payout.service.ts:397` | 404 in Go. |
| S-11 | **Low** (latent) | **`decryptPayoutIdentifiers` takes an account id with no owner or scope.** No route calls it today. | `merchant.payout.service.ts:639` | Go signature requires the owning merchant or an admin scope. |
| S-12 | **Info** | Admin `user.deleted` audits with `clerkUserId` as `adminUserId`; the invitation's `publicMetadata.role` goes stale; `lastSeenAt` is written on every admin request; there's no clock leeway; generic auth middleware is dead code; a banned merchant can read `/api/meta` reference data. | See §1 | §2 table. |

---

## 4. Answers informing the open decisions

### Q1. Merchant memberships: now or later?

**Recommendation: later as a feature, but shaped now so it's cheap to add.**
- **Today:** `MerchantAccount.userId @unique`, one login per merchant, no staff and no outlet-level access (§C). Nothing in the code or data needs memberships yet; ADR-0005 makes it a product decision.
- **What IAM should do now:**
  - The merchant principal is the **`MerchantUser` only** (identity, ban, active).
  - IAM never resolves a `MerchantAccount`. Merchant Management answers "which merchant(s) may this user act for, with what role" behind its own contract: `merchant.ActingContext(userID)`. Today that contract reads `MerchantAccount.userId`.
  - Routes that act on a merchant take the merchant from that contract, never from the client.
  - Then adding a `MerchantMembership` table later (owner, staff, outlet scope) changes one module's internals and no route or frontend contract.
- **Do it now only if** multi-brand operators or outlet staff are on the roadmap before the Merchant module is ported. The schema change is small, but it touches every ownership check (`outlet.merchantId === merchantId` becomes membership-aware).

### Q2. Webhook + first-request provisioning, or webhook-only?

**Recommendation: both, for all three realms. Webhooks keep handling updates and deletions.**
- **Evidence:**
  - The merchant endpoint 404'd for hours (§E).
  - The dashboard polled 26 times in 75 s and looked stuck.
  - Customers get a designed-in 503 `CUSTOMER_ACCOUNT_PENDING`.
  - A merchant re-sign-up can lock a user out for good (S-5).

  Webhook-only provisioning makes every Clerk-to-backend delivery problem a user-facing outage.
- **First-request provisioning is safe if:**
  - It runs only after full token verification for that realm.
  - Its data comes from **Clerk's Backend API** (`GET /users/{sub}`): primary email and its verification status. Never from token claims or the request.
  - It's an idempotent upsert on `externalAuthId`, using the **same function** the webhook calls, so the two paths can't diverge.
  - It increments `provisioned_without_webhook{realm}` (§E item 2).
- **Admin realm:** first-request **activation** only, never creation. The account must already exist as `invited` and unexpired, the Clerk-verified email must match, and the update is conditional (`status='invited' AND externalAuthId IS NULL`). Otherwise 401, and the Clerk user is queued for deletion. This keeps admins invite-only and removes the stranded-invitee case.
- **Cost:** one Clerk API call per realm user, once, at first sight. Clerk rate limits are irrelevant at that volume.

### Q3. Per-realm principal tables, or a central identity table?

**Recommendation: keep per-realm principal tables. Add no central identity table.**
- **Each realm is a separate Clerk instance**, so one person has a **different `sub` in each**. A central table could only link realms by email, which is exactly the weak link S-4 warns against, and nothing needs it: no feature lets one login act in two realms.
- **The tables already exist** with `externalAuthId @unique`: `AdminUser`, `MerchantUser`, `ConsumerAccount`. Physical names are frozen (backend `CLAUDE.md` rule 5), so re-homing them costs a migration for no gain.
- **What IAM adds instead:**
  - One Go `Principal{Realm, ID, ExternalAuthID, Status}` produced by each realm's resolver.
  - One `iam_webhook_inbox` table shared by all realms. It's new, so its name follows the snake_case decision (still to be made).
  - IAM owns the *identity* columns and their writes, per ADR-0005: `MerchantUser`, the identity part of `ConsumerAccount`, and `AdminUser` with its role, grant, scope and setup tables.
  - Profile data (customer addresses, merchant business) stays with the Customer and Merchant modules.
  - Record this in `docs/table-ownership.md` when IAM lands. Note: `ConsumerAccount` mixes identity (`externalAuthId`, `email`, `status`) and profile (`fullName`, `phone`, `countryId`). Pick one owner, most likely IAM, with Customer reading through IAM's contract, or split the table later.

### Q4. Admin MFA status in Clerk

**Not determinable from the code: nothing enforces or checks MFA** (S-3).
- Whether the Clerk admin instance has "require multi-factor" turned on is a dashboard setting you'll need to check: Clerk dashboard → admin application → *User & authentication → Multi-factor*. Also check *Restricted mode* (invitation-only sign-ups), which S-4 depends on.
- **Recommendation:**
  1. Turn on required MFA (TOTP or passkeys; not SMS-only) and invitation-only mode for the admin instance. Leave the merchant and customer instances as product decides.
  2. **Defence in depth in Go:** the admin Authenticator rejects a token whose second factor isn't verified. Clerk session tokens carry `fva` (factor verification age, in minutes, for the first and second factor; -1 when not verified). Confirm the claim's exact format against Clerk's current session-token docs when building it.
  3. For destructive admin actions (deactivate an admin, recovery grants, payout verification), consider Clerk's *reverification* (a recent second factor, e.g. `fva[1] <= 10`) as a per-route policy option later.

---

## 5. Not covered and why

- **Every ERP action button against its backend gate.** I traced the components named in §F; the admin manifest test makes an ungated admin route impossible, which bounds the risk.
- **Which writes a SUSPENDED merchant may still make** in the outlet and payout services. They sit behind the non-banned gate, and the decision is inside each service. Audit this when those services are ported.
- **Clerk dashboard settings** (MFA, restricted mode, session lifetime, allowed origins) aren't visible from the repository.

---

## 6. Follow-ups after review (2026-12-04)

- **S-1 is resolved by policy, not by the Express fix.** Branch `fix/admin-customer-scope` (scoping by `ConsumerAccount.countryId` and markets) was closed without merging. The policy for the customer-admin port, recorded in Go ADR-0002 §2.7:
  - Customer identity is **global**; IAM holds no geographic attribute for a customer. Country belongs to orders and deliveries, so future cross-country ordering needs no IAM change.
  - An admin **views** a customer when the customer has a connection in the admin's scope (a market or address; later orders), or through an **audited exact-match lookup** by email or phone.
  - Account-level **suspend and reinstate need GLOBAL scope.**
  - A suspension **revokes the customer's Clerk sessions.**
  - Until the port, Express's admin customer routes are unchanged (unscoped), as its rulebook records.
- **S-4:** fixed in Express (admin `user.created` requires a Clerk-verified email); the admin webhook moves to Go with 8F.
- **Table naming:** quoted PascalCase tables and camelCase columns are permanent for all tables (ADR-0002 §3.6).

### Data points from 8D (2026-12-04)

- **`azp` on real tokens:** a pass-through probe between the gateway and Express logged every bearer token the three apps sent while the product owner signed in and used each app: 22 tokens (ERP 18, merchant 2, customer 2), from server components (ERP and merchant layouts and pages, the customer account data) and from route handlers called by the browser (ERP notification polling, merchant onboarding lookups). **Every one carried `azp`, equal to its app's origin** (`http://localhost:3002`, `:3000`, `:3003`). No app calls the backend from the browser; every token is fetched by `auth().getToken()` on the Next.js server and is the browser session's token. Not exercised: a customer-app route handler (same `getToken()` path). The Go rule (azp required for browser realms) stands.
- **Merchant webhook 400:** one `POST /webhooks/clerk/merchant` at 02:07 (2026-12-04) got 400 from Express, after the Clerk endpoint URL was fixed. To investigate in 8E: probably S-5 or an event type the handler does not accept.
