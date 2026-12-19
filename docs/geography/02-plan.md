# Geography & Coverage — slice plan

Status: **accepted** with Go ADR-0003 and ADR-0004 (2026-12-08).

"Implement slice N" means: read *Before any slice*, then that slice. One slice is one Claude Code session.

## Before any slice

**Read:** workspace `CLAUDE.md`; `backend/CLAUDE.md`; `DailyBread/CLAUDE.md`; `docs/adr/0003-geography-domain-model.md` (ADR-0003); `docs/adr/0004-postgis-adoption.md` (ADR-0004); `docs/table-ownership.md`; `DailyBread/docs/architecture/PROGRESS.md`. Check the earlier slices it depends on are merged. Route codes (C1, Y1, P7, …) and bug codes (G-n) are defined in `docs/recon/06-geography-recon.md`.

**Always:**
- A schema change is one piece of work: edit `db/schema/schema.sql`, Atlas migration, `schema.prisma`, green `pnpm db:check`, Express update, paired PRs (Go first).
- Ask before destructive migrations and before touching the real dev volume.
- Done means: `task check`, `pnpm check-types`, DailyBread tests, gitleaks, `PROGRESS.md`, and `docs/table-ownership.md` where a writer changes.
- A new Go-only table goes into `TestGoIsTheSoleWriterOf` and into an Express write guard (pattern: `apps/backend/src/modules/admin/admin-identity-writes.guard.test.ts`).
- A removed or added Express route updates the route manifest snapshot.
- A new outbox topic gets an acknowledging handler in the same slice (ADR-0003 §9).
- Caddy: `deploy/local/Caddyfile` `@go`, matched by method and path so Express routes under the same prefix stay put. Never route `/internal/*`.
- The repository is public: no secrets anywhere (ADR-0004 §4).
- Parity harnesses are used only for slices 3 and 4. Elsewhere: database tests, route tests including the isolation matrix, and a scripted pass through the gateway.

**CUSTOM PROMPT** marks a slice with a cutover, a parity harness or a cross-module change. Do not start it from "implement slice N" alone: ask Emmanuel for its prompt (approvals, cutover timing).

## Order

```
1 ─► 2 ─► 3 ─► 4
1 ─► 5 ─► 6 ─► 7 ─► 8 ─► 9 ─► 10 ─► 11 ─► 12 ─► 13        (2 before 5)
```

The old `City`/`Zone` system stays authoritative for a consumer until that consumer's cutover (9 merchant, 10 customer). Slices 5–8 are additive. Nothing is written to both.

---

## Slice 1 — PostGIS foundation
**Model:** Sonnet.
- **Goal:** every development and CI database is PostGIS-capable (ADR-0004).
- **Scope:** Dockerfile and init SQL; public GHCR publish workflow; switch compose and both CI pipelines to the published image; extension creation for harness-built databases; existing-volume runbook; rule text (ADR-0004 §8).
- **Out of scope:** any spatial column or table.
- **Files:** new `deploy/postgres/{Dockerfile,init/01-postgis.sql}`, `.github/workflows/postgres-image.yml`, `docs/plans/postgis-volume.md`; edit `compose.yaml`, `.github/workflows/ci.yml`, `DailyBread/.github/workflows/ci.yml`, `cmd/dualrun` (database creation, if it builds from empty), `CLAUDE.md`, product ADR-0006 §1, workspace `CLAUDE.md`.
- **Order:** PR A = image + publish workflow → merge → confirm the package is **Public** (Emmanuel may have to set it) → PR B = consumers → DailyBread PR.
- **Tests:** a database test asserting the extension, its schema and a spatial predicate.
- **Proof:** anonymous `docker pull` of the tag (logged out); fresh `atlas migrate apply`; `migrate diff` empty; `db:check` green; `task dual-run` starts; both CIs green.
- **Stop:** consumers on the new image; no spatial column. The real dev volume is changed only on approval.

