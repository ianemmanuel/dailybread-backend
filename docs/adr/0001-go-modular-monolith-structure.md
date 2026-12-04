# ADR-0001 (Go backend): modular-monolith structure

- **Status:** accepted (stage 7), with two amendments from review: secure-by-default route policy (rule 3) and UTC timestamps (rule 4).
- **Scope:** this repository. The product-wide ADRs (0001–0006) are in `../DailyBread/docs/architecture/adr/`. Their numbers are independent of this file's, so cite this one as "Go ADR-0001".
- **Read for this ADR** (Express backend, `DailyBread/apps/backend/src`):
  - `bootstrap/app.ts`, `routes/index.ts`, `routes/health.ts`, `bootstrap/{startup,shutdown,readiness}.ts`
  - `helpers/api-response/response.ts`
  - `errors/{ApiError,ZodError,PrismaError}.ts`, `middleware/error/error.middleware.ts`
  - `middleware/logger/requestLogger.ts`, `middleware/rateLimit/identifyCaller.ts`, `config/{cors,rateLimit}.ts`
  - `env.ts`, the admin, customer, merchant and meta route roots, and the webhook routers.
  - Also the three Next.js apps' `.env` files and their `lib/api` clients.

## 1. Context: what the Express backend actually does

### 1.1 Routes

| Mount | Audience (Clerk instance) | Auth at the mount |
|---|---|---|
| `/api/admin/v1/…` | admin | `adminAuthChain` on the whole router: verify the token, load the admin user, check it is active, load permissions, apply the scope filter. `requirePermission()` is applied per route. |
| `/api/merchant/v1/…` | merchant | `merchantAuthChain` on the whole router: verify the token, then load the merchant context. Some sub-routers also apply `requireMerchantState("ACTIVE")`. |
| `/api/meta/v1/…` (countries, merchant-types) | **merchant** | the same `merchantAuthChain`. **The path segment is not the audience.** |
| `/api/customer/v1/…` | customer | **No chain at the mount.** Most customer routes (browse, storefront, cart pricing) are deliberately public. Account routes apply auth per sub-router. |
| *(none)* `/api/courier/…` | courier | Doesn't exist. `CLERK_COURIER_*` is in `env.ts`, but no routes use it. |
| `/api`, `/api/info` | — | Service-info JSON, not the envelope. |
| `/webhooks/clerk/{admin,merchant,customer}` | Svix signature | Raw body, mounted before `express.json`. Answers `{received:true}` or `{error:"Webhook processing failed"}`, not the envelope. |
| `/webhooks/flutterwave` | HMAC | Raw body. Answers `{received:…}`. |
| `/health`, `/ready` | none | At the root, ahead of the rate limiter. |

### 1.2 Middleware order (`app.ts`)

1. `requestLogger` (pino-http, correlation id)
2. `cors`
3. `helmet`
4. `cookieParser`
5. health routes
6. raw-body webhooks
7. `express.json` / `urlencoded` (1 MB)
8. `identifyCaller` (best-effort Clerk verify, used only to key the rate limiter)
9. rate limiters (general, then expensive)
10. `/api` router
11. `errorHandler`

### 1.3 Response envelope (`sendSuccess` / `sendError`)

```jsonc
// success: 200 by default; 201 etc. where the handler says so
{ "status": "success", "message": "…optional, omitted when empty…", "data": <T> }

// error
{ "status": "error", "message": "Human sentence.", "code": "SCREAMING_SNAKE",
  "errors": [ { "field": "items.0.qty", "message": "…" } ] }   // errors: only when non-empty
```

- `code` is in practice always present: `ApiError` defaults it to `"API_ERROR"`.
- `errors[].field` is the Zod path joined with `.`. It is omitted for form-level issues.
- The frontends branch on `code`: for example `MISSING_TOKEN`, `INVALID_TOKEN`, `AUTH_REQUIRED`, `CUSTOMER_ACCOUNT_PENDING`, `MERCHANT_USER_NOT_FOUND`, `SERVICE_UNAVAILABLE`. A `code` is therefore part of the API contract, exactly like a path.

