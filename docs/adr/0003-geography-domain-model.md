# ADR-0003 (Go backend): Geography domain model & operating policy

- **Status:** Accepted (2026-12-08). Emmanuel's answers to the open points are recorded in §12 and cited as "decision n".
- **Baseline:** `docs/geography/geography-coverage-spec.pdf` (v1.0). Cited as "spec §n". Its locked decisions (spec §16.1, cited L1–L18) are binding. This ADR designs its pending Stages 2–4.
- **Evidence:** `docs/geography/00-recon.md` (B.2 references, D conflicts 1–8), `docs/recon/06-geography-recon.md` (cited R06; bugs G-n), `docs/geography/01-postgis-spike.md`.
- **Related:** Go ADR-0001 (structure), ADR-0002 (IAM scope), ADR-0004 (PostGIS, accepted with this one); product ADR-0004 (one writer per table), ADR-0005 (module ownership), ADR-0006 (schema ownership).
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

Dropped from today's table: `code`, `slug`, `timezone`, `boundary`, `boundingBox`, `boundarySource`, `boundarySetAt`, `boundarySetById`, `osmId`, deactivation columns (the audit trail holds the reason). There is no stored City ↔ MarketplaceArea link (decision 1).

### 2.4 MarketplaceArea

Where DailyBread establishes a presence (spec §4, L2). May cover several municipalities. This is **the market** a customer browses (decision 1).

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

Invariants, enforced by the service inside the write transaction (closes G-11, G-18):
- non-retired areas **never overlap anywhere**, across countries too (decision 2). Interiors may not intersect; touching edges are allowed: `extensions.ST_Intersects(a, b) AND NOT extensions.ST_Touches(a, b)` refuses the write. The transaction first takes one global lock, `pg_advisory_xact_lock(hashtext('geography:marketplace-area-boundaries'))`, so two writers cannot both pass the check. A database exclusion constraint cannot express this: the GiST operator usable in one (`&&`) compares bounding boxes, not interiors. A database test covers overlap, containment, touching edges and two concurrent writers. A refusal never names an area outside the caller's scope;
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

Review/approval of sensitive changes (spec §14) is not built in v1 (decision 15).

## 3. Capability model

**Independent booleans, not a ladder** (spec §6).

| Capability | Lives on | Meaning |
|---|---|---|
| outlet registration | MarketplaceArea | an outlet may be registered at a point in the area |
| ordering | OperationalZone | outlets in the zone may take orders, and customers located in the zone may order (§5.2) |
| platform delivery | OperationalZone | DailyBread couriers may deliver for those outlets |
| merchant delivery | OperationalZone | those outlets may deliver themselves |
| pickup | OperationalZone | customers may collect from them |
| meal plans | OperationalZone | outlets may offer meal plans (decision 4) |

- **No inheritance** (decision 3). Registration belongs to the area because merchants register before launch and before zones exist (L5, spec §6.1). The operating capabilities belong to the zone because the zone is the launchable unit (L3). A market launched as a whole is one zone drawn from the area boundary; the ERP offers that as one action.
- Ordering is a precondition: a fulfilment capability or meal plans is never effective where ordering is not. Any combination may still be *configured*.
- **Level 0** (spec §6.2) is not a value. It is what an **outlet** has when its point is inside an authorized area and in no activated zone, or its zone has ordering off: registration and preparation only. For a **destination** the rule differs (§5.2).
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

Two points are judged separately: the **outlet's** point decides what the outlet may offer (§5.3), and the **destination** point decides whether a customer there may order (§5.2).

**Precedence.** Every rule below is a refusal and none can grant what another removes. When several apply, reasons are listed strongest first:
1. Country gate.
2. Another marketplace area (delivery only).
3. Active restrictions. They only ever remove; several combine by union. There are no priorities or overrides between them.
4. Lifecycle (retired, draft, deactivated).
5. Configured capabilities, then the external delivery policy.

### 5.1 Outlet registration eligibility (spec §12.1, L4)

Allowed only if **all** hold:
1. the point is in a non-retired, **authorized** MarketplaceArea of the merchant's country;
2. that area has `outletRegistrationEnabled`;
3. the country is open for merchant onboarding;
4. no active restriction covering the point blocks registration.

Otherwise refused with `OUTSIDE_MARKETPLACE_AREA`, `REGISTRATION_CLOSED`, `COUNTRY_NOT_OPEN` or `LOCATION_RESTRICTED`. This is **restrictive, unlike today**: where no area is authorized, nothing can be registered.

**Outlets left outside** (decision 7). An existing outlet that a later boundary change or retirement leaves outside every authorized area is not deleted or suspended; it simply has no effective capability. In the same transaction as the change Geography emits `geography.outlets.left_outside` (§9), and the ERP shows a list of the outlets that are outside every area now (derived, not stored). Outlet points come from the Merchant module through an interface Geography declares; Geography never reads or writes `Outlet` itself.

### 5.2 Destination policy: may a customer order to this point (decision 5)

For destination point `d` and an outlet in area `A`:
1. `d` is in the outlet's country, and that country is open for customer operations;
2. `d` is not inside **another** authorized, non-retired area (spec §7.4, L10; decision 6), else `OTHER_MARKETPLACE_AREA`. A future explicit cross-area permission would be its own configuration; none is built;
3. no active restriction covering `d` blocks ordering;
4. if `d` is inside a non-retired zone of `A`: that zone is activated and has `orderingEnabled`, else `DESTINATION_NOT_OPEN`;
5. if `d` is inside `A` but in no zone, it is treated like external territory: **restrictions only**. The same holds outside every area.

