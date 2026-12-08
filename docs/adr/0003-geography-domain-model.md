# ADR-0003 (Go backend): Geography domain model & operating policy

- **Status:** Proposed (2026-12-08). Items marked **NEEDS EMMANUEL** are proposals, not decisions; they are collected in §12.
- **Baseline:** `docs/geography/geography-coverage-spec.pdf` (v1.0). Cited as "spec §n". Its locked decisions (spec §16.1, cited L1–L18) are binding. This ADR designs its pending Stages 2–4.
- **Evidence:** `docs/geography/00-recon.md` (B.2 references, D conflicts 1–8), `docs/recon/06-geography-recon.md` (cited R06; bugs G-n), `docs/geography/01-postgis-spike.md`.
- **Related:** Go ADR-0001 (structure), ADR-0002 (IAM scope), ADR-0004 (PostGIS, proposed with this one); product ADR-0004 (one writer per table), ADR-0005 (module ownership), ADR-0006 (schema ownership).
- "Product ADR-n" means `DailyBread/docs/architecture/adr/`.

## 1. Context and binding decisions

Today one `City` row is at once the municipality, the market in customer URLs, the marketplace boundary, the timezone and an admin scope (00-recon D). Capabilities are a four-rung ladder (`DailyBread/packages/geo/src/capabilities.ts:55`). A city with no boundary accepts outlets anywhere (`merchant.placement.ts:99-115`). The dev database has 193 inactive countries and no cities, zones or outlets, and nothing is in production.

Decided by Emmanuel before this ADR:

| | Decision |
|---|---|
| D1 | Redesign first. Only **Country** is ported with parity. City, Zone, MarketplaceArea, OperationalZone, capabilities and restrictions are built fresh in Go with new contracts. Dev data may be rebuilt |
| D2 | PostGIS in schema `extensions`, created outside Atlas (ADR-0004) |
| D3 | No Go geometry library: geometry stays in SQL |
| D4, D5 | Retire `Region`, `ServiceArea`, `DeliveryZone` |
| D6 | `Outlet.zoneId` is no longer stored; membership is derived |
| D7 | Geography never writes other modules' tables; side effects are outbox events |
| D8 | Express quirks (G-7, G-9, …) are fixed, not preserved |

## 2. Entities

All tables follow the physical conventions (quoted PascalCase, camelCase, `TEXT` id defaulting to `(gen_random_uuid())::text`, `TIMESTAMP(3)`, `createdAt`/`updatedAt` with defaults). Every mutable row is updated with `WHERE "updatedAt" = $expected` (409 on zero rows), which closes G-12.

```
Country 1 ─── n City                       (reference localities)
Country 1 ─── n MarketplaceArea 1 ─── n OperationalZone
Country 1 ─── n GeographicRestriction ──(0..1)── MarketplaceArea | OperationalZone
MarketplaceArea / OperationalZone / GeographicRestriction 1 ─── n GeographyRevision
```

### 2.1 Country (existing table, ported)

- Kept: `name`, `code`, `slug`, `phoneCode`, `timezones`, `status`, both readiness flags with their `At`/`ById`, `outletInspectionPolicy`, `currencyCode`.
- Added: `updatedAt` (G-12).
- Removed: `regionId` (D4).
- `currency` and `currencySymbol` stay for now: `/api/meta/v1/countries` and Finance's resolver read them (G-16). `Currency` and currency resolution remain Finance's; Geography stores only the country's `currencyCode`.
- A country existing says nothing about operating there (spec §4).

### 2.2 AdministrativeArea: deferred

Spec §4 makes administrative areas reference data, never mandatory boundaries, and no rule in Stages 2–4 reads them. No table is built. When one is needed it is `(id, countryId, parentId?, level TEXT, name, code?)`, a generic tree, and `City` gains a nullable `administrativeAreaId`. Nothing below depends on it.

### 2.3 City (locality)

A named place used for addresses, municipal compliance and map centring. It is **not** the market and grants nothing.

| Column | Notes |
|---|---|
| `countryId` | FK, RESTRICT |
| `name` | unique per country |
| `latitude`, `longitude` | optional map centre; never used as a point in an evaluation |
| `status` | `ACTIVE`/`INACTIVE`: offered in pickers or not |

Dropped from today's table: `code`, `slug`, `timezone`, `boundary`, `boundingBox`, `boundarySource`, `boundarySetAt`, `boundarySetById`, `osmId`, deactivation columns (the audit trail holds the reason). There is no stored City ↔ MarketplaceArea link (**NEEDS EMMANUEL 1**).