**Error mapping in `errorHandler`:**

| Source | Status | `code` | `message` |
|---|---|---|---|
| Thrown `ApiError` | as thrown | as thrown | as thrown |
| Zod validation | 400 | `VALIDATION_ERROR` | `Validation failed for: a, b.` (or `Validation failed.`), plus `errors[]` |
| Unique violation (P2002) | 409 | `DUPLICATE_RECORD` | `A record with this <fields> already exists.` |
| Record not found (P2025) | 404 | `NOT_FOUND` | `Record not found.` |
| Foreign-key violation (P2003) | 400 | `INVALID_REFERENCE` | `Referenced record does not exist.` |
| Database unreachable | 503 | `SERVICE_UNAVAILABLE` | `We're having trouble connecting right now. Please try again shortly.` |
| Anything else (a bug) | 500 | `INTERNAL_SERVER_ERROR` | `Internal server error.` (logged at error level) |
| Rate limit | 429 | **none** | `{status:"error", message}` |

**Quirks:**
- An **unmatched route** gets Express's default **HTML** `404 Cannot GET /x`. There is no JSON not-found handler.
- A refused CORS origin becomes a 500 `INTERNAL_SERVER_ERROR`.
- Dates serialise as `Date.toJSON()`, always `YYYY-MM-DDTHH:mm:ss.sssZ` (three fraction digits, `Z`). The schema's one `Decimal` field serialises as a string.

### 1.4 Correlation id

- The header is `x-correlation-id`. An inbound value is trusted; otherwise a UUID is generated.
- Express echoes the header **only when it generated the id**.
- The log key is `correlationId`.

### 1.5 Health and readiness

- `GET /health` → `200 {"status":"ok"}`. It runs no checks.
- `GET /ready` → `200 {"status":"ready"}` or `503 {"status":"not ready"}`. This is a **flag**:
  - It is set once bootstrap finishes (Prisma connected, external services started).
  - It is cleared first thing on SIGTERM/SIGINT.
  - **It does not ping the database per request.**
- Shutdown: clear the flag, stop jobs, `server.close`, drain the audit queue, disconnect Prisma, with a 15 s hard exit.

### 1.6 How the Next.js apps call the Express backend

- All calls go **server-side** through `BACKEND_API_URL`. No `NEXT_PUBLIC_*` backend URL exists.
- The values are inconsistent:

| App | `BACKEND_API_URL` (`.env`) |
|---|---|
| customer-app (port 3003) | `http://localhost:8000` (the code appends `/api/…`) |
| erp | `http://127.0.0.1:8000/api` |
| merchant-dashboard | `http://127.0.0.1:8000/api` |

- The customer app also sends `BACKEND_INTERNAL_KEY` (`x-db-internal-key`) and `x-db-client-ip` for rate-limit attribution. A gateway must pass both through unchanged.

## 2. Decision: layout

```
cmd/api/main.go                       entrypoint: load config, build app, run. Nothing else.
internal/
  app/                                composition root: the ONLY package that imports every module
    app.go                            builds platform services, mounts routes, owns lifecycle
    modules.go                        the one list of enabled modules (empty in stage 7)
  platform/                           technical plumbing, no business logic
    config/                           env → typed Config, validated at startup; all errors at once, exit 1
    logger/                           slog: JSON in prod, text in dev
    database/                         pgxpool, enum registration, WithTx
    httpx/                            server, router groups, middleware, envelope, errors, JSON decode
    auth/                             Audience, Principal, Authenticator interface, deny-all default
    health/                           /health, /ready
  modules/<name>/
    <name>.go                         PUBLIC: Module value + the API other modules may call
    internal/                         PRIVATE (Go's internal/ rule: only modules/<name>/... can import)
      domain/                         entities, rules, domain errors; no DB, no HTTP
      service/                        use cases
      store/queries/*.sql             sqlc input
      store/sqlc/                     sqlc output (generated)
      http/{admin,merchant,customer,courier}/   handlers by audience
db/schema/  db/migrations/            Atlas (unchanged; schema may later split per module)
deploy/local/Caddyfile                local gateway
docs/adr/  docs/recon/  docs/table-ownership.md
atlas.hcl  sqlc.yaml  compose.yaml  Taskfile.yml  .golangci.yml
```