Consequence of rule 4: a draft or deactivated zone stops orders to ground that would accept them if no zone were drawn there. The ERP says so when such a zone is saved.

### 5.3 Fulfilment arrangement and external delivery (spec §7, §10)

Boundaries are not delivery walls (L7) and there is no fixed distance (L8). Delivery owns the outlet's reach (L6) and feasibility.

For arrangement `PLATFORM_DELIVERY` or `MERCHANT_DELIVERY` from an outlet to `d`:
1. ordering and the arrangement are effective **at the outlet's point** (§3): the outlet's own zone decides which arrangements it may use;
2. §5.2 permits `d`;
3. no active restriction covering `d` blocks the arrangement;
4. if `d` is outside every area, the outlet area's external switch for that arrangement is on (default on, L9). The switch does not apply to points inside `A`.

Pickup has no destination: it is evaluated at the outlet point only.

Spec §7.3's six conditions map as: outlet approved and operational → Merchant; coverage includes the destination, and fulfilment confirmed feasible → Delivery; destination not excluded by another area, no restriction prohibits, arrangement permitted → Geography (§5.2, §5.3). Orders combines the answers.

Refusal codes are stable identifiers. A restriction's `reason` and `category` are never returned to customers or merchants; they get `LOCATION_RESTRICTED` and generic copy (decision 16).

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
| `MarketSignal` | Dropped from Geography (decision 13). Pre-launch interest gathering (spec §6.1) moves to a future growth/marketing module | writes stop in slice 9; dropped in slice 12 |
| `MealEscalation.cityId/countryId` | Unchanged columns (locality of the outlet) | Meals; revisit in slice 13 |
| `AdminUserScope.cityId` | §7: replaced by `marketplaceAreaId` (MARKET tier) | IAM; slice 13 (§18) |
| Country launch checklist "has a city" | "has an authorized MarketplaceArea" (decision 11) | slice 11 |

**00-recon D conflicts:** 1 City = market = boundary → split (§2.3, §2.4). 2 Region name → Region retired. 3 permissive boundaryless city → §5.1. 4 ladder → §3. 5 delivery reach on Outlet → stays out of Geography (§5.2). 6 `Outlet.zoneId` → derived. 7 admin tiers → §7. 8 "Atlas primary ORM" → read as: Atlas owns the schema, Go queries with sqlc, Express with Prisma; no ORM is introduced.

**Express consumers during the transition** (decision 12). Outlet registration, discovery and storefront remain in Express and need geography answers. **Rules are not re-implemented in TypeScript.**
- Go serves **internal endpoints** for every rule evaluation, and Express calls them through one thin client.
- Plain lists and names (markets, zone public names, cities) may be read by Express through Prisma. Anything that decides whether something is allowed may not.
- The client is transitional and is deleted with Express.

| Endpoint (`POST`, Go only) | Answers |
|---|---|
| `/internal/v1/geography/registration-eligibility` | §5.1 for one country and point |
| `/internal/v1/geography/point-policy` | batch of points: placement, effective capabilities, whether a customer there may order |
| `/internal/v1/geography/delivery-policy` | one destination against a batch of outlet points (§5.2, §5.3) |

- A new `internal` route group, authenticated by its own shared secret (`INTERNAL_API_SECRET`, at least 32 characters, compared in constant time). Not `INTERNAL_PROXY_SECRET`, which the Next.js apps hold. Unset secret = every internal route refuses.
- Never routed by the gateway; Express calls the Go backend directly.
- Failure is closed: if Go cannot answer, outlet registration returns 503 and discovery errors. Nothing falls back to "allowed".
- This is a recorded exception to the workspace rule "no internal HTTP": it exists only while two backends do. Recorded in the workspace `CLAUDE.md` and in this repository's `CLAUDE.md` (slice 8).
- **As built (slice 8):** the group is `/internal/v1` with its own audience (`auth.Internal`, deliberately not a Clerk realm and not in `auth.Audiences`), authenticated by `auth.SharedSecret`: exactly one `X-Internal-Secret` header equal to `INTERNAL_API_SECRET` (constant time, `ratelimit.SecretMatches`); bearer tokens are ignored. Config refuses a secret under 32 characters or equal to `INTERNAL_PROXY_SECRET`; unset logs a warning and every internal route answers 401. Only a request carrying the valid secret skips the rate limiter. The gateway has no `/internal` route: its default upstream is Express, which mounts none. The contract is §13.
- **Other routes in the group (merchant Part 4, 2026-12-24):** `POST /internal/v1/customer/outlets/trading`, for the customer pages Express still serves (merchant PLAN 4.9). It is the Customer module's, under the same secret and the same exception, and ends when those pages move to Go. It replaced Compliance's outlet clearance route (merchant Part 3), which is gone.
- **Since menu Part 3 (2026-12-29)** those pages are Go's, so `/internal/v1/customer/outlets/trading`, `delivery-policy` and `market` are gone. The group is `registration-eligibility`, `point-policy` and `markets`, for Express's address book and markets, and `POST /internal/v1/merchants/selling`, for its offer pages (`docs/storefront.md`).

