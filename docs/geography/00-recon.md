# Geography & Coverage — Stage 0: Recon (read-only)

- **Date:** 2026-12-08
- **Spec:** `docs/geography/geography-coverage-spec.pdf` (v1.0, Stage 1 baseline locked; Stages 2-6 open).
- **Builds on:** `docs/recon/06-geography-recon.md` (2026-12-07, branch `docs/recon-06-geography`). Recon 06 holds the full inventory: every column, every route with its `path:line`, the frontend call sites and the bug list G-1…G-26. This report does not repeat it. It summarises it, checks the figures that matter, and adds what recon 06 did not cover: Go tooling readiness (C) and a gap analysis against the spec (D).
- **Nothing changed** except this file. Dev database: SELECT-only (2026-12-08: `Country` 193, `City`/`Zone`/`Region`/`Outlet`/`ConsumerAddress` 0, the same as recon 06).
- **Shorthand:** `E/` = `DailyBread/apps/backend/src/`, `A/` = `E/modules/admin/`, `S` = `backend/db/schema/schema.sql`, `G/` = `backend/internal/`, `GEO/` = `DailyBread/packages/geo/src/`, `R06 §n` = recon 06 section n.

---

## A. Existing Express implementation (the parity baseline)

### A.1 Models

All geometry is **GeoJSON in `jsonb`**. Points are `double precision` lat/lng pairs. There is no PostGIS, and `DailyBread/docs/architecture/deferred.md:8` lists "PostGIS (in-memory distance over a bbox prefilter, capped at 2000)" as deferred. Soft delete uses `GeoStatus ACTIVE|INACTIVE`. Full column, FK and index tables are in R06 §1.

| Model | What it really is | Geometry | Key constraints |
|---|---|---|---|
| `Region` `S:344` | **A group of countries** above the country level (e.g. a continental grouping), referenced by `Country.regionId`. Fields: name/slug/code/description/status | none | uniq `name`,`slug`,`code` |
| `Country` `S:367` | Country row + launch readiness (`readyForMerchantOnboarding`, `readyForCustomerOperations` + `…ReadyAt/ById`), `outletInspectionPolicy`, `timezones text[]`, legacy `currency`/`currencySymbol`, `currencyCode` → `Currency`. **No `updatedAt`** | none | uniq `code`,`name`,`slug` |
| `City` `S:407` | City + **the operating boundary** (`boundary` jsonb Polygon/MultiPolygon, `boundingBox`, `boundarySource` OSM/MANUAL, `osmId`), required IANA `timezone`, lat/lng fly-to centroid, deactivation fields | jsonb | uniq `code`, `slug`, `(countryId,name)`; FK Country RESTRICT |
| `Zone` `S:1144` | Capability container inside one city: `level` `ZoneLevel` (`REGISTRATION_ONLY`→`MARKETPLACE`→`PLATFORM_DELIVERY`→`FULL_OPERATIONS`, `S:68`), `operationalStatus` (`ACTIVE`/`SUSPENDED`/`MAINTENANCE`/`EMERGENCY`, `S:70`) + `pausedUntil`, `status`, `name` (ops) / `publicName` (customer) | jsonb `boundaries` | uniq `(cityId,name)`; FK City CASCADE |
| `ServiceArea` `S:2130`, `DeliveryZone` `S:799` | Earlier drafts of delivery logistics. Admin CRUD only, no reader, no frontend caller (R06 §2) | jsonb | uniq `(cityId,name)` |
| `MarketSignal` `S:1349` | Merchant/customer launch interest per city/zone (a point) | lat/lng | idx `(cityId,type,status)` |
| `Currency` `S:330` | PK `code`, `minorUnitDigits`. **Finance's**, per ADR-0005 / R06 §2 | — | — |

**There is no** Language model, Timezone model, address-reference model, sub-national administrative area, or locality below City.

### A.2 Endpoints

All are served by **Express**. The `@go` block in `deploy/local/Caddyfile` names no geography path. The per-route table (method, path, gate, service `path:line`, tables, filters, paging, side effects) is R06 §3.1–3.2. Totals:

