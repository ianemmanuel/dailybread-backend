# Stage 6, part 2 — Cut-over report (one database, schema from Atlas)

**Date:** 2026-12-03. **Outcome: done.**
- DailyBread has exactly **one** Postgres: `dailybread-backend-db-1` from `backend/compose.yaml`, port 5432, built by `atlas migrate apply`.
- Atlas owns the schema. `@repo/db` is a Prisma client only, and its hand-maintained `schema.prisma` matches the database (`db:check` exit 0).
- The product owner created the super admin, accepted the invitation and signed in to the ERP.

Decisions applied (product owner, from `02-parity-report.md`):
- §6 **option A**: `schema.prisma` stays hand-maintained with its comments; `db:check` guards it; `prisma db pull` is never run.
- **Step 5 defaults**: `id` gets `(gen_random_uuid())::text` and `updatedAt` gets `CURRENT_TIMESTAMP`.
- Go module path `github.com/ianemmanuel/dailybread-backend`.

## 1. Step 1 — step 4 re-run under option A (throwaway `parity-b`, Atlas-built)

| Check | Result |
|---|---|
| `db:check` | exit 0. With the pre-option-A schema it exits 2, so the check catches drift |
| check-types | 5/5 |
| seeds | complete |
| vitest | 1147 / 68 / 48 |
| smoke | 15 scripts passed. 4 exited 0 but printed SKIPPED (see §6) |

`marketing.heroPromotion.smoke` needed a fix first: it borrowed a hand-entered country, which an Atlas-built database doesn't have. It now builds its own (DailyBread `68c1248`, 40/0 twice, nothing left behind). `meals.smoke` failed once on a network outage (ENOTFOUND on the R2 host) and passed on rerun.

## 2. Step 2 — defaults migration

- `20261203163000_id_and_updated_at_defaults.sql` contains 69 `ALTER TABLE … SET DEFAULT` statements and nothing else: 66 ids and 46 `updatedAt` columns.
- `db/schema/schema.sql` was edited to match. Applied to `parity-b`, `atlas schema diff` reports it in sync.
- `schema.prisma` changes: 66 × `@default(uuid())` became `@default(dbgenerated("(gen_random_uuid())::text"))`, and 46 × `@updatedAt` became `@default(now()) @updatedAt`. That is 112 lines, with comments untouched.
- Results:
  - `db:check` 0; check-types 5/5; vitest 1147/68/48.
  - 15 smoke scripts passed again.
  - The three admin scripts passed against a temporary active super admin (database rows only, no Clerk; deleted afterwards): `admin.identity` 20/0, `admin.permissionSetup` 19/0, `admin.scope` 44/0.
- **Raw INSERT** into `"ConsumerAccount"` with neither `id` nor `updatedAt` gave a uuid v4 id and `updatedAt = createdAt`. It was rolled back, leaving 0 rows.
- Consequence: Prisma now lets Postgres generate ids. Both are uuid v4 `TEXT`, so nothing that reads them changes.

## 3. Step 3 — `@repo/db` slimmed (DailyBread `857761c`)

- Deleted `prisma/migrations/` (96 migrations) and `migration_lock.toml`.
- Removed `db:migrate` / `db:deploy` from the package, the root and the turbo tasks, and dropped `migrations.path` from `prisma.config.ts`.
- Added `db:check` = `prisma migrate diff --from-config-datasource --to-schema prisma/schema.prisma --exit-code`, plus a root proxy.
  - Prisma 7 has no `--from-url`, so it reads `DATABASE_URL` through `prisma.config.ts`. A `DATABASE_URL` set in the shell takes precedence over `.env`.
  - It is read-only and ignores partial indexes and CHECK constraints. Those belong to Atlas and are checked by name in `db/schema/`.