## Slice 2 — Retire Region, ServiceArea, DeliveryZone
**Model:** Sonnet. **CUSTOM PROMPT** (cross-module: drops a column on a Meals table; destructive).
- **Goal:** remove them before anything is ported, so Country parity is against the final shape.
- **Scope:** delete routes R1–R7, `/countries/:ref/region` (2), Y10–Y13, S1–S5, D1–D4 and their UI; drop the tables; add `Country.updatedAt`.
- **Out of scope:** any Go route; `Zone` and city boundaries.
- **Tables:** drop `Region`, `Country.regionId`, `ServiceArea`, `DeliveryZone`, `MealPlanBatchZone.deliveryZoneId` (verify 0 rows first); add `Country.updatedAt`.
- **Files:** `apps/backend/src/modules/admin/{routes/v1,controllers,services}/admin.{region,servicearea,deliveryzone}.*`, `admin.country.*`; ERP country pages; `packages/types/src/domain/{region,country,city}.ts`; seeds; `schema.prisma`.
- **Tests:** DailyBread tests and type check; route manifest updated.
- **Proof:** `db:check`; `grep` for the three names is empty outside migrations and docs; ERP country pages by hand.
- **Stop:** migration applied to dev, both repositories green.

## Slice 3 — Country reads to Go
**Model:** Opus. **CUSTOM PROMPT** (parity harness, cutover, cross-module). Depends on 2.
- **Goal:** Go serves C1 `GET /api/admin/v1/countries`, C3 `GET /api/admin/v1/countries/{ref}` and P7 `GET /api/meta/v1/countries` with parity.
- **Scope:** the three reads; counts and checklist inputs through the owning modules' root contracts; read-only port of finance readiness in a new `finance` module, marked `TEMPORARY: remove when the Finance module moves to Go` in its package comment and ownership notes (decision 10); provider credential variables in Go config.
- **Out of scope:** any write; C12 (stays in Express until slice 11); C11; C2, C14 (below).
- **C2, C14 stay in Express; owned by the Merchant Management migration; CITY-scope leak (decision 9) remains on them until then.** They are merchant data under a `/countries` path, so no slice of this plan moves them (`docs/backlog/merchant-migration.md`).
- **Intended differences:** out of scope is 404 (G-5); a CITY scope gets identity fields and own city only (decision 9). List each in the harness; do not normalise them away.
- **Files:** `internal/modules/geography/`, new `internal/modules/finance/`, `internal/modules/merchant/`, `cmd/sessiondiff/`, `deploy/local/Caddyfile`, `sqlc.yaml`; source `admin.country.service.ts`, `modules/finance/services/finance.readiness.*`, `modules/meta/controllers/countries/`.
- **Tables (read):** `Country`, `City`, catalogue/compliance/finance join tables.
- **Tests:** shared fixtures for readiness with the TypeScript compute tests; scope cases.
- **Proof:** `task session-diff` country matrix (GLOBAL, COUNTRY, CITY, other country; search, paging, status; every readiness reason).
- **Caddy:** the three GETs.
- **Express deleted:** the three handlers, after verification.
- **Stop:** routed and clean; Express still the only writer. If readiness does not fit, stop after C1 and P7 and say so.

## Slice 4 — Country writes to Go
**Model:** Opus. **CUSTOM PROMPT** (parity harness, cutover). Depends on 3.
- **Goal:** Go is the only writer of `Country`: C4–C10 (activate, deactivate, four readiness routes, inspection policy), all in one cutover.
- **Scope:** the seven writes; optimistic lock; audit in the same transaction (G-26); `geography.country.changed`; decide and document how seeds that write `Country` are treated.
- **Out of scope:** changing the launch gates (the checklist counted cities until slice 11, which counts authorized areas).
- **Files:** `internal/modules/geography/`, `cmd/dualrun/scenarios.go`, `Caddyfile`; `admin.country.*`, ERP country actions, `packages/database/src/seed/geography/countries.seed.ts`, `seed/finance/backfill-country-currency.seed.ts`.
- **Tables:** `Country`, `AuditLog` (append), `OutboxMessage`.
- **Tests:** every gate refusal and success; stale version → 409; writer guards.
- **Proof:** `task dual-run`: equal responses, rows and audit.
- **Caddy:** the seven PATCH paths.
- **Express deleted:** country write services and routes.
- **Stop:** Express has no `Country` write.

