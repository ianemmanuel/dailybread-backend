# DailyBread — Go backend

The Go modular monolith that will replace the Express API (`../DailyBread/apps/backend`) capability by capability. Product-wide rules are in the workspace `../CLAUDE.md`. Decisions are in `../DailyBread/docs/architecture/adr/` (ADR-0004, ADR-0006) and progress in `../DailyBread/docs/architecture/PROGRESS.md`.

**Current state:** this repository owns the database schema and has the platform foundation (stage 7, Go ADR-0001: `docs/adr/0001-go-modular-monolith-structure.md`). Slice 8C (Go ADR-0002, `docs/adr/0002-iam.md`) added the IAM core: per-realm Clerk token verification (stdlib RS256/JWKS), principal resolution with Express's exact error codes, admin scope and effective permissions, `iam.Permission`/`AnyPermission`/`SelfScoped` policies, and the isolation matrix. Slice 8D (`feat/iam-sessions`) serves the three session endpoints (`GET /api/{admin,merchant,customer}/v1/auth/session`), assembled by IAM from read-only contributors in `merchant`, `meals`, `geography` and `customer`; they are behind the gateway's `@go` after `task session-diff` showed byte-equal JSON for all 27 cases. Slice 8E (`feat/8e-webhooks`) adds the merchant and customer Clerk webhooks (`POST /webhooks/clerk/{merchant,customer}`: per-realm Svix verification, the `ClerkWebhookEvent` inbox, out-of-order guard on `clerkUpdatedAt`), first-request provisioning from Clerk's Backend API in those realms, and the monitoring (unmatched-path error log, startup check, `iam.WebhookHealth`). These are Go's first writes: its inbox, plus IAM's columns of `MerchantUser` and `ConsumerAccount` under the column-disjoint exception (`docs/table-ownership.md`). The admin webhook stays in Express until 8F. Slice 8F-1 (`feat/8f1-identity-reads`, plan `docs/plans/8F-plan.md`) serves the eight admin identity reads (`GET /api/admin/v1/users`, `/{id}`, `/{id}/permission-options`, `/delegable`, `/permission-setup`, `/permission-setup/summary`, `/meta/roles`, `/meta/roles/{roleId}/pool`) from `iam/internal/realms/admin/identity`: Prisma-shaped queries (same statements, so the same row order), the delegation policy and setup lanes ported with Express's codes, and the JavaScript rules the bytes depend on (`localeCompare`, `parseInt`, NaN as `null`) in `jsrules.go`. The gateway sends them to Go by method (GET only); every write under `/users` stays in Express until 8F-2.

## Layout (Go ADR-0001)