- Also deleted `apps/backend/scripts/audit/verify-meal-owned-groups-migration.ts` and `meal-owned-groups-predeploy.sql`. They read an old `migration.sql` and only made sense before `prisma migrate deploy`.
- Seeds and `create-super-admin` are unchanged.
- Docs: every "db pull" or re-introspection instruction was replaced, in:
  - ADR-0006 §3/§5 and ADR-0004 §3;
  - the workspace, DailyBread and backend `CLAUDE.md` files;
  - both READMEs and PROGRESS.md;
  - recon 01, with a corrections block: 96 migrations, not 104, and the `db pull` claim is withdrawn;
  - recon 02, where the `--from-url` flag was corrected.
- The workspace `CLAUDE.md` is outside both repositories, so it is edited but not committed.

## 4. Step 4 — cut-over to one database (7a–7f)

| Step | What happened |
|---|---|
| 7a | `pg_dump -Fc` of `dailybread-db-1` → `db-backups/dailybread-dev-precutover-20261203-200848.dump` (custom format, Postgres 17.6, 715 TOC entries, data for 80 tables, sha256 `e6e264e86452f84a…`). At the time it held 6 admins, 3 merchants, 2 cities, 1 customer, and 95 of 96 Prisma migrations applied (the pending one was `derive_outlet_temporary_closure`, never approved). |
| 7b | The product owner deleted every user in the three dev Clerk applications and emptied both R2 buckets. |
| 7c | `docker compose … down -v` removed `dailybread-db-1`, volume `dailybread_postgres_data` and network `dailybread_default`. `compose.dev.yaml` contained only the `db` service, so the file was deleted along with the nine `docker:dev:*` scripts. `compose.staging.yaml` and `compose.prod.yaml` were already empty and are unchanged. |
| 7d | `backend/compose.yaml` became **the** dev database (default port 5432). Credentials are in a gitignored `backend/.env`, with the same user, password and database as before; `backend/.env.example` is committed. **No `DATABASE_URL` needed changing**: host, port and credentials are identical, and `packages/database/.env` and `apps/backend/.env` were verified by comparing hashes, without printing the password. The root `.env` never had a `DATABASE_URL`; its `POSTGRES_*` keys only fed the deleted compose file, so it is now a two-line pointer. |
| 7e | `atlas migrate apply`: 2 migrations, 499 statements, status OK at `20261203163000`. `atlas schema diff` (DB → `db/schema`) reports in sync; the CHECK and the 5 partial unique indexes are present; 79 tables. Seeds: 193 countries, 0 cities, 7 roles, 98 permissions (all in the super_admin pool), 24 action reasons, 23 cuisines, 8 dietary tags, 15 currencies, and the system audit user. The product owner then ran `db:super-admin`, accepted the invitation and signed in. |
| 7f | Results in the table below. |

7f results on the **real dev database**:

| Check | Result |
|---|---|
| `atlas migrate status` | OK, 0 pending |
| `db:check` | exit 0 |
| check-types | 5/5. One run reported the customer app failing on `.next/dev/types/routes.d.ts`: a torn write by the running `next dev` (recurring bug 13). The app's sources type-check with that generated file excluded, and the next full run was 5/5 |
| vitest | 1147 / 68 / 48 |
| super admin | `active`, role `super_admin`, 98 grants, GLOBAL scope, Clerk-linked |
| admin smoke | `admin.identity` 20/0 · `admin.permissionSetup` 19/0 · `admin.scope` 44/0 |
| other smoke | 15 passed: cuisineImage 39, address 68, cuisines 16, markets 35, customer.meals 84, moderation 14, singleFlight 6, heroImage 16, heroPromotion 40, adminModeration 92, listings 112, menus 51, reasons 83, meals 258 (1 known issue pinned), outlets 35. `customer.cityBrowse` printed SKIPPED (no published merchant) |
| **total** | **18 scripts, 1,032 checks, 0 failed**. Nothing left behind afterwards (2 admins: system + super admin; 0 merchants, cities, customers or promotions) |
| ERP sign-in | confirmed by the product owner |

Trap found and fixed in 7d: the dev password contains `#`. Written raw into a URL, `#` starts a fragment and breaks the connection string. `backend/.env` single-quotes the password for compose and percent-encodes it (`%23`) in `DATABASE_URL`, as the apps' URLs already did.