## Slice 5 — MarketplaceArea
**Model:** Opus. **CUSTOM PROMPT** (cross-module: IAM permission catalog). Depends on 1, 2.
- **Goal:** create, draw, authorize and retire marketplace areas (ADR-0003 §2.4, §4.1).
- **Scope:** first spatial migration; admin `/api/admin/v1/geography/marketplace-areas` (list, get, create, update, boundary, authorize, retire, delete draft, history, external delivery switches); scoped OSM preview (G-20); global non-overlap (decision 2); add **all** new permission keys now (`settings:zones:set_capabilities`, `settings:restrictions:read/write`, role pools per decision 14) and run `admincatalog sync`; GLOBAL/COUNTRY scopes only.
- **Out of scope:** zones, restrictions, evaluation, any consumer, outlets-left-outside (slice 9).
- **Tables:** `MarketplaceArea`, `GeographyRevision`; `AuditLog` append; `OutboxMessage`.
- **Files:** `db/schema/schema.sql`, `internal/modules/geography/`, `internal/modules/iam/internal/realms/admin/catalog/data.go`, `internal/app/modules.go`, `Caddyfile`; `schema.prisma`; `@repo/types`; ERP market pages, map adapted from `erp/components/cities/geography/CityGeographyWorkspace.tsx`; ERP proxy routes.
- **Tests:** spatial fixtures (ADR-0004 §7); overlap, touching edges, cross-country overlap, two concurrent writers; refusal does not leak another country's area; lifecycle table; scope 404s.
- **Proof:** scripted gateway pass; ERP by hand; `db:check`.
- **Caddy:** `/api/admin/v1/geography/*`.
- **Stop:** areas managed in the ERP; nothing consumes them.

