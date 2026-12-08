# Geography & Coverage — slice plan

Status: **proposed** with Go ADR-0003 and ADR-0004 (2026-12-08). Assumes the proposed answers in ADR-0003 §12; a different answer changes the slices named beside it.

## Rules for every slice

- One Claude Code session. Stop at the stop point, report, wait for review.
- A schema change is one piece of work: Atlas migration, `schema.prisma`, green `pnpm db:check`, Express update, paired PRs (Go first).
- Destructive migrations and anything touching the real dev volume need explicit approval.
- Done also means: `task check`, `pnpm check-types`, DailyBread tests, gitleaks, `PROGRESS.md`, `docs/table-ownership.md` where a writer changes.
- A new Go-only table is added to the writer guards on both sides.
- "Caddy" lines are `deploy/local/Caddyfile` `@go` entries, matched by method and path so that Express routes under the same prefix (e.g. `/countries/:ref/merchant-types`) stay put.
- Pushing waits on ADR-0003 NEEDS EMMANUEL 17.
- The parity harnesses are used **only** for the Country port (slices 3 and 4). Everything else is proven by database tests, route tests with the isolation matrix, and a scripted pass through the gateway.

## Order

```
1 PostGIS ─► 2 retire ─► 3 Country reads ─► 4 Country writes
                       └► 5 areas ─► 6 zones ─► 7 restrictions ─► 8 evaluation
                          8 ─► 9 merchant ─► 10 customer ─► 11 city ─► 12 cleanup ─► 13 scope
```

The old `City`/`Zone` system stays authoritative until a consumer's own cutover (9 for merchant, 10 for customer). Slices 5–8 are additive. No data is written to both.

---

### 1. PostGIS foundation — Sonnet
- **Goal:** every database in development and CI is PostGIS-capable (ADR-0004).
- **Tables:** none.
- **Endpoints / consumers:** none.
- **Work:** `deploy/postgres/`, `compose.yaml`, both CI workflows, harness database creation, rule and ADR text (ADR-0004 §8), existing-volume runbook (rehearsed on a copy; apply only on approval).
- **Tests / proof:** a database test asserting the extension, its schema and a spatial predicate; fresh `atlas migrate apply`; `migrate diff` empty; `db:check` green; `task dual-run` still starts; both CIs green.
- **Caddy:** none. **Express deleted:** none.
- **Stop:** images and CI merged; no spatial column yet.

### 2. Retire Region, ServiceArea, DeliveryZone — Sonnet
- **Goal:** remove D4/D5 before anything is ported, so Country parity is against the final shape.
- **Tables:** drop `Region`, `Country.regionId`, `ServiceArea`, `DeliveryZone`, `MealPlanBatchZone.deliveryZoneId` (destructive: approval; verify 0 rows).
- **Endpoints removed:** R1–R7, `/countries/:ref/region` (2), Y10–Y13, S1–S5, D1–D4 (this includes the doubled path, G-6).
- **Frontend:** ERP region UI and `region` fields; `@repo/types` `domain/region.ts` and country types; seeds.
- **Add:** `Country.updatedAt` (served by Express, so slice 3 compares it).
- **Tests / proof:** DailyBread tests and type check; ERP country pages by hand.
- **Caddy:** none. **Express deleted:** region, service-area, delivery-zone routes, controllers, services.
- **Stop:** migration applied to dev, both repos green.

### 3. Country reads to Go — Opus
- **Goal:** serve C1 `GET /countries`, C3 `GET /countries/:ref` and P7 `GET /api/meta/v1/countries` from Go with parity.
- **Tables (read):** `Country`, `City`, plus counts and checklist inputs through the owning modules' root contracts (merchant, compliance, finance read skeletons).
- **Includes:** the Go read-only port of finance readiness (NEEDS EMMANUEL 10), pinned by fixtures shared with the TypeScript compute tests.
- **Intended differences:** out-of-scope is 404 (G-5); CITY scope gets identity fields and own city only (NEEDS EMMANUEL 9). Each is listed in the harness, not normalised away.
- **Frontend:** none (same contract).
- **Tests / proof:** `task session-diff` with a country matrix (GLOBAL, COUNTRY, CITY, other-country; search, paging, status; readiness reasons).
- **Caddy:** `GET /api/admin/v1/countries`, `GET /api/admin/v1/countries/{ref}`, `GET /api/meta/v1/countries`.
- **Express deleted:** the three handlers after verification (their helpers stay for the writes).
- **Not ported:** C2, C12, C14 (merchant analytics, stay in Express); C11 (rebuilt in slice 11).
- **Stop:** routed, diff clean, Express still the only writer. If finance readiness does not fit the session, stop after C1 and P7 and say so.