### 2.4 MarketplaceArea

Where DailyBread establishes a presence (spec §4, L2). May cover several municipalities. This is **the market** a customer browses (**NEEDS EMMANUEL 1**).

| Column | Notes |
|---|---|
| `countryId` | FK, RESTRICT |
| `name` | operations name; unique per country |
| `publicName` | what customers and merchants see |
| `slug` | globally unique; the `/city/[slug]` segment |
| `timezone` | IANA; outlet clocks use it (replaces `City.timezone`) |
| `boundaries`, `geom` | GeoJSON + generated geometry (ADR-0004); null only while draft |
| `outletRegistrationEnabled` | §3 |
| `externalPlatformDeliveryEnabled`, `externalMerchantDeliveryEnabled` | external delivery policy (spec §3.2, §7); default **true** (L9) |
| `authorizedAt`, `retiredAt` (+ `ById`) | lifecycle, §4.1 |

Invariants, enforced by the service inside one transaction holding an advisory lock per country (closes G-11, G-18):
- non-retired areas of a country do not overlap (shared edges are allowed) (**NEEDS EMMANUEL 2**);
- a boundary change is refused if any non-retired zone would fall outside it (closes G-8);
- an authorized area always has a boundary.

### 2.5 OperationalZone

The smallest independently launchable and controllable unit (spec §5, L3). Replaces `Zone`.

| Column | Notes |
|---|---|
| `marketplaceAreaId` | FK, RESTRICT; never changes |
| `name` | unique per area |
| `publicName` | the only zone name shown outside the ERP |
| `boundaries`, `geom` | must be covered by the area (`ST_CoveredBy`) and not overlap a sibling's interior |
| `orderingEnabled`, `platformDeliveryEnabled`, `merchantDeliveryEnabled`, `pickupEnabled`, `mealPlansEnabled` | §3 |
| `activatedAt`, `retiredAt` (+ `ById`) | lifecycle, §4.2 |

The server refuses a zone that leaves its area. It does not silently clip; the ERP may offer "clip to area" before saving.

### 2.6 GeographicRestriction

Where activities are restricted (spec §8, L11–L15). Independent of zones, so no zone is ever subdivided to express one (L15).

| Column | Notes |
|---|---|
| `countryId` | required; the admin scope of the row |
| target | **exactly one** of: own `boundaries`/`geom` (inside or outside any area, across zones), `marketplaceAreaId`, `operationalZoneId` (CHECK) |
| `category` | `SECURITY`, `CIVIL_UNREST`, `INFRASTRUCTURE`, `REGULATORY`, `ENVIRONMENTAL`, `PERMANENT_NO_SERVICE`, `OTHER` (L12) |
| `reason` | required, internal (L12) |
| `blocksRegistration`, `blocksOrdering`, `blocksPlatformDelivery`, `blocksMerchantDelivery`, `blocksPickup` | at least one true (CHECK). "All delivery" is both delivery flags (L13) |
| `startsAt` | NOT NULL |
| `endsAt` | null = until lifted; CHECK `endsAt > startsAt` |
| `liftedAt`, `liftedById`, `liftReason` | manual lift or cancellation |

A restriction that targets an area or zone uses that row's geometry at evaluation time; no copy is stored. This is also **how an area or a zone is suspended** (spec §5.3, §6.3): there is one mechanism for temporary control, it can be scheduled and expires by itself, and it never touches configuration. `Zone.operationalStatus` and `pausedUntil` (never enforced, G-14) are not carried over.

### 2.7 GeographyRevision (history)

Append-only: `entityType` (`MARKETPLACE_AREA`, `OPERATIONAL_ZONE`, `RESTRICTION`), `entityId`, `action`, `snapshot` jsonb (the whole row after the change, GeoJSON included), `reason?`, `actorAdminId`, `createdAt`. Written in the same transaction as the change (spec §14; closes G-26). An `AuditLog` entry is appended in the same transaction so the ERP audit view stays complete; the revision table is the authoritative history because `AuditLog` is archived by Express. No update or delete statement exists for it (arch test).

Review/approval of sensitive changes (spec §14) is not built in v1 (**NEEDS EMMANUEL 15**).

## 3. Capability model

**Independent booleans, not a ladder** (spec §6).