## 7. Admin scope (cross-module: IAM)

**Decision:** a `MARKET` tier **replaces** `CITY`: GLOBAL / COUNTRY / MARKET, with `AdminUserScope.marketplaceAreaId` (decision 8). Operations are run per market, and a city is now only an address label, so scoping people to it would leave "who runs this market" unanswerable.

- Rows that belong to geography filter by `marketplaceAreaId` directly.
- Rows that only have a point (outlets, and what hangs off them) are filtered by the **owning module** with Geography's **point-policy placement**, the same placement a customer's point gets (§13): a row is in a MARKET scope when its point is placed in the admin's area. *Superseded by slice 13 decision 3:* the area-shapes endpoint planned here (shapes + `ST_Covers` in the owning module) is not built; no module but Geography runs PostGIS, Express included.
- A MARKET admin's country comes from the area. A draft or retired area fails closed (`SCOPE_MARKET_INACTIVE`).
- IAM records the change in an amendment to Go ADR-0002 (§7 there); built in slice 13 (§18).

**Before slice 13** areas, zones and restrictions were managed by GLOBAL and COUNTRY scopes only and a CITY scope saw none of them; a CITY admin reading their own country got its identity fields and their own city (decision 9). §18 records what a MARKET scope reads instead. Out-of-scope ids are 404 (G-5).

**Permissions** (Go catalog): `settings:geography:read/write` for country, city and area; `settings:zones:read/write` for zones; new `settings:zones:set_capabilities` (activation and flags) replaces `settings:zones:set_level`, which is removed with Express's zone routes; new `settings:restrictions:read/write` (decision 14). `settings:zones:receive_alert` stays for the later consumer.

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
func (m *Module) DestinationOrdering(ctx, outlet, destination Point, at time.Time) (Decision, error)
func (m *Module) DeliveryPermitted(ctx, q DeliveryQuery{Outlet, Destination Point; Arrangement Capability; At time.Time}) (Decision, error)

func (m *Module) Markets(ctx) ([]Market, error)
func (m *Module) MarketBySlug(ctx, slug string) (Market, error)
func (m *Module) Countries(ctx, ids []string) ([]Country, error)
func (m *Module) Cities(ctx, ids []string) ([]City, error)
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
| `geography.outlets.left_outside` | `areaId`, `revisionId`, `outletIds` (decision 7) |

- The outbox allows one handler per topic and **dead-letters a message whose topic has none** (`platform/outbox`, `run`). Geography therefore registers an acknowledging handler (logs, succeeds) for each topic until a consumer exists; the consumer replaces it, and fan-out to several consumers is composed in `internal/app`.
- Events acknowledged that way are **not replayed**. A consumer added later reads current state; history is `GeographyRevision`.
- No event fires when a scheduled restriction starts or expires, because nothing runs then. A consumer that needs that moment schedules it from `startsAt`/`endsAt`.
- Express's zone notifications (`ZONE_STATUS_CHANGED`, `ZONE_CAPABILITY_CHANGED`) stop when its zone routes are removed, until a consumer is built.

## 10. API surface (new contracts)

| Audience | Paths |
|---|---|
| Admin | `/api/admin/v1/countries…` (ported, same contract); `/api/admin/v1/geography/{cities,marketplace-areas,operational-zones,restrictions}…`; `…/geography/check` (what applies at a point); `…/geography/outlets-outside` |
| Merchant | `/api/merchant/v1/geography/{cities,coverage,placement}` |
| Customer | `/api/customer/v1/geo/markets`, `/geo/markets/{slug}`, `/geo/locate` |
| Meta | `/api/meta/v1/countries` (ported) |
| Internal (Express only) | `/internal/v1/geography/…` (§6) |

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

## 12. Decisions

Emmanuel's answers, 2026-12-08.

| # | Decision |
|---|---|
| 1 | The market is the MarketplaceArea: slug, `/city/[slug]`, saved markets and promotions point at it. City is a locality with no link to areas |
| 2 | Marketplace areas **never overlap anywhere** (global, not per country). Enforced in the write transaction (§2.4) |
| 3 | Registration is set on the area, operating capabilities on zones, no inheritance |
| 4 | Meal plans is a sixth zone capability |
| 5 | The destination zone's ordering capability, its activation and restrictions govern whether a customer may order; the outlet's own zone governs the arrangement. Points inside an area but outside every zone are like external territory: restrictions only (§5.2, §5.3) |
| 6 | Only authorized, non-retired areas are excluded from another area's delivery |
| 7 | Outlets left outside are kept without capabilities, not suspended. Geography emits an outbox event and the ERP lists them (§5.1) |
| 8 | MARKET replaces the CITY admin scope |
| 9 | A CITY admin sees their own country's identity fields and own city only |
| 10 | Finance readiness is ported read-only into Go. The duplicate is marked **TEMPORARY** in code and docs; it is removed when **the Finance module moves to Go** |
| 11 | The launch checklist requires an authorized marketplace area |
| 12 | No TypeScript rules. Go internal endpoints plus a thin Express client; plain lists via Prisma; the client is deleted with Express (§6) |
| 13 | `MarketSignal` is dropped from Geography. Pre-launch interest gathering (spec §6.1) moves to a future growth/marketing module |
| 14 | New `settings:restrictions:read/write`: write for operations_admin and super_admin; read also for merchant_ops, courier_ops and customer_care |
| 15 | No review/approval workflow in v1 |
| 16 | Customers and merchants see generic restriction wording |
| 17 | The Go repository stays public. Nothing here may depend on it being private (ADR-0004 §4) |

