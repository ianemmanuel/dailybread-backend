# 8F-2 cutover runbook: admin identity writes, admin webhook, catalog, super-admin CLI → Go

**Status:** prepared 2026-12-05, **not executed**. Execute only on the owner's go-ahead.
**Plan:** `docs/plans/8F-plan.md` §2 (8F-2), §4, §7, §7.1. **ADRs:** Go ADR-0002 §2.5, §3.4, §3.5; DailyBread ADR-0004 (§7 superseded at step 5), ADR-0006.

This moves, in **one switch**, every writer of `AdminUser`, `AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup` (and their `AuditLog` rows), the admin webhook, `lastSeenAt`, the permission catalog (`AdminPermission`, `AdminRole`, `AdminRolePermission`, the super admins' grants, the system user) and the super-admin bootstrap from the Express backend to the Go backend. The routes cannot move separately: they all write the same four tables (plan §2), so any partial cutover is two writers.

The switch itself is the gateway restart (step 7). Everything before it is reversible by not restarting; everything after it is reversed by §9.

Ports throughout: the gateway is **:8080**, the Express backend **:8000**, the owner's Go backend **:8001** (the owner restarts it; nothing in this runbook starts a server on :8001 or :8000). The harnesses use :8011/:8012 only.

---

## 0. Preconditions (all must hold; tick before the window)

- [x] 8F-2a … 8F-2e merged on Go backend `main` and DailyBread `main`, CI green on both (8F-2e: Go backend #21 `c675b10`, DailyBread #64 `587d045`, 2026-12-05).
- [ ] `task dual-run` on Go backend `main`: **every step equal, twice in a row** (last: 262 steps, twice, 2026-12-05; re-run on `main` on the day), cleanup verify `0 fixture row(s), 0 Clerk user(s), 0 dualrun database(s)`.
- [ ] `task test` (Go) passes against the dev database, incl. `TestCatalogEqualsTheTSSeed` (not skipped), `TestSync`, `TestSuperAdminBootstrap`, `TestLastSeenNeverCausesAVersionConflict`, `TestEveryGoPermissionKeyIsInTheCatalog`.
- [ ] `task admincatalog -- sync` (dry run) against the dev database prints **`total changes 0`** (it did on 2026-12-05; re-check on the day).
- [ ] The two cutover PRs (§2, §3) are open, reviewed, CI green, **not merged**. The Go PR carries `cmd/livecheck` (§8.4).
- [ ] Nobody is using the ERP's identity screens during the window (single-owner dev stack: the owner).

## 1. Clerk and ngrok checks (before the window)

Nothing in Clerk changes at the cutover: the admin Clerk instance, its webhook endpoint URL and its signing secret stay as they are; only the process behind the gateway path changes.

- [ ] **ngrok** is up and forwards to the **gateway** (`ngrok http 8080`): `curl -s localhost:4040/api/tunnels` shows `"addr":"http://localhost:8080"`, and a request whose route differs proves it: an unsigned `POST https://<ngrok-host>/webhooks/clerk/merchant` comes back **without** Express's `Content-Security-Policy` header (Go). Same host as the one registered in Clerk. *(A `/health` probe proves nothing: both backends answer it 200. The first 8F-2 run, 2026-12-07, failed because ngrok forwarded to Express on :8000.)* `task live-check` repeats this check before any write.
- [ ] **Admin Clerk dashboard → Webhooks:** the endpoint is `https://<ngrok-host>/webhooks/clerk/admin`, subscribed to `user.created` and `user.deleted` (what both the Express and Go handlers process; anything else is acknowledged and ignored by both). No change.
- [ ] **No failing deliveries** on that endpoint (Svix "Failed"/"Retrying" list empty). A retry queued before the switch is delivered to whichever backend the gateway names at retry time; both handle it identically (dual-run "Express invites, Go activates"), but an empty queue keeps the verification simple.
- [ ] **Go backend `.env` has the admin realm's Clerk settings** (today it does not; the dual-run passes them on the command line). Copy, without printing, from `DailyBread/apps/backend/.env` into `backend/.env`:
  - `CLERK_ADMIN_SECRET_KEY` (must be the same `sk_test_…` as Express's: the same admin instance),
  - `CLERK_ADMIN_WEBHOOK_SECRET` (the **same** `whsec_…` the Clerk endpoint signs with; a different one makes every delivery 401 at Go),
  - `CLERK_ADMIN_INVITE_REDIRECT_URL` (the ERP's accept page, as Express uses it).
  Check presence only: `for k in CLERK_ADMIN_SECRET_KEY CLERK_ADMIN_WEBHOOK_SECRET CLERK_ADMIN_INVITE_REDIRECT_URL; do grep -c "^$k=" backend/.env; done` → `1 1 1`.
- [ ] `CLERK_API_URL` is **unset** in both `.env` files (it is the harness's fake-Clerk override only).
- [ ] `IAM_ADMIN_REQUIRE_MFA` stays `false` (ADR-0002 §2.5 trigger not reached; the ERP invite dialog states the exception).

## 2. The Go cutover PR (prepared on a branch, merged at step 5)

1. **`deploy/local/Caddyfile`** — exact change:

   ```diff
   -	# Webhooks that stay in Express: the admin Clerk realm (until 8F) and
   -	# Flutterwave. Listed BEFORE @go, whose /webhooks/* would otherwise take them
   -	# (named-matcher handles are tried in the order written).
   -	@expressWebhooks path /webhooks/clerk/admin /webhooks/clerk/admin/* /webhooks/flutterwave /webhooks/flutterwave/*
   +	# Webhooks that stay in Express: Flutterwave. Listed BEFORE @go, whose
   +	# /webhooks/* would otherwise take them (named-matcher handles are tried in
   +	# the order written). 8F-2: /webhooks/clerk/admin is Go's (under /webhooks/*).
   +	@expressWebhooks path /webhooks/flutterwave /webhooks/flutterwave/*
   	handle @expressWebhooks {
   		reverse_proxy {$EXPRESS_UPSTREAM}
   	}

   	@go {
   		path /health /ready
   		# 8D: the three sessions (byte-equal per `task session-diff`, 27 cases)
   		path /api/admin/v1/auth/session /api/merchant/v1/auth/session /api/customer/v1/auth/session
   		# 8E: every other webhook: Clerk merchant + customer (and the
   		# /webhooks/clerk/vendor alias); anything unmatched is logged at error by Go
   +		# 8F-2: and the admin realm's
   		path /webhooks/*
   +		# 8F-2: every admin identity route, all methods (W1-W13, R1-R8), and
   +		# reviewer availability (A1-A3). Equal rows and Clerk calls per `task dual-run`.
   +		path /api/admin/v1/users /api/admin/v1/users/*
   +		path /api/admin/v1/merchant-reviewers /api/admin/v1/merchant-reviewers/*
   	}
   	handle @go {
   		reverse_proxy {$GO_UPSTREAM}
   	}
   -
   -	# 8F-1: the identity reads, GET only (byte-equal per `task session-diff`:
   -	# R1-R8 for 12 admin actors). Writes under the same paths stay in Express
   -	# until 8F-2.
   -	@goIdentityReads {
   -		method GET
   -		path /api/admin/v1/users /api/admin/v1/users/*
   -	}
   -	handle @goIdentityReads {
   -		reverse_proxy {$GO_UPSTREAM}
   -	}
   ```

   (`@goIdentityReads` is folded into `@go`: with every method of the path in Go, the GET-only matcher is redundant. The header comment's "admin Clerk realm (until 8F)" line goes with it.)

2. **`.env.example`:** `IAM_ADMIN_LAST_SEEN=true`, its comment rewritten ("Go is the only writer of `lastSeenAt` since the 8F-2 cutover; false only to stop the write"). The admin realm's three keys move from comments to required entries.
3. **`docs/table-ownership.md`:** the four tables and the catalog tables become **Go (iam), sole writer**; the `AdminUser` row of the column-disjoint table and the 8F-2e catalog row are replaced; `AuditLog` keeps its "two insert-only writers until Express's other admin modules move" note. The Go-only routes (W1-W13, A1-A3, the admin webhook) are listed.
4. **Tests:** `TestGoWritesOnlyItsColumns` is replaced, for these four tables, by **`TestGoIsTheSoleWriterOf`** (the four tables and the catalog tables are writable by IAM's SQL; no column-list restriction). `TestCatalogEqualsTheTSSeed` is **deleted** (its job ends when the TS data files are; the Go catalog is the one source). `TestEveryGoPermissionKeyIsSeeded` stays.
5. **`cmd/dualrun`:** stays (it compares the Express code, still present but unrouted, with Go's, and is the rollback check). The §8 #1 retry rule stays until the Express code is deleted; after the DailyBread PR it should count **0** retries (Express no longer writes `lastSeenAt`), and the run prints that count.
6. **Docs:** plan §2 "Cutting over" marked done with the date; `CLAUDE.md` gateway paragraph (`@goIdentityReads` gone, admin webhook Go's); ADR-0002 §3.4 "in force from" date.
7. **`cmd/livecheck`** (`task live-check`): the automated same-day verification of §8.4, against the gateway, the dev database and the real development Clerk. `harness.TestAddress` gains the `livecheck` prefix so a stray sweep covers it.

## 3. The DailyBread cutover PR (prepared on a branch, merged at step 6)

1. **Remove Express's `lastSeenAt` write** — `apps/backend/src/modules/admin/middleware/checkIsActive.ts`, the fire-and-forget block before `next()`:

   ```diff
   -  // Fire and forget — never blocks the request
   -  void prisma.adminUser
   -    .update({ where: { id: adminUser.id }, data: { lastSeenAt: new Date() } })
   -    .catch((err) => authLog.warn({ err, adminUserId: adminUser.id }, "lastSeenAt update failed"))
   -
      next()
   ```

   (Plan §1.6 cites it as lines 54-57. The middleware keeps every check; any now-unused `prisma` import is removed.)
2. **Seeds:** `packages/database/src/seed/admin/index.ts` keeps only `seedActionReasons()` (renumber the steps); `roles.seed.ts`, `permissions.seed.ts`, `role-permissions.seed.ts`, `sync-super-admin-permissions.seed.ts` and the three files in `seed/admin/data/` (permissions, roles, role-permissions) are deleted. `seed/system`: `seedSystemUser()` is removed (and `seedSystem()` with it, if nothing else remains; `seed/index.ts` drops the call). `SYSTEM_USER_ID` in `src/constants` stays: Express still audits with it.
3. **`db:super-admin`** is removed from `packages/database/package.json` and `src/commands/create-super-admin.ts` deleted; its replacement is `task superadmin` in the Go backend.
4. **Guard test** (plan §7): fails if any source under `apps/backend/src` or `packages/database/src` (dev smoke scripts excepted by path) contains a Prisma write (`create`, `createMany`, `update`, `updateMany`, `upsert`, `delete`, `deleteMany`) on `adminUser`, `adminUserScope`, `adminUserPermission`, `adminPermissionSetup`, or a raw `INSERT`/`UPDATE`/`DELETE` on `"AdminUser"`, `"AdminUserScope"`, `"AdminUserPermission"`, `"AdminPermissionSetup"`, `"AdminPermission"`, `"AdminRole"`, `"AdminRolePermission"`. The still-present, unrouted Express identity services are listed by path as the one temporary exception, removed with them in the follow-up (§10).
5. **CI** (`.github/workflows/ci.yml`): after "Build the database from the Go backend's migrations", add `actions/setup-go` (the version in the Go backend's `go.mod`) and `go run ./cmd/admincatalog sync -apply` in `.go-backend`; plus a test that every `AdminPermissions` value (`@repo/types`) is an **active** `AdminPermission` key in that database.
6. **Docs:** `CLAUDE.md` recurring bug #10 ("permissions live in seed data" → "in the Go catalog; `task admincatalog -- sync -apply`"); ADR-0004 §7 marked **superseded by Go ADR-0002 §3.4** (a key Go or Express checks is added to the Go catalog first, then used); `PROGRESS.md` 8F-2 row → cut over (date), same-day verification (§8) running.
7. The ERP invite-dialog MFA notice is already on `main` (8F-2e); nothing to add.

## 4. Rehearsal and backup (start of the window)

1. `docker compose ps` (Go backend dir): `db` and `gateway` up.
2. Full backup of the dev database, kept outside both repositories:
   `docker compose exec -T db sh -c 'pg_dump -U "$POSTGRES_USER" -d dailybread -Fc' > "$TEMP/dailybread-pre-8F2-$(date +%Y%m%d-%H%M).dump"` and check it is non-empty.
3. Record the "before" counts (kept for §8): 
   ```sql
   SELECT (SELECT count(*) FROM "AdminUser") users, (SELECT count(*) FROM "AdminUserPermission") grants,
          (SELECT count(*) FROM "AdminPermission" WHERE "isActive") perms, (SELECT count(*) FROM "AdminRolePermission") pool,
          (SELECT max("receivedAt") FROM "ClerkWebhookEvent" WHERE "realm" = 'admin') last_admin_hook;
   ```
4. `task admincatalog -- sync` → **`total changes 0`**. If not zero: **stop**; the catalogs have drifted since 8F-2e.
5. **Dry run of every live-check step, before the window** (added after attempts 1 and 2, 2026-12-07, each stopped by a check bug only a live run reached). It never switches the real gateway:
   - clone the database: `createdb dailybread_rehearsal`, then `pg_dump -Fc dailybread | pg_restore -d dailybread_rehearsal --no-owner` (inside the `db` container);
   - a test Go server against the clone, with `lastSeenAt` on: `PORT=8021 DATABASE_URL=<clone> IAM_ADMIN_LAST_SEEN=true` running the built `./cmd/api`;
   - a second gateway on the **cutover** Caddyfile: `docker run -d --name dailybread-rehearsal-gateway -p 8090:8080 --add-host host.docker.internal:host-gateway -e EXPRESS_UPSTREAM=host.docker.internal:8000 -e GO_UPSTREAM=host.docker.internal:8021 -v <cutover Caddyfile>:/etc/caddy/Caddyfile:ro caddy:2.11-alpine`;
   - `DATABASE_URL=<clone> go run ./cmd/livecheck run -gateway http://localhost:8090 -tunnel http://localhost:8090 -rehearse-db <real DATABASE_URL>` → **`PASS`**. It uses real Clerk and the real webhook secret: Clerk's delivery still reaches Express (a placeholder row, status active, makes Express skip it), and the same event, signed, is relayed through :8090 to Go (`cmd/livecheck/rehearse.go`). It ends by proving the real database holds nothing of the run;
   - tear down: stop the test server, `docker rm -f dailybread-rehearsal-gateway`, `dropdb dailybread_rehearsal`.

## 5. Merge the Go cutover PR

1. `gh pr merge <go-pr> --squash --delete-branch`; `git -C backend switch main && git -C backend pull`.
2. Set `IAM_ADMIN_LAST_SEEN=true` in `backend/.env` (the keys of §1 already present).
3. **Owner: restart your Go backend on :8001 from `main`.** Check `curl -s localhost:8001/ready` → 200.
   - From here until step 6.3 both processes write `lastSeenAt`. That is harmless: Go's write never bumps `updatedAt` and never causes a 409 (ADR-0002 §3.5); Express's is the pre-existing one. The window is minutes.
4. `task admincatalog -- sync -apply` → `APPLIED`, `total changes 0` (a proven no-op: from now on the Go catalog is the catalog's writer).

The gateway has not been restarted: every write still reaches Express.

## 6. Merge the DailyBread cutover PR

1. Re-run its CI (it builds the database from Go `main`, which now has the catalog step); green.
2. `gh pr merge <db-pr> --squash --delete-branch`; `git -C DailyBread switch main && git -C DailyBread pull` (leave the unrelated `apps/customer-app/next-env.d.ts` modification alone).
3. **Owner: restart the Express backend on :8000** (it no longer writes `lastSeenAt`).

## 7. The switch

`docker compose restart gateway` (Go backend dir). From this moment the Go backend is the only writer of the four tables, the catalog and `lastSeenAt`, and receives the admin webhook.

## 8. Same-day verification (replaces the 7-day soak; all must pass, in this order)

Decided by the owner on 2026-12-05: the soak of plan §7.1 is replaced by this checklist, run on the day of the switch. **(a)** is automated, **(b)** is the ERP in a browser. If both pass, §10 deletes the Express code the same day. Any failure: **stop**, §9 first, then investigate on the restored routing.

**Routing proof used throughout.** The two backends answer the same bytes by design, so a request's *headers* name who served it: the Express backend sends helmet's and the rate limiter's headers (`Content-Security-Policy`, `RateLimit-Policy`), the Go backend sends neither. Every request in (a) goes through the gateway (`http://localhost:8080`) and must arrive without them.

### (a) Automated, through the gateway, on the dev database

**8.1 Routing.** Unauthenticated through the gateway, each answers 401 **without** the Express headers: `GET /api/admin/v1/users`, `POST /api/admin/v1/users`, `PATCH /api/admin/v1/users/x/profile`, `GET /api/admin/v1/merchant-reviewers/unavailable`, `PATCH /api/admin/v1/merchant-reviewers/me/availability`; `POST /webhooks/clerk/admin` with an empty body and no Svix headers → `401 INVALID_WEBHOOK_SIGNATURE` (Go's webhook core). Control: `POST /webhooks/flutterwave` and `GET /api/admin/v1/merchants` **carry** them (still Express).

**8.2 Dual run.** `task dual-run` on `main`: every step equal (it compares the unrouted Express code with Go's; it must still hold after the PRs), §8 #1 retries **0**, cleanup verify 0/0/0. The one exception: the DailyBread PR deletes `create-super-admin.ts`, so the `8F-2e super-admin CLI` scenario logs `retired` and is not compared (attempt 3 failed on it, 2026-12-07); the Go CLI is live-check's step 1.

**8.3 Catalog.** `task admincatalog -- sync` (dry run) → `total changes 0`.

**8.4 Live flows: `task live-check`** (`cmd/livecheck`). Real development Clerk, the real admin webhook (Clerk → ngrok → gateway → Go), the dev database; only `livecheck-<marker>-<case>+clerk_test@example.com` users; every Clerk user, invitation and row is written to a manifest **before** the step that creates it; it never prints a token, key or body. Each step checks the HTTP status and error code, the routing proof, the rows, the `AuditLog` row and the Clerk state:

1. **Super-admin CLI:** `cmd/superadmin` creates the actor (`super_admin`, GLOBAL, invited, a 30-day Clerk invitation). The actor accepts it (Frontend API sign-up with the invitation ticket, as the ERP's accept page does) → the **admin webhook in Go** activates it (`active`, `externalAuthId`, inbox row `processed`). The CLI again on that address refuses ("already active"), exits 1, writes nothing (rows and audit counted).
2. **Create** a `merchant_ops` COUNTRY target (W1): `pending`, no grants, `admin_user.created`.
3. **Invite** (W2): `invited`, `invitationSentById` = actor, setup open, one pending Clerk invitation. **Re-invite against real Clerk:** still exactly one pending invitation, a new one, the first `revoked`; `invitationSentCount` 2.
4. **Accept via the real webhook:** the target signs up with the latest ticket → `active`; the inbox row `processed`; setup still open (acceptance never touches it).
5. **Grants:** recovery (Department setup) grants two pool keys → setup completed; ordinary delegation revokes one and grants it back; a stale `expectedGrants` → 409 `PERMISSIONS_CHANGED`.
6. **Profile and assignment:** profile (name, employee id); role + scope as one request (grants cleared, one audit row); a stale `expectedUpdatedAt` → 409 `ACCOUNT_CHANGED`; the single-field role and scope routes.
7. **Availability:** own and the target's (A1, W13); `GET /merchant-reviewers/unavailable` (A3) lists the target.
8. **Suspend** (Clerk user banned) → **reinstate** (unbanned) → **deactivate** (Clerk user deleted, grants deleted, setup cancelled) → **reactivate** (`pending`, no grants, no identity link) → **invite** again (one pending Clerk invitation).
9. **`lastSeenAt`:** the actor's advances while its `updatedAt` does not.
10. **Cleanup, verified to zero:** pending invitations revoked, Clerk users deleted, then the run's `AdminUser` rows (cascades), `AuditLog` rows and `ClerkWebhookEvent` rows; a count by marker must give `0 row(s), 0 Clerk user(s), 0 pending invitation(s)`. A run that dies: `go run ./cmd/livecheck cleanup -manifest <OUT>/manifest-<marker>.json`.

**8.5 Session diff.** With Express on :8000 and Go on :8001: `task session-diff` — sessions + the R1-R8 read matrix byte-equal for every actor, cleanup verified 0 rows / 0 Clerk users.

**8.6 Counts.** Re-run the §4.3 counts: users and grants equal to "before" (+0), `perms`/`pool` unchanged; Svix shows the run's admin deliveries 2xx and nothing failing.

### (b) ERP in a browser (Chrome, signed in as the owner; ERP on :3002, through the gateway)

Each result checked in the UI **and** in the database; a `+clerk_test` address for the test admin.

- [ ] `/identity` lists the directory with status counts; filters and search narrow it.
- [ ] Create a `merchant_ops` COUNTRY admin: row `pending`, no grants, `admin_user.created` audit.
- [ ] Send invitation: the dialog shows the **MFA notice**; confirm; the row is `invited`, `invitationSentById` = you, a pending setup opens.
- [ ] Resend invitation: one live invitation in Clerk (the older one revoked), `invitationSentCount` 2.
- [ ] Department setup: grant two pool keys (review dialog → save); setup leaves the queue (`/identity/setup`).
- [ ] Revoke one key (ordinary delegation).
- [ ] Edit account: profile (name, employee id); role + scope as one request (grants cleared, setup reopened).
- [ ] Stale edit: the edit page in two tabs, save in one, then the other → `ACCOUNT_CHANGED`, the page reloads.
- [ ] Reviewer availability: your own and the test admin's; `/merchant-reviewers/unavailable` reflects it.
- [ ] Suspend (reason) → reinstate → deactivate (reason) → reactivate (`pending`, no grants).
- [ ] After each action: its `AuditLog` row exists, and the ERP's request was answered by Go (no Express headers).
- [ ] Cleanup: the test admin's Clerk invitation revoked, its rows and audit rows deleted, counted to zero.

(Acceptance by a real sign-up is (a)'s step 4; the browser is signed in as the owner, so the click-through does not sign up a second user.)

## 9. Rollback

Usable until §10 merges (the same day). No data migration either way: 8F changes no schema, and Go wrote every row by Express's rules (dual run).

1. **Routing (alone sufficient to stop Go's writes):** revert the Go cutover PR's Caddyfile hunk (restore `@expressWebhooks` with `/webhooks/clerk/admin`, the GET-only `@goIdentityReads`, drop the two `@go` path lines), `docker compose restart gateway`.
2. **`lastSeenAt` one writer:** `IAM_ADMIN_LAST_SEEN=false` in `backend/.env`; owner restarts Go on :8001. Revert the DailyBread PR (`git revert`, PR, merge) to restore Express's write and the seed steps and `db:super-admin`; owner restarts Express on :8000.
3. **Catalog:** nothing to undo: the first Go sync was a proven no-op, so the TS seed and the Go catalog describe the same rows.
4. **Clerk:** nothing to undo; invitations, bans and deletions made by Go are what Express would have made. The webhook endpoint never changed.
5. Verify: §8.1 now shows the Express headers on the moved paths; `task session-diff` green.
6. Only if data is wrong (not expected): restore the §4.2 backup — **a destructive operation, ask the owner first.**

After §10, rollback is a forward fix.

## 10. Same-day removal of the Express code (when (a) and (b) both pass)

A DailyBread PR, merged the same day:

1. Delete Express's admin-identity code: the identity routes, controllers and services (`/admin/v1/users`, W1-W13, R1-R8), the setup lifecycle and queue, reviewer availability (A1-A3), and what only they use; the admin Clerk webhook handler and its route (`/webhooks/clerk/admin`). The middleware chain (`checkIsActive`, scope, permissions) stays: every other admin module uses it.
2. The guard test's temporary exception (§3.4) is removed with the code: from now on no Express or `packages/database` source writes the four tables or the catalog.
3. Check: `pnpm check-types` 5/5, the vitest suites (counts updated), the route manifest snapshot reviewed (the moved routes leave it), lint adds no warning.
4. `PROGRESS.md`: 8F-2 **done** (date), with the §8 results; `CLAUDE.md` (DailyBread) rules that name the deleted files point to the Go backend.
5. Owner restarts the Express backend on :8000; §8.1's control still carries the Express headers, the moved paths still do not.
6. Go: `cmd/dualrun` loses its Express side (its job ends with the code); recorded in the Go follow-up, not the same day.

## 11. Outcome (2026-12-07)

**Live since attempt 4** (Go #33 + DailyBread #71); the Express code was removed the same day (DailyBread #72).

| Attempt | Failed at | Cause (always a check, never Go behaviour) | Fix |
|---|---|---|---|
| 1 (2026-12-05) | §8 live-check | ngrok forwarded to Express, not the gateway | `task tunnel` / `task tunnel-check` (#25) |
| 2 | §8 live-check | the CLI re-run check expected the wrong refusal text | #28 |
| 3 (2026-12-07) | §8 dual-run | the CLI scenario needs Express's `create-super-admin.ts`, which the cutover deletes | the scenario retires with the command (#32) |
| 4 | — | passed | — |

Each failure was rolled back by §9 and the rollback verified by `session-diff`. Before attempt 3, `livecheck run -rehearse-db` (#29, §4.5) ran every live-check step on a clone and found two more check bugs (W3's empty baseline, A3's field name).

§8 on attempt 4:
- **live-check:** 25/25, including the real Clerk → ngrok → gateway → Go admin webhook.
- **dual-run:** 12 scenarios equal, the CLI scenario retired, 0 changes.
- **catalog dry run:** 0 changes.
- **session-diff:** 31/31.
- **counts:** unchanged (2 admins, 98 grants), 0 unprocessed admin inbox rows.
- **cleanup:** 0 rows and 0 Clerk users.
- **ERP click-through:** passed, every write served by Go. Details are in `PROGRESS.md` §8. It ran with these limits:
  - The account was GLOBAL because the dev database has no countries.
  - A1 and A3 have no ERP screen; live-check covers them.

**Follow-up (§10.6):** `cmd/dualrun` has no Express side left to compare against. Retire it, or keep it as a Go-only regression run.