| Capability | Lives on | Meaning |
|---|---|---|
| outlet registration | MarketplaceArea | an outlet may be registered at a point in the area |
| ordering | OperationalZone | outlets in the zone may take orders |
| platform delivery | OperationalZone | DailyBread couriers may deliver for those outlets |
| merchant delivery | OperationalZone | those outlets may deliver themselves |
| pickup | OperationalZone | customers may collect from them |
| meal plans | OperationalZone | outlets may offer meal plans (**NEEDS EMMANUEL 4**) |

- **No inheritance** (**NEEDS EMMANUEL 3**). Registration belongs to the area because merchants register before launch and before zones exist (L5, spec §6.1). The operating capabilities belong to the zone because the zone is the launchable unit (L3). A market launched as a whole is one zone drawn from the area boundary; the ERP offers that as one action.
- Ordering is a precondition: a fulfilment capability or meal plans is never effective where ordering is not. Any combination may still be *configured*.
- **Level 0** (spec §6.2) is not a value. It is what a point has when it is inside an authorized area and in no activated zone, or its zone has ordering off: registration and preparation only.
- **Configured, activated, restricted** (spec §6.3) are three separate inputs, and "effective" is derived, never stored:

```
effective(capability) = configured flag
                    AND zone activated and not retired
                    AND area authorized and not retired
                    AND country open for it
                    AND no active restriction covering the point blocks it
```

"Country open" means `status = ACTIVE` and `readyForMerchantOnboarding` for registration, `readyForCustomerOperations` for everything else.

## 4. Lifecycles

State is derived from timestamps. There are no status columns and no jobs.

### 4.1 MarketplaceArea

| State | Rule | Moves |
|---|---|---|
| `DRAFT` | `authorizedAt` null, `retiredAt` null | → authorize (needs boundary); may be deleted if it has no zones |
| `AUTHORIZED` | `authorizedAt` set, `retiredAt` null | → retire (no activated zones) |
| `RETIRED` | `retiredAt` set | terminal; kept for history; does not count for overlap |

There is no "unauthorize" and no "suspended": suspension is a restriction targeting the area. Boundaries of an authorized area may be edited (audited).

### 4.2 OperationalZone

| State | Rule | Moves |
|---|---|---|
| `DRAFT` | `activatedAt` null, `retiredAt` null | → activate (area authorized); may be deleted if never activated |
| `ACTIVE` | `activatedAt` set, `retiredAt` null | → deactivate (clears `activatedAt`, reason required) or retire |
| `RETIRED` | `retiredAt` set | terminal |

Capability flags may be changed in any non-retired state without changing it. A reason is required when the zone is active.

### 4.3 GeographicRestriction

With `now` the evaluation instant:

| State | Rule |
|---|---|
| `SCHEDULED` | not lifted, `now < startsAt` |
| `ACTIVE` | not lifted, `startsAt <= now`, and `endsAt` null or `now < endsAt` |
| `EXPIRED` | not lifted, `endsAt <= now` |
| `LIFTED` | `liftedAt` set (a lift before `startsAt` is a cancellation) |

Immediate = `startsAt` of now. Scheduled = a future one. Expiry needs nothing. Lift sets `liftedAt`. Modification is allowed while scheduled or active (new revision); expired and lifted rows are immutable. Restrictions are never deleted. They may be configured before or after launch (L14).

## 5. Policy and evaluation

Containment is always `extensions.ST_Covers` (a point on the edge is inside). Where two areas or zones share an edge, the lowest id wins.

**Precedence, strongest first:**
1. Country gate.
2. Active restrictions. They only ever remove; several combine by union.
3. Lifecycle (retired, draft, deactivated).
4. Configured capabilities and external delivery policy.

Nothing can grant what a higher rule removes. There are no priorities or overrides between restrictions.

### 5.1 Outlet registration eligibility (spec §12.1, L4)

Allowed only if **all** hold:
1. the point is in a non-retired, **authorized** MarketplaceArea of the merchant's country;
2. that area has `outletRegistrationEnabled`;
3. the country is open for merchant onboarding;
4. no active restriction covering the point blocks registration.

Otherwise refused with `OUTSIDE_MARKETPLACE_AREA`, `REGISTRATION_CLOSED`, `COUNTRY_NOT_OPEN` or `LOCATION_RESTRICTED`. This is **restrictive, unlike today**: where no area is authorized, nothing can be registered.

An existing outlet that a later boundary change or retirement leaves outside every area is not deleted or suspended by Geography; it simply has no effective capability, and an event tells whoever needs to act (**NEEDS EMMANUEL 7**).

### 5.2 Destination policy and external delivery (spec §7, §10)