## Slice 6 — OperationalZone and capabilities
**Model:** Sonnet. Depends on 5.
- **Goal:** zones, six capability flags, activation (ADR-0003 §2.5, §3, §4.2).
- **Scope:** zone list, get, create, update, boundary, capabilities, activate, deactivate, retire, delete draft, history; "create from area boundary"; an area boundary change now rechecks zones; the ERP warns that a non-active zone stops orders to its ground (§5.2); `geography.operational_zone.changed`.
- **Out of scope:** restrictions, evaluation, consumers, the old `Zone`.
- **Tables:** `OperationalZone`.
- **Files:** `db/schema/schema.sql`, `internal/modules/geography/`; `schema.prisma`, `@repo/types`, ERP zone panel and proxy routes.
- **Tests:** covered-by, sibling overlap, transition table, permission per route, events enqueued.
- **Proof:** scripted gateway pass; ERP by hand.
- **Caddy:** none new.
- **Stop:** zones managed; no consumer.
- **Built (2026-12-15; Go #48, DailyBread #83):** as planned. Zone routes under `/api/admin/v1/geography/operational-zones`, the five operating flags on the zone (registration stays on the area), DRAFT / ACTIVE / RETIRED with deactivate returning to a draft, one transaction per write with revision, audit and event, and every zone write under the shared area-boundary lock so coverage and sibling overlap hold while an area changes. Decisions made in the build: retire is allowed from a draft or an active zone; a zone that was ever active cannot be deleted (checked in `GeographyRevision`); zone names are unique among non-retired zones of an area; a boundary outside the area is refused, never clipped; "create from area boundary" is `fromAreaBoundary` on create and runs the same checks as a drawn boundary (a first version skipped them; fixed before merge). Verified: Go tests (spatial, lifecycle, scope, concurrency), `db:check`, and by hand through the gateway and the ERP; not verified: per-permission 403s and COUNTRY/CITY scope through the gateway, which only the Go tests cover. See `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 7 — GeographicRestriction
**Model:** Sonnet. Depends on 6.
- **Goal:** restrictions with scheduling, expiry, lift and history (ADR-0003 §2.6, §4.3).
- **Scope:** list by derived state, get, create, modify, lift, history; the three target kinds; `geography.restriction.changed`. Permissions exist since slice 5. No approval step (decision 15).
- **Out of scope:** evaluation, consumers, jobs.
- **Tables:** `GeographicRestriction`.
- **Files:** `db/schema/schema.sql`, `internal/modules/geography/`; `schema.prisma`, `@repo/types`, ERP restriction list and map layer.
- **Tests:** state at the exact `startsAt`/`endsAt` instants with an injected clock; exactly one target; at least one effect; immutable after expiry or lift.
- **Proof:** scripted gateway pass; ERP by hand.
- **Caddy:** none new.
- **Stop:** restrictions managed; no consumer.
- **Built (2026-12-15; Go PR #50, merged as `c389122`; DailyBread PR #84):** as planned. Table `GeographicRestriction` (migration `20261215144324_geographic_restriction`, additive; CHECKs for exactly one target, at least one effect, `endsAt > startsAt`, lift columns together, the category set, a valid own geometry). Routes under `/api/admin/v1/geography/restrictions`: list (`state`, `countryId`, `targetKind`, `areaId`, `zoneId`), get, create, modify (PATCH), lift (POST `/lift`), history; no DELETE. Reads `settings:restrictions:read`, writes `settings:restrictions:write`; scope is the restriction's country (GLOBAL all, COUNTRY its own, CITY none, out of scope 404). Decisions made in the build: the target and country never change after create (lift and create another); an area or zone target must not be retired when the restriction is created, but a restriction outlives its target's retirement; a draft target may be restricted (L14); a zone or draft area that has a restriction cannot be deleted (409 `ZONE_HAS_RESTRICTIONS` / `AREA_HAS_RESTRICTIONS`, retire instead); `startsAt` omitted = now, a past `startsAt` is refused beyond a one-minute slack; the start can change only while scheduled, a note (`changeReason`) is required to modify an active restriction; an instant exactly at `endsAt` is already expired. The list and each response derive state with the one function `RestrictionStateAt`; a test pins the SQL filter to it at every boundary instant. **Verified:** `task check` and the spatial, concurrency, lifecycle and permission tests on PostgreSQL (scratch Atlas-built database and the dev database); `pnpm db:check` clean; a runtime pass on the built Go backend through the gateway (401 unauthenticated, no DELETE route, the validation and conflict codes, create, modify, lift and history for each target kind, a start and an end seen within 50 ms of their instants); the ERP by hand as a signed-in GLOBAL Super Admin (list and map layer, create for each target kind with the boundary drawn on the map, modify while scheduled and active, cancel and lift, a stale write refused, a server error shown). A review fix names `changeReason` in the modify refusal. **Not verified:** per-permission 403s and COUNTRY or CITY scope through the gateway (route-permission and isolation tests only), any admin other than the GLOBAL Super Admin, the ERP on small or touch screens, and a scheduled restriction turning active under an open ERP page (seen through the API). Dev verification data stays (restrictions have no delete): area `S7 Verify Area`, zone `S7 Zone`, 8 lifted or expired restrictions.

## Slice 8 — Evaluation and internal endpoints
**Model:** Opus. **CUSTOM PROMPT** (platform change, cross-backend, new secret). Depends on 7.
- **Goal:** ADR-0003 §5, §6 and §8: the rules, in Go only, callable by Express.
- **Scope:** module contract; admin `…/geography/check`; internal route group with `INTERNAL_API_SECRET`; `registration-eligibility`, `point-policy`, `delivery-policy`; thin Express client with timeouts, failing closed, **not yet called**; record the internal-HTTP exception in the workspace `CLAUDE.md`.
- **Out of scope:** any consumer switch; any rule in TypeScript; `area-shapes` (planned for slice 13, then not built: ADR-0003 §18).
- **Files:** `internal/platform/{auth,httpx,config,ratelimit}`, `internal/app/`, `internal/modules/geography/`, `.env.example` (name only, empty); new `apps/backend/src/lib/geography/client.ts`, `apps/backend/src/env.ts`; ERP "check a location".
- **Tables:** read only.
- **Tests:** a fixture per rule of §5.1–§5.3, including: draft zone destination, unzoned in-area destination, external switch, other area, edge points, scheduled restriction at `at`; internal routes refuse without the secret and with every realm's token; isolation matrix; client failure paths.
- **Proof:** the client against a running Go returns each fixture's decision; `/internal/*` through the gateway never reaches Go.
- **Caddy:** none.
- **Stop:** endpoints live; nothing depends on them.
- **Built (2026-12-15; Go and DailyBread PRs `geography-slice-8-evaluation`):** as planned, with Emmanuel's decisions D1–D4 and the admin-check isolation recorded in ADR-0003 §13. Platform: audience `auth.Internal` (not a Clerk realm), `auth.SharedSecret` on `X-Internal-Secret`, `INTERNAL_API_SECRET` (≥ 32 chars, never the proxy secret; unset = 401 everywhere and a startup warning), group `/internal/v1`, and the rate limiter skips a request only when that header is valid. In the geography module, `internal/policy` holds the pure rules (with reason precedence), the three internal routes and the admin check with its scope projection, over one read-only facts statement (`queries/policy.sql`); `RegistrationAreaAt` was replaced by it and removed. Root contract: `RegistrationEligibility`, `PointPolicy`, `DeliveryPolicy` (§8's `Locate*`/`CapabilitiesAt`/`DestinationOrdering`/`DeliveryPermitted` refined into these three). No schema change, no Caddy change, no permission or grant change (`admintest.WithAdminPermissions` and `admin.PermissionSetOf` added for handler tests). Tests: pure rules (every code and its order, ordering as precondition, meal plans), database fixtures (placement, edges and corners, lowest id on shared area and zone edges, draft and retired areas, D1 across countries, D2 retired zone and area, a restriction at `startsAt` − 1 ms / `startsAt` / `endsAt` − 1 ms / `endsAt`, delivery with the outlet's country, the external switch, a draft destination zone, batch order), route validation, admin isolation (out of scope byte-equal to empty ground, no foreign identifier in the bytes, CITY 404 identical everywhere, section matrix), internal auth (no header, bearer, proxy secret, wrong, prefix, repeated, empty, unset), rate limiting. Verification and what was not verified: `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 9 — Merchant cutover
**Model:** Opus. **CUSTOM PROMPT** (cutover, cross-module). Depends on 8.
- **Goal:** outlet registration, coverage and placement use the new model, restrictively.
- **Scope:** Go `/api/merchant/v1/geography/{cities,coverage,placement}`; Express outlet create and update call `registration-eligibility`; `Outlet.cityId` gets its FK and country check; `Outlet.zoneId` no longer written; admin outlet placement view; **outlets left outside** (decision 7): `geography.outlets.left_outside` on area boundary change and retirement, and `GET …/geography/outlets-outside` with an ERP list, outlet points supplied by the Merchant module through an interface Geography declares; stop the `MarketSignal` write.
- **Out of scope:** discovery, storefront, customer paths; dropping columns.
- **Tables:** `Outlet` (FK; Express stays writer); reads through contracts.
- **Files:** `internal/modules/{geography,merchant}/`, `internal/app/modules.go`, `Caddyfile`; `merchant.{city,outlet,geography}.service.ts`, `merchant.placement.ts`, `merchant.city.*` routes, `admin.outlet.service.ts`; `merchant-dashboard` (`app/(dashboard)/outlets/create`, `components/outlets/OutletLocationPicker.tsx`, `app/api/cities`, `lib/merchant/outlets.ts`); ERP outlets pages.
- **Tests:** each refusal code; preview and create agree; Go unavailable → 503; left-outside event and list, scoped.
- **Proof:** merchant flow by hand through the gateway.
- **Caddy:** the three merchant geography paths.
- **Express deleted:** `merchant.city.service.ts`, `merchant.placement.ts`, `merchant.geography.service.ts` (with the zone recompute, G-13); P3–P5.
- **Stop:** no merchant path reads `Zone` or a city boundary. Discovery still reads `Outlet.zoneId`: note in the report that outlets created now have none until slice 10, so run 10 next (0 outlets today).
- **Built (2026-12-16; Go and DailyBread PRs `geography-slice-9-merchant-cutover`):** as planned, with Emmanuel's decisions D1–D8 recorded in ADR-0003 §14. One contract correction: point-policy capabilities carry Go's `reasons` (D1), so go-live and meal-plan readiness copy Go's codes instead of `ZONE_*`. Merchant Management implements the two interfaces Geography declares (`MerchantCountries`, `OutletLocations`). Go-live uses `ordering` and readiness `mealPlans` at the outlet's point, never `destinationEligibility`. The ERP outlet page uses the admin check (D2) and lists outlets left outside at `/geography/outlets-outside`. Express deleted as planned plus the merchant `/cities` routes and the admin outlet coverage read; the market-signal placement moved to a private admin copy (D5). Migration `20261216113801_outlet_city_fk` is not yet applied to the dev database. Verification and what was not verified: `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 10 — Customer cutover
**Model:** Opus. **CUSTOM PROMPT** (cutover, cross-module, destructive). Depends on 9.
- **Goal:** markets, location, discovery, storefront and promotions use areas and zones.
- **Scope:** Go `GET /api/customer/v1/geo/markets`, `/geo/markets/{slug}`, `/geo/locate`; Express discovery, storefront and address book call `point-policy`/`delivery-policy`; Go session reads move off `OperatingCities`; generic restriction wording (decision 16); `/city/[slug]` unchanged.
- **Out of scope:** dropping `Zone` or city columns.
- **Tables:** `ConsumerMarket.cityId` → `marketplaceAreaId`; `HeroPromotion.cityId` → `marketplaceAreaId` (approval).
- **Files:** `internal/modules/{geography,customer}/`, `Caddyfile`; `modules/customer/services/*`, `customer.geo.*`, `modules/marketing/`; `customer-app` (`lib/data/{markets,cities,market}`, `lib/market/context.ts`, `app/city/**`, `app/api/cities`, `components/location/LocationWorkbench.tsx`); ERP `marketing/places.ts`.
- **Tests:** serviceability and discovery tests rewritten for decision 5; batch behaviour (one call per page of outlets).
- **Proof:** `task session-diff` sessions still equal; storefront by hand.
- **Caddy:** the three customer geo paths.
- **Express deleted:** city resolution in `customer.geo.service.ts` and its routes; Go `internal/geo` and `OperatingCities`.
- **Stop:** no customer path reads `Zone` or a city boundary. If discovery does not fit, stop after markets and location and report.
- **Built (2026-12-16, merged: Go #54, DailyBread #87):** the three Go routes, the customer discovery, storefront, cart and address book on point and delivery policy in batches of 200, and generic restriction wording, as recorded in ADR-0003 §15. Internal additions: `areaSlug` in placement, `POST /internal/v1/geography/market` and `POST /internal/v1/geography/markets`. After the integration pass the `ConsumerMarket` migration was authorized and done (2026-12-17): keyed by `marketplaceAreaId`, the migration refusing to run over existing rows; the City boundary test is gone from both backends (`OperatingCities`, `FindCityForPoint`, `customer.marketCity.ts`), as are `internal/geo`'s zone rules and `ResolveAtPoint`. Then the `HeroPromotion` migration was authorized and done (2026-12-17): scope CITY → MARKET, `marketplaceAreaId`, the migration refusing CITY-scoped rows, the ERP picker listing markets, CITY-tier admins refused until slice 13 (ADR-0003 §15). Verification: `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 11 — City as a locality, in Go
**Model:** Sonnet. **CUSTOM PROMPT** (cutover, cross-module readers). Depends on 10.
- **Goal:** Go owns `City` in its reduced shape.
- **Scope:** admin `…/geography/cities` (list, get, create, update, activate, deactivate; `status` not patchable, G-7); checklist counts authorized areas (decision 11); first list and move every remaining reader of `City.timezone`, `slug` and boundary (outlet clocks, meals services, admin outlets, KPIs, jobs).
- **Out of scope:** dropping the old columns.
- **Tables:** `City` (Go sole writer); `timezone` and `slug` become nullable.
- **Files:** `internal/modules/geography/`; `admin.city.*`, `modules/meals/services/*`, `jobs/`; ERP `cities` and `countries/[countrySlug]/cities` pages, pickers; `packages/types/src/domain/city.ts`.
- **Tests:** CITY scope sees only its own city (G-1..G-4); duplicates; stale version.
- **Proof:** scripted gateway pass; ERP by hand.
- **Caddy:** covered by `/geography/*`; the `cities` shape in `GET /countries/{ref}` changes together with the ERP.
- **Express deleted:** Y1–Y9, C11, C13, C12.
- **Stop:** Express writes neither `Country` nor `City`.
- **Built (2026-12-17, merged: Go #55 as `a26f3b7`, DailyBread #88 as `f910c75`; migration `20261217120000` applied to the dev database):** the City API, its migration, the reduced C3 and the authorized-area checklist, the module-owned Merchant and Compliance counts, Express Y1–Y9 and C11–C13 removed, outlet clocks on the MarketplaceArea timezone through point policy, and the ERP City screens and pickers on Go, as recorded in ADR-0003 §16. Verification and what was not verified: `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 12 — Remove the old model
**Model:** Sonnet. **CUSTOM PROMPT** (destructive, cross-module). Depends on 11.
- **Goal:** one geography model remains.
- **Scope:** delete Z1–Z7, Y14–Y18, M1 and their UI; drop `MarketSignal` (decision 13: record that pre-launch interest gathering moves to a future growth/marketing module); remove `settings:zones:set_level`.
- **Out of scope:** new behaviour.
- **Tables:** drop `Zone`, `Outlet.zoneId`, old `City` columns, `MarketSignal`, unused enums (approval).
- **Files:** `admin.{zone,marketSignal}.*`, `admin.zone.notification.service.ts`, `packages/geo/`, ERP geography workspace, zone and market-signal proxies and panel, `@repo/types`, `schema.prisma`, IAM catalog.
- **Tests:** whole suites.
- **Proof:** `grep` for removed names is empty outside migrations and docs; both CIs; `db:check`.
- **Stop:** old model gone.
- **Built (2026-12-17; merged: Go #56 as `0dfb827`, DailyBread #89 as `7a7b0e3`; migration `20261217191021` applied to the dev database, and `settings:zones:set_level` is inactive there):** as planned, with decisions D0–D3 recorded in ADR-0003 §17. Migration `20261217191021_legacy_geography_model_removal` drops `Zone`, `MarketSignal`, `Outlet.zoneId`, twelve legacy `City` columns and the four enums, behind guards that refuse it over any legacy data. City deactivation details are derived from the `city.deactivated` audit row (D1); the listing detail loses `areaName` (D2); the zone notification types stay dormant (D3); `settings:zones:set_level` is retired. Express's 13 legacy routes, `@repo/geo` and the ERP zone and signal panels and proxies are deleted. Verification: `DailyBread/docs/architecture/PROGRESS.md`.

## Slice 13 — Admin MARKET scope
**Model:** Opus. **CUSTOM PROMPT** (cross-module: IAM; cutover). Depends on 12.
- **Goal:** MARKET replaces CITY (decision 8, ADR-0003 §7).
- **Scope:** amendment to Go ADR-0002 first, reviewed; schema; Go identity routes; internal `area-shapes`; Express scope filters that read `cityIds`; ERP scope picker. Existing CITY scopes are listed and reassigned by Emmanuel.
- **Out of scope:** new roles or permissions.
- **Tables:** `AdminUserScope.marketplaceAreaId` replaces `cityId`; enum and CHECK.
- **Files:** `internal/modules/iam/`, `internal/modules/geography/`; `apps/backend/src/lib/permissions/`, `modules/admin/lib/scope/`, every service reading `cityIds`; ERP identity pages.
- **Tests:** scope unit matrix; isolation matrix; outlet filtering by shape.
- **Proof:** `task session-diff` identity reads updated; ERP by hand as a MARKET admin.
- **Caddy:** none.
- **Express deleted:** `cityIds` handling.
- **Stop:** no CITY scope remains. If the Express surface is too large, convert one module group and plan the rest.
- **Built (2026-12-19, on branch `geography/slice-13-admin-market-scope` in both repositories, paired PRs, not merged; the migration is not applied):** with the six locked decisions recorded in ADR-0003 §18 and Go ADR-0002 §7. Changes from the plan: no `area-shapes` endpoint (decision 3: a point-only record is filtered with Geography's point-policy placement, through the existing internal route); MARKET admins read their own area, its zones and restrictions, the location check in their area, and their country's identity fields and ACTIVE cities, all read-only (decision 5); records with no point are out of a MARKET admin's reach (decision 4). The migration refuses to run while a CITY scope exists; the dev database has none. Verification: `DailyBread/docs/architecture/PROGRESS.md`.

---

## Not in this plan

C2 `GET /countries/insights/onboarding` and C14 `GET /countries/{ref}/merchants` (Merchant Management migration, `docs/backlog/merchant-migration.md`); outlet delivery areas, routing and feasibility (Delivery); coverage analytics and heat maps (spec §9); `AdministrativeArea`; cross-area delivery permissions; approval workflow; real consumers of the geography events; pre-launch interest gathering (future growth/marketing module); porting Finance (which removes the temporary readiness copy); moving the remaining Express merchant and customer routes to Go.