| Path | What |
|---|---|
| `cmd/api/main.go` | Entrypoint: load config, build the app, run. Nothing else |
| `internal/app/` | Composition root, the **only** package that imports every module. `app.go` (wiring, lifecycle, audience prefixes), `modules.go` (**the** list of enabled modules and the per-audience Authenticators) |
| `internal/platform/config` | Env → typed `Config`; reports every problem at once, exits 1 |
| `internal/platform/logger` | slog: JSON when `APP_ENV=production`, text otherwise; request logger in the context carries `correlationId` |
| `internal/platform/database` | `Open` (pgxpool), `AfterConnect` (enums + UTC timestamps), `WithTx`, `ErrNotFound` |
| `internal/platform/httpx` | Router groups per audience, middleware, Express-compatible envelope and errors, `Decode`/`DecodeValid`, `Time`, graceful server |
| `internal/platform/auth` | `Audience`, `Principal`, `Authenticator` (`DenyAll` default), optional `Resolver`, `Policy` (`Required`/`Public`/`Gated`), `BearerToken` |
| `internal/platform/health` | `/health` (liveness), `/ready` (started, not draining, DB ping) |
| `internal/modules/<name>/*.go` | A module's **root package: contract and wiring only** (rule 1 below) |
| `internal/modules/iam` | Root: `contract.go` (`Actor`, `iam.ActorFrom`, `iam.AdminAuthorityOf`, `iam.MerchantIdentityOf`, `iam.ActingMerchant`, `Scope`, `PermissionSet`, `Directory`, `TenantResolver`, session contributors: aliases of the internal types), `policy.go`, `iam.go` (`New`, routes, `WebhookHealth`; names no realm), `realms.go` (**all realm wiring**: `realmDefs`, `NewPostgresDirectory`). Internal, in two parts (**realm separation**, enforced by `TestRealmIsolation` in `internal/archtest`: the core imports no realm, no realm imports another): **`internal/core`** = realm-agnostic: `core` (`Actor` with a realm-specific `Authority`, `Realm` = token verification + a realm's `Resolver`, `FirstRequest`), `token` (JWT/JWKS), `clerkapi` (Clerk Backend API: `GET /users/{id}`), `store` (inbox, system audit, IAM's one sqlc package; `queries/{admin,merchant,customer,inbox}.sql`), `provision` (**the one upsert** `ApplyUser`, shared by webhook and first request, over a realm's `Principals`), `webhook` (Svix verification, inbox processing, old-path alias, unmatched path). **`internal/realms/<realm>`** (`admin`, `merchant`, `customer`) = each realm's principal, authority, refusals, `Resolver`, Postgres reads, `Principals` writes, session handler (admin: scope, permissions, policies). `iamtest` = fake Clerk instances and Svix-signed deliveries for tests |
| `internal/modules/merchant` | Skeleton: `iam.TenantResolver` (`internal/store`), the merchant lifecycle, go-live status and the admin nav dots for compliance/appeals/profiles (`internal/session`) |
| `internal/modules/meals` · `geography` · `customer` | Skeletons holding the session reads: the flagged-dish dot (`meals/internal/store`); the `@repo/geo` model and rules (`geography/internal/geo`) and operating cities with the 60 s cache (`geography/internal/store`); the address book and markets (`customer/internal/session`) |
| `cmd/sessiondiff` | The Express ↔ Go diff harness (`task session-diff`; see *Proving a route move* below) |
| `internal/modules/<name>/internal/<unit>` | Private, compiler-enforced. One sub-package per real unit (e.g. `domain`, `store`, `session`, `token`), not per layer for tidiness. `store/queries/*.sql` → `store/sqlc/` (generated) |
| `db/schema/*.sql` | **Desired state.** Plain Postgres DDL, loaded in lexicographic order |
| `db/migrations/` | Versioned history generated by Atlas, plus `atlas.sum` |
| `deploy/local/Caddyfile` | The local gateway's routing |
| `atlas.hcl` · `sqlc.yaml` · `compose.yaml` · `Taskfile.yml` · `.golangci.yml` | Tooling. `compose.yaml` is **the** dev database for the whole product (Postgres 17.6, port **5432**; credentials in the gitignored `.env`, see `.env.example`) and the gateway |
| `docs/adr/` · `docs/recon/` · `docs/table-ownership.md` | Go ADRs, stage reports, table → owning module |

## Tasks (`Taskfile.yml`, go-task; loads `.env`)

`task up` (db + gateway) · `task run` (:8001) · `task test` · `task lint` · `task check` (build, vet, test, lint) · `task session-diff` · `task sqlc` · `task migrate-diff NAME=…` · `task migrate-apply` · `task migrate-status`. Database tests need `DATABASE_URL` (from `.env`), and only read or roll back.

## Ports and the local gateway

| Port | What |
|---|---|
| 8080 | **Gateway** (Caddy, `compose.yaml` service `gateway`). The Next.js apps' `BACKEND_API_URL` points here |
| 8000 | Express backend (`DailyBread/apps/backend`), the gateway's default upstream; it still receives `/webhooks/clerk/admin` (until 8F) and `/webhooks/flutterwave` through the gateway's `@expressWebhooks` |
| 8001 | Go backend; the gateway sends it only the paths in `deploy/local/Caddyfile`'s `@go` matcher (today `/health`, `/ready`, the three `…/auth/session`, since the 8E cutover every other `/webhooks/*`, and since 8F-1 **GET** `/api/admin/v1/users` and `/api/admin/v1/users/*` (`@goIdentityReads`)) |

**Webhook tunnel:** ngrok points at the **gateway (`:8080`)**, never at a backend, so moving a webhook is a Caddyfile change (since the 8E cutover, 2026-12-04). The merchant and customer Clerk endpoints (`/webhooks/clerk/{merchant,customer}`) are served by Go; the admin one by Express.

Moving a route to Go = build it here, prove it byte-equal with the diff harness, then add its path or prefix to `@go` (`docker compose restart gateway`). Reverting = removing the line. Frontends never change.

## Proving a route move: the diff harness (`cmd/sessiondiff`)

`task session-diff` (Express on :8000 and `task run` on :8001 both up) creates a principal for every case, signs each in through the **development** Clerk instance as its app's browser would (Frontend API with the app's `Origin`, so the token carries `azp`), sends the same token to Express and to Go, and requires the same status and the same bytes. Then it deletes everything it created and verifies by count: 0 rows, 0 Clerk users. It exits non-zero on any DIFF or on an incomplete cleanup.

