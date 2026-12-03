# Stage 5 — Database migration recon

**Date:** 2026-12-03 · **Mode:** read-only. Nothing in either repository was edited, no migration was run, no git command changed state. This file is the only output.

**Evidence tags:** **[V]** verified in code, catalog or docs during this recon · **[I]** inferred, not confirmed · **[?]** could not be confirmed. The reason is given.

Paths are relative to the workspace root `Documents/dailybread/` unless stated.

> **Corrections (2026-12-03, after recon 02):**
> 1. There are **96** Prisma migrations, not 104 (`prisma migrate status`: "96 migrations found"). Fixed inline.
> 2. **`prisma db pull` re-introspection does not work for this schema.** Prisma's "comments are preserved" holds only for `///` doc comments: all 1,214 `//` comments are deleted. Introspection also turns three relations into one-to-one because of unique indexes, and one of them makes the schema invalid (`P1012`). This happens from the Prisma-built database too. Everything below that relies on `db pull` (§C table, §E, risk 2, plan steps 4 and 6, Q6) is superseded: `schema.prisma` stays **hand-maintained**, checked by `db:check` (`prisma migrate diff … --exit-code`). See ADR-0006 §3 and recon 02 §5–§6.
> 3. Prisma 7 has no `migrate diff --from-url`; `db:check` uses `--from-config-datasource` (`DATABASE_URL`).

---

## 0. Before reading: four facts that change the brief

1. **The package is `DailyBread/packages/database`, not `packages/db`.** Its npm name is `@repo/db` [V]. Every reference below uses the real path. Renaming the directory is optional. See open question Q1.
2. **The workspace moved and `node_modules` is broken.** The workspace was renamed from `Documents/dev/` to `Documents/dailybread/`, and the Go folder from `backend/` to `dailybread-backend/`. Every pnpm symlink still points at `Documents/dev/DailyBread/node_modules/.pnpm/...`, which no longer exists [V]. So `prisma --version`, `prisma validate`, typecheck and tests **cannot run** until `pnpm install` re-links them, and that writes files, which this stage forbids. The installed store holds prisma **7.2.0**, @prisma/client **7.2.0** and @prisma/adapter-pg **7.3.0** [V, from `node_modules/.pnpm` directory names]. The workspace `CLAUDE.md` and `PROGRESS.md` still say `dev/` and `backend/`.
3. **The dev database is offline.** Docker Desktop's engine is not running, nothing is listening on 5432, and `psql`, `pg_dump`, `atlas` and `sqlc` are not installed. Go 1.27.1 is [V]. Every catalog statement below comes from the Prisma migrations, not from the live database. In particular I **cannot confirm** whether the pending migration `20261202100000_derive_outlet_temporary_closure` was applied [?]. Under decision 5 (drop and rebuild) that no longer matters, because `schema.prisma` already lacks `Outlet.isTemporarilyClosed` [V].
4. **Decision 2 supersedes an accepted ADR and three rule files.** I'm not reopening the decision; these files just need updating when it lands (plan step 1):
   - `DailyBread/docs/architecture/adr/0004-shared-database-rules.md` §1 says "Prisma owns the schema… Go never creates, alters or migrates shared tables". Its *Consequences* plan the ownership move only "when Express is retired".
   - The workspace `CLAUDE.md` says "Prisma … is the **only** schema and migration owner … Go will not run its own migrations".
   - `DailyBread/CLAUDE.md` (*Verify* → Migrations) and `packages/database/README.md` (*Database Ownership*) say the same.

   PROGRESS.md also numbers the stages differently: 5 = "Go repository", 6 = "Go foundation".

---

## 1. Findings

### A. The database package — `DailyBread/packages/database` (`@repo/db`)

**Layout and versions** [V]
- Schema: `prisma/schema.prisma`, 3,551 lines. Generator `prisma-client` (the new Prisma 7 generator), output `../generated/prisma`. `generated/` is git-ignored, so 0 files are tracked.
- Config: `prisma.config.ts` (`schema`, `migrations.path`, `datasource.url = env("DATABASE_URL")`, `dotenv/config`).
- Client: `src/client.ts` holds one `PrismaClient` with the `PrismaPg` driver adapter, cached on `global` outside production. `src/index.ts` re-exports `prisma`, **everything from `generated/prisma/client`** (model types, enums, the `Prisma` namespace) and `src/constants` (`SYSTEM_USER_ID = 00000000-0000-0000-0000-000000000001`).
- `exports: { ".": "./src/index.ts" }`. Consumers compile the TypeScript source directly; there is no build step.
- Oddity: a stray npm `package-lock.json` (and `node_modules/.package-lock.json`) inside a pnpm workspace.

**Counts** [V, parsed from `schema.prisma`]

