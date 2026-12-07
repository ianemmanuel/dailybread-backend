# Recon 06 — Geography / reference data (read-only)

- **Date:** 2026-12-07
- **Scope:** the Express backend, `@repo/geo`, `@repo/db` seeds, `@repo/types`, the three Next.js apps, the Go `geography` skeleton and Go IAM's `Scope`; the gateway (`deploy/local/Caddyfile`). Dev database: SELECT-only counts. No code, schema, data or routing was changed.
- **Path shorthand:**

  | Shorthand | Path |
  |---|---|
  | `E/` | `DailyBread/apps/backend/src/` |
  | `A/` | `E/modules/admin/` |
  | `DB/` | `DailyBread/packages/database/src/` |
  | `T/` | `DailyBread/packages/types/src/` |
  | `GEO/` | `DailyBread/packages/geo/src/` |
  | `FE/` | `DailyBread/apps/` |
  | `S` | `backend/db/schema/schema.sql` |
  | `G/` | `backend/internal/` |

- **Labels:** every claim carries `path:line`. **UNVERIFIED** marks an inference that was not read in code.
- **Dev data (2026-12-07):** `Country` 193 (all `INACTIVE`, 0 with a region, 136 with `currencyCode` NULL), `Currency` 15, `CountryFinancialConfig` 1 (DRAFT, KES), `AdminUserScope` 1. `Region`, `City`, `Zone`, `ServiceArea`, `DeliveryZone`, `Outlet`, `ConsumerAddress`, `MarketSignal`, `CountryTaxConfig`, `MealPlanBatchZone` all **0**. So no polygon-validity or overlap figure can be measured on dev; those gaps are read from code.

---

## 1. Model inventory

Geometry is **always GeoJSON in `jsonb`** (no PostGIS; `deferred.md` lists PostGIS as deferred). Points are `double precision` `latitude`/`longitude` pairs. Soft delete is by `status` (`GeoStatus` `ACTIVE|INACTIVE`, `S:16`); only `Zone`, `ServiceArea`, `DeliveryZone` and `MarketSignal` are ever hard-deleted.

### 1.1 Core geography

| Table | Columns (type, null, default) | Enums | FKs out → / ← in | Indexes / uniques | Geometry | Rows |
|---|---|---|---|---|---|---|
| `Region` `S:344` | `id` text uuid-default; `name`,`slug`,`code` text NN; `description` text?; `status` GeoStatus=ACTIVE; `createdByAdminId`?; `createdAt`,`updatedAt` ts(3) | GeoStatus | ← `Country.regionId` (SET NULL) | uniq `name`,`slug`,`code`; idx `slug`(dup of uniq),`status` | none | 0 |
| `Country` `S:367` | `name`,`code`,`slug`,`phoneCode` NN; **`currency` text NN (legacy)**; `currencySymbol`?; **`currencyCode`? → Currency**; `timezones text[]`?; `regionId`?; `status`=ACTIVE; `readyForMerchantOnboarding`/`readyForCustomerOperations` bool=false + `…ReadyAt`/`…ReadyById`; `outletInspectionPolicy`=MEAL_PLAN_ONLY; `createdAt`. **No `updatedAt`** | GeoStatus, OutletInspectionPolicy (`S:78`) | → Currency (SET NULL), Region (SET NULL). ← City (RESTRICT), AdminUserScope (SET NULL), CountryProviderAccount/FinancialConfig/TaxConfig/TaxRate (CASCADE), Cuisine/DietaryTag/MerchantType-Country, MerchantApplication, MerchantAccount (RESTRICT), DocumentTypeConfig (CASCADE), HeroPromotion (RESTRICT) | uniq `code`,`name`,`slug`; idx `currencyCode`,`regionId`,`slug`(dup),`status` | none | 193 |
| `City` `S:407` | `countryId` NN; `name` NN; `code`?; **`timezone` NN**; `latitude`/`longitude`? (map fly-to only); `status`; `boundary jsonb`?; `boundingBox jsonb`?; `boundarySource` text?; `boundarySetAt`/`ById`; `osmId`?; `slug` NN; `deactivatedAt`/`ByAdminId`/`Reason`; `createdAt`,`updatedAt` | GeoStatus | → Country (RESTRICT). ← Zone, ServiceArea, DeliveryZone, ConsumerMarket, MarketSignal, DocumentTypeConfig (CASCADE); AdminUserScope (SET NULL); HeroPromotion (RESTRICT) | uniq `code`, `slug`, `(countryId,name)`; idx `countryId`,`slug`(dup),`status` | `boundary` GeoJSON Polygon/MultiPolygon; `boundingBox` `{north,south,east,west}` derived on write | 0 |
| `Zone` `S:1144` | `cityId` NN; `name` NN (ops); **`publicName` NN** (customer-facing); `boundaries jsonb` NN; `level` ZoneLevel=REGISTRATION_ONLY + `levelChangedAt/ByAdminId/Reason`; `operationalStatus`=ACTIVE + `…Reason/ChangedAt/ChangedById`; `pausedUntil`?; `status`; timestamps | ZoneLevel (`S:68`), ZoneOperationalStatus (`S:70`), GeoStatus | → City (CASCADE). ← Outlet.zoneId (SET NULL), MarketSignal.zoneId (SET NULL) | uniq `(cityId,name)`; idx `cityId`,`level`,`operationalStatus`,`status` | `boundaries` GeoJSON | 0 |
| `ServiceArea` `S:2130` | `cityId`,`name`,`boundaries` NN; `status`; `mode` ServiceAreaMode=WAITLIST; timestamps | ServiceAreaMode (`S:42`) | → City (CASCADE) | uniq `(cityId,name)`; idx `cityId`,`mode`,`status` | GeoJSON | 0 |
| `DeliveryZone` `S:799` | `cityId`,`name`,`boundaries` NN; `status`; `maxCourierCount`?; timestamps | GeoStatus | → City (CASCADE). ← `MealPlanBatchZone.deliveryZoneId` (SET NULL) | uniq `(cityId,name)`; idx `cityId`,`status` | GeoJSON | 0 |
| `MarketSignal` `S:1349` | `type`; `cityId` NN; `zoneId`?; `latitude`/`longitude` NN; `withinCityBoundary` bool; `merchantAccountId`?; contact fields; `note`,`source`; `status`=OPEN; `reviewedBy/At`; timestamps | MarketSignalType/Status (`S:72-74`) | → City (CASCADE), Zone (SET NULL), MerchantAccount (SET NULL) | idx `(cityId,type,status)`,`status`,`zoneId` | point | 0 |

Scalars, not models: timezones are `Country.timezones text[]` and `City.timezone text` (IANA names, validated on write by `validateCityTimezone`, `A/services/admin.city.service.ts:184-185`). **No Language, Timezone or Address-reference model exists.**

### 1.2 Reference data and per-country config read alongside geography

| Table | Key facts | Rows |
|---|---|---|
| `Currency` `S:330` | PK `code`; `minorUnitDigits` int NN **default 2**; `status` FinanceReferenceStatus; **no** `deletedAt` | 15 |
| `CountryFinancialConfig` `S:612` | 1:1 Country (uniq `countryId`); **`currencyCode` copy** of `Country.currencyCode`; collections/payout switches; `bankVerificationMode`; lifecycle status | 1 |
| `PaymentProvider` `S:560`, `CountryProviderAccount` `S:579`, `PaymentMethod`, `CountryPaymentMethod` `S:661` | Finance catalog + per-country enablement. `CountryPaymentMethod.countryId` has **no FK to Country** (only the nullable composite to CountryProviderAccount, `S:675`) | — |
| `CountryTaxConfig` `S:689`, `TaxCategory` `S:704`, `CountryTaxRate` `S:726` | Tax: per-country config (uniq `countryId`), global categories, per-country `rateBps`, one standard (partial uniq `S:745`) | 0 |
| `MerchantTypeCountry` `S:1982`, `CuisineCountry` `S:779`, `DietaryTagCountry` `S:841`, `DocumentTypeConfig` `S:1263` | Catalog/compliance enablement per country (and city for documents) | — |