- **Session cases today (31):** admin GLOBAL / COUNTRY with every nav dot / COUNTRY with none / CITY / CITY of an INACTIVE city / no role / no scope / suspended / unlinked; merchant in every lifecycle state, ACTIVE with and without go-live, banned, inactive, unprovisioned; customer empty / with an address book and markets (each serviceability status) / suspended / unprovisioned.
- **Identity reads (8F-1):** four more admin actors (identity admins: GLOBAL; COUNTRY with only MANAGE; with RECOVER + profiles:read; with profiles:read only) join the admin session cases, and 14 target admins (rows only: every status, an expired invite, setups PENDING/COMPLETED/CANCELLED in every lane, role-less, scope-less, super_admin, another country, an inactive city, an invalid role/scope pair, a stale grant and an inactive marker permission, availability fields; no two with the same `createdAt` or `openedAt`, because Postgres returns tied rows in heap order, which Express's own per-request `lastSeenAt` write changes, so not even Express repeats it). Every actor but `admin-country-quiet` sends all 91 identity requests (each route; status, search including `%` and `_`, role, country, lane and mode filters; paging edge cases such as `abc`, `0`, `-1`, `1.7`, `0x2`, a repeated key; unknown ids, the system user, self). The one declared normalisation: `lastSeenAt`/`updatedAt` on a fixture actor's own row (Express writes them fire-and-forget per request); every other byte must match. It prints a MATCH/DIFF count per route.
- **The two unprovisioned cases differ from Express by design (8E):** Go provisions on the first request. They pass when Express answers 401 `MERCHANT_USER_NOT_FOUND` / 503 `CUSTOMER_ACCOUNT_PENDING`, Go then answers 200 (its log shows `iam_provisioned_without_webhook`), and Express, asked again, returns Go's bytes from the row Go created. That last step also proves the provisioned row is what Express itself would serve.
- **Safety, enforced in code:** only `sk_test_` keys and `*.clerk.accounts.dev` issuers (read from `../DailyBread/apps/backend/.env`); only `+clerk_test` users whose email carries the run's marker; only `DATABASE_URL` on localhost; only the tables in `fixtureTables`; every user and row is written to a manifest **before** the run goes on. It never prints a token, a key or a body: a DIFF names JSON paths and kinds, and both bodies go to `OUT` (default the OS temp dir; keep it outside the repository).
- **Webhooks:** creating users fires the Clerk webhooks: merchant and customer to Go (each delivery becomes a `ClerkWebhookEvent` row, swept by Clerk id at cleanup and counted in the verify), admin to Express. Admin rows are inserted `active` before their Clerk user (otherwise the admin webhook deletes the user and writes a security audit); database rows are deleted before Clerk users, so `user.deleted` finds nothing.
- **A run that dies:** `go run ./cmd/sessiondiff cleanup -manifest <OUT>/manifest-<marker>.json` finishes the cleanup (with `.env` loaded).
- **Shadow mode** (`sessiondiff shadow -out DIR`, then `EXPRESS_UPSTREAM=host.docker.internal:8009 docker compose up -d --no-deps gateway`) compares the apps' own session traffic, and the ERP's identity reads (`MATCH (but lastSeenAt/updatedAt)` marks a body that differs only in those), while a person uses them; restore with `docker compose up -d --no-deps gateway`.
- **A new route move** adds its cases to `cmd/sessiondiff/run.go` (fixtures through `fixtures.insert`, which records them) and its path to `paths`.

## Architecture rules (Go ADR-0001)

1. **Module boundary and public surface.** A module's root package holds **only its public contract** (types, interfaces, policies, permission keys, errors) **and its wiring** (`Module`, `New`, the route table with each route's policy, one-line delegates that satisfy another module's interface). All implementation (SQL/pgx, token verification, HTTP handlers, session assembly, webhook processing) lives under `modules/<name>/internal/`, which the compiler keeps private. Modules call each other only through the other's root package, never with sqlc rows.
   - When the implementation needs the contract's types, they live in the module's internal packages and the root re-exports them as **aliases** (`type Actor = core.Actor`, `type AdminRecord = admin.Record`), so internal packages never import the root that wires them (no import cycle).
   - **IAM realm separation** (`TestRealmIsolation`): realm-agnostic code under `iam/internal/core`, each realm's under `iam/internal/realms/<realm>`; the core imports no realm and no realm imports another; only the root wires them (`realms.go`). A new realm (courier) is a package under `realms/`, a `queries/<realm>.sql`, its `CLERK_<REALM>_*` config and its entries in `realms.go` + `contract.go`; no core file changes.
   - **Enforced** by `TestModuleRootIsContractOnly` (`internal/app/architecture_test.go`): a root `.go` file may not import pgx, `platform/database` or any `sqlc` package, nor declare a function taking `http.ResponseWriter`. Test files are exempt: black-box tests of the module's public surface stay in the root (`iam/realm_test.go`, `session_test.go`); tests of an internal unit sit beside it.
2. **`platform` is a leaf:** it never imports `modules` or `app`; `modules` never import `app` (depguard, `task lint`).
3. **Audiences and policy.** Groups: admin `/api/admin/v1`; merchant `/api/merchant/v1` **and** `/api/meta/v1`; customer `/api/customer/v1`; courier `/api/courier/v1`. Register with the full Express path: `r.Customer.Handle("GET /api/customer/v1/…", auth.Public, h)`. **Secure by default:** every route passes `auth.Required` or `auth.Public`; an unset policy is enforced as Required and fails `TestEveryRouteHasAnExplicitPolicy`. The group only identifies the caller; authority (permissions, scope, account state) is loaded from the database by IAM, never from token claims. **Admin routes** use `iam.Permission(key)`, `iam.AnyPermission(...)` or `iam.SelfScoped(reason)` (`TestEveryAdminRouteHasAPermission`); data is narrowed with `iam.AdminAuthorityOf(actor)`'s `Scope.Filter/Args`. **Merchant routes** take the merchant from `iam.ActingMerchant(r)`, never from the client. `TestIsolationMatrix` probes every Required route with every other realm's token and every malformed own token.
4. **Wire compatibility with the Express backend:** same paths, status codes and **error codes**; envelope `{status,message?,data}` / `{status,message,code,errors?}` via `httpx.OK/Created/Success` and returned errors (`httpx.NewError`, `httpx.Validation`); JSON times as `httpx.Time` (`…T10:05:06.789Z`); 401 `MISSING_TOKEN` / `INVALID_TOKEN`; header `x-correlation-id`. A store returns `database.ErrNotFound` for "not found"; unique/FK/connection errors map automatically.
5. **Timestamps are UTC.** Columns are `TIMESTAMP(3)` without zone holding UTC (as Prisma). `database.AfterConnect` installs a codec that converts to UTC before writing (stock pgx writes the local wall clock) and sets the session `TimeZone` to UTC. Never bypass the pool's `AfterConnect`.
6. **Enums** are registered on every connection from the catalog (`database.RegisterEnums`); a new enum needs no code.
7. **Tables have one owning module**: `docs/table-ownership.md`. One writer per table while Express runs (below).
8. **sqlc:** one `sql:` entry per module in `sqlc.yaml` (template inside), `schema: db/migrations`, `omit_unused_structs: true`.
9. **No new dependency** without a reason recorded in an ADR (stdlib first: `net/http` ServeMux, `log/slog`, `encoding/json`).

## Local databases (`compose.yaml`)

| Service | Port | What |
|---|---|---|
| `db` | 5432 | **The** dev database for Go and the Turborepo's Express API. Volume `pgdata`. Built only by `atlas migrate apply`; then `pnpm db:seed` in `../DailyBread` |
| `atlas-dev` | 5433 | Atlas's scratch ("dev") database: empty Postgres 17.6 that `migrate diff` / `schema diff` / `migrate validate` replay SQL into. tmpfs, no volume, never holds data. It is the default `dev_url` in `atlas.hcl`. **On demand** (compose profile `tools`) |

- `docker compose up -d --wait` (`task up`) starts `db` and the `gateway`, not `atlas-dev`. `task migrate-diff` starts `atlas-dev` itself. **Before `atlas migrate diff`** (or `schema diff` / `migrate validate`), start the scratch DB: `docker compose --profile tools up -d --wait atlas-dev`. Stop it afterwards with `docker compose --profile tools stop atlas-dev` if you like; it holds nothing. `migrate apply` and `migrate status` need only `db`.
- Credentials for `db` live in the gitignored `.env` (template `.env.example`); percent-encode special characters of the password inside `DATABASE_URL` (`#` → `%23`).
- Atlas does not read `.env`; the `task migrate-*` tasks load it. To run `atlas migrate … --env local` by hand, load it first:
  - bash: `set -a; . ./.env; set +a`
  - PowerShell: `Get-Content .env | ? { $_ -match '^\w+=' } | % { $k, $v = $_ -split '=', 2; Set-Item "env:$k" $v.Trim("'") }`
- `atlas` (v1.4.0) and `sqlc` (v1.31.1) are in `~/bin`, which only Git Bash puts on `PATH`; in PowerShell call `& "$HOME\bin\atlas.exe"`. So `task sqlc` and `task migrate-*` find them from Git Bash; for PowerShell, add `%USERPROFILE%\bin` to the user `PATH`. `task` (go-task) and `golangci-lint` are in `~/go/bin`, which is on `PATH` everywhere.
- Do not use `docker://` dev URLs on this machine: Atlas dials a LAN address and times out.

## Schema rules (non-negotiable)

1. **Atlas is the only thing that changes the database structure.** No `psql` DDL, no Prisma migrate, no `db push`, no hand-run SQL against a shared database. Every change is an edit to `db/schema/`, then `atlas migrate diff <name> --env local`, then `atlas migrate apply`.
2. **Every generated migration is read before commit.**
   - Atlas emits a rename as drop + add, which destroys data. Renames are hand-written `ALTER … RENAME` (ADR-0002).
   - Destructive statements need explicit approval.
   - After editing a migration by hand, run `atlas migrate hash`.
3. **An applied migration is never edited.** Fix forward with a new migration. The free plan has no `migrate down`; rollback is a forward migration or a dump restore.
4. **Express reads this schema through Prisma** (`@repo/db`, `../DailyBread/packages/database`).
   - Its `schema.prisma` is **hand-maintained**. A change to a table Express uses is one piece of work: migration + the matching `schema.prisma` edit + `pnpm db:check` exiting 0 + the Express change.
   - `pnpm check-types` must stay 5/5.
   - **Never `prisma db pull`**: it deletes the schema's comments and emits an invalid schema (recon 02 §5).
   - `db:check` ignores partial indexes and CHECKs; those are checked here, by name.
6. **Paired PRs for a migration.** A Go PR that adds a migration Prisma can see (anything but partial indexes, CHECKs and comments) is one half of a pair:
   - Its description **links the paired DailyBread PR** (the `schema.prisma` edit, plus any Express change), and that PR links back.
   - **The Go PR merges first.** DailyBread's CI builds its database from Go `main`, so the DailyBread PR goes green only once the migration is on `main`: re-run its CI after the Go merge, then merge it.
   - Between the two merges DailyBread `main` is expected to fail `db:check`. Keep that window short.
   - Safety net: a push to Go `main` that changes `db/migrations/` triggers DailyBread's CI within minutes (`.github/workflows/dailybread-schema-check.yml`, `repository_dispatch` with the `DAILYBREAD_DISPATCH_TOKEN` secret), and DailyBread's CI also runs nightly. A red run there means a schema change landed without its pair.
5. **Physical names are permanent** (Go ADR-0002 §3.6; there is no snake_case migration): quoted PascalCase tables, camelCase columns, `TEXT` ids, `TIMESTAMP(3)`, Postgres enum types with today's value order (order changes `ORDER BY`). Constraint and index names are a contract too: Express's `errors/prismaUnique.ts` matches `<Table>_<column>_key`.
6. **Hand-written objects** (the CHECK and seven partial unique indexes in ADR-0006 §6, including `MerchantUser_email_active_key` and `ConsumerAccount_email_active_key` from 8E) must stay in `db/schema/` by name.
7. **`id` and `updatedAt` have database defaults** (`(gen_random_uuid())::text`, `CURRENT_TIMESTAMP`; migration `20261203163000`). Prisma relies on the id default. A default never bumps `updatedAt` on UPDATE, so **every UPDATE sets `"updatedAt"`** explicitly, and a new table with these columns gets the same defaults.
8. **Free Atlas only.** No triggers, functions, views, extensions, sequences or domains in `db/schema/`; those need Atlas Pro.

## Shared-database rules while Express runs (ADR-0004)

- One writer per table. Go may read a table Express writes, never write it. **One recorded exception** (ADR-0004 §2, from 8E): column-disjoint writes on `MerchantUser` and `ConsumerAccount`, only through `iam/internal/core/store/queries/{merchant,customer}.sql` (+ AuditLog/inbox in `inbox.sql`), checked by `TestGoWritesOnlyItsColumns` (`docs/table-ownership.md`).
- No dual writes.
- Optimistic concurrency: conditional `UPDATE … WHERE "updatedAt" = $expected`, with a 409 on zero rows.
- Scheduled jobs take `pg_try_advisory_xact_lock(hashtext('job:<name>'))` with the same names as Express.

## Git

Own history. Never commit or push unless asked. Never nest the Turborepo or any other repository in here.