The current `internal/db/{dbgen,paritycheck}` and `db/queries/parity_spike.sql` are deleted (recon 02 §4.1). The enum lesson moves into `platform/database`, with a test.

## 3. Rules

1. **Module boundary.**
   - A module's internals live under `modules/<name>/internal/`. The Go compiler refuses imports of them from outside `modules/<name>/`.
   - Modules call each other only through the other module's root package (`modules/<other>`).
   - The root package exposes **its own types**, never sqlc rows or `internal/domain` types. Otherwise the boundary leaks through signatures.
2. **Platform is a leaf.**
   - `platform/**` never imports `modules/**` or `app`. `modules/**` never imports `app`.
   - Enforced by golangci-lint `depguard`.
   - Platform packages may import each other: `httpx` uses `auth` and `logger`.
3. **Audiences.**
   - The four audiences are admin, merchant, customer and courier, each a separate Clerk instance with its own `Authenticator`.
   - Routes are mounted per **audience group**, and a group owns one or more path prefixes:

     | Group | Prefixes |
     |---|---|
     | admin | `/api/admin/v1` |
     | merchant | `/api/merchant/v1`, **`/api/meta/v1`** |
     | customer | `/api/customer/v1` |
     | courier | `/api/courier/v1` (new; no Express counterpart) |

   - **Authentication is not authorisation.**
     - The group's middleware only *resolves* identity: Clerk token → `Principal{Audience, ExternalAuthID}`. It verifies the signature, issuer and `azp`, as the Express backend does.
     - It does **not** refuse the request; an invalid token simply leaves the caller anonymous. The **per-route policy** decides.
   - **Secure by default.** Every route carries a policy: `auth.Required` or `auth.Public`.
     - `auth.Required` refuses an anonymous caller with the same two 401s that all three Express verify-token middlewares send:
       - no `Authorization: Bearer <token>` header (absent, empty or another scheme) → `{message:"Missing or malformed token", code:"MISSING_TOKEN"}`;
       - a bearer token that does not verify → `{message:"Unauthorized", code:"INVALID_TOKEN"}`.
       The customer app maps both codes to copy (`lib/api/error-copy.ts`). `auth.BearerToken` reads the header exactly as Express's `extractBearerToken` does.
     - A route registered **without** a policy is treated as `Required` at runtime.
     - A test walks every registered route and fails if any lacks an explicit policy, so "public" is always a visible, reviewed decision.
     - **This deliberately differs from the Express backend**, where a route is protected only if its router applies an auth chain, and the customer router applies none at its mount.
     - Authority (admin user, permissions, scope; merchant state) is loaded from the database by **IAM**, never from token claims.
   - Stage 7 ships the interface and a **deny-all** default: no token ever verifies, so every `auth.Required` route answers 401 and public routes still work. IAM provides the real implementation next stage.