| Group | Routes | Gate | Notes |
|---|---|---|---|
| Regions R1–R7 | 7 | `settings:geography:read/write` + service `isGlobal` | no frontend caller |
| Countries C1–C16 | 16 (+3 merchant-types routes on the same router, not geography) | same; lifecycle/readiness/region are GLOBAL-only | C1 pages with `page`,`pageSize`=10; C11 sorts and pages **in memory** |
| Cities Y1–Y9 | 9 | same | Y7 boundary save triggers the outlet zone recompute; Y9 calls Nominatim |
| Zones Y14–Y15, Z1–Z7 | 9 | `settings:zones:read/write/set_level` | Z3/Z4/Z5/Z6 send zone notifications (merchant + admin, in-app + email) |
| Market signals Y16–Y18, M1 | 4 | zones keys | |
| ServiceArea / DeliveryZone Y10–Y13, S1–S5, D1–D4 | 13 | geography keys | D1–D4 mounted at a doubled path (G-6) |
| Public / merchant / meta P1–P7 | 7 | P1/P2 public; P3–P6 `merchantAuthChain`+NON_BANNED; P7 `merchantAuthChain` only | P7 returns legacy `currency` |

Conventions shared by every admin geography write (R06 §3):
- envelope `sendSuccess`;
- audit through `auditService.log`, **fire-and-forget, outside any transaction**;
- **no transaction and no optimistic lock** on any geography write;
- out-of-scope refusals are **403 `SCOPE_FORBIDDEN`** after the lookup (G-5);
- Zod is not used here. Controllers destructure fields by hand.

### A.3 Seeds

- `db:seed` → `seedGeography` (`DailyBread/packages/database/src/seed/geography/countries.seed.ts:11-37`): 193 countries, upsert by `code`, created `INACTIVE`.
- `db:seed:finance`: 15 currencies, a backfill of `Country.currencyCode`, and one `CountryFinancialConfig` (KES).
- Dev helper `seed/dev/kenya-onboarding-test-data.ts`.

Cities, zones and regions are **never seeded**. They are entered by hand in the ERP, and the dev DB has none today.

### A.4 Shared types and frontend consumers

- **Types:** `@repo/types` `domain/{country,city,region,geography,customer}.ts` and `enums/geography.ts`. Drift is recorded in G-21.
- **Consumers:** 97 call sites (84 ERP, 5 merchant, 8 customer; R06 §4).
  - **ERP:** `app/(dashboard)/countries/**` (about 20 pages), `cities/**`, and `components/cities/geography/CityGeographyWorkspace.tsx`, which draws the city boundary and zones on Mapbox.
  - **Merchant app:** outlet create (P3–P5 coverage/placement preview) and onboarding countries (P7).
  - **Customer app:** markets (P1), city detail (P2), and serviceability/discovery/addresses (customer-owned routes that call into geography).
  - **No app** calls regions, service areas, delivery zones or finance currencies. The courier app does not exist.

---

## B. Dependencies on geography

### B.1 Go backend

| What | Where | Reads |
|---|---|---|
| IAM admin scope | `G/modules/iam/internal/realms/admin/scope.go` (`Tier` GLOBAL/COUNTRY/CITY; `Covers`, `Filter`, `Args`), re-exported `G/modules/iam/contract.go` | `AdminUserScope.countryId/cityId` (FK → Country/City, SET NULL, shape CHECK) and `City.countryId`/`City.status` for the CITY tier (`SCOPE_CITY_INACTIVE`) |
| Geography skeleton | `G/modules/geography/geography.go` (aliases + `OperatingCities`; no routes), `internal/geo/geo.go` (point-in-polygon, `ZONE_CAPABILITIES`, `findCityForPoint`), `internal/store/queries/cities.sql` | `City`, `Country`, `Zone` (read-only, 60 s cache) |
| Customer session | `G/modules/customer/internal/session/addressbook.go` via the geography root | operating cities/zones for address serviceability |

**Ownership (`docs/table-ownership.md`):**
- `Country`, `City`, `Zone` → geography, **writer Express** (read since 8D).
- `AdminUserScope` → iam (Go sole writer since 8F-2).
- Not listed yet: `Region`, `ServiceArea`, `DeliveryZone`, `MarketSignal`, `Currency`.

### B.2 Express and other modules that store location