### 4. Country writes to Go — Opus
- **Goal:** C4–C10 (activate, deactivate, four readiness routes, inspection policy). All in one cutover: they write the same columns.
- **Tables:** `Country` (Go sole writer), `AuditLog` append, `OutboxMessage` (`geography.country.changed`).
- **Fixes:** optimistic lock; audit in the same transaction (G-26).
- **Frontend:** ERP sends the version where the contract needs it (`updatedAt`).
- **Also:** the seeds that write `Country` (`countries.seed.ts`, currency backfill) are documented as bootstrap-only or moved to Go.
- **Tests / proof:** `task dual-run` scenarios (every gate refusal and success, rows and audit equal).
- **Caddy:** the seven PATCH paths.
- **Express deleted:** country write services and routes; write guard added.
- **Stop:** Go is the only writer of `Country`.

### 5. MarketplaceArea — Opus
- **Goal:** create, draw, authorize and retire marketplace areas.
- **Tables:** `MarketplaceArea`, `GeographyRevision` (first spatial migration).
- **Endpoints:** admin `…/geography/marketplace-areas` (list, get, create, update, boundary, authorize, retire, delete draft, history); boundary preview from OSM, scoped (fixes G-20).
- **Permissions:** existing geography keys; GLOBAL/COUNTRY scopes only.
- **Frontend:** new ERP market pages; the map workspace adapted from `CityGeographyWorkspace.tsx`.
- **Tests / proof:** spatial fixtures (ADR-0004 §7); overlap under concurrency; scope and isolation; scripted gateway pass; ERP by hand.
- **Caddy:** `/api/admin/v1/geography/*`. **Express deleted:** none.
- **Stop:** areas managed in the ERP; nothing consumes them.

### 6. OperationalZone and capabilities — Sonnet
- **Goal:** zones, flags, activation (ADR-0003 §2.5, §3, §4.2).
- **Tables:** `OperationalZone`.
- **Endpoints:** zone CRUD, boundary, capabilities, activate, deactivate, retire, history; "create from area boundary". Area boundary change now rechecks zones.
- **Permissions:** rename `set_level` → `set_capabilities` via `admincatalog sync` (NEEDS EMMANUEL 3, 4).
- **Frontend:** ERP zone panel (replaces `ZoneEditPanel` for the new model).
- **Tests / proof:** covered-by and sibling-overlap cases; transition table; events enqueued; acknowledging handlers registered.
- **Caddy:** none new. **Express deleted:** none.
- **Stop:** zones managed; no consumer.

### 7. GeographicRestriction — Sonnet
- **Goal:** restrictions with scheduling, expiry, lift, history.
- **Tables:** `GeographicRestriction`.
- **Endpoints:** list (by derived state), get, create, modify, lift, history.
- **Permissions:** `settings:restrictions:*` (NEEDS EMMANUEL 14, 15).
- **Frontend:** ERP restriction list and map layer.
- **Tests / proof:** state derivation at boundaries of `startsAt`/`endsAt` with an injected clock; exactly-one-target and at-least-one-effect checks; immutability after expiry.
- **Caddy:** none new. **Express deleted:** none.
- **Stop:** restrictions managed; no consumer.

### 8. Evaluation contract — Opus
- **Goal:** ADR-0003 §5 and §8 in the Go module, plus the Express read adapter.
- **Tables:** read only.
- **Endpoints:** admin `…/geography/check` (what applies at one or two points, with reason codes).
- **Express:** one read-only adapter over the new tables, not yet called (NEEDS EMMANUEL 5, 6, 12).
- **Frontend:** ERP "check a location" tool.
- **Tests / proof:** one JSON fixture file (shapes, flags, restrictions, instants, expected decisions) run by both Go and TypeScript; every precedence rule and all six delivery rules.
- **Caddy:** none new. **Express deleted:** none.
- **Stop:** both implementations agree on every fixture.

