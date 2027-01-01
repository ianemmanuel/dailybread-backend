# Geography & Coverage module (`internal/modules/geography`)

Module reference for Geography in the Go backend. The repository-wide rules are in `../CLAUDE.md`. Decisions are Go ADR-0003 (`docs/adr/0003-geography-domain-model.md`; the section for each part is named below) and ADR-0004 (PostGIS). The slice plan, recon and spike are in `docs/geography/`; what each slice shipped is in `../DailyBread/docs/architecture/PROGRESS.md`. The Express and app side is `../DailyBread/docs/geography.md`.

## What Geography owns

Geography is the **only evaluator** of the geography rules and the sole writer of its tables. Every write takes one transaction holding the write, its audit row and its event.

| Package | Owns |
|---|---|
| `internal/countries` | Country reads C1, C3, P7. It is the sole writer of `Country` (C4-C10), and each write emits `geography.country.changed`. Opening a country to customers needs its allergen list approved, which Catalogue answers (`ALLERGENS_NOT_APPROVED`; `docs/storefront.md` § *Allergens*) |
| `internal/areas` | The sole writer of `MarketplaceArea` and `GeographyRevision` (`geography.marketplace_area.changed`). Non-overlap is checked in SQL under a global `pg_advisory_xact_lock`. Write, audit, revision and event share one transaction |
| `internal/areas/zones*.go` | The sole writer of `OperationalZone` (`geography.operational_zone.changed`). Every zone write takes the same global boundary lock. So "a zone is covered by its area, and siblings never overlap" holds even while an area's boundary changes or an area retires |
| `internal/areas/restrictions*.go` | The sole writer of `GeographicRestriction` (`geography.restriction.changed`). Its state is derived from the clock by `RestrictionStateAt` and never stored. Create share-locks its area or zone target. Modify and lift lock the restriction's own row, and in SQL they also require the `updatedAt` match and a restriction neither lifted nor expired. No DELETE exists |
| `internal/areas/outside.go` | Outlets left outside after an area change: the `geography.outlets.left_outside` event and the admin list (ADR-0003 §14) |
| `internal/policy` | The rule evaluator (contract: ADR-0003 §13). Its facts come from one read-only statement (`store/queries/policy.sql`), and its rules are pure. It serves the admin check and the internal routes below |
| `internal/merchantgeo` | The merchant's cities, coverage and placement (ADR-0003 §14) |
| `internal/customergeo` | The customer's markets and point resolution (`/geo/markets`, `/geo/markets/{slug}`, `/geo/locate`), plus the internal market reads (ADR-0003 §15) |
| `internal/cities` | The sole writer of `City` as a locality (ADR-0003 §16), under `/api/admin/v1/geography/cities`: list, get, create, update, activate, deactivate, leaderboard and snapshot. Every write takes `expectedUpdatedAt`, and there is no delete. A city's deactivation details come from its latest `city.deactivated` audit row |
| `internal/geo` | Only `LocaleCompare` |

- **The legacy City/Zone model is gone** (ADR-0003 §17). A City is a locality only and grants nothing. The zone rules and the City boundary test are gone.
- The country checklist counts authorized areas.

## Cross-module reads (interfaces Geography declares, `internal/app` wires)

- Merchant Management (`internal/modules/merchant`, read-only, `store/queries/outlets.sql`): `MerchantCountries` and `OutletLocations` (outlet points).
- City counts: `CityOutlets` and `CityDocumentTypes`.
- Compliance: `DocumentTypeCounts` per country, for the country launch checklist.
- Finance: the **temporary** read-only copy of the Express backend's financial readiness and payment-method counts (ADR-0003 decision 10; see `../CLAUDE.md` layout).
- Customer Management (`customer/internal/session`, `internal/places`) copies point policy for an address's serviceability, and reads it in its own transaction when an address is saved (`PointPolicyIn`, `ListedMarketsIn`). Its `ConsumerMarket` is keyed by `marketplaceAreaId`, resolved against Geography's `ListedMarkets` and each pin's placement. No City is read.

## Admin scope (ADR-0003 §18, ADR-0002 §7)

Admin scope tiers are GLOBAL, COUNTRY and MARKET, where a market is a marketplace area. A MARKET admin can read:
- its own area, zones and restrictions;
- the check in its area;
- its country's identity and ACTIVE cities.

A MARKET admin writes no geography. The list routes return `canCreate`, the create rule itself.

## Routes served

- **Admin:** every `/api/admin/v1/geography/*` path (inside `@go`); C1 and C3 (`@goCountryReads`, GET only); C4-C10 (`@goCountryWrites`, PATCH only).
- **Merchant:** P7 (`@goCountryReads`); `/api/merchant/v1/geography/{cities,coverage,placement}` (`@goMerchantGeography`, GET only).
- **Customer:** `/api/customer/v1/geo/{markets,markets/*,locate}` (`@goCustomerGeography`, GET only).
- **Internal** (`r.Internal`, never routed by the gateway; Express reaches them only through `apps/backend/src/lib/geography/client.ts`):
  - `/internal/v1/geography/{registration-eligibility,point-policy}`: the evaluation. `delivery-policy` and `market` ended with Express's customer pages (menu Part 3): Go's Delivery and storefront modules ask in process. Customer Management stopped asking over HTTP in its Part 2; `point-policy` stays for Express's offers (outlet clocks) and `markets` for its hero promotions;
  - `/internal/v1/geography/markets`: every listed market, for the customer's markets.

## Testing notes

- sqlc does not type-check `ST_*` calls, so every spatial query has a database test (ADR-0004 §7).
- A new Go-only table goes into `TestGoIsTheSoleWriterOf` and into an Express write guard (pattern: `apps/backend/src/modules/admin/admin-identity-writes.guard.test.ts`).
- Session-diff and country-read cases: `docs/sessiondiff-cases.md`.