Boundaries are not delivery walls (L7) and there is no fixed distance (L8). Geography answers only "is this arrangement permitted from this outlet point to this destination point at this time". Delivery owns the outlet's reach (L6) and feasibility.

For arrangement `PLATFORM_DELIVERY` or `MERCHANT_DELIVERY`:
1. the capability is effective **at the outlet's point** (§3);
2. the destination is in the same country as the outlet's area;
3. no active restriction covering the destination blocks the arrangement or ordering;
4. if the destination is inside the outlet's own area: permitted. Destination zones do not gate it; to stop delivery somewhere, restrict it (**NEEDS EMMANUEL 5**);
5. else if the destination is inside **another** authorized area: refused, `OTHER_MARKETPLACE_AREA` (spec §7.4, L10). A future explicit cross-area permission would be its own configuration; none is built (**NEEDS EMMANUEL 6** covers draft and retired areas);
6. else (outside every area): permitted unless the outlet area's external policy for that arrangement is off (L9).

Pickup is evaluated at the outlet point only.

Spec §7.3's six conditions map as: outlet approved and operational → Merchant; coverage includes the destination, and fulfilment confirmed feasible → Delivery; destination not excluded by another area, no restriction prohibits, arrangement permitted → Geography (rules 1–6). Orders combines the answers.

Refusal codes are stable identifiers. A restriction's `reason` and `category` are never returned to customers or merchants; they get `LOCATION_RESTRICTED` and generic copy (**NEEDS EMMANUEL 16**).

## 6. What happens to what exists

| Today | Becomes | Writer / moved in (02-plan) |
|---|---|---|
| `City` as market, boundary, timezone | Locality only (§2.3). Boundary, slug, timezone move to MarketplaceArea | Geography |
| `Zone` | Dropped; replaced by `OperationalZone` | Geography |
| `Region`, `ServiceArea`, `DeliveryZone` | Dropped (D4, D5) | slice 2 |
| `MealPlanBatchZone.deliveryZoneId` | Column dropped with `DeliveryZone`; `cityId` stays | slice 2 |
| `ConsumerMarket.cityId` | `marketplaceAreaId`, FK RESTRICT; unique `(consumerAccountId, marketplaceAreaId)` | Customer (Express); slice 10 |
| Customer `/city/[slug]` | **URLs unchanged**; the slug is the area's. "City" stays the customer-facing word | slice 10 |
| `Outlet.cityId` | Stays: the address locality, chosen by the merchant, now with a real FK (G-15) and validated against the merchant's country. It says nothing about the marketplace | Merchant; slice 9 |
| `Outlet.zoneId` | Not written from slice 9, dropped in slice 12 (D6, G-13) | Merchant |
| `Outlet.deliveryRadius`, `deliveryZones` | Untouched; Delivery's later | — |
| `HeroPromotion.cityId` (scope CITY) | `marketplaceAreaId`; `countryId` stays | Marketing; slice 10 |
| `DocumentTypeConfig.cityId` | Unchanged: municipal rules follow the municipality | Compliance |
| `MarketSignal` | Dropped; "outlets registered where nobody can sell yet" is derived from outlet points and zone state (**NEEDS EMMANUEL 13**) | slice 12 |
| `MealEscalation.cityId/countryId` | Unchanged columns (locality of the outlet) | Meals; revisit in slice 13 |
| `AdminUserScope.cityId` | §7 | IAM; slice 13 |
| Country launch checklist "has a city" | "has an authorized MarketplaceArea" (**NEEDS EMMANUEL 11**) | slice 11 |

**00-recon D conflicts:** 1 City = market = boundary → split (§2.3, §2.4). 2 Region name → Region retired. 3 permissive boundaryless city → §5.1. 4 ladder → §3. 5 delivery reach on Outlet → stays out of Geography (§5.2). 6 `Outlet.zoneId` → derived. 7 admin tiers → §7. 8 "Atlas primary ORM" → read as: Atlas owns the schema, Go queries with sqlc, Express with Prisma; no ORM is introduced.

**Express consumers during the transition.** Outlet registration, discovery and storefront remain in Express and need geography answers. There is no internal HTTP, so Express reads the new tables through **one read-only adapter** that implements the same rules with `ST_Covers`, proven against the same fixture file as the Go module, and deleted as each consumer moves to Go (**NEEDS EMMANUEL 12**). It never writes them.

## 7. Admin scope (cross-module: IAM)