### 9. Merchant cutover — Opus
- **Goal:** outlet registration, coverage and placement use the new model (restrictive).
- **Tables:** `Outlet.cityId` FK added; `Outlet.zoneId` no longer written or read by merchant code.
- **Endpoints:** Go `…/merchant/v1/geography/{cities,coverage,placement}`; Express outlet create and update call the adapter's registration eligibility. P3–P5 removed.
- **Frontend:** merchant outlet create (map, verdict copy, new refusal codes); admin outlet placement view.
- **Tests / proof:** route tests per refusal code; preview and create never disagree; a merchant flow by hand.
- **Caddy:** the three merchant geography paths.
- **Express deleted:** `merchant.city.service.ts`, `merchant.placement.ts`, `merchant.geography.service.ts` (including the zone recompute, G-13) and the `MarketSignal` write in outlet create.
- **Stop:** no merchant path reads `Zone` or a city boundary.

### 10. Customer cutover — Opus
- **Goal:** markets, location resolution, discovery and promotions use areas and zones (NEEDS EMMANUEL 1, 16).
- **Tables:** `ConsumerMarket.cityId` → `marketplaceAreaId`; `HeroPromotion.cityId` → `marketplaceAreaId` (0 rows; destructive: approval).
- **Endpoints:** Go `GET /api/customer/v1/geo/markets`, `/geo/markets/{slug}`, `/geo/locate`; Express discovery, storefront and address book use the adapter; Go's session reads move off `OperatingCities`.
- **Frontend:** customer `lib/data/{markets,cities,market}`, `app/city/[citySlug]` (URLs unchanged), location picker; ERP marketing place picker.
- **Tests / proof:** serviceability and discovery tests rewritten against fixtures; `task session-diff` sessions still equal; storefront by hand.
- **Caddy:** the three customer geo paths.
- **Express deleted:** `customer.geo.service.ts` city resolution, the old geo controllers; Go `internal/geo` and `OperatingCities`.
- **Stop:** no customer path reads `Zone` or a city boundary. If discovery does not fit, stop after markets and location and report.

### 11. City as locality, in Go — Sonnet
- **Goal:** Go owns `City` with the reduced shape; checklist counts authorized areas (NEEDS EMMANUEL 11).
- **Tables:** `City` (Go sole writer). `timezone` and `slug` become nullable here (they are dropped in slice 12). First move every remaining reader of `City.timezone`, `slug` and boundary (outlet clocks, meals services, admin outlets, KPIs, jobs): list them at the start of the session.
- **Endpoints:** admin `…/geography/cities` (list, get, create, update, activate, deactivate; `status` not patchable, G-7).
- **Frontend:** ERP cities pages and country → cities tabs; country pickers; `@repo/types` city types.
- **Tests / proof:** scope (CITY sees only its own, G-1..G-4); duplicate and optimistic-lock cases.
- **Caddy:** covered by `/geography/*`; `GET /countries/{ref}` response changes its `cities` shape together with the ERP.
- **Express deleted:** `admin.city.service.ts` and routes (Y1–Y9, C11, C13), city leaderboard.
- **Stop:** Express writes no geography table except `MarketSignal` and `Zone` leftovers.

### 12. Remove the old model — Sonnet
- **Goal:** delete everything unused.
- **Tables:** drop `Zone`, `Outlet.zoneId`, old `City` columns, `MarketSignal` (NEEDS EMMANUEL 13); old enums (destructive: approval).
- **Endpoints removed:** Z1–Z7, Y14–Y18, M1.
- **Frontend:** old geography workspace, zone proxies, launch-signals panel, dead `@repo/types`.
- **Express deleted:** zone and market-signal services and notifications; `@repo/geo` package.
- **Tests / proof:** `grep` for the removed names is empty; both CIs; `db:check`.
- **Stop:** one geography model remains.

### 13. Admin MARKET scope — Opus
- **Goal:** ADR-0003 §7 (NEEDS EMMANUEL 8). Starts with an amendment to Go ADR-0002 and its own review.
- **Tables:** `AdminUserScope.marketplaceAreaId` replaces `cityId`, enum value and CHECK (data check first; existing CITY scopes need reassignment).
- **Endpoints:** Go identity routes accept MARKET; Express scope filters replaced where they read `cityIds`.
- **Frontend:** ERP identity scope picker.
- **Tests / proof:** scope unit matrix; isolation matrix; session-diff identity reads updated.
- **Caddy:** none.
- **Express deleted:** `cityIds` handling.
- **Stop:** no CITY scope remains. If the Express surface is too large for one session, stop after listing and converting one module group, and plan the rest.

---

## Not in this plan

Outlet delivery areas, routing and feasibility (Delivery); coverage analytics and heat maps (spec §9); `AdministrativeArea`; cross-area delivery permissions; approval workflow; consumers of the geography events; moving the remaining Express merchant and customer routes to Go.