## 13. Evaluation contract as built (slice 8)

Emmanuel's slice 8 decisions (2026-12-15) are D1–D4 below; the rest is the approved contract. Code: `internal/modules/geography/internal/policy` (rules, pure) and `store/queries/policy.sql` (facts, one read-only statement per evaluation).

- **Placement.** A point is in the authorized, non-retired area that covers it (`ST_Covers`, edge inside), the lowest id on a shared edge, and in that area's non-retired zone that covers it (drafts included), lowest id first. Every rule uses this one placement; registration in an area of another country is `OUTSIDE_MARKETPLACE_AREA`.
- **D1, evaluation country.** Only restrictions whose `countryId` is the evaluation country apply: the supplied country (registration), the placement area's country (point policy, admin check), the originating outlet's placement country (delivery; the destination is read with it). No evaluation country, no restriction. Limitation: countries have no geometry, so a destination outside every area is judged by the outlet's country's restrictions and the outlet area's external switch.
- **D2, retired targets.** A restriction keeps applying over its retired area's or zone's retained boundary until lifted or expired. A target without a boundary covers nothing. Consequence: a restriction on a retired area still covers a new area of the same country drawn over that ground.
- **Time.** A restriction applies when ACTIVE at `at` (§4.3: from `startsAt` inclusive, expired at `endsAt`, a lift wins). Only restrictions are judged at `at`; areas, zones, flags and country gates as they are now. Nothing is cached.
- **Capabilities.** `effective = configured AND activated AND country open AND not restricted`, and ordering effective for the four after it. Registration: the area's flag, activated by an authorized area, `blocksRegistration`, merchant gate. The rest: the zone's flag, activated by an ACTIVE zone, its own `blocks*` flag (meal plans: `blocksOrdering`), customer gate. "Country open" requires `status = ACTIVE` as well as the readiness flag.
- **D3, point policy.** `destinationEligibility` is §5.2 rules 1, 3, 4 for the point on its own (rule 5: no zone = restrictions only), `null` outside every authorized area. It is geographic eligibility only: no outlet, availability or fulfilment is established.
- **D4, reason codes**, listed strongest first, each at most once: `COUNTRY_NOT_OPEN`, `OTHER_MARKETPLACE_AREA`, `LOCATION_RESTRICTED`, `OUTSIDE_MARKETPLACE_AREA` (the anchoring point, registration or originating outlet, is in no authorized area of the evaluation country), `DESTINATION_NOT_OPEN`, `REGISTRATION_CLOSED` / `ARRANGEMENT_NOT_AVAILABLE` (same rank, never together; the latter is ordering or the arrangement not configured or not activated at the outlet), `EXTERNAL_DELIVERY_DISABLED`. Delivery: an outlet in no authorized area gets `OUTSIDE_MARKETPLACE_AREA` on all four decisions; each arrangement is the outlet side + the destination decision + a destination restriction on that arrangement + the external switch; pickup is the outlet only.
- **Internal endpoints** (`POST`, strict bodies: unknown fields 400; points `{latitude, longitude}` in range; `at` optional RFC 3339): `registration-eligibility` `{countryId, point, at?}` → `{allowed, reasons, placement}` (unknown country 400); `point-policy` `{points[1..200], at?}` → `results[]` in order `{placement, capabilities{…: {configured, activated, restricted, effective, reasons}}, destinationEligibility}` (`reasons` since slice 9, §14); `delivery-policy` `{destination, outlets[1..200]{ref, point}, at?}` → `results[]` in order `{ref, destination, platformDelivery, merchantDelivery, pickup}`. `ref` is echoed, never read.
- **Admin check** `GET /api/admin/v1/geography/check?latitude=&longitude=&at=`: `settings:geography:read` (403 first); a CITY or invalid scope 404 for every request, before validation; then 400 validation; GLOBAL sees every placement; COUNTRY sees a point only when the placement area is in its country, otherwise the **empty result**, byte-identical to ground with no area for the same admin and `at` (no echo of the point, no flag). On a shared edge where another country's area has the lower id, a COUNTRY admin gets the empty result although its own area also covers the line: the one residual inference, the same fact an `AREA_OVERLAP` refusal already gives (decision 2). Sections: base (country gates, area settings, outcome with decisions and `effective` only); `zone` with `settings:zones:read`; `restrictions` (id, target, category, reason, effects, window) with `settings:restrictions:read`; a section the admin lacks is absent at every point. No permission key or role grant was added.

## 14. Merchant cutover as built (slice 9)

Emmanuel's slice 9 decisions (2026-12-16) are D1–D8 of the slice prompt; this section records what they became. Ownership is unchanged: Geography evaluates, Merchant Management owns merchants and outlets (spec §3.3, §12.1), Express stays the writer of `Outlet`.