4. **Wire compatibility with the Express backend.** A route moves from Express to Go with no frontend change, so Go reproduces:
   - The same paths, methods, status codes and **error codes**.
   - The envelope in §1.3: `message` is omitted when empty, and `errors` is omitted when empty.
   - Timestamps as `YYYY-MM-DDTHH:mm:ss.sssZ` (UTC, exactly three digits). `httpx` provides a JSON time type for this; plain `time.Time` would emit a variable number of digits.
   - **Timestamp columns hold UTC.** Every timestamp column is `TIMESTAMP(3)` without time zone, and Prisma writes and reads them as UTC. Go does the same, whatever the machine's zone (development runs on Africa/Nairobi):
     - pgx's default `timestamp` codec **encodes the wall clock and drops the zone**, so a Nairobi `time.Now()` would be stored 3 hours ahead. `platform/database` replaces the codec on every connection with one that converts to UTC before encoding; scans already return UTC.
     - Every connection also sets the session `TimeZone` to `UTC`, so `CURRENT_TIMESTAMP` defaults (`updatedAt`, `createdAt`) mean the same instant whatever the server's setting.
     - A test sets the process's local zone to Africa/Nairobi and round-trips a timestamp.
   - `x-correlation-id`: trusted inbound, generated otherwise, **always echoed** (a harmless fix). The log key is `correlationId`.
   - The `/health` and `/ready` bodies.
   - Validation failures as 400 `VALIDATION_ERROR`, using Express's message format and dotted field paths.
   - Unknown JSON fields are **ignored**, not rejected, matching Zod's default strip.

   **Deliberate differences:**
   - An unmatched route, or a wrong method, under a Go-owned prefix answers JSON `404 {status:"error", message:"Route not found.", code:"NOT_FOUND"}`, never HTML and never 405. The Express backend sends HTML there; no client parses it.
   - Every route needs an explicit policy, and an unmarked route requires authentication (rule 3).
   - A malformed JSON body answers 400 `INVALID_JSON`, and a body over 1 MB answers 413 `PAYLOAD_TOO_LARGE`. The Express backend answers 500 `INTERNAL_SERVER_ERROR` for both, because body-parser errors are not `ApiError`s.
   - Postgres errors map by SQLSTATE:

     | SQLSTATE | Maps to |
     |---|---|
     | `23505` | 409 `DUPLICATE_RECORD` (fields parsed from the constraint name `<Table>_<cols>_key`, which is frozen; see `backend/CLAUDE.md` rule 5) |
     | `23503` | 400 `INVALID_REFERENCE` |
     | `pgx.ErrNoRows` | 404 `NOT_FOUND`, **only when a store returns it as `NotFound`** |
     | connection failure | 503 `SERVICE_UNAVAILABLE` |
5. **Table ownership.**
   - Each table has one owning module, and other modules go through that module's API.
   - `docs/table-ownership.md` lists table → owning Go module → writer today. Today the writer is the Express backend for all 79 tables. Rows are added as modules arrive.
   - ADR-0004's rule still applies: one writer per table, so Go writes a table only after its capability has been cut over.