### 1.3 Geography columns on other modules' tables

| Table.column | FK? | Owner today |
|---|---|---|
| `Outlet.cityId` `S:1186` | **No FK** (scalar; `E/modules/merchant/services/merchant.geography.service.ts:100` says so) | merchant |
| `Outlet.zoneId` `S:1218` | → Zone SET NULL. **A stored derivation** of lat/lng × zones, rewritten by recompute (§3.4) | merchant |
| `Outlet.latitude/longitude/deliveryRadius/deliveryZones jsonb` `S:1192-1196` | — | merchant |
| `ConsumerAddress.countryId` `S:526` | **No FK** | customer |
| `ConsumerAccount.countryId` `S:493` | **No FK** | iam/customer |
| `ConsumerMarket.cityId` `S:540` | → City CASCADE | customer |
| `AdminUserScope.countryId/cityId` `S:448-449` | → SET NULL + shape CHECK | iam |
| `MealPlanBatchZone.cityId` `S:1483` (no FK), `.deliveryZoneId` (FK) | partial | meal plans (no code) |
| `MealEscalation.cityId/countryId` `S:1418-1419` | **No FK** | meals |
| `AdminActionReason.countryId` `S:122`, `MerchantCommissionConfig.countryId` `S:176` | **No FK** | admin/merchant |
| `HeroPromotion.cityId/countryId` `S:1313-1314` | → RESTRICT | marketing |

### 1.4 Current owners (`backend/docs/table-ownership.md`)

`Country`, `City`, `Zone` → geography (read since 8D). **Not listed:** `Region`, `ServiceArea`, `DeliveryZone`, `MarketSignal`, `Currency`, every finance/tax config table. Writer today for all: Express.

---

## 2. Ownership verdict

| Model | Verdict | Who writes / reads / how often / invariants |
|---|---|---|
| `Region` | **geography** | GLOBAL admins only write (`A/services/admin.region.service.ts:39-307`); only the ERP country list reads it (`admin.country.service.ts:115`). Changes yearly. No consumer outside geography. |
| `Country` (row, `timezones`, `regionId`, `status`) | **geography** | Seeds create (`DB/seed/geography/countries.seed.ts:13`), ERP writes lifecycle. Read by every module (21 Express files, §3.3). Invariant: a country needs readiness flags before activation (`admin.country.service.ts:190-215`). |
| `Country` readiness flags + `outletInspectionPolicy` | **geography (columns and routes)**, policy consumed by others | Written only by geography routes (`admin.country.routes.ts:48-52`); read by customer (`customer.geo.service.ts:154`), merchant onboarding, compliance (UNVERIFIED for the inspection-policy reader). Keep them on the Country aggregate; consumers read through the contract. |
| `Country.currency`, `currencySymbol` (legacy) | **geography, retire** | Seed-only writes (`countries.seed.ts:18-19`); read by meta countries (`E/modules/meta/controllers/countries/countries.controller.ts:39-41`) and the currency fallback (`E/modules/finance/services/finance.countryCurrency.service.ts:67`). |
| `Country.currencyCode` | **geography stores, finance decides** | No route writes it; only the seed backfill (`DB/seed/finance/backfill-country-currency.seed.ts:21-29`). Finance treats it as "the ONE source of truth" (`finance.countryConfig.service.ts:57-63`). |
| `Currency` | **finance** (decided) | Written by finance routes only (`E/modules/finance/routes/admin.routes.ts:74-78`, GLOBAL-only `finance.currency.service.ts:41,78`); assessment §10 and ADR-0005 give currencies to Finance. |
| Currency-for-country resolution | **finance** | `getCurrencyForCountry` is Finance's barrel export (`finance.countryCurrency.service.ts:100`), called by customer, meals, merchant (§3.3). It needs `Currency.minorUnitDigits`, which is Finance's. Geography exposes `Country.currencyCode`; Finance resolves. |
| Tax config (`CountryTaxConfig`, `TaxCategory`, `CountryTaxRate`) | **tax** (decided) | Its own Express module (`E/modules/tax`), own router (`A/routes/v1/index.ts:66`). Changes per legislation; invariant "unrated falls back to standard, never zero". |
| Payment config (`PaymentProvider`, `CountryProviderAccount`, `PaymentMethod`, `CountryPaymentMethod`, `CountryFinancialConfig`) | **finance** (decided) | Finance routes write them (`route-manifest` snapshot `:242-270`); country-level arrangements live there. |
| `Zone` | **geography** | ERP zone routes write (`A/services/admin.zone.service.ts`); read by customer location, merchant placement, admin outlets, market signals. Capability container (level × operationalStatus × status), not a delivery boundary (`DailyBread/CLAUDE.md` Domain). |
| `ServiceArea` | **undecided → recommend retire** | Admin CRUD only (`A/services/admin.servicearea.service.ts`); **no reader** outside its CRUD and `_count`s (`admin.country.service.ts:162,439`, `admin.city.service.ts:129,526`); **no frontend calls it** (§4). Superseded by `Zone`. If ever revived: future Delivery module. |
| `DeliveryZone` | **undecided → recommend retire** | Same as ServiceArea; its item routes are unreachable at the intended path (G-6). Only `MealPlanBatchZone` references it (no code). Future Delivery/logistics if revived. |
| `MarketSignal` | **geography** (recommend) | Written/read only by the ERP's city launch-signals panel under `settings:zones:*` (`A/routes/v1/admin.city.routes.ts:61-63`); keyed by city/zone; resolves placement through merchant's `resolveCapabilitiesForPoint` (`A/services/admin.marketSignal.service.ts:200`). |
| `Outlet.zoneId` | **merchant**, but recomputed on geography events | Written by `recomputeOutletZonesForCity` (`merchant.geography.service.ts:137-191`), triggered by geography writes (§3.4). Blocker: see Q3. |
| `AdminUserScope` | **iam** | unchanged |
| Enablement joins (`MerchantTypeCountry`, `CuisineCountry`, `DietaryTagCountry`) | **catalogue/merchant** | Catalog pattern: global catalog + per-country enablement (`DailyBread/CLAUDE.md` Other admin rules). `/countries/:ref/merchant-types` routes stay with merchant types. |
| `DocumentTypeConfig` | **compliance** | |
| `ConsumerAddress`, `ConsumerMarket` | **customer** (already, 8D) | |