- **Capability reasons (D1, a contract correction).** Point policy's capability state gains `reasons`: Go's reason codes for that capability at the point, `effective` exactly when empty, ordered by the §13 D4 precedence. Registration: `OUTSIDE_MARKETPLACE_AREA` (no area), `COUNTRY_NOT_OPEN` (merchant gate), `LOCATION_RESTRICTED`, `REGISTRATION_CLOSED`. The rest: `OUTSIDE_MARKETPLACE_AREA`, `COUNTRY_NOT_OPEN` (customer gate), `LOCATION_RESTRICTED` (its own block, or ordering's for the four after it), `ARRANGEMENT_NOT_AVAILABLE` (not configured or not activated, or ordering not effective). Without it Express would have re-derived codes from the flags (decision 12). The Express client refuses a response whose `effective` and `reasons` disagree. Outlet go-live reads `ordering`, meal-plan readiness `mealPlans`, both at the outlet's own point; `destinationEligibility` is never read for an outlet.
- **Merchant routes** (merchant audience, `iam.MerchantNotBanned` = 401 `MISSING_MERCHANT_CONTEXT` / 403 `INVALID_MERCHANT_STATE` as Express's `requireMerchantState`; the merchant from `iam.ActingMerchant`, never the client; no merchant account 404): `GET /api/merchant/v1/geography/cities` (ACTIVE cities of the merchant's country), `…/coverage` (D3: the country's authorized, non-retired areas with a boundary: id, public name, boundary, `outletRegistrationEnabled`; no zones, no restrictions), `…/placement?latitude=&longitude=` (`{allowed, reasons, area}`: §5.1 for the merchant's country at the point, the same evaluation as the internal `registration-eligibility` that outlet create and update ask; `area` only when the point's area is in the merchant's country). Code: `internal/merchantgeo`. Routed by `@goMerchantGeography` (GET only).
- **Express writes (D6, D8).** Create asks `registration-eligibility` for `MerchantAccount.countryId`; update asks only when the pin moves; `cityId` never changes. Refusal 422 with the strongest reason as the code and generic copy; Go unreachable 503 `GEOGRAPHY_UNAVAILABLE`; no fallback. `GO_INTERNAL_URL` and `INTERNAL_API_SECRET` stay optional at startup (unset = every outlet write 503).
- **Outlet city (D4).** `Outlet_cityId_fkey` (RESTRICT on delete; migration `20261216113801_outlet_city_fk`); the city's country equals the merchant's, checked by the Express service (no trigger).
- **Interfaces Geography declares, Merchant Management implements** (wired in `internal/app/modules.go`): `MerchantCountries.MerchantCountry(merchantID)` and `OutletLocations.OutletLocations(countryIDs)` (non-deleted outlets with id, name, merchant, country, city, point). Geography writes no Merchant table and stores no outlet data.
- **Outlets left outside (D7).** On an authorized area's boundary change or retirement Geography reads the outlet points of the area's country (outside the transaction), keeps those the area covered before the write and that no authorized, non-retired area covers after it (inside the transaction, under the boundary lock), and enqueues `geography.outlets.left_outside` `{areaId, countryId, action, actorAdminId, revisionId, outletIds}` with the change only when that set is non-empty (acknowledging handler; no consumer yet). Limitation: an outlet created during the write is missed by the event, never by the list. `GET /api/admin/v1/geography/outlets-outside` (`settings:geography:read`; GLOBAL all, COUNTRY its own, CITY 404) derives the list live; nothing is stored.
- **Market signals (D5).** Unchanged in behaviour; their old-model placement moved into a private Express admin file and is removed with `MarketSignal` in slice 12. The outlet create no longer writes one.
- **Known drift until slice 10:** customer discovery reads `Outlet.zoneId`, which is no longer written, so outlets created from slice 9 on are invisible to customers until slice 10.

## 15. Customer cutover as built (slice 10)

Authorized 2026-12-16 with Emmanuel's decisions A–H of the slice prompt. Ownership is unchanged: Geography answers where a point falls and what geography permits there; Customer Management owns addresses, the customer's markets, discovery, storefront and cart, and composes Geography's answers; Delivery feasibility and order eligibility are not decided by Geography (a policy result is never presented as one).

- **Customer routes** (public, `internal/customergeo`, routed by `@goCustomerGeography`, GET only):
  - `GET /api/customer/v1/geo/markets` lists the **listed** markets: authorized, not retired, with a boundary, in an ACTIVE country `readyForCustomerOperations`. Grouped by country, each market as `{id, name, slug, timezone}` (the area's public name and slug: "city" stays the customer's word, decision 1).
  - `GET /api/customer/v1/geo/markets/{slug}` is one listed market: `{city, country, areas, viewport}`. `areas` are the public names of its zones that are activated, not retired and take orders. The viewport is a point on the surface plus the bounding box. Otherwise 404 `MARKET_NOT_FOUND`.
  - `GET /api/customer/v1/geo/locate?latitude=&longitude=` answers point resolution only (decision B). It returns `{market, zone, destination}`: the listed market holding the point, the zone's public name only when that zone is ACTIVE, and the destination eligibility copied from point policy. All three are null outside every listed market. Refusals: `LOCATION_REQUIRED`, `INVALID_LOCATION`. It manages no address or preference, returns no outlet, and decides no delivery or order.
- **Internal contract, additive.**
  - Point-policy placement gains `areaSlug`, so Express can name an outlet's market without reading `MarketplaceArea`.
  - `POST /internal/v1/geography/market {slug}` returns `{market: detail|null}` for city-wide browsing.
  - `POST /internal/v1/geography/markets {}` returns `{markets: [{id, slug, name, countryId}]}`, every listed market (same membership as `GET /geo/markets`, public name only), for Customer Management's markets. Never cached.
- **Express (Customer Management) composes, in batches.** Every list goes to Go in chunks of at most 200 (`MaxBatch` unchanged), in parallel. Every candidate is evaluated before ranking, paging, totals and facets (decision A).
  - **Market browsing:** candidates are the sellable outlets of the market's country. Each is kept where point policy at its own point places it in this market with `ordering` effective.
  - **Located feeds:** the outlet's own radius is applied first, then point policy for the outlet's market and clock, then delivery policy for the point. An outlet is kept when platform or merchant delivery is allowed. `platformDelivers` is that outlet's platform answer.
  - **Storefront, meal detail and cart:** they 404 unless `ordering` is effective at the outlet's point. Their `city` is the outlet's market, and their clock is that market's timezone (decision F).
  - Geography unavailable is 503 `GEOGRAPHY_UNAVAILABLE` everywhere, never empty or allowed.
- **Serviceability** (the address book and the located feeds) is Customer Management's presentation of Geography's answer. It reads `{status, isEligible, marketplaceAreaId, marketName, zoneName, countryId}`.
  - `status` is ELIGIBLE, the first destination reason (`COUNTRY_NOT_OPEN`, `LOCATION_RESTRICTED`, `DESTINATION_NOT_OPEN`), or `OUTSIDE_MARKETPLACE_AREA` when there is no area.
  - The zone is named only when ACTIVE.
  - It is built identically by Go's session and Express (`task session-diff`). Restrictions surface only as the generic `LOCATION_RESTRICTED` (decision 16).
- **Addresses** stay Customer Management's (decision E). A save is refused `OUTSIDE_COVERAGE` only outside every area or where the country is not open; the country comes from Geography's placement.
- **Customer markets (`ConsumerMarket`, Customer Management; authorized after the integration pass, replacing decision C).** The table's `cityId` became `marketplaceAreaId` (FK RESTRICT, unique `(consumerAccountId, marketplaceAreaId)`; migration `20261216202512_consumer_market_area`). There is no stored City ↔ area link (decision 1), so no City-keyed row can be mapped deterministically: the migration refuses to run while any row exists (the dev database had 0).
  - A customer's market is a **listed** area. An address's `market` (`{id, slug, name}`, after `serviceability`) is the listed area its pin's placement names, else null. A stored row whose area is no longer listed is not offered (the row is kept).
  - The contract renames: `CustomerMarket {marketplaceAreaId, slug, name, countryId, isDefault, defaultAddressId, addressCount, lastSelectedAt}`, the session's `defaultMarketSlug`, and `PUT /api/customer/v1/markets/{slug}` (an unlisted slug, a City slug included, is 404 `MARKET_NOT_FOUND`).
  - The City boundary test is gone from both backends: Go `OperatingCities`, `FindCityForPoint`, `store/cities.go` and the `City` model in `internal/geo`; Express `customer.marketCity.ts`.
- **Hero promotions (`HeroPromotion`, Marketing; authorized after the integration pass, replacing decision D).** Scope `CITY` became `MARKET` (enum value renamed in place, so it keeps the first position the `scope ASC` ranking relies on) and `cityId` became `marketplaceAreaId` (FK RESTRICT, index `(marketplaceAreaId, status)`; hand-written migration `20261217002000_hero_promotion_market`). It refuses to run while any CITY-scoped row exists, archived and soft-deleted included: **production must map each one to a market by an approved data change first**; GLOBAL and COUNTRY rows are kept unchanged.
  - A MARKET promotion names a **listed** market, resolved through Geography's listed markets (unknown, draft or a City slug: 404 `MARKET_NOT_FOUND`; Geography unavailable: 503, nothing written). Its country comes from the market. Admin reads name the market through the same read (`market: {id, name, slug}`, name and slug null once no longer listed), asking Geography only when a row names a market.
  - The storefront sends its market id as `marketplaceAreaId`; resolution compares ids only, so the public hero never calls Geography.
  - **Interim admin rule until MARKET admin scopes (slice 13):** GLOBAL any market, COUNTRY the markets of its own country (another country's: 404), CITY tier none (403 `MARKETING_SCOPE_FORBIDDEN`); a City scope is never read as a market. The ERP picker lists a country's markets from `GET /admin/v1/marketing/hero-promotions/markets?countryRef=` (`marketing:promotions:manage`).

## 16. City as a locality, as built (slice 11)

Authorized 2026-12-17 with decisions D1–D5 of the slice prompt. A City is a **locality** (§2.3): a name, an optional map centre and a status. It is not the market and grants nothing. Go (Geography) is its only writer; Express writes no City (`city-writes.guard.test.ts`, `TestGoIsTheSoleWriterOf`).

- **Routes** (`internal/cities`, admin audience, under `/api/admin/v1/geography/cities`, already inside the gateway's `/geography/*` match): `GET` list (`countryId`, `status`, `search`, `sort` name|status|outletCount, `dir`, `page`, `pageSize` ≤ 200 → `{items,total,page,pageSize,totalPages}`), `GET /{id}`, `POST`, `PATCH /{id}`, `POST /{id}/activate`, `POST /{id}/deactivate`, plus `GET /leaderboard?countryId=` (active cities by outlet count) and `GET /{id}/snapshot` (outlet counts by state and the document-type count). **No delete** (`TestCitiesAreNeverDeleted`). Reads need `settings:geography:read`, writes `settings:geography:write` (`TestCityRoutesPermissions`); no new permission.
- **Scope (D1).** GLOBAL and COUNTRY write. A CITY-tier admin reads **its own city only** (decision 9) and cannot create, update, activate or deactivate: its own city answers 403 `SCOPE_FORBIDDEN` on a write, and any other city, or an unknown id, answers the same 404. A COUNTRY admin outside its country gets 404. The viewer's `actions` (`edit`, `activate`, `deactivate`) say what the actor may do.
- **Writes.** Every mutation carries `expectedUpdatedAt` (400 if absent) and is conditional on it in SQL; a stale write is 409 `CONCURRENT_MODIFICATION`. A name is unique per country ignoring case (409 `DUPLICATE_CITY`, serialized per country by an advisory lock). PATCH takes `name`, `latitude`, `longitude`; **`status` is refused with 400** (G-7: use activate/deactivate). Deactivate needs a `reason` (≤ 500). Activating an active city or deactivating an inactive one is 400. Each write and its `AuditLog` row (`city.created`, `.updated`, `.activated`, `.deactivated`) commit in one transaction. Go never writes `slug`, `code`, `timezone` or the boundary columns (`TestGoNeverWritesLegacyColumns`).
- **Schema.** Migration `20261217120000_city_locality_nullable`: `City.timezone` and `City.slug` become nullable. Nothing is dropped. `schema.prisma` follows; `pnpm db:check` is clean against an Atlas-built database.
- **Country reads.** C3's `cities` is `{id, name, status, latitude, longitude}`. The launch checklist's `cityCount` is replaced by `authorizedAreaCount`: authorized, **non-retired** MarketplaceAreas of the country (a draft or retired area, or a City alone, does not count), and activation requires it > 0 (decision 11). The merchant `MerchantCities` endpoint is unchanged.
- **Other modules' data (D2).** Geography declares `CityOutlets` and `CityDocumentTypes`; Merchant Management (outlet counts by city and by state) and Compliance (document types per city) implement them, wired in `internal/app`. Geography reads neither table.
- **Outlet clocks (D4).** Express's `loadOutletClocks` no longer reads `City.timezone`: it asks point policy at each outlet's own point and uses the placement's MarketplaceArea timezone, in batches of 200. An outlet outside every area has no clock; Geography unavailable is 503 `GEOGRAPHY_UNAVAILABLE`. There is no fallback to a City timezone.
- **Express removed:** Y1–Y9 and C11–C13 (with their controller, service and helpers). The legacy zone and market-signal routes Y14–Y18 stay for slice 12 and still resolve `:cityRef` by id or slug.
- **Compatibility fields (D5).** `deactivatedAt`, `deactivatedByAdminId` and `deactivationReason` stay on `City`, are still populated by deactivate (and cleared by activate), and the reason is also in `AuditLog`. They exist for the ERP's deactivated-cities list and are **dropped in slice 12** with `slug`, `code`, `timezone`, the boundary columns, `Zone` and `Outlet.zoneId`.
- **ERP (D3).** The City screens use Go by City id; the timezone field is gone; the City boundary editor, its page and its entry point are removed (the legacy zone and signals panels have no page until slice 12 deletes them). Both City pickers (IAM scope, document types) read ACTIVE cities from Go.

## 17. Legacy model removal, as built (slice 12)

Authorized 2026-12-17 with decisions D0–D3 of the slice prompt. The old City/Zone model is gone from the schema and from both backends.

- **Migration** `20261217191021_legacy_geography_model_removal` (destructive, no down migration; recovery is a restore of the `pg_dump` taken before it is applied). It drops `Zone`, `MarketSignal`, `Outlet.zoneId` (with its FK and index), the enums `ZoneLevel`, `ZoneOperationalStatus`, `MarketSignalType` and `MarketSignalStatus`, and twelve `City` columns: `code`, `slug`, `timezone`, `boundary`, `boundarySetAt`, `boundarySetById`, `boundarySource`, `boundingBox`, `osmId`, `deactivatedAt`, `deactivatedByAdminId`, `deactivationReason` (with `City_code_key`, `City_slug_key`, `City_slug_idx`). `City` keeps nine columns: `id`, `countryId`, `name`, `latitude`, `longitude`, `status`, `createdByAdminId`, `createdAt`, `updatedAt`. `GeoStatus` stays.
- **Guards.** Before any drop, a `DO` block refuses the migration (and, Atlas running each file in one transaction, changes nothing) if any `Outlet.zoneId` is set, `Zone` or `MarketSignal` has a row, any `City` has `slug`, `code`, `timezone` or boundary data, or any `City` has a deactivation column set. Each was tested on disposable databases built to the previous version: every guard refuses and leaves the schema at `20261217120000`, and a populated database without legacy data migrates with its unrelated rows intact. Dev holding no legacy data today is not the proof; the guards are.
- **Deactivation from the audit log (D1).** The City API keeps `deactivatedAt`, `deactivatedByAdminId`, `deactivatedByName` and `deactivationReason`. For an INACTIVE city they come from its latest `city.deactivated` `AuditLog` row (`metadata.reason`, which Express and Go both wrote) unless a later `city.activated` row exists; ACTIVE cities, and inactive ones with no such row, show null. Nothing is invented. Deactivate and activate write only `status` and `updatedAt` (plus their audit row). `TestDeactivationComesFromTheAuditLog`.
- **Merchant cities.** `MerchantCities` returns `{id, name}`; `code` is gone (it was always null for a Go-created city).
- **Permission (D0).** `settings:zones:set_level` is retired from the catalog with its pool entries. `admincatalog sync` deactivates the definition (grants on an inactive key grant nothing: `EffectivePermissions` in both backends ignores it) and deletes the role-pool rows only with `-confirm-removals`. `settings:zones:receive_alert` stays.
- **Notifications (D3).** `ZONE_STATUS_CHANGED` and `ZONE_CAPABILITY_CHANGED` stay in both notification enums, dormant, for a future consumer of the outbox events in §9.
- **Express removed:** the 13 legacy routes (Y14–Y18, the zone and market-signal routes, M1), their controllers, services, the market-signal placement, the zone notification service and its email template; `@repo/geo` (its distance arithmetic moved to `lib/delivery/distance.ts`, unchanged); `City.slug` from the finance city list; `areaName` from the meals listing detail (D2; no Geography call replaces it).
- **Tests.** `TestLegacyGeographyModelIsGone` (the exact `City` columns; `Zone`, `MarketSignal`, `Outlet.zoneId` and the four enums absent) replaces `TestGoNeverWritesLegacyColumns`.
- **Deployment order.** Old code fails against the new schema (it selects dropped columns); new code works against the old one. So both new builds are deployed first and the migration is applied after, behind a fresh `pg_dump`.

## 18. Admin MARKET scope, as built (slice 13)

Decisions locked 2026-12-19 (the slice prompt's decisions 1–6). IAM's side is Go ADR-0002 §7.

- **Migration** `20261219120000_admin_market_scope` (hand-written: Atlas refuses to drop an enum value). A guard refuses it, changing nothing, while any `AdminUserScope` row is CITY or has a `cityId`: each such admin is reassigned by a person first, never mapped from a City to an area (decision 1). Then `CITY` is renamed `MARKET` in place, `cityId` is dropped, and `marketplaceAreaId` is added with the shape CHECK and the composite foreign key `("marketplaceAreaId","countryId")` → `MarketplaceArea ("id","countryId")` (`ON DELETE RESTRICT`), over the new unique index `MarketplaceArea_id_countryId_key` (decision 2). Deployment: stop the backends that write admin scopes, apply, start the new builds (old code reads `cityId`).
- **Assignment** (IAM, decision 2): only an authorized, non-retired area; a COUNTRY actor only an area of its country (else 404 `MARKET_NOT_FOUND`). Express may read the area's `countryId`, `authorizedAt` and `retiredAt` to revalidate a MARKET scope on each request (`docs/table-ownership.md`).
- **Geography reads for a MARKET admin** (decision 5), all read-only:
  - **Areas:** its own area (list, get, history). **Zones:** its area's zones. **Restrictions:** those targeting its area or one of its zones; an own-boundary restriction of its country is not shown. Every write path (create, update, boundary, policy, authorize, retire, delete; the zone and restriction writes) loads through the country-only check, so a MARKET admin's write is the unknown-id 404, its own area included, and no action is offered. `outlets-outside` is 404 (an outlet outside every area is in no market).
  - **Location check:** a point is shown only when it is placed in its own area; anywhere else is the viewer's empty result (§13 rules). Its restrictions section lists only the restrictions on its area and zones; an own-boundary restriction still shapes the outcome.
  - **Countries:** C1/C3 show its area's country's identity fields, no `_count`, no `checklist`, and the country's ACTIVE cities only. **Cities:** the ACTIVE cities of that country; create, update, activate and deactivate are 403 `SCOPE_FORBIDDEN`; the leaderboard is empty and the snapshot 403 (outlet counts are country-level figures). No country write (C4–C10 stay GLOBAL-only).
  - A City never grants a MARKET admin anything: it is reference data.
  - **Create actions** (amended 2026-12-20): the area, zone, restriction and city lists return `canCreate`, the create rule itself (the write key and a GLOBAL or COUNTRY scope), so the ERP offers "New area", "New zone", "New restriction" and "Add City" only when the write could succeed. A MARKET admin holding a write key gets `false`.
  - **Session label** (amended 2026-12-20): a valid MARKET session carries `scope.market` `{id, name}` (the area's operations name), answered by this module through IAM's `MarketNames` contributor (ADR-0002 §7); a label only.
- **Point-only records** (decision 3): an outlet, and what hangs off it (listings, meal moderation and escalations, whose market is derived from the outlet at read time, decision 6), is in a MARKET scope when Geography's point policy places the outlet's point in the admin's area. Express asks through `lib/geography/client.ts` and filters before it pages.
- **Records with no point** (decision 4): merchant accounts, applications, compliance cases, appeals, payout accounts, country catalogs and configuration are not reachable by a MARKET admin in this slice; a country id never widens a MARKET scope. Merchant visibility through its outlets is a recorded future feature (`DailyBread/docs/architecture/deferred.md`).
- **Tests.** `scope_test.go` (MARKET matrix, `NoScope` tier `NONE`, never country-wide), `directory_test.go` (authorized, draft and retired areas), `identity/policy_test.go` (containment, nil ids fail closed), `session_test.go` (MARKET bytes), and the geography handler tests for areas, zones, restrictions, outside, cities, countries and the check.