## 5. Step 5 — clean-up (step 8)

- Removed `DATABASE_URL` from turbo `globalEnv` and `build.env`. No turbo task reads it: the builds are `tsup`/`tsc`, the Express backend's `dev` reads its `.env` file directly, and the Dockerfile's `prisma generate` runs outside turbo.
- Removed `DATABASE_URL` from `apps/erp/.env` and `apps/merchant-dashboard/.env` (local, gitignored). Neither app reads it.
- Dropped the dead `@repo/db` dependency from `apps/merchant-dashboard`; the lockfile change is those 3 lines. Deleted the stray `packages/database/package-lock.json`.
- The README's seed policy no longer contradicts the geography seed: countries are reference data.
- `docker rm -f -v parity-a parity-b parity-dev`: containers and their anonymous volumes are gone. **Not touched:** `reverent_colden` (created 2025-10-18 from `postgres:latest`, not from this work), `somali-etas-frontend-1`, `next-docker-frontend-1`, `vite-project-web-1`.
- **Atlas scratch database:** the new `atlas-dev` service in `backend/compose.yaml` (postgres:17.6, port 5433, `tmpfs` data directory, so no volume at all) is the default `dev_url` in `atlas.hcl`, and is documented in `backend/CLAUDE.md`. Proof with defaults only:
  - `atlas migrate diff proof_no_changes --env local` reports "synced, no changes"; no file was written.
  - `migrate validate` OK, `migrate status` OK, `schema diff` DB → `db/schema` in sync.
  - `atlas-dev` holds 0 tables afterwards.
- Verification after clean-up:
  - check-types 5/5 (after one more torn `routes.d.ts`, the same cause as in 7f).
  - merchant vitest 68.
  - lint unchanged at 67 warnings (customer 13, merchant 16, ERP 38).
  - Builds: see §6.
- `db-backups/` sits in the workspace root, outside both repositories, and the root is not a repository, so git cannot commit it. Both `.gitignore` files now also ignore `*.dump` and `/db-backups/` in case a dump is ever copied into a repo.
- Go: `go.mod` → `github.com/ianemmanuel/dailybread-backend`, import fixed; `go build`, `go vet` and the parity test (against B, before it was removed) pass. `origin` = `https://github.com/ianemmanuel/dailybread-backend.git`, not pushed.

## 6. What was not fully verified

- **Next.js builds were not run.** The product owner's `turbo run dev` was serving ports 3000/3002/3003, and `next build` over a running `next dev` breaks the dev server (`CLAUDE.md`). Their sources are covered by check-types, and nothing in this stage changed their code. The only change on their side is the merchant app's `package.json` dependency.
- **The Express backend build is very slow, for a pre-existing reason.**
  - `tsup` hangs for 10+ minutes at "ESM Build start".
  - Cause: `esbuild-plugin-tsconfig-paths@1.0.2` (added 2026-07-03, `7864f73`) calls `ts.createProgram([file], {})` for **every file it loads**, re-walking the import graph (including the generated Prisma client) each time.
  - Without the plugin, the same build succeeds in 7 s (1.32 MB bundle).
  - Not caused by this stage, which changed no backend source.
  - **Result: the uncapped build succeeded in 451 s** (1.32 MB bundle), against 7 s without the plugin. **Fixed afterwards** (DailyBread `fix/backend-build-speed`): the plugin is removed, esbuild resolves the paths natively, and the Express backend build takes ~5 s (§9).
- **`customer.cityBrowse.smoke`** has never exercised its checks on an Atlas-built or rebuilt database. It needs a published merchant (follow-up 1).

## 7. Commits (none pushed)

| Repo | Branch | Commits |
|---|---|---|
| backend | `main` | `bc57350` defaults migration · `7cb9a80` docs + recon corrections · `57a0f42` module path · the closing commit (compose `atlas-dev`, `.env.example`, `CLAUDE.md`, `.gitignore`, this report) |
| DailyBread | `feat/db-client-only` (on top of `chore/schema-ownership`, which sits on `main` `f293dc1`) | `74a8ce3` ADR-0006 · `68c1248` hero smoke fixture · `dbf96f3` schema.prisma defaults · `857761c` client-only `@repo/db` · the closing commit (cut-over and step 8) |