| Item | Count |
|---|---|
| Models | **79** |
| Enums | **56** (305 values) |
| Views | 0 |
| Migrations | **96** folders (corrected; first published as 104), `20260119120209_foundation_schema` … `20261202100000_derive_outlet_temporary_closure`, plus `migration_lock.toml` |
| FK relations (`fields: [...]`) | 119 (onDelete: Cascade 68, Restrict 8, SetNull 6, NoAction 2) |
| `@@index` / `@@unique` / field `@unique` | 217 / 33 / 41. None carries a custom `map:`/`name:`, so every constraint and index uses Prisma's default name |
| Named `@relation("…")` fields | 22 |

The full migration list is in `prisma/migrations/`. It is not repeated here because under decision 5 it is retired, not ported.

**ID strategy** [V]

| Strategy | Models |
|---|---|
| `String @id @default(uuid())`, stored as `TEXT` | **66** |
| Natural string key, no default | 3: `Currency` (ISO-4217 code), `DashboardStat` (`key`), `AdminPermissionSetup` (`adminUserId`, 1:1 with AdminUser) |
| Composite `@@id` (join tables) | 10: `AdminRolePermission`, `MerchantProfileCuisine`, `MerchantProfileDietaryTag`, `MenuItemCuisine`, `MenuItemDietaryTag`, `MenuMeal`, `MenuItemModifierGroup`, `DiscountOutlet`, `DiscountMenuItem`, `MealPlanMeal` |

No cuid, no nanoid, no autoincrement, no `dbgenerated`. All 66 `id` columns are `TEXT`, not `uuid` (counted in the migrations).

**Behaviour that lives in Prisma, not Postgres** [V]

| Behaviour | Where | In Postgres? |
|---|---|---|
| `@default(uuid())` | 66 ids | **No.** The column has no default. |
| `@updatedAt` | 46 models | **No.** No default, no trigger. |
| `@default(now())` | 73 fields | Yes, `DEFAULT CURRENT_TIMESTAMP`. |
| Literal / enum `@default(...)` | many | Yes. |
| `$extends`, `$use` (middleware), `$on` | none (0 hits) | n/a |
| Soft delete | **Application code**: `deletedAt` appears 370 times in 65 files. No extension, no middleware. | Partly. Two partial unique indexes key on `deletedAt IS NULL`. |
| Implicit many-to-many (`_AToB` tables) | **none** (no `CREATE TABLE "_…"` in any migration). Every m:n is an explicit join model. | n/a |

**Hand-written database objects Prisma cannot express** [V, from migration SQL]. These are part of the schema contract and must exist in the Atlas baseline:

| Object | Migration |
|---|---|
| `CHECK AdminUserScope_shape_check` | `20261006090000_admin_single_scope` |
| Partial unique `AdminUserScope_one_scope_per_admin` (`WHERE "adminUserId" IS NOT NULL`) | same |
| Partial unique `CountryTaxRate_one_standard_per_country` (`WHERE "isStandard" = true AND "status" = 'ACTIVE'`) | `20260911120000_add_consumption_tax` |
| Partial unique `ConsumerMarket_one_default_per_customer` (`WHERE "isDefault"`) | `20260926090000_consumer_markets` |
| Partial unique `MenuItem_merchantId_name_live_key` (`WHERE "deletedAt" IS NULL`) | `20260927090000…`, renamed in `20261202090000` |
| Partial unique `MenuSection_merchantId_name_live_key` (same predicate) | same |

ADR-0004 §4 lists only the first two, so it understates the contract.

**Raw SQL, extensions, JSON, views** [V]
- Raw SQL in runtime code: **one place**. `apps/backend/src/jobs/singleFlight.ts` runs `pg_try_advisory_xact_lock(hashtext('job:<name>'))` through `$queryRaw` inside `$transaction`. Everything else raw lives in `apps/backend/scripts/` (audit, backfill and smoke scripts: `$queryRaw`, `$executeRaw`, `$executeRawUnsafe`, `$queryRawUnsafe`).
- Postgres extensions: **none**. No `CREATE EXTENSION`, triggers, persistent functions or views in any migration. `20261202090000_merchant_terminology` creates a `pg_temp` function, which disappears at session end.
- JSON: 22 `Json` columns (17 nullable). Examples: `AuditLog.changes/metadata`, GeoJSON on `City.boundary`, `Zone/ServiceArea/DeliveryZone/MealPlanBatchZone.boundaries`, `ProviderWebhookEvent.payload`. Express writes `Prisma.JsonNull` in 3 files, so JSON-null vs SQL-NULL is a real distinction in the data.
- Scalar arrays: 13 `String[]`, plus enum arrays: `PaymentProvider.capabilities`/`methodTypes`, `CountryProviderAccount.enabledCapabilities`, `PaymentMethod.direction`, `Discount.daysOfWeek`.
- Other types: 14 `Float` (double precision), 1 `Decimal(20,4)` (`DashboardStat.value`). All 266 timestamp columns are **`TIMESTAMP(3)` without time zone**.
- Identifiers: tables are PascalCase and columns camelCase, both quoted. There is no `@map` layer, by ADR-0002.