| Data | Column(s) | Spec owner | Note |
|---|---|---|---|
| Outlet location + reach | `Outlet.latitude/longitude`, `deliveryRadius`, `deliveryZones jsonb`, `cityId` (**no FK**), `zoneId` (FK, **stored derivation**, rewritten by geography writes) `S:1186-1218` | Vendor & Outlet (location); **Delivery Management** (`OutletDeliveryArea`) | Today the radius lives on `Outlet`; there is no Delivery module. `Outlet.zoneId` recompute is post-commit best-effort (G-13) |
| Customer addresses | `ConsumerAddress` lat/lng (pin required), `countryId` (no FK); no stored city/zone (re-resolved on read) | Customer | matches the spec: geography supplies context only |
| Customer markets | `ConsumerMarket.cityId` → City | Customer | a "market" = country + city |
| Merchant country | `MerchantAccount.countryId`, `MerchantApplication.countryId` (RESTRICT) | Vendor & Outlet | |
| Orders | **none exist yet** (no `Order` table) | Orders & Checkout | the eligibility orchestration in spec §10 has no consumer to build against yet |
| Others with geo ids | `MealEscalation`, `AdminActionReason`, `MerchantCommissionConfig`, `CountryPaymentMethod`, `MealPlanBatchZone` (several without FKs, G-15); `HeroPromotion` (FK); finance/tax per-country tables (FK CASCADE) | their modules | consumers of `Country`/`City` lookups |

Read-side consumers in Express (≈40 service call sites: customer location chokepoint, merchant placement, admin outlets, currency resolution, outlet clocks via `City.timezone`, jobs) are listed in R06 §3.4.

**What outlet registration does today** (`E/modules/merchant/services/merchant.outlet.service.ts:54-70`, `merchant.placement.ts:95-130`):
- An outlet is refused **only** if it falls outside a city boundary that has been drawn (`OUTSIDE_CITY_BOUNDARY`).
- A city with no boundary allows registration anywhere.
- Inside the boundary, an outlet that falls in no zone gets the `REGISTRATION_ONLY` floor.

The spec's rule is different: an outlet must be inside an **authorized MarketplaceArea** (§4.4, locked decision 4).

---

## C. Go backend readiness

### C.1 Postgres and PostGIS

| Fact | Evidence |
|---|---|
| Dev DB image is stock `postgres:17.6`; `atlas-dev` uses the same image | `compose.yaml` (`db`, `atlas-dev`) |
| CI uses `postgres:17.6` for both the migrated DB and Atlas's dev DB; DailyBread's CI does the same to build from Go `main` | `.github/workflows/ci.yml:27,37`; `DailyBread/.github/workflows/*.yml:34` |
| **PostGIS is not installed or available** in the image. Available extensions include `btree_gist`, `cube`, `earthdistance`, `pgcrypto`; only `plpgsql` is installed | `pg_available_extensions` on the running `db` container, 2026-12-08 |

**What enabling PostGIS would take:**
1. Switch three images to one with PostGIS on 17.x (e.g. `postgis/postgis:17-3.5`): `db`, `atlas-dev`, and both CI workflows (Go and DailyBread). The `db` volume keeps its data across the image swap because the major version (17) is the same. This should be verified on a copy first.
2. Run `CREATE EXTENSION postgis` once per database, outside the free Atlas flow (see C.2).
3. Decide which schema the extension lives in. PostGIS by default creates the table `spatial_ref_sys` and about 1,000 functions in `public`. `public` is the schema that Atlas is scoped to (`search_path=public`) and that Prisma's `db:check` diffs. An extension placed in `public` would show up in both diffs.

### C.2 Atlas (v1.4.0, free plan)