## 8. Follow-ups

1. **`customer.cityBrowse.smoke` should build its own published merchant** (account, user, published and approved profile) instead of borrowing one. Today it SKIPs on every fresh database.
2. **Smoke scripts that print SKIPPED should fail**: exit non-zero, or take a `--strict` flag that the full run uses. Four scripts reported success while testing nothing, and that was only caught by reading the logs.
3. **`meals.menus.smoke` leaves R2/S3 connections open after finishing.** It printed 51/0 and "cleaned up", then held about 12 HTTPS sockets to Cloudflare and never exited (killed by hand on parity-b; it exited normally in the 7f run). The S3 client is never closed (`client.destroy()`), and nothing calls `process.exit` at the end.
4. **Kenya's `bankVerificationMode` is seeded as `PROVIDER`.**
   - `CLAUDE.md` (Domain → Finance) says Kenya is `MANUAL`.
   - The `schema.prisma` comments describe the manual document fallback (payout-account proof) as meaningful only in MANUAL mode.
   - The finance seed binds a bank-verification provider and leaves PROVIDER, so the rebuilt dev DB differs from the old hand-entered data, which had MANUAL.
   - Decide which is right, then fix the seed or the docs.
5. **`timestamptz` migration** (high priority; multi-country). Every timestamp is `TIMESTAMP(3)` without a zone today.
6. **snake_case decision** before the first Go module writes SQL (ADR-0006 §4).
7. **pgx enum and enum-array registration in the Go pool setup.** sqlc's pgx code needs `conn.LoadTypes` for each enum and its array type, using **unquoted** names (`PaymentProviderCapability`, `_PaymentProviderCapability`). Quoted names silently load nothing. Do it once in an `AfterConnect` hook. See `internal/db/paritycheck` for the working pattern.
8. **Atlas `docker://` dev URLs time out on this machine** (Docker Desktop for Windows; Atlas dials a LAN address). The `atlas-dev` compose service works around it, so CI on Linux could still use `docker://`.
9. Also found:
   - `db:check` in CI (already in PROGRESS).
   - The Express backend `tsup` plugin above (since fixed, §9).
   - `atlas`/`sqlc` live in `~/bin`, which only Git Bash puts on `PATH`.
   - `next dev` torn writes to `.next/dev/types/routes.d.ts` make check-types flaky while dev servers run.

## 9. Express backend packaging — known, won't fix (Express is being retired)

Nothing is deployed. The Express backend is retired before anything reaches production, so its production packaging gets no further investment. Found while fixing its build speed (DailyBread `fix/backend-build-speed`):

| Defect | Effect | Status |
|---|---|---|
| `node dist/index.js` (the `start` script) cannot start | `@repo/db` and `@repo/geo` stay external, and their `exports` point at `.ts` sources: `ERR_UNKNOWN_FILE_EXTENSION`. Bundling them (`noExternal`) moves the failure to `@prisma/client`, which pnpm does not expose to `apps/backend` | **Known, won't fix — Express is being retired** |
| Workspace packages export TypeScript sources | Plain Node cannot load them; local runs use `tsx` (`pnpm dev`, smoke scripts). `node --import tsx dist/index.js` runs the bundle | **Known, won't fix — Express is being retired** |
| The Docker runtime stage has no pnpm | It is plain `node:22-alpine` (not the corepack-enabled `base`), so `CMD ["pnpm", …]` fails: "Cannot find module '/app/pnpm'" | **Known, won't fix — Express is being retired** |

Cheap fixes that were made:
- The plugin removal (451 s → ~5 s).
- A placeholder `DATABASE_URL` build ARG so `prisma generate` works in the image build. Generate never connects.
- `.dockerignore` no longer re-includes the root `.env`. It held the dev database password before the cut-over, and the runtime stage copies all of `/app`.