**Scripts, Turbo, env, seeds, Docker** [V]
- `packages/database/package.json` scripts: `db:generate` (prisma generate), `db:migrate` (migrate dev), `db:deploy` (migrate deploy), `db:seed`, `db:seed:admin|geography|merchant|finance|system`, `db:super-admin` (`tsx --env-file=../../.env --env-file=.env src/commands/create-super-admin.ts`).
- Root `package.json` proxies `db:generate`, `db:migrate`, `db:deploy`, `db:seed`, `db:seed:admin|system|geography` and `db:super-admin`. It does **not** proxy `db:seed:merchant` or `db:seed:finance`.
- `turbo.json`: `globalEnv: ["DATABASE_URL", "BACKEND_API_URL"]`. `build.env: ["DATABASE_URL"]`, which also busts the Next apps' build cache. Tasks `db:generate` (no cache), `db:migrate` (no cache, **persistent**), `db:deploy` (no cache).
- Seeds: `src/seed/index.ts` runs system → geography → admin → merchant → finance. All use `prisma` from `../../index` and are idempotent upserts. There is also `src/seed/dev/kenya-onboarding-test-data.ts`. The README says "do NOT seed Countries/Cities", but a geography seed for countries exists. The two contradict each other.
- `src/commands/create-super-admin.ts`: interactive CLI built on `@inquirer/prompts` and `@clerk/backend`. It creates `AdminUser`, grants, GLOBAL scope and a bootstrap `AuditLog` entry, then sends a Clerk invitation. If the invitation fails, it deletes what it wrote by hand (no transaction). Needs `CLERK_ADMIN_SECRET_KEY`, `ADMIN_APP_URL`, and `DATABASE_URL`.
- Env files: `DATABASE_URL` is in the root `.env`, `packages/database/.env` (which also holds the two Clerk admin keys), `apps/backend/.env` (validated by `apps/backend/src/env.ts:153`), **and `apps/erp/.env` and `apps/merchant-dashboard/.env`**. Neither frontend needs it, and those two files hold a live credential.
- Docker: `DailyBread/docker/compose/compose.dev.yaml` has one service, `db`, running `postgres:17.6` with a named volume `postgres_data`, a `pg_isready` healthcheck and port `${POSTGRES_PORT}`. `compose.prod.yaml` and `compose.staging.yaml` are **empty (0 bytes)**.
- `DailyBread/docker/backend/Dockerfile` runs `pnpm --filter @repo/db db:generate` and then builds the backend. No migration runs in the image.
- Backups: `db-backups/2026-12-02-pre-merchant-rename.dump` is the only dump. It predates the rename and there is none of the current state.

### B. Who uses the database

**Dependencies** [V]

| Workspace | DB-related dependency | Actually imports it? |
|---|---|---|
| `apps/backend` | `@repo/db`, `@repo/types` | **Yes**: 162 files, 170 import statements |
| `packages/database` | `@prisma/client`, `@prisma/adapter-pg`, `pg`, `prisma` | Yes: `src/client.ts`, plus 3 seed files that self-import `@repo/db` for enum types |
| `apps/merchant-dashboard` | **`@repo/db` (workspace:*)** | **No.** 0 imports, so the dependency is dead. Its `.env` still carries `DATABASE_URL`. |
| `apps/erp` | none | No. Its `.env` carries `DATABASE_URL`. |
| `apps/customer-app` | none | No. |
| `packages/types`, `packages/geo`, `packages/ui` | none | No. Only comments mention Prisma. |

**Nothing imports `@prisma/client` directly** outside `packages/database/src/client.ts`. Every consumer goes through `@repo/db` [V].

**Backend imports by area** [V]. One row per area; the per-file list is reproducible with the import scan described in §Method.

