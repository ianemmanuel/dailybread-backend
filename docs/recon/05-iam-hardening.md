# Recon 05: IAM hardening (analysis only)

**Date:** 2026-12-07. **Status (same day):** every FIX NOW code item is done (PR A Go #36, PR B Go #37 + DailyBread #73, PR C Go #38); the operator checklist (item 8) is the owner's. **Scope:** the Go IAM as cut over in 8F-2 (Go #33, verified per `docs/plans/8F-2-cutover.md` §11), checked against OWASP ASVS 4.0 (V1.4 access-control architecture, V2 authentication, V3 session management, V4 access control, V7 logging, V11 business logic) and common enterprise admin practice. **No code changed.** Sources: ADR-0002, `docs/plans/8F-plan.md` §8, `iam/internal/**`, `platform/httpx`, and Express's `config/rateLimit.ts` and `jobs/audit-archive.job.ts`.

**Verdicts:**
- **FIX NOW**: a real hole, or a cheap quick win.
- **LATER**: an enterprise feature that matters only once there are several admins (today there is one bootstrap super admin plus the system user).

## 1. Gap analysis

| Area | What Go does today | Gap |
|---|---|---|
| **Least privilege** (ASVS V4.1.3, 1.4) | One role, explicit grants ∩ the role's active pool, one scope. Evaluated from the database on every request, never from claims. Secure-by-default route policies (`TestEveryRouteHasAnExplicitPolicy`, `TestEveryAdminRouteHasAPermission`). | **Met.** `super_admin` holds the whole pool by design. |
| **Deny by default, 404 for out of scope** (V4.2.1, workspace invariant) | Scope filtering is in SQL for the reads. | **Open.** Writes and reviewer availability answer an out-of-scope existing target with **403 `SCOPE_FORBIDDEN`** and check `SUPER_ADMIN_PROTECTED` before scope, which reveals that the account exists (§8 #18, #2). `GET /users/:id` returns `externalAuthId`, the Clerk user id, which the ERP never reads (#12). |
| **Separation of duties** for sensitive grants | No self-management (`SELF_ACTION_FORBIDDEN`). Grants stay within the grantor's pool and scope (delegation policy). | **No four-eyes approval:** one admin holding `permissions:manage` grants alone. LATER. |
| **Time-limited elevated access** | Grants are permanent until revoked. | **No expiry or JIT access.** LATER. |
| **Access reviews** | The setup queue covers *new* placements only. | **No periodic review** and no exportable who-holds-what report. LATER. |
| **Break-glass** | `task superadmin` bootstraps a super admin (needs database and Clerk secret access). | **Super admins cannot be suspended or deactivated through the API** (`SUPER_ADMIN_PROTECTED`). A compromised super admin can be stopped only by a Clerk dashboard ban plus a hand-written SQL status change. No runbook or tool exists. FIX NOW. |
| **Revocation on suspend/deactivate** (V3.3, V3.3.4) | **Immediate at application level.** Every request re-reads `AdminUser.status`, in Go (`admin.Resolver`) and in Express (`checkIsActive`), so a suspended or deactivated admin is refused on the next request, whatever their token. Suspend bans in Clerk, which revokes the Clerk sessions. Deactivate deletes the Clerk user and clears `externalAuthId`. | (a) **Suspend calls Clerk *before* the database** (#10): if Clerk is down, the suspension fails (502) and the admin stays **active**. An urgent lockout depends on a third party. (b) **Deactivate's Clerk delete is best-effort and never retried** (#11): the database still blocks the user, but the Clerk user and its sessions survive. (c) Deactivate does not revoke pending invitations (#11); the webhook refuses them later, so this is low risk. FIX NOW (a, b). |
| **MFA** (V2.2, ASVS L2 for admins) | Enforcement is built and off by default (`IAM_ADMIN_REQUIRE_MFA`, 401 `MFA_REQUIRED`). | **Off.** This is the ADR-0002 §2.5 launch gate: before a second admin or launch, whichever comes first. The ERP handling (#28) is part of the same gate. LATER (gated, already tracked). This is the largest single risk until the gate fires. |
| **Token and session** (V3.5) | RS256 only, known `kid`, `azp` required, 5 s leeway, per-realm issuer/JWKS. The isolation matrix runs in CI. Clerk owns session lifetime. | **Met.** |
| **Audit** (V7.1-7.3) | Every Go identity write audits **in its own transaction** (better than Express's fire-and-forget). Refused admin sign-ups write security audits. Logs carry `correlationId`. | **No tamper evidence:** the app's database role can `UPDATE`/`DELETE` `AuditLog`. **No export.** Express's archive job would delete rows older than 730 days (it is not scheduled). Authorization refusals (403) are logged, not audited. **No alerting** on security audits. LATER. |
| **Rate limiting** (V11.1.4, V2.2.1) | **None in Go**, and none in Caddy. | **Regression from the port.** Express charges every `/api` request against `rateLimiters.general` (and `expensive`). The routes moved to Go (sessions, every admin identity route, reviewer availability) lost that limit. That includes invite, which triggers Clerk email sends and uses the Clerk API quota, and suspend/deactivate, which call Clerk. Webhooks verify the signature before any database work (1 MiB cap, HMAC first), so they are cheap to refuse, but they have no per-IP limit either. FIX NOW. |
| **Secret rotation** (V6.4) | Svix verification accepts any of the space-separated signatures, so Svix's 24-hour dual signing covers webhook rotation. JWKS is refetched on an unknown `kid`, which covers Clerk key rotation. | Clerk secret keys and webhook secrets are read once at startup, so rotating one means a restart. **No written rotation runbook.** LATER (S). |
| **Admin Clerk sign-up mode** | Webhook refusals plus the invite-only rule (ADR-0002 §2.4). | Not verifiable from code. The admin Clerk instance should be in **Restricted** sign-up mode, so uninvited sign-ups never reach the webhook. An operational check (below). |

## 2. Triage of 8F plan §8 ("found, not fixed")

**Status key:**
- **Fixed** = fixed in Go.
- **Open** = ported as is and still present.
- **n/a** = not a defect, or ends by design.

| # | Item | Status | Verdict |
|---|---|---|---|
| 1 | `lastSeenAt` bumps `updatedAt` | **Fixed** (ADR-0002 §3.5, `TestLastSeenNeverCausesAVersionConflict`) | — |
| 2 | Reviewer availability: no lock, no status check, `NOT_FOUND` code, 403 reveals existence | Leak and status check **Fixed** (PR A, Go #36); lock and `NOT_FOUND` code Open | FIX NOW: the leak and the status check. Lock and code: LATER |
| 3 | Missing body → 500 | **Fixed** (PR A, Go #36): 400 `MISSING_BODY` / `INVALID_JSON`, 413 over 1 MiB | FIX NOW (S) |
| 4 | `?page=abc` → NaN / `page: null` | Open | LATER |
| 5 | Create validation (name types, `""` middle name, P2002 race) | Open | LATER |
| 6 | Invite: Clerk before the DB, authorization outside the transaction, fire-and-forget audit | Audit **Fixed** (`auditTx`); order and locks **Open** | LATER |
| 7 | Grants: no order, a suspended target accepts edits, check order | Suspended target **Fixed** (PR A, Go #36); order Open | FIX NOW: refuse edits to suspended targets. Order: LATER |
| 8 | `PATCH /:id/role` has no deactivated check | **Fixed** (PR A, Go #36) | FIX NOW (S) |
| 9 | A role-less target accepts any scope | **Fixed** (PR A, Go #36): 400 `NO_ROLE` | FIX NOW (S) |
| 10 | Suspend/reinstate: Clerk before the DB, no lock, reason stored in `deactivationReason` | DB first **Fixed** (PR B, Go #37) (outbox; reinstate unbans in its transaction); lock and reason column Open | FIX NOW: DB first. Reason column: LATER |
| 11 | Deactivate: Clerk delete best-effort, invitations not revoked, status read outside the transaction, no actor lock | Retry and invitation revoke **Fixed** (PR B, Go #37); locks Open | FIX NOW: retry and revoke. Locks: LATER |
| 12 | `GET /:id` returns the full row, including `externalAuthId` | **Fixed** (PR A, Go #36) | FIX NOW: drop `externalAuthId` (no ERP reader) |
| 13 | List: no tiebreak, search mismatch, `totalPages` 0 vs 1 | Open | LATER |
| 14 | Delegable loads every candidate into memory | Open | LATER (bounded by the admin count) |
| 15 | Pool ordered by `module` only | Open | LATER |
| 16 | `localeCompare` ordering | n/a (a port hazard, reproduced in `jsrules.go`) | — |
| 17 | Setup queue truncates silently at 500 | Open | LATER |
| 18 | 403 `SCOPE_FORBIDDEN` / `SUPER_ADMIN_PROTECTED` before scope reveal existence | **Fixed** (PR A, Go #36): 404 `USER_NOT_FOUND`, scope before `SUPER_ADMIN_PROTECTED` | FIX NOW (S; the ERP does not branch on these codes) |
| 19 | AuditLog has two insert-only writers | n/a (ends as Express's admin modules move) | — |
| 20 | Webhook `user.deleted` audit FK | **Fixed** (fix-during-port) | — |
| 21 | "cron will clean up" refused Clerk users: never retried | Open | LATER (harmless: no row means 401). Restricted mode prevents it |
| 22 | `unavailableUntil` never expires | Open | LATER: derive at read, not with a job |
| 23 | Permission seed never reactivates a key | **Fixed** (catalog sync sets `isActive = true`; seed deleted) | — |
| 24 | Role-permission seed never removes | **Fixed** (declarative sync) | — |
| 25 | CLI email case | **Fixed** | — |
| 26 | CLI invitations never expire | **Fixed** | — |
| 27 | CLI resend revives suspended/deactivated | **Fixed** | — |
| 28 | ERP has no `MFA_REQUIRED` handling | Open | LATER (MFA launch gate) |
| 29 | `isActive` duplicates `status` | Open | LATER (schema change, paired PRs) |
| 30 | Availability window may end before it starts | **Fixed** (PR A, Go #36): 400 `INVALID_DATE_RANGE` | FIX NOW (S) |

Of the 30 items, 9 are fixed, 2 are n/a and 19 are open; 10 of the open items are in FIX NOW. **After PRs A-C:** 13 fixed (#1, #3, #8, #9, #12, #18, #20, #23-#27, #30), 5 partly fixed with their remainder LATER (#2, #6, #7, #10, #11), 2 n/a, 10 open, all LATER.

## 3. Prioritized table

| P | Item | Risk | Effort | Verdict |
|---|---|---|---|---|
| 1 | No rate limiting on the routes moved to Go (sessions, admin identity incl. invite/suspend/deactivate, reviewers), and none per IP on the webhooks | Regression: brute force or loops against Clerk email and API quotas; noisy-neighbour DoS | M | **FIX NOW** → done, PR C (Go #38) |
| 2 | Suspend depends on Clerk; deactivate's Clerk delete is never retried (#10, #11) | An urgent lockout fails when Clerk is down; Clerk sessions survive a failed delete | M | **FIX NOW** → done, PR B (Go #37) |
| 3 | No break-glass for a compromised super admin | No in-app way to stop the most privileged account | S | **FIX NOW** → done, PR B (`task superadmin -- -lock/-unlock`) |
| 4 | 403 reveals existence (#18, #2) | Account enumeration across scopes; breaks the 404 invariant | S | **FIX NOW** → done, PR A (Go #36) |
| 5 | Writes to suspended/deactivated or role-less targets (#2 status, #7, #8, #9), and an inverted availability window (#30) | Authority edited on accounts that should be frozen | S | **FIX NOW** → done, PR A (Go #36) |
| 6 | `externalAuthId` in `GET /:id` (#12) | Leaks the Clerk identifier to every `profiles:read` holder | S | **FIX NOW** → done, PR A (Go #36) |
| 7 | Missing body → 500 (#3) | Noise; 500s mask real faults | S | **FIX NOW** → done, PR A (Go #36) |
| 8 | Ops check: admin Clerk instance in Restricted sign-up mode; `CLERK_ADMIN_*` secrets not shared across environments | Uninvited sign-ups reach the webhook | S (config) | **FIX NOW** (checklist, no code) → **open: owner to confirm** |
| 9 | MFA off (§2.5, #28) | A stolen password is a full admin takeover | S code / plan | LATER, **gated**: launch or second admin |
| 10 | Audit tamper evidence, export, alerting, retention policy | Weak forensics; insider can edit the trail | M-L | LATER |
| 11 | Four-eyes approval for `permissions:manage` / recovery grants and super-admin creation | Single admin can escalate others | L | LATER |
| 12 | Time-limited grants / JIT elevation | Standing privilege | M-L | LATER |
| 13 | Periodic access review + who-holds-what export | Drift unnoticed | M | LATER |
| 14 | Secret-rotation runbook | Slow incident response | S | LATER |
| 15 | Invite/deactivate ordering and locks (#6, #11 locks, #10 reason column) | Rare races; Clerk ahead of DB | M | LATER |
| 16 | Remaining §8: #4, #5, #13-#15, #17, #21, #22, #29 | Correctness/cosmetic | S-M each | LATER |

## 4. FIX NOW as three small PRs (Go repository)

**PR A: authorization correctness** (S; items 4-7):
- Out-of-scope targets → **404 `USER_NOT_FOUND`**, with scope checked before `SUPER_ADMIN_PROTECTED` in `assertCanManageTarget` and `assertCanAssignTo`. Reviewer availability answers 404 the same way.
- Refuse writes to the wrong targets:
  - a suspended or deactivated target in grants (#7) and in role (#8);
  - scope writes on a role-less target (#9);
  - availability on a non-active target (#2);
  - `unavailableUntil < unavailableFrom` (#30).
- A missing body answers 400 (#3).
- Drop `externalAuthId` from the detail.
- **Contract:** these are deliberate divergences from Express, now safe because Express's code is gone. The ERP does not read the removed field or branch on the changed codes; confirm with a `DailyBread/apps/erp` grep in the PR, and keep `identity.types.ts` equal. The `session-diff`/`dual-run` expectations update in the same PR.

**PR B: revocation that doesn't depend on Clerk, plus break-glass** (M; items 2-3):
- **Suspend and deactivate write the database first.** That is effective immediately, because every request re-reads `status`. Then they call Clerk (ban / delete).
- **A Clerk failure no longer fails the request.** It is recorded as a security audit (`security.clerk_revocation_pending`) and retried by a small sweep (an advisory-locked job, `job:iam-clerk-revocation`) until it succeeds. Reinstate keeps Clerk-first (unban), since failing closed is safe.
- **Deactivate revokes the address's pending Clerk invitations** (#11).
- **Break-glass:** `task superadmin -- -lock -email …` sets any admin, super admin included, to `suspended`, bans it in Clerk and writes `admin_user.emergency_locked` with `via: cli`. Its runbook section covers who runs it, how to unlock and how the event is reviewed.

**PR C: rate limiting in Go** (M; item 1):
- **A `platform/httpx` limiter, a stdlib token bucket in memory:**
  - keyed like Express's `rateLimitKey` (identity → user, otherwise IP; the internal-proxy secret exempt);
  - Express's `general` budgets, plus a stricter tier for the Clerk-calling writes (invite, suspend, reinstate, deactivate) and per-IP on `/webhooks/*` before verification;
  - 429 with Express's envelope and message, so the wire stays compatible.
- **One instance today**, so in-memory is enough. A shared store waits until there is more than one replica (ADR-0001 rule 9: no new dependency).

**Not in a PR (operator checklist, item 8):**
- confirm the admin Clerk instance is in Restricted mode;
- confirm per-environment `CLERK_ADMIN_*` secrets.