**Proposal:** a `MARKET` tier **replaces** `CITY`: GLOBAL / COUNTRY / MARKET, with `AdminUserScope.marketplaceAreaId` (**NEEDS EMMANUEL 8**). Operations are run per market, and a city is now only an address label, so scoping people to it would leave "who runs this market" unanswerable.

- Rows that belong to geography filter by `marketplaceAreaId` directly.
- Rows that only have a point (outlets, and what hangs off them) are filtered by the **owning module**: it asks Geography for the scope's area shapes and applies `ST_Covers` to its own columns in its own SQL. No module joins another's table.
- A MARKET admin's country comes from the area. A retired area fails closed (`SCOPE_MARKET_INACTIVE`).
- IAM records the change in an amendment to Go ADR-0002; it is built in slice 13, after areas exist.

**Until then:** areas, zones and restrictions are managed by GLOBAL and COUNTRY scopes only; a CITY scope sees none of them (fail closed). Out-of-scope ids are 404 (G-5). City reads are narrowed to the admin's own city, which closes G-1..G-4 on everything Go serves.

A CITY admin reading **their own country** gets the identity fields and their own city, with no country-wide counts or launch checklist (**NEEDS EMMANUEL 9**).

**Permissions** (Go catalog): `settings:geography:read/write` for country, city and area; `settings:zones:read/write` for zones; `settings:zones:set_level` becomes `settings:zones:set_capabilities` (activation and flags); new `settings:restrictions:read/write` (**NEEDS EMMANUEL 14**). `settings:zones:receive_alert` stays for the later consumer.

## 8. Public contract of the geography module

Root package `internal/modules/geography`: types and one-line delegates only (Go ADR-0001 rule 1). Signatures are the design intent; names may be refined in the slice that adds them.

```go
type Point struct{ Latitude, Longitude float64 }

type Placement struct {
    CountryID, MarketplaceAreaID, OperationalZoneID string // "" when none
    AreaPublicName, ZonePublicName, Timezone        string
}

type Capability int // Registration, Ordering, PlatformDelivery, MerchantDelivery, Pickup, MealPlans

type CapabilityState struct{ Configured, Activated, Restricted, Effective bool }

type Decision struct {
    Allowed bool
    Reasons []ReasonCode // stable codes, §5
}

func (m *Module) Locate(ctx, p Point) (Placement, error)
func (m *Module) LocateMany(ctx, ps []Point) ([]Placement, error) // same order; one query
func (m *Module) CapabilitiesAt(ctx, p Point, at time.Time) (map[Capability]CapabilityState, error)
func (m *Module) RegistrationEligibility(ctx, countryID string, p Point, at time.Time) (Decision, error)
func (m *Module) DeliveryPermitted(ctx, q DeliveryQuery{Outlet, Destination Point; Arrangement Capability; At time.Time}) (Decision, error)

func (m *Module) Markets(ctx) ([]Market, error)
func (m *Module) MarketBySlug(ctx, slug string) (Market, error)
func (m *Module) Countries(ctx, ids []string) ([]Country, error)
func (m *Module) Cities(ctx, ids []string) ([]City, error)
func (m *Module) AreaShapes(ctx, areaIDs []string) (json.RawMessage, error) // GeoJSON, for §7
```

`at` is explicit so a scheduled order is judged at its delivery time. Capability and restriction answers are not cached: a restriction must take effect when saved. `OperatingCities`, `ResolveAtPoint` and the ray-casting port (`internal/geo`) are removed when their last caller moves (D3).

## 9. Outbox events (D7)

Enqueued with `outbox.Enqueue` in the change's own transaction; `Key` = entity id; payload carries ids, `action`, `actorAdminId` and `revisionId`, no copied data.

| Topic | Actions |
|---|---|
| `geography.country.changed` | activated, deactivated, readiness_changed |
| `geography.marketplace_area.changed` | authorized, boundary_changed, policy_changed, retired |
| `geography.operational_zone.changed` | activated, deactivated, capabilities_changed, boundary_changed, retired |
| `geography.restriction.changed` | created, modified, lifted |

- The outbox allows one handler per topic and **dead-letters a message whose topic has none** (`platform/outbox`, `run`). Geography therefore registers an acknowledging handler (logs, succeeds) for each topic until a consumer exists; the consumer replaces it, and fan-out to several consumers is composed in `internal/app`.
- Events acknowledged that way are **not replayed**. A consumer added later reads current state; history is `GeographyRevision`.
- No event fires when a scheduled restriction starts or expires, because nothing runs then. A consumer that needs that moment schedules it from `startsAt`/`endsAt`.
- Express's zone notifications (`ZONE_STATUS_CHANGED`, `ZONE_CAPABILITY_CHANGED`) stop when its zone routes are removed, until a consumer is built.