| Area (`apps/backend/…`) | Files | What they use |
|---|---|---|
| `src/modules/admin` | 54 | `prisma`, `Prisma.*WhereInput/Include/GetPayload/TransactionClient`, enums (AdminUserStatus, AdminScopeType, GeoStatus, ProfileReviewStatus, …) |
| `src/modules/merchant` | 19 | `prisma`, enums, `Prisma` types |
| `src/modules/meals` | 18 | `prisma`, `Prisma.MealWhereInput/GetPayload`, MealStatus |
| `src/modules/customer` | 14 | `prisma`, ConsumerStatus, GeoStatus |
| `src/modules/finance` | 12 | `prisma`, payment/finance enums |
| `src/modules/integrations`, `tax`, `meta`, `marketing` | 3 / 2 / 2 / 1 | `prisma`, enums |
| `src/jobs/*` (incl. `singleFlight.ts`, `audit-archive.job.ts`, `merchant/*`) | 6 | `prisma`, `$transaction`, `$queryRaw` |
| `src/lib/*` (catalog, contracts, moderation, outlet, payout-verification, permissions, pricing) | 8 | Enums and types. `lib/contracts/enumMirrors.ts` does `import type * as Db` |
| `src/errors/PrismaError.ts`, `prismaUnique.ts` (+ test) | 3 | `Prisma.PrismaClientKnownRequestError`/`ValidationError`/`InitializationError` |
| `src/bootstrap/startup.ts`, `shutdown.ts` | 2 | `prisma.$connect()` / `$disconnect()` |
| `src/services/audit`, `src/helpers/auth` | 3 | `prisma`, `SYSTEM_USER_ID` |
| `scripts/smoke` (19), `scripts/audit` (2), `scripts/backfill` (2) | 23 | `prisma`, raw SQL |

Most-used symbols: `prisma` ×128, `Prisma` namespace ×38, then 47 different enums. `Prisma.*` members used: `OutletWhereInput` ×13, `InputJsonValue` ×11, `MealWhereInput` ×9, `TransactionClient` ×7, `PrismaClientKnownRequestError` ×7, `JsonNull` ×5, and ~25 `*WhereInput/*GetPayload/*Include/*Select` types.

**Next.js touching the database:** **none found** [V]. No Server Component, Server Action, route handler or middleware in `customer-app`, `erp` or `merchant-dashboard` imports `@repo/db`, `@prisma/*` or `pg`. Flags:
- **FLAG (dead dependency):** `apps/merchant-dashboard/package.json` declares `"@repo/db": "workspace:*"` and imports nothing from it.
- **FLAG (secret sprawl):** `apps/erp/.env` and `apps/merchant-dashboard/.env` hold a database `DATABASE_URL` with credentials that neither app uses.
- Some Next apps have `app/api/**/route.ts` handlers, for example `merchant-dashboard/app/api/cities/[cityId]/coverage/route.ts`. None of them imports the DB package. I did not read every handler body; the import scan is the evidence.

**Prisma types re-exported to frontends:** **no** [V]. `@repo/types` has no Prisma dependency. Its enums under `src/enums/*` are hand-mirrored and say so in comments ("frontend apps must never pull @repo/db in"). Agreement is pinned at compile time by `apps/backend/src/lib/contracts/enumMirrors.ts`, so a Prisma-side enum change fails `check-types`. Frontends depend only on `@repo/types`, never on generated Prisma types.

### C. Express