**ServiceArea vs DeliveryZone vs Zone:** `Zone` is the only live concept and belongs to geography (it is the platform's *permission*: level → capability flags, `GEO/capabilities.ts:55`). `ServiceArea` (`mode` FULL_SERVICE/SELF_DELIVERY/WAITLIST/EXCLUDED) and `DeliveryZone` (`maxCourierCount`) are earlier drafts of delivery logistics with no consumer. A future Delivery module would own courier operations, not the capability ladder. Recommendation: retire both now; Delivery designs its own tables later.

---

## 3. Express surface

All routes below are served by **Express**: the gateway's `@go` matcher names none of them (`backend/deploy/local/Caddyfile`, `@go` block). Admin chain for every admin row: `adminAuthChain` (`verifyAdminToken → loadAdminUser → checkIsActive → buildScopeContext → loadPermissions`, recon 04 §A), then the per-route gate. Envelope `sendSuccess(res, data, message[, 201])`. Every admin write audits via `auditService.log` **fire-and-forget, outside any transaction**; no geography write uses a transaction or an optimistic lock.

### 3.1 Admin (`/api/admin/v1`, mounts `A/routes/v1/index.ts:43-49`)

Permission keys: `GR`/`GW` = `settings:geography:read/write`; `ZR`/`ZW`/`ZL` = `settings:zones:read/write/set_level`.

| # | Method path | Gate | Service fn (`A/services/…`) | Tables R / W | Filters, paging | Side effects |
|---|---|---|---|---|---|---|
| R1 | GET `/regions` | GR | `admin.region.service.ts:38` getRegions | Region(+count Country) | none; `name asc` | — |
| R2 | GET `/regions/breakdown` | GR | `:94` getRegionBreakdown | Region, Country | — | — |
| R3 | GET `/regions/:regionRef` | GR | `:59` getRegionById | Region, Country | uuid-or-slug | — |
| R4 | POST `/regions` | GW | `:174` createRegion | W Region | — | audit `:205` |
| R5 | PATCH `/regions/:regionId` | GW | `:216` updateRegion | W Region | — | audit `:258` |
| R6-7 | PATCH `/regions/:regionId/{activate,deactivate}` | GW | `:301`, `:268` | W Region | — | audit `:318`,`:289` |
| C1 | GET `/countries` | GR | `admin.country.service.ts:82` getCountriesByStatus | Country (+region, `_count` cities/merchants/merchantTypes/documentTypes) | `status`,`search`,`page`,`pageSize`=10; `name asc` | — |
| C2 | GET `/countries/insights/onboarding` | GR | `:612` getMerchantOnboardingLeaderboard | Country, merchant counts | — | — |
| C3 | GET `/countries/:countryRef` | GR | `:130` getCountry | Country, City, checklist counts incl. finance readiness | uuid-or-slug | — |
| C4-5 | PATCH `/countries/:ref/{activate,deactivate}` | GW + service GLOBAL check | `:174`, `:239` | R checklist, MerchantAccount count; W Country | — | audit `:221`,`:276`; deactivate clears both readiness flags |
| C6-9 | PATCH `/countries/:ref/{ready,not-ready}-for-{merchants,customers}` | GW + GLOBAL | `:640`, `:695` | W Country | — | audit |
| C10 | PATCH `/countries/:ref/inspection-policy` | GW + GLOBAL (UNVERIFIED: GLOBAL check inside `setOutletInspectionPolicy` not read) | country service | W Country | — | audit (UNVERIFIED) |
| C11 | GET `/countries/:ref/cities` | GR | `:383` listCitiesForCountry | City(+`_count` SA/DZ), Outlet groupBy, AdminUser names | `page`,`pageSize`,`status`,`search`,`sort`∈name/status/outletCount,`dir`; **in-memory sort+slice** | — |
| C12 | GET `/countries/:ref/cities/leaderboard` | GR | `:495` getCityOutletLeaderboard | City, Outlet | — | — |
| C13 | POST `/countries/:ref/cities` | GW | `admin.city.service.ts:160` createCity | R Country; W City | — | audit `:221` |
| C14 | GET `/countries/:ref/merchants` | GR | `admin.country.service.ts:522` getCountryMerchantSnapshot | MerchantApplication, MerchantAccount, MerchantUser, MerchantType | — | — |
| C15-16 | PATCH / DELETE `/countries/:ref/region` | GW + GLOBAL | `:292`, `:322` | W Country.regionId | — | audit |
| Y1 | GET `/cities/:cityRef` | GR | `admin.city.service.ts:121` getCity | City + ServiceArea + DeliveryZone + … | uuid-or-slug | — |
| Y2 | GET `/cities/:ref/outlets-snapshot` | GR | `:369` | Outlet groupBy, DocumentTypeConfig | — | — |
| Y3 | PATCH `/cities/:ref` | GW | `:232` updateCity | W City (name, code, tz, lat/lng, **status**, slug) | — | audit `:284` |
| Y4-5 | PATCH `/cities/:ref/{activate,deactivate}` | GW | `:298`, `:326` | W City | deactivate needs `reason` | audit `:315`,`:351` |
| Y6 | GET `/cities/:ref/boundary` | GR | `:399` | City | — | — |
| Y7 | POST `/cities/:ref/boundary` | GW | `:446` saveCityBoundary | W City (boundary, bbox, centroid, source, osmId) | body `boundary`,`source`∈OSM/MANUAL,`osmId` | audit `:488`; **Outlet zone recompute** `:503` |
| Y8 | DELETE `/cities/:ref/boundary` | GW | `:517` clearCityBoundary | R ServiceArea/Zone counts; W City → `JsonNull` | refused while SA/zones exist | audit `:559` |
| Y9 | GET `/cities/:ref/boundary/osm-preview` | GR | `:439` → `GEO/osm-boundary.ts:42` | none; **outbound Nominatim** (`osm-boundary.ts:27,57`, 10 s timeout) | `q`,`countryCode` (`admin.city.controller.ts:124-130`) | — |
| Y10-11 | GET / POST `/cities/:ref/service-areas` | GR / GW | `admin.servicearea.service.ts:59`, `:96` | ServiceArea | `mode asc, name asc` | audit `:144` |
| Y12-13 | GET / POST `/cities/:ref/delivery-zones` | GR / GW | `admin.deliveryzone.service.ts:127`, `:155` | DeliveryZone | `name asc` | audit `:218` |
| Y14 | GET `/cities/:ref/zones` | ZR | `admin.zone.service.ts:167` listZones | Zone (+`_count` outlets) | `level desc, name asc` | — |
| Y15 | POST `/cities/:ref/zones` | ZW | `:205` createZone | R City, Zone; W Zone | dup name (ci) 409; placement checks `:101-133` | audit `:254`; recompute `:263` |
| Y16 | GET `/cities/:ref/market-signals/summary` | ZR | `admin.marketSignal.service.ts:49` | MarketSignal, Zone | — | — |
| Y17 | GET `/cities/:ref/market-signals` | ZR | `:125` | MarketSignal | query filters (UNVERIFIED which) | — |
| Y18 | POST `/cities/:ref/market-signals` | ZW | `:184` | R City/Zone (via merchant `resolveCapabilitiesForPoint`); W MarketSignal | — | audit `:221` |
| M1 | PATCH `/market-signals/:signalId/status` | ZW | `:232` | W MarketSignal | — | audit `:258` |
| Z1 | GET `/zones/:zoneId` | ZR | `admin.zone.service.ts:197` | Zone (+city, `_count`) | — | — |
| Z2 | PATCH `/zones/:zoneId` | ZW | `:266` updateZone | W Zone (name, publicName, boundaries) | placement re-check if boundary | audit `:316`; recompute if boundary |
| Z3 | PATCH `/zones/:zoneId/level` | **ZL** | `:333` setZoneLevel | W Zone | `reason` required | audit `:363`; **notifyZoneChange** `:373` |
| Z4 | PATCH `/zones/:zoneId/operational-status` | ZW | `:383` | W Zone (+`pausedUntil`) | reason required to pause | audit `:431`; notify `:443` |
| Z5-6 | PATCH `/zones/:zoneId/{activate,deactivate}` | ZW | `:454`, `:489` | W Zone; R Outlet | — | audit; recompute; notify `:485`,`:514` |
| Z7 | DELETE `/zones/:zoneId` | ZW | `:525` | W Zone (hard delete) | refused if outlets assigned | audit `:540` |
| S1-5 | GET/PATCH/PATCH activate/PATCH deactivate/DELETE `/service-areas/:serviceAreaId` | GR / GW | `admin.servicearea.service.ts:87-273` | ServiceArea | — | audit |
| D1-4 | PATCH/PATCH activate/PATCH deactivate/DELETE **`/delivery-zones/delivery-zones/:zoneId`** | GW | `admin.deliveryzone.service.ts:230-366` | DeliveryZone | — | audit (G-6: doubled prefix) |

Not geography but on the same routers: `/countries/:ref/merchant-types` ×3 (`admin.country.routes.ts:63-65`, merchant types). Finance currency routes (finance-owned): GET/POST `/finance/currencies`, GET/PATCH `/finance/currencies/:code`, PATCH `/finance/currencies/:code/status` (`E/modules/finance/routes/admin.routes.ts:74-78`).

**Zone notifications** (`A/services/admin.zone.notification.service.ts:45-170`, fire-and-forget): writes `MerchantNotification` per affected merchant + email (`:55-64`); `AdminNotification` + email to active admins effectively holding `settings:zones:receive_alert` scoped to the city or its country, never GLOBAL (`:108-121`); audit `:144`.

### 3.2 Public, merchant and meta reads

| # | Method path | Realm / chain | Handler → service | Tables | Response | Notes |
|---|---|---|---|---|---|---|
| P1 | GET `/api/customer/v1/geo/markets` | customer, **no middleware** (`E/modules/customer/routes/v1/customer.geo.routes.ts:20`) | `customer.geo.controller.ts:19` → `listOperatingMarkets` `customer.geo.service.ts:324` | cached City+Zone; Country | `{markets:[{countryId,countryName,countrySlug,countryCode,cities:[{id,name,slug,timezone}]}]}` | cities sorted `localeCompare` |
| P2 | GET `/api/customer/v1/geo/cities/:citySlug` | public (`:24`) | `getCityDetail` `:383` | cached; Country | `{city,country,areas:[publicName…],viewport:{center,bounds}}`; null → 404 (UNVERIFIED code) | areas = ACTIVE zones with `canListOnDemand` |
| P3 | GET `/api/merchant/v1/cities` | `merchantAuthChain` + `requireMerchantState(NON_BANNED)` (`E/modules/merchant/routes/v1/index.ts:24,30`) | `merchant.city.service.ts:27` | MerchantAccount, City | ACTIVE cities of the merchant's country | |
| P4 | GET `/api/merchant/v1/cities/:cityId/coverage` | same | `:89` | City, Zone (ACTIVE) | zone shapes + public names + coverage status | foreign/inactive city → 404 (`:58-62`) |
| P5 | GET `/api/merchant/v1/cities/:cityId/placement` | same | `:129` → `resolveCapabilitiesForPoint` | City, Zone | placement + `zoneName` (publicName) | 400 `INVALID_COORDINATES` |
| P6 | GET `/api/merchant/v1/outlets/cities` | same | `merchant.outlet.service.ts:671` | Outlet, City | cities the merchant has outlets in | consumer, merchant-owned |
| P7 | GET `/api/meta/v1/countries` | `merchantAuthChain` only (no state gate, recon 04 §A) | `countries.controller.ts:13` (Prisma in the controller) | Country, MerchantTypeCountry | `{countries:[{id,name,code,currency,phoneCode,currencySymbol}]}` | ACTIVE countries with ≥1 active merchant type; **legacy `currency`** |

Customer routes that **consume** geography (owned by customer): GET `/discovery/serviceability`, `/discovery/cities/:citySlug/{outlets,meals}` (`attachCustomerContext`, `customer.discovery.routes.ts:30-47`); POST/DELETE `/addresses…`, PUT `/markets/:citySlug` (`customerAuthChain`, `customer.account.routes.ts:22-41`).

### 3.3 Jobs, seeds, scripts

| What | Path | Tables |
|---|---|---|
| `compliance-case-sync` job | `E/jobs/merchant/compliance-case-sync.job.ts:63` | R Country (ACTIVE ids) |
| `merchant-ops-notifications` job | `E/jobs/merchant/merchant-ops-notifications.job.ts:57` | R Country |
| `outlet-compliance` job | `E/jobs/merchant/outlet-compliance.job.ts:49` | R Country |
| `db:seed` → `seedGeography` | `DB/seed/index.ts:37-45`, `DB/seed/geography/countries.seed.ts:11-37` | W Country (upsert by code; `status` only on create = INACTIVE) |
| `db:seed:finance` | `DB/seed/finance/currencies.seed.ts`, `backfill-country-currency.seed.ts:21-29`, `country-financial-config.seed.ts` | W Currency, Country.currencyCode, CountryFinancialConfig |
| Dev data | `DB/seed/dev/kenya-onboarding-test-data.ts:29-56` | W Country.status, MerchantTypeCountry |
| Super-admin CLI | Go `cmd/superadmin` (since 8F-2) | none of these tables (writes GLOBAL scope only) |

No job or cron writes a geography table. Nothing resumes a zone at `pausedUntil` (G-14).

### 3.4 Other Express services that read geography (future consumers)

| Consumer | Path:line | Needs |
|---|---|---|
| customer location chokepoint | `E/modules/customer/services/customer.geo.service.ts:151` getOperatingCities (60 s cache `:87`), `:203` findCityForPoint, `:229` resolveCustomerLocation, `:264` resolveOutletArea | operating cities + zones; point → city/zone/capabilities; zone-id → capabilities |
| customer address / discovery / market / storefront / meals | `customer.address.service.ts:49,95,226,333`; `customer.discovery.service.ts:95,112,540`; `customer.market.service.ts:36`; `customer.storefront.service.ts:123,256,499`; `customer.mealDiscovery.service.ts:68`; `customer.eligibleOutlets.ts:140` | same |
| merchant placement | `E/modules/merchant/services/merchant.geography.service.ts:63` resolveCapabilitiesForPoint, `:91` …ForOutlet, `:122` getZonePublicName, `:137` recomputeOutletZonesForCity (exported `E/modules/merchant/index.ts:21`) | point in a named city; zone public name; zone membership for many points |
| merchant outlet create/read | `merchant.outlet.service.ts:59,215,409,658,678` | city lookup, placement |
| admin outlets, market signals | `A/services/admin.outlet.service.ts:102,202,224,244`; `admin.marketSignal.service.ts:200` | city lookup, placement |
| currency | `getCurrencyForCountry` callers: `customer.cart.service.ts:59`, `customer.discovery.service.ts:358`, `customer.mealDiscovery.service.ts:177`, `customer.storefront.service.ts:132,263`, `meals/services/listings.service.ts:245,330`, `menu.service.ts:92,380`, `menus.service.ts:184,247`, `moderation.service.ts:169,207,337`, `merchant.discount.service.ts:119` | Finance's resolver (§2) |
| outlet clocks | `E/modules/meals/services/outletClocks.service.ts:20` | `City.timezone` by id |
| meals ops / listings / moderation | `meals/services/operations.service.ts:80,99`; `listings.service.ts:147,357`; `moderation.service.ts:339` | country / city names |
| marketing | `E/modules/marketing/services/heroPromotion.service.ts:201,229,238` | city/country by ref |
| finance | `finance.countryConfig.service.ts:57`, `finance.providerAccount.service.ts:114`, `finance.readiness.service.ts:84` | country row, currencyCode |
| admin catalog/compliance/KPIs | `admin.actionReason.service.ts:63`, `admin.documentType.service.ts:148,181`, `admin.finance.service.ts:56,83`, `admin.foodTag.service.ts:193`, `admin.kpi.service.ts:69-94`, `admin.merchant.service.ts:1322`, `admin.merchantType.service.ts:67,446`, `admin.outletInspection.service.ts:196`, `admin.paymentMethod.service.ts:52,108,277`, `A/lib/scope/resolve-country-id.ts:32` | country/city by ref within scope; counts |

---

## 4. Frontend consumers

97 call sites (84 ERP, 5 merchant, 8 customer), counted by grep of `/v1/<geography path>` strings in `FE/{erp,merchant-dashboard,customer-app}`, tests excluded. **No app calls** `/regions`, `/service-areas`, `/delivery-zones` or `/finance/currencies` (grep for those paths in all three apps returns nothing).

| App | Where | Endpoints | Fields relied on | Caching |
|---|---|---|---|---|
| ERP :3002 | `FE/erp/app/(dashboard)/countries/**` (≈20 pages: overview, cities, documents, finance, merchants, merchant-categories, payment-methods, activation) | C1, C2, C3, C11, C12, C14, merchant-types | Country fields of `T/domain/country.ts:6-40` (status, readiness, checklist, region, `_count`) | SSR `adminFetch`; tags `cities-<slug>`, `cities-leaderboard-<slug>` (`FE/erp/app/(dashboard)/cities/page.tsx`) |
| ERP | `FE/erp/app/(dashboard)/cities/page.tsx`, `cities/[citySlug]/page.tsx`, `cities/[citySlug]/geography/page.tsx`; `components/cities/geography/CityGeographyWorkspace.tsx` | C1, C11, C12, Y1, Y2, Y6, Y14, Y16, **C3 with `city.countryId`** | zones: `boundaries`,`level`,`operationalStatus`,`publicName`,`_count.outlets`; city boundary + bbox | tags `city-<ref>`, `city-<ref>-zones` |
| ERP proxies | `FE/erp/app/api/cities/[cityRef]/{route,[action],boundary,boundary/osm-preview,market-signals,market-signals/summary,zones}/route.ts`; `api/zones/[zoneId]/{route,[action]}/route.ts`; `api/countries/{route,[countryRef]/route,[countryRef]/[action],[countryRef]/cities}/route.ts`; `api/market-signals/[signalId]/status/route.ts` | Y3-Y9, Y15, Y18, Z2-Z7, C4-C13, M1 | — | `revalidateTag(tag, {})` after writes (G-22) |
| ERP other | `identity/page.tsx`, `merchants/{accounts,applications}/page.tsx`, `merchant-categories/page.tsx`, `marketing/places.ts`, `lib/countries/filterable-countries.ts` | C1 (country pickers) | id, name, slug | |
| Merchant :3000 | `FE/merchant-dashboard/app/(dashboard)/outlets/create/page.tsx`, `app/api/cities/[cityId]/{coverage,placement}/route.ts`, `lib/merchant/outlets.ts`, `app/api/onboarding/countries/route.ts` | P3, P4, P5, P6, P7 | coverage shapes + publicName; placement verdict; `currency`,`phoneCode` | |
| Customer :3003 | `FE/customer-app/lib/data/markets.ts`, `lib/data/cities.ts` (anonymous ISR), `app/api/location/route.ts` + `lib/market/context.ts` (serviceability), `app/api/markets/select/route.ts`, `lib/data/market/{places,meals,meal-plans}.ts` | P1, P2 (**public**), serviceability, discovery, PUT markets | `Market`, `CityMarket` (`T/domain/customer.ts:148-213`), `Serviceability` (`:112`) | anonymous reads use ISR; token-bearing `no-store` (`DailyBread/CLAUDE.md` customer specifics) |
| `@repo/types` | `T/domain/{country,city,region,geography,customer}.ts`, `T/enums/geography.ts` | — | mirrors; drift in G-21 | — |

---

## 5. Existing Go geography code

| Item | Where | What |
|---|---|---|
| Root (contract + wiring) | `G/modules/geography/geography.go` | Aliases `City`, `Zone`, `Point`, `Boundary`, `BoundingBox`, `Capabilities`, `Flags`; `NewCity`, `NewZone`, `FindCityForPoint`, `ResolveAtPoint`, `LocaleCompare`; `Module.OperatingCities`; **no routes** (`RegisterRoutes` empty) |
| Rules | `G/modules/geography/internal/geo/geo.go` (6 tests in `geo_test.go`) | Port of `GEO/point-in-polygon.ts` (ray casting, outer rings only `:70-90`), `ZONE_CAPABILITIES` (`:131-136`), `resolveCapabilities({by:"point"})` (`:151-169`), `matchZone` (`:173-192`), `findCityForPoint` (`:314-329`), `localeCompare` approximation (`:202-262`) |
| Store | `G/modules/geography/internal/store/cities.go:39-75`, `queries/cities.sql:1-17` | `getOperatingCities` with the 60 s process cache, same SQL shape as Prisma (no ORDER BY) |
| Caller | `G/modules/customer/internal/session/addressbook.go:87-169,312-314`, via the interface in `customer/internal/session/session.go:16` | the address book's serviceability in the customer session |
| Wiring | `G/app/modules.go:19,33` | reads the pool directly through its own sqlc package; nobody reads the tables but this module |

**Differences from the TypeScript originals:**

| # | Difference | Where | Effect |
|---|---|---|---|
| D1 | Only `by:"point"`; no `by:"zone"` (`resolveOutletArea`, `GEO/capabilities.ts:128-142`) | `geo.go:151` | needed before storefront/discovery/merchant reads move |
| D2 | `Capabilities` drops `reason`, `effectiveLevel`, `operationalStatus`, `zoneId/zoneName`, `canAcceptOnDemandOrders/MealPlanOrders` | `geo.go:139-146` vs `GEO/capabilities.ts:186-200` | fine for the session; the merchant placement and admin market-signal payloads need them |
| D3 | `LocaleCompare` orders non-ASCII by code point after letters (documented gap) | `geo.go:196-201` | tie-break order of accented zone/city names can differ from ICU |
| D4 | A boundary whose `coordinates` is a non-empty array of the wrong shape: Express keeps it (`normalizeBoundary` checks only "non-empty array", `customer.geo.service.ts:116-123`), Go's JSON decode fails and treats it as unset (`geo.go:27-43`) | | Express says "outside boundary", Go says "boundary not configured". Unreachable through the admin writes, which validate shape (UNVERIFIED for coordinate *contents*: `validateGeoJsonBoundary` checks only type and non-empty, `admin.zone.service.ts:82-94`) |
| D5 | No `haversine`, bbox derivation, polygon-within/overlap, OSM search | `GEO/distance.ts`, `point-in-bbox.ts:34-51`, `polygon.ts:44-59`, `osm-boundary.ts` | needed by the write slices and discovery |

---

## 6. Admin scope enforcement

### 6.1 Go IAM (the target)

`G/modules/iam/internal/realms/admin/scope.go` (re-exported `G/modules/iam/contract.go:36-56`): one scope per admin, `Tier` GLOBAL/COUNTRY/CITY; a CITY scope carries its city's own country (`:41-43`). Modules decide access only with **`Covers(countryID, cityID)`** (`:63-74`), **`Filter(countryCol, cityCol, n)`** (`:82-92`) or **`Args()`** for sqlc (`:102-120`). Rule: a CITY scope covers only rows of its city; a row with no city (a country) is **outside** a CITY scope (`:59-62`). ADR-0002 already decides that Go closes S-2 from the first ported module and Express keeps it until each capability moves (`backend/docs/adr/0002-iam.md:95,290`). Out of scope is 404 (recon 05 PR A).

### 6.2 Express today

The Express scope context folds a CITY scope's country into `countryIds` (`E/lib/permissions/single-scope.ts:58`); `tier` exists to tell them apart (`T/domain/admin.ts:100-112`). Each geography service has its own copy of a scope assert:

| Helper | Where | Rule | Correct for CITY? |
|---|---|---|---|
| `assertCountryInScope` | `A/services/admin.city.service.ts:97-100`, `admin.servicearea.service.ts:24-27`, `admin.deliveryzone.service.ts:17-20`, `admin.country.service.ts:30-33` | `isGlobal || countryIds.includes(c)` → else **403** | **No** (S-2) |
| `assertCityInScope` | `admin.zone.service.ts:43-57`, `admin.marketSignal.service.ts:22-33` | `cityIds` present → must contain city; else country | Yes (but **403**) |
| `cityScopeFilter` | `admin.country.service.ts:140,403,502` | narrows city lists to `cityIds` | Yes |
| `resolveCountryIdInScope` | `A/lib/scope/resolve-country-id.ts:25-40` | country within `countryIds`, else **404** | country-wide for CITY |
| `isGlobal` gates | region `:39-307`; country lifecycle/readiness/region `:179,244,299,328,646,701` | GLOBAL only, else 403 | Yes |

Roles that can hold the keys at CITY tier (Go catalog `G/modules/iam/internal/realms/admin/catalog/data.go`): `operations_admin` (GR **+ GW**, `:144-147`), `merchant_ops` (GR, ZR, ZW, ZL, alert, `:238-242`), `courier_ops` (ZR, alert, `:265-266`); all three allow CITY (`scope.go:160-164`). So **a CITY `operations_admin` can write any city of its country today.**

### 6.3 Route matrix

✔ = allowed, ✘ = refused, ~ = allowed but wrong data. "Correct?" is against the Go rule (§6.1).

| Route | GLOBAL | COUNTRY | CITY | Enforced where | Correct? |
|---|---|---|---|---|---|
| R1-R7 regions | ✔ | ✘ 403 | ✘ 403 | service `isGlobal` | yes (403 on a whole collection reveals nothing) |
| C1 GET /countries | ✔ all | own | own country, `_count` of **all** its cities/merchants | `admin.country.service.ts:92-94` | **no** for CITY (G-4) |
| C2 insights/onboarding | ✔ | own | own country, country-wide | `:617` | **no** (G-4) |
| C3 GET /countries/:ref | ✔ | own; else 403 | own country; city list narrowed | `:135`, `:140` | partial; Go `Covers(country,"")` refuses CITY (Q1); out-of-scope must be 404 (G-5) |
| C4-C10, C15-16 lifecycle/readiness/region | ✔ | ✘ 403 | ✘ 403 | service `isGlobal` | yes |
| C11-C12 cities, leaderboard | ✔ | own | own country, list narrowed to own city | `:396/403`, `:500/502` | yes (except 403 vs 404) |
| C13 POST cities | ✔ | own country | **any city in its country** | `admin.city.service.ts:166` | **no** (G-1) |
| C14 merchants snapshot | ✔ | own | **country-wide** | `resolve-country-id.ts:33` via `:526` | **no** (G-4) |
| Y1-Y9 city read/write/boundary | ✔ | own country | **any city in its country** | `admin.city.service.ts:123,239,304,333,374,423,453,523` | **no** (S-2, G-1); Y9 has no scope check at all (G-20) |
| Y10-11, S1-S5 service areas | ✔ | own | **any city in its country** | `admin.servicearea.service.ts:70,92,109,162,202,231,260` | **no** (G-2) |
| Y12-13, D1-D4 delivery zones | ✔ | own | **any city in its country** | `admin.deliveryzone.service.ts:138,168,237,287,312,344` | **no** (G-3) |
| Y14-15, Z1-Z7 zones | ✔ | own | own city | `admin.zone.service.ts:169,199,212,273,340,390,456,491,527` | yes (403 → 404, G-5) |
| Y16-18, M1 market signals | ✔ | own | own city | `admin.marketSignal.service.ts:54,131,191,247` | yes (403 → 404) |
| KPI country/city counts (not geography routes) | ✔ | own | country-wide | `admin.kpi.service.ts:36-42` | **no** (same pattern) |

### 6.4 S-2 traced

- **Root cause:** `buildScopeContext` puts a CITY admin's country in `countryIds` (`E/lib/permissions/single-scope.ts:58`), and four geography services each define a local `assertCountryInScope` that reads only `countryIds` (`admin.city.service.ts:97-100`, `admin.servicearea.service.ts:24-27`, `admin.deliveryzone.service.ts:17-20`, `admin.country.service.ts:30-33`), with no `tier`/`cityIds` check. The code acknowledges it at `E/lib/permissions/scope-rules.ts:19-22` (recon 04's citation `scope-rules.ts:144` is stale: the file moved and is now 81 lines). The correct pattern already exists in the same folder: `admin.zone.service.ts:43-57`.
- **Blast radius in geography:** 22 service functions (9 city, 7 service-area, 6 delivery-zone) let a CITY admin read and **write** every city of its country: rename, retimezone, deactivate, set or clear another city's boundary (which recomputes that city's outlets, `admin.city.service.ts:503`), create cities. Plus 4 country-level reads that return country-wide counts (G-4).
- **Same pattern elsewhere (UNVERIFIED individually, not traced):** files that read `countryIds` but never `cityIds`: `A/services/admin.{discount,documentType,financePayout,foodTag,kpi,merchant.appeal,merchant.commission,merchant.compliance-case,merchant.compliance,merchant.payout,merchantProfile,merchantType,outletDocument,paymentMethod,payoutReview}.service.ts`, `A/controllers/admin.document.controller.ts`, `A/lib/reasons/reason-choice.ts`, `E/modules/finance/services/finance.countryConfig.service.ts`. Some are country-wide by design and gate on `tier` (e.g. `foodTag` per `T/domain/admin.ts:111-112`).
- **Where the fix lands:** in the Go port (ADR-0002 `:95,290`): each geography read and write narrows with `Scope.Covers/Filter`. Express stays frozen, so the session-diff and dual-run cases for CITY actors on S-2 routes are **expected differences** (like 8E's unprovisioned cases), listed in the slice plan.

### 6.5 Hierarchy edge cases

| Case | Today | What "out of scope = 404" requires |
|---|---|---|
| Region for a COUNTRY admin | refused 403 on every region route; but region `{id,name,code}` is embedded in their country rows (`admin.country.service.ts:115-117`) | keep regions GLOBAL-only; the embedded label is harmless |
| City → Country | `City.countryId` NN FK RESTRICT (`S:409,431`); a CITY scope's country is read from the city (`single-scope.ts:58`) | resolve the city first, then `Covers(city.countryId, city.id)`; unknown and out-of-scope both 404 with the same body |
| Zones crossing cities | impossible by FK (`Zone.cityId`); a zone must sit inside its city boundary at write (`admin.zone.service.ts:107-113`), but a later city-boundary save does not re-check zones (G-8), and two cities' boundaries may overlap (G-18) | no scope case: a zone is in exactly one city |
| Country-level row for a CITY admin | Express allows (C3, C14); Go `Covers(country,"")` = false | decide per route (Q1) |
| Out-of-scope id | 403 `SCOPE_FORBIDDEN` after a 404-able lookup (existence oracle) | 404 `NOT_FOUND` identical to unknown, per route (G-5) |
| Inactive city in a CITY scope | the admin has no permissions at all (`SCOPE_CITY_INACTIVE`, `E/lib/permissions/effective.ts:76`) | unchanged |

---

## 7. Bugs and gaps

Class: **PA** = port-as-is, **MF** = must-fix-before-cutover (security/scope), **FU** = follow-up.

| ID | Description | path:line | Sev | Class |
|---|---|---|---|---|
| G-1 | S-2: CITY admin reads and writes any city of its country (create, update, activate/deactivate, boundary save/clear, snapshot) | `A/services/admin.city.service.ts:97-100` (+ callers `:123,166,239,304,333,374,423,453,523`) | High | MF (fix in Go port) |
| G-2 | S-2 in service areas (7 functions) | `A/services/admin.servicearea.service.ts:24-27` | Med | MF, moot if retired (Q2) |
| G-3 | S-2 in delivery zones (6 functions) | `A/services/admin.deliveryzone.service.ts:17-20` | Med | MF, moot if retired (Q2) |
| G-4 | CITY admin gets country-wide data: countries list `_count`, onboarding leaderboard, merchant snapshot, KPI city/country counts | `A/services/admin.country.service.ts:92-94,617,522-526`; `A/lib/scope/resolve-country-id.ts:33`; `A/services/admin.kpi.service.ts:36-42` | Med | MF (shape decided by Q1) |
| G-5 | Out-of-scope ids answer 403 `SCOPE_FORBIDDEN` after the record was found (existence oracle) in every geography assert | `admin.city.service.ts:99`, `admin.country.service.ts:32`, `admin.zone.service.ts:50,55`, `admin.servicearea.service.ts:26`, `admin.deliveryzone.service.ts:19`, `admin.marketSignal.service.ts:26,31` | Med | MF |
| G-6 | Delivery-zone item routes are mounted at `/delivery-zones/delivery-zones/:zoneId` (router repeats its mount path) | `A/routes/v1/admin.deliveryzone.routes.ts:16-19`; snapshot `route-manifest.test.ts.snap:117-120` | Low | FU (no caller; retire, Q2) |
| G-7 | `PATCH /cities/:ref` accepts `status`, bypassing the deactivate reason and `deactivated*` fields and the activate path | `A/controllers/admin.city.controller.ts:72-83`; `admin.city.service.ts:278` | Med | FU (decide whether Go refuses `status`; a byte-parity port keeps it) |
| G-8 | Saving a city boundary does not re-check that existing zones (or service areas) lie inside it | `admin.city.service.ts:446-515` | Med | FU |
| G-9 | Boundary save overwrites `City.latitude/longitude` with the vertex mean of the first ring, and the response returns the **old** centroid | `admin.city.service.ts:464-470,479-480,511` | Low | PA (record) |
| G-10 | `activateCity` does not check the country is ACTIVE | `admin.city.service.ts:298-324` | Low | FU |
| G-11 | Zone placement is vertex-approximate and not transactional: two concurrent creates can both pass the overlap check | `admin.zone.service.ts:101-133,205-264`; `GEO/polygon.ts:1-13` | Med | FU (advisory lock or serializable txn in Go) |
| G-12 | No optimistic concurrency on any geography write; `Country` has no `updatedAt` column | `S:367-392`; all services above | Low | FU |
| G-13 | Outlet zone recompute runs after commit, best-effort, capped at 5000 outlets with no ORDER BY; a failure leaves `Outlet.zoneId` stale until the next edit. `Outlet.zoneId` is a stored copy of a derivable value | `E/modules/merchant/services/merchant.geography.service.ts:21,137-191`; `admin.zone.service.ts:141-162`; `admin.city.service.ts:500-505` | Med | FU; **cutover blocker** (Q3) |
| G-14 | `Zone.pausedUntil` is stored and emailed but never enforced; nothing resumes a zone | `admin.zone.service.ts:406-423`; only reader `E/lib/email/templates/zone-notice.ts:82` | Low | PA |
| G-15 | Geography ids without FKs: `Outlet.cityId`, `ConsumerAccount.countryId`, `ConsumerAddress.countryId`, `CountryPaymentMethod.countryId`, `MealPlanBatchZone.cityId`, `MealEscalation.cityId/countryId`, `AdminActionReason.countryId`, `MerchantCommissionConfig.countryId` | `S:1186,493,526,663,1483,1418-1419,122,176` | Med | FU (Go migration + `schema.prisma` pair; orphan check first) |
| G-16 | Country currency stored four ways: `currency` (legacy NN), `currencyCode` (FK; NULL for 136/193 on dev), `currencySymbol`, and a copy in `CountryFinancialConfig.currencyCode`; no route writes `currencyCode` | `S:371,387,376,615`; `finance.countryConfig.service.ts:69-90`; meta returns legacy `currency` `countries.controller.ts:39` | Med | FU |
| G-17 | Currency resolver ignores `Currency.status` (an INACTIVE currency still resolves) and caches resolved answers for the process lifetime | `E/modules/finance/services/finance.countryCurrency.service.ts:38,63-71` | Low | PA (Finance's) |
| G-18 | City boundaries may overlap (no check); `findCityForPoint` takes the first match from an unordered query | `admin.city.service.ts:446-515`; `customer.geo.service.ts:154,203-219`; Go `G/modules/geography/internal/store/queries/cities.sql:1-11` | Med | PA (Go copies the order); FU check at write |
| G-19 | `GET /countries/:ref/cities` loads every city of the country, sorts and pages in memory | `admin.country.service.ts:413-485` | Low | PA |
| G-20 | OSM preview ignores `:cityRef` (no city lookup, no scope check) and calls Nominatim (ToS 1 req/s) under the general limiter only | `admin.city.controller.ts:121-135`; `GEO/osm-boundary.ts:19,57` | Low | FU |
| G-21 | Contract drift with `@repo/types`: `Country` lacks `currencyCode` and still types `currency` as the currency; `City._count {serviceAreas, deliveryZones}` describes the legacy models; `BoundarySource` "OSM"/"MANUAL" has no DB constraint (`City.boundarySource text`) | `T/domain/country.ts:6-40`; `T/domain/city.ts:12-35`; `S:422` | Low | FU |
| G-22 | ERP zone/city proxies use `revalidateTag(tag, {})`, which only marks stale (bug class #14) | `FE/erp/app/api/zones/[zoneId]/[action]/route.ts` (revalidate after PATCH) | Low | FU (frontend) |
| G-23 | Dead code: `handleListCountries`/`listCountriesForScope` not routed; `GLOBAL` constants that are really READ | `A/controllers/admin.country.controller.ts:23-29`; `admin.city.routes.ts:32`; `admin.servicearea.routes.ts:16` | Low | FU (delete with Express) |
| G-24 | Country deactivation does not cascade to cities, merchants or scoped admins (acknowledged TODO) | `admin.country.service.ts:232-240` | Med | FU (product decision) |
| G-25 | Go treats a malformed-but-non-empty boundary as unset where Express treats it as configured (D4) | `G/modules/geography/internal/geo/geo.go:27-43`; `customer.geo.service.ts:116-123` | Low | PA-gap (record; no such rows) |
| G-26 | Every geography audit is fire-and-forget outside the write (a failed audit is dropped) | e.g. `admin.zone.service.ts:254`; `DailyBread/CLAUDE.md` Other admin rules | Low | PA (audit redesign is separate) |

**Not found:** missing indexes (every FK column above has an index; `Region_slug_idx`, `Country_slug_idx`, `City_slug_idx` duplicate their unique indexes, `S:361,401,438`); N+1 queries in the geography reads (counts use `groupBy`/`_count`). Missing timezone per country: none on dev (193/193 have `timezones`).

---

## 8. Proposed module boundary (proposal; the ADR decides)

**Module:** `geography` (exists). **Owns** (diff to `table-ownership.md`):

| Table | Change |
|---|---|
| `Country`, `City`, `Zone` | unchanged (geography) |
| `Region`, `MarketSignal` | **add** (geography) |
| `ServiceArea`, `DeliveryZone` | **add as geography, frozen**: no Go code; retire per Q2 |
| `Currency` | **add as finance** |
| `CountryTaxConfig`, `TaxCategory`, `CountryTaxRate` | add as tax (no Go module yet) |
| `PaymentProvider`, `CountryProviderAccount`, `PaymentMethod`, `CountryPaymentMethod`, `CountryFinancialConfig` | add as finance |

**Public root API** (sketch; types are root aliases of `internal/geo`, scope is `iam.Scope`):

```go
// Lookups (cached where marked). ErrNotFound for unknown ids.
func (m *Module) Country(ctx context.Context, id string) (Country, error)            // id, code, slug, name, status, currencyCode, timezones, readiness, inspection policy
func (m *Module) City(ctx context.Context, id string) (City, error)                  // id, countryID, slug, name, timezone, status
func (m *Module) CitiesByID(ctx context.Context, ids []string) (map[string]City, error)
func (m *Module) ActiveCitiesOf(ctx context.Context, countryID string) ([]City, error)

// Scoped resolution for admin routes: unknown and out of scope are the same 404.
func (m *Module) CountryInScope(ctx context.Context, ref string, s iam.Scope) (Country, error)
func (m *Module) CityInScope(ctx context.Context, ref string, s iam.Scope) (City, error)   // Covers(city.CountryID, city.ID)

// Point and zone resolution.
func (m *Module) OperatingCities(ctx context.Context) ([]OperatingCity, error)       // exists; 60 s cache
func (m *Module) Locate(ctx context.Context, p Point) (Location, error)               // resolveCustomerLocation minus customer copy
func (m *Module) ResolveInCity(ctx context.Context, cityID string, p Point) (Capabilities, error) // resolveCapabilitiesForPoint
func ResolveByZone(city OperatingCity, zoneID string) Capabilities                     // resolveOutletArea (pure)
func (m *Module) ZoneMembership(ctx context.Context, cityID string, pts []Point) ([]*string, error) // for merchant's recompute
func (m *Module) ZonePublicName(ctx context.Context, zoneID string) (string, error)
```

Finance (not geography) exposes `CurrencyForCountry(ctx, countryID) (Currency, error)` / `CurrenciesForCountries`, reading `Country.currencyCode` through `geography.Country`.

**Stays out:** Currency and per-country payment config (finance); tax (tax); enablement joins (catalogue/merchant); `DocumentTypeConfig` (compliance); `Outlet.zoneId` writes (merchant); `AdminUserScope` (iam); addresses and markets (customer); notifications (a future module; Go today has the outbox only).

**Existing Go code:** stays where it is (`internal/geo`, `internal/store`); it is already the module. Add D1/D2/D5 to `internal/geo`. The customer session keeps depending on the root (`customer/internal/session/session.go:16`) and moves from `ResolveAtPoint` to `Locate` when D2 lands.

**Outbox events** (only where a consumer needs them):

| Topic | Emitted by | Consumer | Why |
|---|---|---|---|
| `geography.zone_membership_changed {cityId}` | zone create/boundary/activate/deactivate, city boundary save | merchant: recompute `Outlet.zoneId` | replaces the best-effort post-commit call (G-13) and keeps one writer per table |
| `geography.zone_changed {zoneId, kind, from, to, reason, pausedUntil}` | level, operational status, activate/deactivate | notifications (merchant + admin in-app + email) | replaces fire-and-forget `notifyZoneChange` |
| none for country/city reads | — | — | consumers read through the contract |

**Caching:** keep the 60 s TTL for operating cities (`cities.go:21`), uninvalidated (correct on every instance without coordination). A short TTL cache for `Country`/`City` lookups is fine; Finance keeps its own currency cache. No cross-instance invalidation needed while a 60 s staleness is acceptable (it is today in Express).

---

## 9. Proposed slicing (proposal)

Reads before writes. Every slice: build in Go, prove, flip Caddy, verify the same day, delete the Express code.

| # | Scope | Parity tool | Caddy `@go` additions | Express deleted after | Depends on | Size | Model |
|---|---|---|---|---|---|---|---|
| 1 | **Public and merchant reads:** P1, P2, P3, P4, P5, P7. Adds D1/D2 to `internal/geo` | session-diff (customer anonymous, merchant states) | `/api/customer/v1/geo/*`, `/api/merchant/v1/cities`, `/api/merchant/v1/cities/*`, `/api/meta/v1/countries` | `customer.geo.routes/controller` (service stays: customer still uses it), `merchant.city.routes/controller/service`, `meta/routes/v1/countries.routes.ts` + controller | merchant `TenantResolver` (exists) | M | Sonnet |
| 2 | **Admin geography reads:** R1-R3, C1, C2, C3, C11, C12, C14, Y1, Y2, Y6, Y14, Y16, Y17, Z1. **S-2 fix lands here** (scope through `CityInScope`/`Filter`; 404 not 403) | session-diff with an actor matrix (GLOBAL, COUNTRY in/out, CITY in/out) per route; CITY rows on S-2 routes listed as expected diffs | GET-only matchers on `/api/admin/v1/regions*`, `/countries*`, `/cities*`, `/zones/*` (Caddy `method GET` + `not path /api/admin/v1/countries/*/merchant-types*`) | read handlers in the region/country/city/zone/marketSignal controllers + services | Q1; cross-module reads (merchant counts, outlet groupBy, finance readiness for the C3 checklist, iam `Directory` for `deactivatedByName`) | L | Opus |
| 3 | **Region + country writes:** R4-R7, C4-C10, C15-C16 | dual-run (rows, audit) | the matching PATCH/POST/DELETE paths | the rest of `admin.region.*`, country write handlers | 2; finance readiness read for activation | M | Sonnet |
| 4 | **City writes:** C13, Y3-Y5, Y7-Y9 (boundary + OSM preview) | dual-run; live-check for OSM | `/api/admin/v1/cities/*` writes, POST `/countries/*/cities` | `admin.city.*` | 2; **Q3** (recompute); outbox topic `zone_membership_changed` | M | Opus |
| 5 | **Zone + market-signal writes:** Y15, Y18, Z2-Z7, M1, zone notifications | dual-run (rows, `MerchantNotification`/`AdminNotification`, emails recorded) | `/api/admin/v1/zones/*`, `/api/admin/v1/market-signals/*`, POST `/cities/*/{zones,market-signals}` | `admin.zone.*`, `admin.zone.notification.service.ts`, `admin.marketSignal.*` | 4; Q3; a notifications writer in Go (or a recorded exception for those two tables) | L | Opus |
| 6 | **Retire ServiceArea / DeliveryZone** (Q2): no port; delete Express routes, controllers, services, the `_count`s; later drop tables with owner approval | route-manifest snapshot diff; ERP click-through | none (paths 404 from Express until deleted, then from both) | `admin.servicearea.*`, `admin.deliveryzone.*` | owner approval | S | Sonnet |

Notes:
- **Caddy overlap:** `/api/admin/v1/countries/*` also serves the merchant-types routes (`admin.country.routes.ts:63-65`), which are not geography; the matcher must exclude them until merchant types move.
- **S-2 placement:** the fix lands in slice 2 for reads and slices 3-5 for writes, in Go, at the same time as each port (ADR-0002 `:95`). Nothing is fixed in frozen Express.
- `getCurrencyForCountry` moves with Finance, not here; until then Go callers read `Country.currencyCode` + `Currency` read-only.

---

## 10. Open questions

| # | Question | Recommended answer |
|---|---|---|
| Q1 | What does a CITY admin get on country-level reads (C1, C2, C3, C14)? Go's `Covers(country,"")` refuses them, but the ERP city pages call `GET /countries/{city.countryId}` (`FE/erp/app/(dashboard)/cities/[citySlug]/page.tsx`, `…/geography/page.tsx`). | Allow a CITY admin the **header** of its own country (C1 and C3: name, slug, code, currency, timezones, readiness; city list narrowed as today; counts limited to its city). Country-wide aggregates (C2, C14) are COUNTRY+ and 404 for CITY. This keeps the ERP working; it is a deliberate response difference for CITY actors. |
| Q2 | Retire `ServiceArea` and `DeliveryZone` instead of porting them? (No reader, no frontend caller, routes partly unreachable.) | **Yes.** Freeze now, delete the Express routes in slice 6, drop the tables later with explicit approval. A Delivery module designs its own. |
| Q3 | Who writes `Outlet.zoneId` once zone and boundary writes are Go's, while Express still writes `Outlet`? | A **column-disjoint exception** (ADR-0004 §2 style, like 8E): only Go's merchant-module handler for `geography.zone_membership_changed` writes `Outlet.zoneId`; Express keeps every other column, and Express's own recompute is deleted with slices 4/5. Longer term, stop storing it (derive on read). Otherwise slices 4/5 wait for the merchant Outlet cutover. |
| Q4 | Confirm Finance owns `Currency` and the currency-for-country resolver, and geography stores `Country.currencyCode`. Who may set `currencyCode` (today only seeds)? | Yes to the split. Add a GLOBAL-only finance write for `currencyCode` when needed; retire `Country.currency`/`currencySymbol` after the meta route and the resolver fallback stop reading them; derive `CountryFinancialConfig.currencyCode` instead of copying it (follow-up). |
| Q5 | Zone notifications write `MerchantNotification`/`AdminNotification` and send email. Is a Go notifications writer in scope for slice 5? | Yes, minimal: the outbox topic `geography.zone_changed` with a handler in a small `notifications` module (or merchant/iam for the two tables) that writes the rows and sends the email; record the table owners first. |
| Q6 | Keep Express's quirks in the port (G-7 `status` on PATCH, G-9 stale centroid in the response) for byte parity, or fix in Go? | Fix in Go and list as expected diffs: G-7 refused with 400 (`status` is not editable here), G-9 returns the stored centroid. Both are ERP-invisible: the ERP's only city PATCH sends name, timezone, latitude, longitude (`FE/erp/components/cities/CityActions.tsx:94-102`), though its proxy comment still lists `status` (`FE/erp/app/api/cities/[cityRef]/route.ts:7`). |
| Q7 | `MarketSignal` in geography? | Yes (launch signals per city/zone, same permissions as zones). |
| Q8 | Add write-time checks the port could carry cheaply: country ACTIVE on city activate (G-10), zones inside a new city boundary (G-8), city-boundary overlap (G-18), a per-city advisory lock for zone writes (G-11)? | Yes for G-10 and G-11 in slices 4/5 (expected diffs); G-8 and G-18 as warnings first (refusing could block an admin fixing bad data). |

**Blocking the ADR:** Q1, Q2, Q3, Q4.