- **Setup:** the desired state is plain SQL DDL in `db/schema/schema.sql` (one file). `atlas migrate diff --env local` replays it into `atlas-dev` (`:5433`) and writes `db/migrations/*.sql` + `atlas.sum`. `atlas migrate apply` is the only way to change a database. Revisions are kept in schema `atlas_schema_revisions` (`atlas.hcl`). Four migrations exist so far (baseline, id/updatedAt defaults, iam webhooks, outbox).
- **Project rule:** "Free Atlas only. No triggers, functions, views, extensions, sequences or domains in `db/schema/`" (`backend/CLAUDE.md` schema rule 9; ADR-0006 line 13).
- **Atlas docs** (https://atlasgo.io/features):
  - "Extensions" is listed as a **Pro** feature for PostgreSQL. The open (free) list is tables/columns, indexes, check/unique/exclusion constraints, FKs, enums and comments.
  - PostGIS types (`geometry`, `geography`) are **not documented** as supported on the free plan.
  - The documented way to pre-create an extension in the dev database (a `docker` block with a `baseline`) is **Pro** (https://atlasgo.io/concepts/dev-database).
  - A `docker://postgis/latest/dev` dev URL is documented, but `docker://` dev URLs time out on this machine (`backend/CLAUDE.md`).
  - The docs say nothing about `spatial_ref_sys`. The PostGIS guide URL returns 404.
- **Not tested** (no change allowed in this stage):
  - whether free Atlas v1.4.0 diffs a `geometry(Polygon,4326)` column and a GiST index correctly when the dev DB already has PostGIS;
  - whether it then tries to drop `spatial_ref_sys` or the extension's functions.

  This needs a throwaway spike against a separate PostGIS dev DB before Stage 6 commits to anything.
- **Likely free-plan paths** (Stage 6 decides):
  - **(a)** Enable PostGIS outside Atlas (an image init script or a one-time admin step), install it into a dedicated schema (e.g. `extensions`), and put geometry columns in `db/schema/` only if the spike shows free Atlas handles them.
  - **(b)** Hand-written migrations (`atlas migrate hash`) for the extension and spatial columns, kept out of `db/schema/`. CI's "migrate diff makes nothing" check would then need an exclusion.
  - **(c)** Buy Atlas Pro.
  - **(d)** No PostGIS for now: keep GeoJSON `jsonb` with Go-side geometry (the current approach) and revisit when volume demands it.

### C.3 sqlc (v1.31.1) and pgx

- `sqlc.yaml`: one entry per module (iam, merchant, meals, geography, customer).
  - Each entry uses `schema: db/migrations`, `sql_package: pgx/v5`, `omit_unused_structs: true`.
  - **No `overrides` / `db_type` mappings** exist anywhere.
- `go.mod`: the only direct dependency is `github.com/jackc/pgx/v5 v5.13.0` (ADR-0001 rule 9: no new dependency without an ADR).
- Today `City.boundary` and `Zone.boundaries` (jsonb) arrive as `[]byte` (`G/modules/geography/internal/store/sqlc/cities.sql.go:79`) and are decoded by `internal/geo`.
- A PostGIS `geometry` column:
  - sqlc has no built-in Go type for it; an unknown type falls back to `interface{}`.
  - pgx has no codec for it without a library such as `twpayne/go-geom` + `pgx-geom`, and adding one needs an ADR.
  - The dependency-free option: queries return `ST_AsGeoJSON(col)::jsonb` or `ST_AsBinary`, take input through `ST_GeomFromGeoJSON($1)`, and filter with `ST_Contains`/`ST_Intersects` inside SQL. Go then never handles a geometry value.
  - sqlc must parse those PostGIS functions in queries. sqlc's PostgreSQL catalog may not know them and would need type casts. **UNVERIFIED**, so it belongs in the same spike.
- **Prisma side:** Prisma 7 (`packages/database/package.json:18`) can describe a geometry column only as `Unsupported("geometry(…)")`.
  - Such a column cannot be read or written through the Prisma client, but `db:check` can describe it.
  - An extension in `public` would also need the `postgresqlExtensions` preview, or `db:check` would report drift.
  - While Express still reads `City.boundary`/`Zone.boundaries`, a PostGIS column has to be **added beside** the jsonb, not replace it, or Express breaks. That creates two copies of the geometry, and the "derive, don't store" invariant requires deciding which one is derived.

### C.4 Module template (IAM)

| Layer | IAM | Rule |
|---|---|---|
| Root package (contract + wiring only) | `iam/contract.go` (types as aliases of internal types), `policy.go` (permission keys/policies), `iam.go` (`New`, route table with a policy per route), `realms.go` (wiring), `admintools.go` | `TestModuleRootIsContractOnly`: no pgx/sqlc/`database` import, no `http.ResponseWriter` in the root |
| Internal units | `internal/core/{core,token,clerkapi,store,provision,webhook}`, `internal/realms/{admin,merchant,customer}`; admin further split into `catalog/`, `identity/` (handlers + pure policy) | one sub-package per real unit; realm isolation enforced by `internal/archtest` |
| Queries | `internal/core/store/queries/*.sql` → `store/sqlc/` (generated) | one sqlc package per module |
| Tests | Pure units beside their code (`scope_test.go`, `permissions_test.go`). DB tests use `testTx` (`iam/internal/realms/admin/directory_test.go:21-40`): open the pool from `DATABASE_URL` (skip if unset), one transaction, **always rolled back**. Black-box root tests (`realm_test.go`, `session_test.go`); fakes in `iamtest/` | `task test` = `go test ./... -count=1` with `.env` loaded. CI applies migrations to an empty Postgres first, so DB tests run against the empty schema plus fixtures |
| Parity | `cmd/sessiondiff` (reads, byte-equal Express↔Go), `cmd/dualrun` (writes: equal bytes, rows, side effects), `cmd/livecheck` (same-day check after the switch) | then add the paths to `@go` in the Caddyfile |
| Arch guards | `TestEveryRouteHasAnExplicitPolicy`, `TestEveryAdminRouteHasAPermission`, `TestIsolationMatrix`, `TestGoIsTheSoleWriterOf`-style writer guard | |

The geography skeleton already follows this shape (`geography.go` root; `internal/geo`, `internal/store`).

### C.5 Caddy

No geography path goes to Go. Every path in A.2 falls to the Express default upstream:
- `/api/admin/v1/{regions,countries,cities,zones,service-areas,delivery-zones,market-signals}*`
- `/api/customer/v1/geo/*`
- `/api/merchant/v1/cities*`
- `/api/meta/v1/countries`

`@go` today: `/health`, `/ready`, the three sessions, `/webhooks/*` (except Flutterwave), `/api/admin/v1/users*`, `/api/admin/v1/merchant-reviewers*`.

**Matcher trap:** `/api/admin/v1/countries/*` also serves the merchant-types routes (R06 §9 notes), so a prefix move must exclude them.

---

## D. Gap analysis against the spec

| Spec concept | Status | Where / why |
|---|---|---|
| **Country** (§4.1) | **EXISTS** | `Country`. Existence ≠ operating (all 193 `INACTIVE`) matches the spec. Readiness flags already split merchant onboarding from customer operations. Currency/compliance live on finance/compliance tables, as the spec wants |
| **AdministrativeArea** (§4.2) | **MISSING** | No sub-national division. **`Region` is not an administrative area**: it groups countries *above* country level (`Country.regionId`) |
| **City / Locality** (§4.3) | **PARTIAL** | `City` exists, but it is also the **market** (URL `/city/[slug]`, `ConsumerMarket.cityId`) and holds the **operating boundary**. No locality/municipality level |
| **MarketplaceArea** (§4.4) | **PARTIAL, merged into City** | The city boundary works as the marketplace boundary (outlet registration refuses `OUTSIDE_CITY_BOUNDARY`). But it is 1:1 with City and cannot span municipalities (§4.3: "must not assume one MarketplaceArea = one city"). A city with **no boundary allows registration anywhere**, whereas the spec requires an authorized area. Not independently configurable apart from City status |
| **OperationalZone** (§5) | **PARTIAL** | `Zone` belongs to a City (not a MarketplaceArea), with `operationalStatus` (activate/suspend/maintenance/emergency + `pausedUntil`, not enforced, G-14), level-derived capabilities, and its own boundary that must sit inside the city boundary. Areas inside the city but outside every zone fall to a `REGISTRATION_ONLY` floor |
| **Capabilities** (§6: registration, ordering, platform delivery, merchant delivery, pickup) | **PARTIAL** | `ZONE_CAPABILITIES` (`GEO/capabilities.ts:55`) maps a **linear level ladder** to flags (`canRegisterOutlet`, `canListOnDemand`, `canSelfDeliverOnDemand`, `canPlatformDeliverOnDemand`, meal-plan flags). The spec wants configurable, non-hardcoded capabilities. A ladder cannot express "platform delivery without merchant delivery". **Pickup is missing**. Level 0 = `REGISTRATION_ONLY` matches §6.2. "Configured vs activated vs temporarily restricted" (§6.3) is roughly level × operationalStatus × status |
| **OutletDeliveryArea** (§7.2, Delivery's) | **PARTIAL, wrong owner** | `Outlet.deliveryRadius` (+ an unused-looking `deliveryZones jsonb`), circle only, on the merchant's table. No Delivery module |
| **External delivery / cross-marketplace exclusion** (§7.1, 7.3, 7.4) | **MISSING** | Customer serviceability is point → city → zone, and an address outside every city is `OUTSIDE_COVERAGE`. No concept of an outlet serving outside its marketplace, or of excluding another marketplace's territory |
| **GeographicRestriction** (§8: polygon, category, reason, affected activities, schedule/lift, history) | **MISSING** | Nearest existing thing: zone-wide `operationalStatus` + `pausedUntil` + a reason. No polygon restrictions, categories or scheduling |
| **Coverage monitoring / analytics** (§9, 11.5) | **PARTIAL** | ERP city geography workspace (boundary + zones on Mapbox), outlet leaderboards/snapshots (C12, Y2), `MarketSignal` launch-interest panel. No delivery-coverage map, no overlap or external-coverage analysis |
| **Eligibility policy evaluation** (§10) | **PARTIAL** | `resolveCustomerLocation` / `resolveCapabilitiesForPoint` (Express) and `ResolveAtPoint` (Go) answer point → capabilities. No orders exist, so no orchestration |
| **ERP admin + RBAC + audit** (§11, §14) | **PARTIAL** | Reference/city/zone management exists with permission keys and audit. Missing: effective-dated changes and approval of sensitive changes. Audit is fire-and-forget (G-26). CITY-scope leak S-2 (G-1…G-4) |
| **PostGIS / spatial index** (§13.1, 13.3) | **MISSING** | see C.1–C.3 |

**Conflicts between the existing code and the spec:**
1. **City = market = marketplace boundary.** All three are one row today. The customer URL, `ConsumerMarket`, admin CITY scope, `HeroPromotion` scope and `Outlet.cityId` all key on City. Splitting out a MarketplaceArea touches every one of them.
2. **`Region` name collision.** Our `Region` is above country level. The spec's administrative areas are below it. Reusing the word would mislead.
3. **A city with no drawn boundary is permissive** (registration anywhere in it). The spec's rule 4 is restrictive (no authorized area → no registration).
4. **Capabilities are a monotonic ladder** (`GEO/capabilities.ts` comment: "If the ladder ever grows a non-linear rung … this is the only place that changes"). The spec wants independently configurable capabilities.
5. **Outlet delivery reach lives on `Outlet`** (merchant). The spec gives it to a Delivery module that does not exist.
6. **`Outlet.zoneId` is a stored copy** of geometry × location, written into the merchant's table by geography writes. That breaks the spec's §13.5 ("must not directly modify" another module's persistence) and the derive-don't-store invariant.
7. **Admin scope tiers are COUNTRY/CITY.** If MarketplaceArea replaces City as the operational unit, IAM's `AdminUserScope.cityId` and `Scope.Covers` may need a MarketplaceArea tier. That is a cross-module decision.
8. Spec §13.1 says "Atlas will remain the primary ORM". Atlas is a migration tool. In this repository the query layer is **sqlc** (Go) and **Prisma** (Express).

---

## Risks & unknowns

1. **Atlas free plan vs PostGIS** (high): extensions are Pro, PostGIS types are not documented as free, and the free plan has no way to baseline the dev DB. Whether `migrate diff` tolerates PostGIS-created objects (`spatial_ref_sys`, functions) is unknown. A throwaway spike is needed before Stage 6.
2. **Shared `public` schema** (high): PostGIS objects in `public` would show up in Prisma `db:check` and Atlas diffs. A dedicated extension schema affects `search_path` for Go, Prisma and Atlas alike.
3. **Image change across three places** (medium): compose `db` + `atlas-dev`, Go CI, DailyBread CI. Missing one breaks CI or `db:check`.
4. **sqlc + PostGIS** (medium): no Go type without a new dependency (ADR needed); sqlc may not type-check `ST_*` functions. **UNVERIFIED.**
5. **Dual representation while Express runs** (medium): Express reads jsonb geometry, so a PostGIS column means two copies until those reads move, plus a rule for which one is authoritative.
6. **City-as-market coupling** (high, design): introducing MarketplaceArea touches customer URLs, `ConsumerMarket`, admin scope, promotions, outlets.
7. **One writer per table** (medium): `Outlet.zoneId` recompute and zone notifications (`MerchantNotification`, `AdminNotification`) are written by geography code into other modules' tables (R06 Q3, Q5).
8. **No real data** (low/medium): 0 cities and 0 zones on dev, so parity harnesses need fixtures for every case and no migration-of-data risk can be measured.
9. **Known bugs to decide on during the port**: S-2 CITY scope leak (G-1…G-4), 403-vs-404 (G-5), no transactions or optimistic locks (G-11, G-12), `pausedUntil` not enforced (G-14).

## Open questions for Emmanuel

1. **Port first, or redesign first?** Should Track A port today's Country/City/Zone surface with parity (including the S-2 fix) before Stage 2 modelling? Or should the City→MarketplaceArea redesign come first, so that ported code is not immediately reshaped?
2. **PostGIS route:** which do you prefer?
   - (a) PostGIS enabled outside Atlas in a dedicated schema, free Atlas, after a spike proves it works;
   - (b) hand-written migrations;
   - (c) Atlas Pro;
   - (d) stay on jsonb + Go geometry until scale demands it.

   This also amends the "no extensions" rule in `backend/CLAUDE.md` and ADR-0006.
3. **New dependency:** may the Go backend take a geometry library (`go-geom`/`pgx-geom`) via an ADR, or must PostGIS values stay inside SQL (`ST_AsGeoJSON`/`ST_GeomFromGeoJSON`)?
4. **`Region`:** keep it (group of countries), rename it, or retire it? It has no frontend caller.
5. **ServiceArea and DeliveryZone:** retire them (R06 Q2 recommends yes) instead of porting?
6. **Who writes `Outlet.zoneId`** once zone writes are Go's (R06 Q3): a column-disjoint exception, wait for the merchant Outlet cutover, or stop storing it?
7. **What does a CITY-scoped admin see** on country-level reads (R06 Q1)?
8. **Zone notifications** (merchant + admin rows and email): build a minimal Go notifications writer in this module's write slice, or record an exception (R06 Q5)?
9. **Express quirks** (G-7 `status` on city PATCH, G-9 stale centroid): fix in Go as expected differences, or keep for byte parity (R06 Q6)?

## Suggested Track A scope (parity port, before any new build)

Port **as-is in behaviour**, fixing only the security/scope defects (S-2, out of scope = 404), which are listed as expected differences in the harness. No new concepts. In the order of R06 §9:

| Step | Endpoints | Tables Go reads (R) / writes (W) | Proof |
|---|---|---|---|
| A1 Public + merchant reads | P1 `GET /api/customer/v1/geo/markets`, P2 `GET /api/customer/v1/geo/cities/:citySlug`, P3 `GET /api/merchant/v1/cities`, P4 `…/cities/:cityId/coverage`, P5 `…/cities/:cityId/placement`, P7 `GET /api/meta/v1/countries` (P6 stays with outlets) | R Country, City, Zone, MerchantAccount, MerchantTypeCountry | session-diff |
| A2 Admin reads | R1–R3, C1, C2, C3, C11, C12, C14, Y1, Y2, Y6, Y14, Y16, Y17, Z1 | R + cross-module counts (Outlet, merchant tables, finance readiness, AdminUser names) through contracts | session-diff, actor matrix GLOBAL/COUNTRY/CITY in/out |
| A3 Region + country writes | R4–R7, C4–C10, C15–C16 | W Region, Country (+ AuditLog) | dual-run |
| A4 City writes | C13, Y3–Y5, Y7–Y9 | W City (+ AuditLog); Outlet zone recompute per Q6 | dual-run; live-check for OSM |
| A5 Zone + market-signal writes | Y15, Y18, Z2–Z7, M1 + zone notifications | W Zone, MarketSignal (+ AuditLog, notifications per Q8) | dual-run |

**Tables Geography would own and write after Track A:** `Country`, `City`, `Zone`, `Region` (pending Q4), `MarketSignal`.

**Excluded:**
- `ServiceArea`, `DeliveryZone` (Q5: retire);
- `Currency` and per-country finance/tax tables (Finance/Tax);
- the merchant-types routes under `/countries/:ref/merchant-types`.

Track A adds no PostGIS and no schema change. Schema work starts with the Stage 2 model.