- **Client creation/sharing** [V]. A single module-level `prisma` in `packages/database/src/client.ts` with `PrismaPg({ connectionString: process.env.DATABASE_URL })`. `startup.ts` calls `$connect()` before listening and `shutdown.ts` calls `$disconnect()`. No per-request clients, no `$extends`, no middleware, no logging hooks.
- **Transactions** [V]. 59 `$transaction` calls in 28 files: 32 interactive (`async tx =>`), 18 batch (`[…]`), 3 other forms. No `isolationLevel` anywhere, so everything runs at READ COMMITTED. Concurrency uses conditional `updateMany` + count checks (ADR-0004 §5). Files are listed in the recon command output; the main ones are `modules/admin/services/*`, `modules/merchant/services/*`, `modules/meals/services/*`, `modules/customer/services/*`, `modules/finance/services/finance.providerAccount.service.ts`, `modules/tax/services/tax.service.ts`, `jobs/singleFlight.ts`, `jobs/audit-archive.job.ts` and `packages/database/src/commands/create-super-admin.ts`.
- **Error handling depends on constraint names** [V]. `apps/backend/src/errors/prismaUnique.ts` reads P2002 in two shapes (classic `meta.target`, and the Prisma 7 adapter's `driverAdapterError.cause.constraint`). It falls back to matching the **constraint name** `"<Table>_<column>_key"`. `P2002` appears in 9 files, `P2025` in 2, `P2003` in 1.

**What would break if the client were generated from a pulled schema.** "Pulled" means `prisma db pull` against a database built by Atlas. Prisma v7 docs on re-introspection, verbatim: *"Introspection for relational databases maintains the following manual changes: order of model blocks, order of enum blocks, comments, `@map`/`@@map`, `@updatedAt`, `@default(cuid())`, `@default(uuid())`, custom `@relation` names"*. *"Order of fields within model blocks"* and *"order of values within enum blocks"* are *"determined by the database"*. `--force` discards all of it. Source: [Prisma v7 introspection](https://www.prisma.io/docs/orm/v7/prisma-schema/introspection). So it depends how the pull is done:

| Pull mode | Result for Express |
|---|---|
| **Fresh pull** into an empty schema, or `db pull --force` | **Breaks.** All 66 `@default(uuid())` and 46 `@updatedAt` are lost, so every `create` fails NOT NULL on `id`, unless the DB gains defaults, and `updatedAt` stops moving. Relation field names are regenerated from table names (for example `AdminUser_AdminUser_createdByIdToAdminUser`), so every `include`/`select`/`_count` (126 `_count` hits) and every `Prisma.*Include/GetPayload` type breaks. All comments, which carry the schema's rationale, are lost. |
| **Re-introspection** of the current `schema.prisma` (recommended here; **wrong, see Corrections**) | Keeps defaults, `@updatedAt` and `@relation` names, per the docs above. **Corrected:** it deletes every `//` comment (only `///` survives) and writes an invalid schema (recon 02 §5). **Not confirmed by the docs:** whether hand-chosen relation *field* names survive (the page is silent) [?]. I believe they do, but that is unverified, so plan step 4 must prove it with `git diff` on the schema and a 5/5 typecheck. Field order and enum value order follow the database, a cosmetic first diff. |

Under either mode, Express also breaks if the Atlas baseline changes any of these:
- **table/column names**: Prisma would see a new model and drop the old one;
- **enum type names or values**: `enumMirrors.ts` would catch that at compile time;
- **constraint/index names**: `prismaUnique.ts` name matching, and compound-unique inputs like `merchantProfileId_cuisineId`;
- **column types**: `TEXT` → `uuid` turns a malformed id into a Postgres error (500) instead of "not found" (404). Only 6 `z.string().uuid()` checks exist in `apps/backend/src`, so most ids reach SQL unvalidated, against the "out-of-scope opaque ids are 404" invariant. `TIMESTAMP(3)` → `timestamptz` also changes semantics.
- CHECK constraints are on Prisma's "unsupported features" list. `db pull` warns and adds a comment; the constraints stay in Postgres and are harmless to a client-only package. The docs are silent on partial indexes [?]. Prisma ignores them today, which is why the team wrote them partial.

### D. `dailybread-backend/`

Empty directory, created 2026-12-02 [V]: no files, no `.git`, no `go.mod`, no `CLAUDE.md`. `docs/recon/` exists only because of this file. Go 1.27.1 is installed on the machine. The workspace `CLAUDE.md` calls it `backend/` and says not to make it a repository "before Stage 5". Creating the repo is plan step 2 and needs your instruction.

### E. Tooling checks (docs read 2026-12-03)

**Atlas: free vs Pro.** Sources: [atlasgo.io/features](https://atlasgo.io/features), [community-edition](https://atlasgo.io/community-edition), [pricing](https://atlasgo.io/pricing).
- *"Supported by the PostgreSQL driver in **all versions** of Atlas"*: tables and columns, **indexes**, **check, unique and exclusion constraints**, **foreign keys**, **enum types**, comments. [V]
- *"Only available in the **Pro Plan**"*: **functions**, **triggers**, extensions, views, materialized views, sequences, domains, composite and range types, RLS, partitions. The Community Edition (Apache-2.0 build) lists the same objects as unsupported. [V]
- Partial indexes (`WHERE`) are not named on the features page. The HCL reference describes them as "supported by PostgreSQL", and Atlas needs a dev database to normalise them [I]. They must be proven in the spike (step 3).
- Editions: the standard binary on the free **Starter** plan ("Basic" database features), Pro at **$9/user/month** with a 30-day trial, and the Community Edition (open source). Community lacks `migrate lint`, `migrate down`, `schema lint/validate/plan/push`, drift detection, `migrate test` and the Go SDK. **`migrate diff`, `migrate apply` and `migrate hash` are not on that list**, so they exist in every edition [V]. The features page and the Community page disagree on whether basic linting is free.
- Using SQL files as the desired state works: `--to file://schema.sql` or a directory, and **requires a dev database** (`--dev-url`, typically `docker://postgres/17/dev`). Files load "one by one… ordered according to their dependencies", and a directory loads in lexicographic order. [V, [atlas-schema/sql](https://atlasgo.io/atlas-schema/sql)]

**So: does `updated_at` via trigger + function work on free Atlas?** **No.** Both are Pro-only as *managed schema objects* [V]. One possible free workaround: a hand-added versioned migration file with `CREATE FUNCTION`/`CREATE TRIGGER`, which `migrate apply` will simply execute. Free `migrate diff` would then neither see nor drop those objects. That is **unverified** [I], and it leaves objects outside the desired state, which defeats the point of declarative ownership. Our enums, indexes, FKs and CHECKs are free [V]. There is also a third option that needs no trigger at all (Q3).

**Recommended Atlas workflow:** declarative desired state, generated versioned migrations:
1. Desired state: `dailybread-backend/db/schema/*.sql`, plain Postgres DDL, reviewable by anyone.
2. `atlas migrate diff <name> --dir file://db/migrations --to file://db/schema --dev-url docker://postgres/17.6/dev` generates a reviewed migration file plus `atlas.sum`.
3. `atlas migrate apply` is the only thing that changes a database.
4. CI: (a) run `atlas migrate diff` and fail if it would produce a file (schema and migrations agree); (b) check `atlas.sum` integrity; (c) apply to an empty Postgres 17.6. Linting needs Pro, so review is human for now.
5. Renames: house rule (ADR-0002) is to hand-write `RENAME`. Every generated file is read before merge. I could not confirm whether Atlas's non-interactive `migrate diff` emits a rename as drop + add [?], so assume it does.

**sqlc + Atlas** [V, [sqlc DDL docs](https://docs.sqlc.dev/en/latest/howto/ddl.html), [Atlas sqlc-versioned](https://atlasgo.io/guides/frameworks/sqlc-versioned)]. sqlc lists **atlas**, dbmate, golang-migrate, goose, sql-migrate and tern as supported migration formats. Set `schema: "db/migrations"`. sqlc parses files in **lexicographic** order, which Atlas's `YYYYMMDDHHMMSS_` prefixes satisfy, and ignores down migrations. Atlas says pointing sqlc at the directory "should just work". Neither doc mentions `atlas.sum` causing trouble [?]. Alternative: point sqlc at `db/schema/` (the desired state) instead. Both are valid; pointing at migrations guarantees sqlc sees what was actually applied.

**`prisma db pull`: what it loses, and keeping Express's types stable.** See §C for the table. In short: never `--force`; always re-introspect into the committed `schema.prisma`; and keep table, column, enum, constraint and index names and column types identical in the Atlas baseline. Gate every pull with `git diff schema.prisma`, `prisma generate`, `pnpm check-types` (5/5, including `enumMirrors.ts`), backend vitest and the smoke suite.

---

## 2. Risks and blockers, ranked

| # | Risk / blocker | Severity | Mitigation |
|---|---|---|---|
| 1 | **Broken `node_modules`** after the workspace move. No Prisma CLI, typecheck or test runs. | Blocker for any verification | `pnpm install` at `DailyBread/` root as the first act of implementation |
| 2 | **Fresh-pull or `--force` `db pull`** loses 66 uuid defaults, 46 `@updatedAt`, relation names and every comment, and Express can no longer insert. | Critical | Re-introspection only. Script it, ban `--force`, and keep a CI drift check (step 6). Add DB defaults (Q3) as a second safety net. |
| 3 | **Baseline drift from the Prisma schema**: any renamed object, changed type (`TEXT`→`uuid`, `timestamp`→`timestamptz`), reordered enum values (changes `ORDER BY` on enum columns), or a lost partial index or CHECK. | Critical | Phase 1 is a **parity baseline**, proven by a catalog diff between a Prisma-built and an Atlas-built database (step 3). Improvements come later as separate migrations. |
| 4 | **`updatedAt` and `id` have no DB-side behaviour.** Once Go writes, every Go `INSERT/UPDATE` must supply them (ADR-0004 §3), or the DB must. A trigger needs Atlas Pro. | High | Q3. Recommended: DB `DEFAULT` for `id` (`gen_random_uuid()::text`, built into PG 13+, no extension) and `updatedAt` (`now()`), and Go sets `updatedAt = now()` on update. No trigger. All of this is free-tier. |
| 5 | **Decision 2 contradicts ADR-0004, the workspace and repo `CLAUDE.md`, and the package README.** Agents and people will follow the stale rule. | High | New ADR superseding ADR-0004 §1, and update those files before the switch (step 1) |
| 6 | **Drop and rebuild orphans external state**: Clerk users in 3 instances whose `externalAuthId` rows vanish, S3 objects whose keys vanish, and the super-admin invitation flow running against an email that already exists in Clerk. | Medium (dev only, but blocks sign-in until handled) | Q5. Clerk itself is out of scope, but the rebuild must leave a working sign-in. |
| 7 | **No process for propagating schema changes** across repos: a Go migration changes a table Express uses → pull → regenerate → Express update. | Medium | One piece of work per change (the workspace contract rule). The Go PR names the paired Turborepo PR; the Turborepo drift check fails if they disagree (Q6). |
| 8 | **Atlas partial-index and enum-array support** not yet proven, nor sqlc's handling of enum arrays and `TEXT` ids. | Medium | Proven in the step-3 spike before committing to the toolchain |
| 9 | **Atlas tier**: free lacks lint, `migrate down` and drift detection; triggers and functions need Pro. | Low–Medium | Free covers our objects. Rollback is "restore dump / forward migration", not `migrate down`. Revisit Pro if triggers are wanted. |
| 10 | **No current backup**: the only dump predates the merchant rename. | Medium (rollback depends on it) | `pg_dump -Fc` before the drop (step 7) |
| 11 | **Secret sprawl**: `DATABASE_URL` in two frontend `.env` files; `turbo.json` puts `DATABASE_URL` in `globalEnv` and `build.env`. | Low | Remove in step 8 |
| 12 | Hygiene: dead `@repo/db` dependency in merchant-dashboard, stray `package-lock.json`, empty prod/staging compose files, README vs geography-seed contradiction. | Low | Step 8 |

---

## 3. Proposed plan

Each step changes one thing and ends green before the next starts. "Prisma DB" means a database built by replaying the current Prisma migrations, and "Atlas DB" one built from the Atlas migrations.

**Step 0 — Restore the toolchain** (Turborepo, no schema change)
- Run `pnpm install`. Start Docker and dev Postgres. Install `atlas` (standard binary, Starter) and `sqlc`.
- *Verify:* `prisma --version` shows 7.2.0. `prisma validate` passes. `pnpm check-types` 5/5. Backend 1147, merchant 68 and ERP 48 tests pass.
- *Rollback:* none needed; nothing in the repo changes except a possibly re-written lockfile, which `git checkout` reverts.

**Step 1 — Record the decision** (docs only)
- ADR-0006 "Schema ownership moves to dailybread-backend (Atlas / sqlc / pgx)", superseding ADR-0004 §1 and the Consequences paragraph; §§2–7 stay.
- Update the workspace `CLAUDE.md` (paths `dailybread/`, `dailybread-backend/`, ownership), `DailyBread/CLAUDE.md` (Verify → Migrations), `PROGRESS.md` (stage numbering) and the `packages/database` README.
- *Verify:* review.
- *Rollback:* revert the commit.

**Step 2 — Create the Go repository** (needs your instruction)
- `git init` in `dailybread-backend/` with `go.mod`, `CLAUDE.md`, `db/schema/`, `db/migrations/`, `atlas.hcl`, `sqlc.yaml`.
- *Verify:* `go build ./...` on an empty module. `atlas migrate validate`/hash on an empty dir.
- *Rollback:* delete the directory. Nothing else references it yet.

**Step 3 — Parity spike: produce the baseline and prove it equal**
1. Fresh Postgres 17.6 **A**: `prisma migrate deploy` (all 96 migrations).
2. `atlas schema inspect -u <A> --format '{{ sql . }}'`, excluding `_prisma_migrations`, gives `db/schema/*.sql`. Hand-check that the 5 partial indexes and the CHECK are present, by name.
3. `atlas migrate diff baseline` gives `db/migrations/<ts>_baseline.sql`.
4. Fresh Postgres **B**: `atlas migrate apply`.
- *Verify:*
  - `atlas schema diff --from <A> --to <B>` is empty.
  - **and** `pg_dump --schema-only` of A and B are identical after removing `_prisma_migrations`/`atlas_schema_revisions` and normalising order. This catches anything the free Atlas inspector ignores.
  - **and** `sqlc generate` succeeds on 3 sample queries: an enum-array table (`PaymentProvider`), a partial-unique table (`MenuItem`), a Json table.
  - **and** enum value order is identical (`SELECT enum_range(NULL::"X")` for all 56).
- *Rollback:* throw away A, B and the spike branch. Nothing shared has changed.

**Step 4 — Prove Express runs on the Atlas DB** (still no change to dev)
- In a Turborepo branch: point `DATABASE_URL` at B. Run `prisma db pull` (re-introspection, no `--force`) and `prisma generate`.
- *Verify:*
  - `git diff schema.prisma` shows only field-order or cosmetic changes: no lost `@default(uuid())`, `@updatedAt`, relation field names or comments.
  - `check-types` 5/5.
  - Seeds run.
  - Backend vitest green.
  - **All 19 smoke scripts pass against B.**
- *Rollback:* discard the branch.

**Step 5 — Optional hardening, as separate Atlas migrations** (only after Q3)
- DB defaults: `id DEFAULT gen_random_uuid()::text` on 66 tables, `updatedAt DEFAULT now()` on 46.
- *Verify:* step-4 checks again. A raw `INSERT` without `id`/`updatedAt` succeeds.
- *Rollback:* forward migration dropping the defaults. No data impact.

**Step 6 — Slim `@repo/db` to a client-only package**
- Delete `prisma/migrations/` and `migration_lock.toml`. Remove `db:migrate`/`db:deploy` from both `package.json` files and `turbo.json`.
- Add `db:pull` (`prisma db pull && prisma generate`; never `--force`).
- `prisma.config.ts` drops `migrations.path`.
- Seeds and `create-super-admin` stay for now (Q4).
- CI drift check: apply Go's migrations to an empty DB, run `db:pull`, fail on `git diff --exit-code prisma/schema.prisma`.
- *Verify:* step-4 suite green. `prisma migrate` scripts are gone (grep).
- *Rollback:* revert the commit. The migrations folder is in git history.

**Step 7 — Cut over the dev database**
- `pg_dump -Fc` the dev DB into `db-backups/2026-12-xx-pre-atlas.dump`.
- Drop and recreate. `atlas migrate apply`.
- Run seeds (system → geography → admin → merchant → finance), then `db:super-admin`.
- *Verify:* `atlas migrate status` is clean. Typecheck, tests and the 19 smoke scripts pass against dev. The ERP sign-in works for the super admin (see Q5).
- *Rollback:* `pg_restore` the dump into a recreated DB, and re-check out the pre-step-6 Turborepo commit (Prisma migrations restored).

**Step 8 — Clean-up**
- Remove `DATABASE_URL` from the `erp` and `merchant-dashboard` `.env` files and from turbo `build.env`/`globalEnv`.
- Drop the dead `@repo/db` dependency from merchant-dashboard. Delete the stray `package-lock.json`. Fix the README.
- *Verify:* 4/4 builds, lint unchanged at 67, typecheck 5/5.
- *Rollback:* revert.

---

## 4. Open questions for you

1. **Package path.** Keep `packages/database` (npm name already `@repo/db`), or rename the directory to `packages/db` as the brief says? Renaming touches the Dockerfile, root scripts and docs, and no imports.
2. **Physical naming in the Go schema.** Phase 1 must keep PascalCase/camelCase quoted identifiers, or Express needs `@map` on 79 models and hundreds of fields (re-introspection preserves `@map`, but ADR-0002 chose no `@map` layer). Is snake_case a goal later, and if so in which stage?
3. **`id` / `updatedAt`.** Which option?
   - (a) App-supplied only: Go sets both, Prisma keeps `@default(uuid())`/`@updatedAt`. Today's rule, free.
   - (b) **(a) plus DB defaults** (`gen_random_uuid()::text`, `now()`). Free, recommended.
   - (c) Triggers for `updatedAt`, which means Atlas Pro at $9/user/month or a hand-managed SQL file outside the desired state.
4. **Seeds and `create-super-admin`.** Stay in `@repo/db` as Prisma-client scripts until IAM moves (they are data, not structure), or move to Go now? ADR-0004 §7 makes permissions seed data in `@repo/db`.
5. **External state on drop.** After the rebuild, existing Clerk users (three instances) and S3 objects point at nothing. Is it acceptable to delete or ignore them, and should `create-super-admin` handle "Clerk user already exists"? Clerk is out of scope, but the stage-7 verification needs a working ERP sign-in.
6. **Cross-repo change process.** Who runs `db:pull` when a Go migration lands, and where does the drift check run? The Turborepo CI would need the Go repo's migrations, as a git submodule, an artifact, or a pinned checkout.
7. **Column types.** Keep `TEXT` ids and `TIMESTAMP(3)` (without zone) in the baseline (recommended for parity), and decide `uuid`/`timestamptz` later as explicit migrations? Moving ids to `uuid` needs id validation in Express first (only 6 routes validate today).
8. **Atlas edition.** Is the standard binary on the free Starter plan (needs `atlas login` for some features) acceptable, or must it be the Apache-2.0 Community build? Community lacks `schema validate`/`plan` and linting.
9. **Pending items from PROGRESS "Before Stage 5".** The rebuild makes the pending `derive_outlet_temporary_closure` migration moot. Confirm the Clerk merchant webhook change and ADR-0005 (merchant memberships) are deferred along with IAM.

---

## Method (for reproducibility)

- Schema statistics: a throwaway Node parser over `schema.prisma` (ids, defaults, relations, types). Migration objects: grep over `prisma/migrations/*/migration.sql` for `CHECK`, `CREATE … INDEX … WHERE`, `EXTENSION`, `TRIGGER`, `FUNCTION`, `VIEW` and `CREATE TABLE "_`.
- Consumers: a Node scan of every `.ts/.tsx/.js/.mjs` file (excluding `node_modules`, `.next`, `dist`, `generated`) for imports from `@repo/db`, `@prisma/*` or `generated/prisma`, plus grep for `DATABASE_URL`, `$transaction`, `$queryRaw*`, `$executeRaw*`, `$extends`, `$use`, `deletedAt` and `P20xx`.
- Not done, and why: `prisma validate` and `--version` (broken symlinks, §0.2); live catalog queries (DB offline, §0.3); reading every Next route handler body (the import scan covers DB access).