## 10. API surface (new contracts)

| Audience | Paths |
|---|---|
| Admin | `/api/admin/v1/countries…` (ported, same contract); `/api/admin/v1/geography/{cities,marketplace-areas,operational-zones,restrictions}…`; `…/geography/check` (what applies at a point) |
| Merchant | `/api/merchant/v1/geography/{cities,coverage,placement}` |
| Customer | `/api/customer/v1/geo/markets`, `/geo/markets/{slug}`, `/geo/locate` |
| Meta | `/api/meta/v1/countries` (ported) |

Envelope and error shape follow Go ADR-0001. Boundaries travel as GeoJSON. Request types live in `@repo/types` and change in the same piece of work as the route.

## 11. Table ownership changes (`docs/table-ownership.md`)

| Table | Owner | Writer |
|---|---|---|
| `Country` | geography | Go from slice 4 |
| `City` | geography | Go from slice 11 |
| `MarketplaceArea`, `OperationalZone`, `GeographicRestriction`, `GeographyRevision` | geography | Go only, from creation |
| `Zone`, `Region`, `ServiceArea`, `DeliveryZone`, `MarketSignal` | removed | — |
| `Currency` | finance (not geography) | Express |
| `ConsumerMarket`, `Outlet`, `HeroPromotion`, `DocumentTypeConfig` | customer, merchant, marketing, compliance (unchanged by this ADR) | Express |

Each Go-only table is added to `TestGoIsTheSoleWriterOf` and to DailyBread's Express write guard.

## 12. NEEDS EMMANUEL

1. **Market = MarketplaceArea.** Slug, `/city/[slug]`, `ConsumerMarket` and promotions point at the area; City is a locality with no link to areas. *Proposed:* yes. Alternative: keep City as the market and add a City ↔ area link.
2. **Marketplace areas never overlap** (within a country). *Proposed:* yes; overlap would make "which market is this outlet in" ambiguous.
3. **Capability placement:** registration on the area, operating capabilities on zones only, no inheritance. *Proposed:* yes. Alternative: area defaults that zones override.
4. **Meal plans as a sixth zone capability.** The spec lists five (§6); today's ladder has a meal-plan flag. *Proposed:* add it.
5. **Destination zones do not gate delivery** inside the outlet's own area; only restrictions do. *Proposed:* yes. Alternative: the destination zone must also be active and permit the arrangement (stricter than for destinations outside the area).
6. **Which "other registered areas" are excluded** (L10): *Proposed:* authorized, non-retired areas only; drafts and retired areas do not block delivery.
7. **Outlets left outside** by a boundary change or retirement: *Proposed:* kept, no effective capability, event emitted, no automatic suspension.
8. **Admin scope:** MARKET replaces CITY. *Proposed:* yes. Alternatives: keep CITY, or have both tiers.
9. **CITY admin reading their own country:** *Proposed:* identity fields and own city only; no counts or checklist.
10. **Country activation needs Finance readiness**, which lives in Express (`finance.readiness.*`), and D1 moves Country writes to Go. *Proposed:* port readiness read-only into a Go `finance` skeleton, pinned by shared fixtures; accept two implementations until Finance moves (Go also needs the provider credential variables to check they resolve). Alternative: leave all Country writes in Express until Finance moves (a change to D1).
11. **Launch checklist:** replace "has an active city" with "has an authorized marketplace area". *Proposed:* yes.
12. **Express adapter** for geography reads during the transition (a second implementation of §5, fixture-pinned). *Proposed:* yes. Alternative: move the dependent merchant and customer routes to Go first, which is far larger.
13. **MarketSignal:** *Proposed:* drop it (0 rows) and derive launch demand later. Alternative: keep it, re-pointed to areas.
14. **Restriction permissions:** new `settings:restrictions:read/write`. *Proposed:* write for operations_admin (and super_admin) only; read also for merchant_ops, courier_ops, customer_care.
15. **Review/approval for sensitive changes** (spec §14): *Proposed:* none in v1; reason + history + permission.
16. **What customers and merchants are told** about a restriction: *Proposed:* generic wording; category and reason stay internal.
17. **Repository visibility.** The Go repo is public and these documents are only on local `main`. CI, and DailyBread's CI (which builds from Go `main`), cannot see slice 1 until it is pushed. *Proposed:* make the repo private, then push.