6. **sqlc: one package per module.**
   - Each module gets one `sql:` entry in `sqlc.yaml`: `queries: internal/modules/<m>/internal/store/queries`, `out: …/store/sqlc`, `package: sqlc`, `schema: db/migrations` (the applied history). (IAM's is `internal/core/store/…`, one query file per realm; see Go ADR-0002 §2.1.)
   - Set **`omit_unused_structs: true`**. Without it, every module's package gets all 79 table structs and 56 enums.
7. **Local gateway (Caddy in `compose.yaml`).**
   - One port, default upstream the Express backend. Explicit path prefixes go to Go; stage 7 sends only `/health` and `/ready`.
   - Caddy runs in Docker and reaches both servers on the host through `host.docker.internal`.
   - Headers pass through unchanged (`Authorization`, `x-db-*`, `x-correlation-id`, `Svix-*`), and so do raw bodies.
8. **Schema stays where it is.** Atlas and `db/schema/` are unchanged by this ADR. Splitting `schema.sql` per module is a later, mechanical change.

## 4. Challenges to the brief

| Brief | What the code shows | Proposal |
|---|---|---|
| Routes mounted as `/api/<audience>/v1` | `/api/meta/v1` is **merchant**-audience, and courier has no routes at all | An audience group owns a **list** of prefixes (rule 3). The merchant group gets `/api/meta/v1`. |
| "Each group gets its own Authenticator"; deny-all default | The customer group is mostly public. Deny-all at the group would also break public routes once they move. | The group *resolves* identity and never refuses; a per-route policy decides. **Amended on review:** secure by default, so a route is public only when marked `auth.Public` (rule 3). Deny-all means "never verifies". |
| `/ready` = DB ping | The Express `/ready` is a lifecycle flag with no DB ping | Do both: 503 before startup completes and from the first shutdown signal, otherwise a `Ping` with a 1 s timeout. Same bodies as Express. |
| "Request ID" middleware | The Express backend uses `x-correlation-id` / `correlationId` | Use those names so a log search finds both servers. |
| Gateway on "a single port"; frontends point at it | The Express backend owns `:8000`, and that port is likely also where the Clerk/Flutterwave webhook tunnel points. `BACKEND_API_URL` differs between apps. | Gateway on **`:8080`**, Go on **`:8001`**, the Express backend stays on `:8000`. Each app's `.env` changes only host:port (keeping its own `/api` suffix or not). Going back is one line, and the webhook tunnel is untouched. |
| `errors` and "envelope exactly" | The Express backend emits a 500 for CORS refusals, HTML 404s, and a code-less 429 | Mirror the envelope and codes; don't copy the HTML 404 (rule 4). Go has no CORS (all callers are server-side) and no rate limiter in stage 7; both are added when a module's routes need them. |
| sqlc schema from `db/migrations`, one package per module | Without `omit_unused_structs`, every package duplicates every table and enum | Turn it on (rule 6). |
| Enum registration (recon 02 §4.1) | 56 enums; a hard-coded list would drift | `AfterConnect` reads the enum names from `pg_type` (`typtype='e'` in `public`), then calls `LoadTypes` on the **unquoted** names plus `_<name>` arrays, and registers them. A test round-trips an enum array, and asserts that the registered type count equals the catalog's. |

## 5. Library choices (stdlib first)

| Need | Choice | Why |
|---|---|---|
| Router | **stdlib `net/http.ServeMux`** (method + `{wildcard}` patterns) | No dependency, and enough for audience groups: each group is a sub-mux behind its middleware. We need two small `httpx` helpers: a JSON catch-all 404, and turning the mux's plain-text 405 into that 404. chi would give these for free, but it is the first thing to add only if group or middleware plumbing proves clumsy. |
| Config | **stdlib `os.LookupEnv`** + a typed loader in `platform/config` | It collects every problem and fails fast, like `env.ts`. Go never reads `.env`; Taskfile's `dotenv: ['.env']` loads it for `task run`. |
| Validation | **Hand-written `Validate() []httpx.FieldError`** per request type, plus helpers | It produces Express's exact message and field paths. go-playground/validator is a reflection-heavy tag language whose messages we would have to rewrite anyway. |
| JSON | stdlib `encoding/json` | Unknown fields are ignored (Zod parity), with a 1 MB body limit like `express.json`. |
| Logging | stdlib `log/slog` | JSON handler in production, text handler in development. |
| Database | `jackc/pgx/v5` + `pgxpool` (already in `go.mod`) | sqlc's `pgx/v5` target. |
| IDs | stdlib `crypto/rand` (UUID v4 helper in `httpx`) | Used only for correlation ids. Row ids come from the database default. |
| Tests | stdlib `testing` + `net/http/httptest` | DB tests skip unless `DATABASE_URL` is set, and run inside a rolled-back transaction. |
| Lint | golangci-lint v2 + `depguard` | Rule 2. |
| Tasks | go-task (`Taskfile.yml`) | Cross-platform. **Not installed yet**: `go install github.com/go-task/task/v3/cmd/task@latest`; golangci-lint is installed from its release binary. |
| Gateway | `caddy:2` image (pinned in part B) | Runs in Docker, so there is no host install. |

**Stage 7 adds no new Go module dependency.** `go.mod` stays at pgx only.

## 6. Consequences

- The boundaries are mechanical: `internal/` is enforced by the compiler, and `platform ↛ modules` by depguard. Only `app` sees every module.
- Moving a route means building it in Go, adding its prefix to the Caddyfile and verifying it. No frontend change, and a one-line revert.
- Express-compatibility code (the envelope, the timestamp format, the error codes) lives in `httpx`. It is removed or relaxed only after the Express backend is retired.
- Go ADR-0001 and DailyBread ADR-0001 share a number. Always cite this one as "Go ADR-0001".
