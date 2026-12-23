# Table ownership

Go ADR-0001 rule 5: every table has exactly one owning module. Other modules
read or change it only through the owner's root package (`internal/modules/<owner>`).
ADR-0004 adds the shared-database rule: one writer per table, so Go writes a
table only after its capability is cut over from the Express backend.

Go reads the tables below. Since slice 8E it writes its own
`ClerkWebhookEvent` and, under the exception below, IAM's columns of
`MerchantUser` and `ConsumerAccount` (from the 8E cutover, when the gateway
routes the merchant and customer webhooks to Go). Since the 8F-2 cutover
(2026-12-05) it is the sole writer of the admin identity tables and the
permission catalog, and since geography slice 4 the sole writer of `Country`.
Express writes everything else. Add a row when a module claims a table; change "Writer today" at its
cutover.

| Table | Owning Go module | Writer today | Since |
|---|---|---|---|
| `AdminUser`, `AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup` | iam | **Go (iam), sole writer** (below) | 8F-2 cutover |
| `AdminPermission`, `AdminRole`, `AdminRolePermission` (+ the super admins' grants, the system `AdminUser`) | iam (catalog) | **Go (iam), sole writer**: `cmd/admincatalog sync -apply` | 8F-2 cutover |
| `MerchantUser` | iam (principal; see the exception below) | Express | 8C (read) |
| `ConsumerAccount` | iam (principal; `fullName`, `phone`, `countryId` are Customer's, see below) | Express | 8C (read) |
| `ClerkWebhookEvent` | iam (the webhook inbox) | Go only | 8E |
| `OutboxMessage` | platform/outbox (generic; each module owns its topics; iam: the admin Clerk revocations; geography: `geography.country.changed`, `geography.marketplace_area.changed`, `geography.operational_zone.changed`, `geography.restriction.changed`, `geography.outlets.left_outside` (slice 9)) | Go only | recon 05 PR B |
| `AuditLog` | (audit; Express) | Express; **Go appends only**: system entries (below), the admin identity writes (8F-2), the Country writes (geography slice 4), the MarketplaceArea writes (slice 5) | 8E |
| `MerchantPayoutAccount` | merchant (Finance's, until it moves) | Express | 8C/8D (read) |
| `PayoutAccountProof` | finance | **Express** (`merchant.payoutProof.ts`). Go writes nothing here; the Part 3 migration copied the proofs out of `MerchantDocument` with their ids | merchant Part 3 |
| `MerchantApplication`, `MerchantAppeal` | merchant (`merchant/internal/applications`, `appeals`) | **Go (merchant), sole writer** (PLAN 2.3, 2.6; DailyBread `merchant-writes.guard.test.ts`) | merchant Part 2 |
| `OutletApplication`, `ReviewCase`, `ReviewSubmission`, `ReviewDecision`, `ReviewRevisionItem`, `ReviewAssignment` | merchant (`merchant/internal/outlets`, `review`) | **Go (merchant), sole writer** | merchant Part 2 |
| `MerchantDocument`, `OutletDocument`, `DocumentDecision`, `DocumentTypeConfig`, `DocumentRequirement`, `ApplicationRequirementSet`, `MerchantComplianceCase` (its history is the `AuditLog`), `MerchantComplianceWaiver`, `OutletInspection`, `InspectionEvidence` | compliance (`compliance/internal/store`) | **Go (compliance), sole writer** (`TestGoIsTheSoleWriterOf`; DailyBread `compliance-writes.guard.test.ts`). `DocumentDecision` and `ApplicationRequirementSet` are append-only, by trigger (`TestAppendOnlyRecords`); past `DocumentRequirement` versions are, by the code. One seed exception: Finance's `payout-verification.seed.ts` creates the `DocumentTypeConfig` rows whose scope is `PAYOUT_ACCOUNT`. See *Merchant Management Part 3* below | merchant Part 3 |
| `DocumentTypeMerchantType`, `OutletDocumentInheritance` | compliance | **Nobody.** Replaced by `DocumentRequirement`; dropped by the contract migration | merchant Part 3 |
| `MerchantProfile` + `MerchantProfileCuisine`, `MerchantProfileDietaryTag`, `MerchantProfileBusinessCategory` | merchant (`merchant/internal/profiles`) | **Go (merchant), sole writer** (PLAN 1.7): save, publish, unpublish, the moderation flags and the ERP approve/reject. **One Express column:** `MerchantProfile.staleNotifiedAt` (the stale-flag sweep's mark; Express's writers are held by DailyBread `profile-outlet-writes.guard.test.ts`) | merchant Part 1 |
| `ProfileFlagDelivery` | **Express** (`jobs/merchant/profile-flag-delivery.job.ts`) | **TEMPORARY migration bridge** (PLAN 1.7): which `merchant.profile.flagged` outbox messages Express has already turned into admin notifications. Go never reads or writes it, and Go writes no Express notification table. No FK. Dropped when the fan-out moves to Go | merchant Part 1 |
| `MerchantAccount`, `Outlet` | merchant | **Split by column while Express runs** (merchant Part 1; see *Merchant Management Part 1* below) | merchant Part 1 |
| `MerchantMember`, `MerchantMemberOutlet`, `MerchantInvitation`, `MerchantInvitationOutlet`, `MerchantSuspension`, `OutletSuspension`, `LegalEntity` | merchant (`merchant/internal/store`) | **Go (merchant), sole writer** (`TestGoIsTheSoleWriterOf`, DailyBread `merchant-writes.guard.test.ts`); Express reads `MerchantMember` (`loadMerchantContext`) | merchant Part 1 |
| `OutletProfile`, `OutletProfileBusinessCategory`, `OutletProfileCuisine` | merchant | Written only by `merchant/internal/profiles` (PLAN 1.9; held by `TestSoleWriters`) | merchant Part 1 |
| `BusinessCategory`, `BusinessCategoryCountry`, `OperatingFormat`, `OperatingFormatCountry` | merchant | Created by merchant Part 1's migration; read by the profile (1.7). `OperatingFormat` and `OperatingFormatCountry` have Go CRUD since Part 2 (`merchant/internal/formats`); the Express seed only creates missing formats. The business categories have none yet (G-6) | merchant Part 1 (schema), Part 2 (formats) |
| `MerchantAccount.countryId`, `Outlet` points (read) | merchant (`merchant/internal/store`, `queries/outlets.sql`), for geography through the interfaces Geography declares and Merchant implements: `geography.MerchantCountries` (`MerchantCountry`) and `geography.OutletLocations` (`OutletLocations`, non-deleted outlets by country). Geography stores no outlet data. `Outlet.cityId` has `Outlet_cityId_fkey` (RESTRICT) since migration `20261216113801`; Express checks the city's country | Express | geography slice 9 (read) |
| `MenuItem` | meals | Express | 8D (read) |
| `Country` | geography | **Go (geography), sole writer** (below); Express reads | geography slice 4 |
| `City` | geography (`geography/internal/store`, `queries/cities.sql`); Merchant Management counts its outlets and Compliance its document types per city through interfaces Geography declares (`CityOutlets`, `CityDocumentTypes`) | **Go (geography), sole writer** (`TestGoIsTheSoleWriterOf`, `city-writes.guard.test.ts`); Express reads (outlet and document-type validation; since slice 13 no admin scope is a City). No delete (`TestCitiesAreNeverDeleted`). Since slice 12 a locality only: the legacy columns are dropped and deactivation details come from its `city.deactivated` `AuditLog` row | geography slices 11, 12 |
| `MarketplaceArea`, `GeographyRevision` | geography (`geography/internal/store`, `queries/areas.sql`) | **Go only** writes them (`marketplace-area-writes.guard.test.ts`). `GeographyRevision` is append-only (`TestGeographyRevisionIsAppendOnly`). **Reads outside Geography (slice 13):** IAM reads `MarketplaceArea` (`id`, `countryId`, `name`, `authorizedAt`, `retiredAt`) to resolve, assign and label a MARKET admin scope; Express reads the same `countryId`, `authorizedAt`, `retiredAt` (and nothing else) in `loadAdminUser` to revalidate a MARKET scope on every request. Neither ever decides a geography rule from it | geography slices 5, 13 |
| `OperationalZone` | geography (`geography/internal/store`, `queries/zones.sql`) | **Go only**; no Express code reads or writes it (`operational-zone-writes.guard.test.ts`). It replaced the legacy `Zone`, dropped in slice 12 | geography slice 6 |
| `GeographicRestriction` | geography (`geography/internal/store`, `queries/restrictions.sql`) | **Go only**; no Express code reads or writes it (`geographic-restriction-writes.guard.test.ts`). Rows are never deleted (`TestGeographicRestrictionsAreNeverDeleted`); history is `GeographyRevision` (entityType `RESTRICTION`) | geography slice 7 |
| `ConsumerAddress`, `ConsumerMarket` | customer | Express | 8D (read) |
| `MerchantType`, `MerchantTypeCountry` | merchant (read through `CountriesOfferingMerchantTypes`, `MerchantTypeLinkCounts`; `MerchantAccount` through `MerchantAccountCounts`, `ActiveMerchantAccountCount`) | Express | geography slice 3 (read) |
| `CountryPaymentMethod`, `CountryFinancialConfig`, `CountryProviderAccount`, `PaymentProvider`, `PaymentMethod`, `Currency` | finance (**TEMPORARY**, below) | Express | geography slice 3 (read) |

Removed in geography slice 2 (Go ADR-0003 D4, D5; migration
`retire_region_service_area_delivery_zone`): `Region`, `ServiceArea`,
`DeliveryZone`, `Country.regionId` and `MealPlanBatchZone.deliveryZoneId`.
`Country` gained `updatedAt`; since slice 4 Go sets it on every write (and
conditions each write on it, ADR-0003 §2).

Removed in geography slice 12 (Go ADR-0003 §17; migration
`legacy_geography_model_removal`): `Zone`, `MarketSignal`, `Outlet.zoneId`,
the legacy `City` columns and the four zone and signal enums.

## TEMPORARY: Finance's read-only readiness copy (geography slice 3)

Geography's country detail (C3) shows the launch checklist, which includes
the Express backend's financial readiness. Go ADR-0003 decision 10 keeps that
rule's authority in Express and gives Go a read-only copy:
`internal/modules/finance` (`FinancialReadiness`, `ActivePaymentMethodCounts`)
reads the finance tables above and writes nothing. The two rules are held
equal by one fixture file, generated by the Express backend
(`finance.readiness.cases.json`, copied to
`finance/internal/readiness/testdata/cases.json`; each side's test compares
the two files when both repositories are present). Which provider aliases
have credentials is read from the names of the `FINANCE_PROVIDER_SECRET__*`
variables in Go's environment, never their values. **Remove the module when
the Finance module moves to Go**: it then owns these tables and the rule.

## Go only: Country (geography slice 4)

Go (`geography/internal/store`, `queries/writes.sql`) is the only runtime
writer of `Country`. The routes that write it are Go's alone behind the
gateway (`@goCountryWrites`): C4-C10, `PATCH /api/admin/v1/countries/{ref}/`
`activate`, `deactivate`, `ready-for-merchants`, `not-ready-for-merchants`,
`ready-for-customers`, `not-ready-for-customers`, `inspection-policy`. Each
write, its `AuditLog` row (entityType `Country`) and its
`geography.country.changed` outbox message (C4-C9) commit in one
transaction, conditional on the `updatedAt` the request read. Express still
**reads** `Country`. Its other routes under `/countries` (cities, merchants,
insights, merchant types) write other tables and stay in Express.

**Seeds** (decided in slice 4): the two bootstrap seeds run by `pnpm db:seed`
keep writing reference-data columns that no Go route writes, never the
lifecycle, readiness or policy columns: `countries.seed.ts` (name, slug,
currency, currencySymbol, phoneCode, timezones; `status` INACTIVE only when it
creates a row) and `backfill-country-currency.seed.ts` (a null
`currencyCode`). The dev script `seed/dev/kenya-onboarding-test-data.ts` no
longer activates Kenya: it requires the country to be activated in the ERP.
When Go takes over reference data, the seeds move with it.

**Enforced:** `TestGoIsTheSoleWriterOf` (`iam/internal/archtest`, Country's
root `geography/internal/store`) and DailyBread's
`apps/backend/src/modules/admin/country-writes.guard.test.ts` (no Express or
`packages/database` write but the two seeds, which may not name a Go column).

## Exception: column-disjoint writers on principal tables (Go ADR-0002 §3.2)

During the IAM transition, a principal table may have two writers **only on
disjoint columns**. Each writer updates only its own columns plus
`"updatedAt"`, and no column appears in both lists. The exception starts at the
8E cutover (merchant and customer webhooks in Go) and ends when the remaining
Express writes move.

| Table | Go writes (IAM, from 8E) | Express keeps writing | Notes |
|---|---|---|---|
| `MerchantUser` | create; `externalAuthId`, `email`, `isDeleted`, `clerkUpdatedAt` | none since merchant Part 1: the ERP ban is now `MerchantAccount.status` BANNED, written by Go (merchant PLAN 1.6). `isBanned`, `banReason`, `bannedAt`, `isActive` keep bans recorded before and are only read | Go's `user.deleted` sets `isDeleted`, never `isActive` |
| `ConsumerAccount` | create (incl. initial `fullName`, `phone`); `externalAuthId`, `email`, `deletedAt`, `clerkUpdatedAt`; `status` **only** to `DELETED`, conditionally (`WHERE status <> 'DELETED'`) | `fullName`, `phone` (`PATCH /me`), `countryId`, `suspendedAt`, `suspensionReason`; `status` only between `ACTIVE` and `SUSPENDED`, conditionally on the status read | `status` is the one shared column. The conditional updates on both sides are the guard |

## Go only: the admin identity tables and the catalog (8F-2 cutover, 2026-12-05)

Go (`iam/internal/realms/admin`) is the only writer of `AdminUser`,
`AdminUserScope`, `AdminUserPermission`, `AdminPermissionSetup`, and of the
catalog (`AdminPermission`, `AdminRole`, `AdminRolePermission`, the super
admins' grants, the system user). The routes that write them are Go's alone
behind the gateway:

- W1-W13 and R1-R8: every method under `/api/admin/v1/users` and `/api/admin/v1/users/*`;
- A1-A3: `/api/admin/v1/merchant-reviewers` and `/api/admin/v1/merchant-reviewers/*`;
- the admin Clerk webhook `POST /webhooks/clerk/admin` (`user.created`, `user.deleted`), through the 8E inbox;
- `AdminUser.lastSeenAt` (throttled, never `updatedAt`; `IAM_ADMIN_LAST_SEEN=true`);
- the catalog sync (`cmd/admincatalog`) and the super-admin bootstrap (`cmd/superadmin`).

**Enforced:** `TestGoIsTheSoleWriterOf` (`iam/internal/archtest`) fails if a
write to these tables appears in Go outside `iam/internal/realms/admin`
(harness fixtures under `cmd/` excepted); DailyBread's guard test fails if an
Express or `packages/database` source writes them. Express's code for these
routes is deleted the same day once the runbook's same-day verification passes
(`docs/plans/8F-2-cutover.md` §8, §10).

`AuditLog` keeps two insert-only writers (Go and Express) until Express's
other admin modules move; Go's identity writes audit in their own transaction.

`AuditLog` is append-only for Go: IAM inserts one system entry
(`adminUserId` = the seeded system user `SYSTEM_USER_ID`, NULL where it is
not seeded; `action` `merchant_user.orphan_released` /
`consumer_account.orphan_released`) when it releases an orphaned principal's
email, in the same transaction as the release. It never updates or deletes an
entry, and Express's archive job treats these rows like any other
(`TestAuditLogIsAppendOnly`).

**Enforced:** Go's only statements that write these tables are in
`internal/modules/iam/internal/core/store/queries/` (`merchant.sql`,
`customer.sql`; the inbox and AuditLog in `inbox.sql`).
`TestGoWritesOnlyItsColumns` parses every IAM query file and fails on any
column outside the "Go writes" lists, and `TestConsumerAccountSharedRules`
fails if an UPDATE sets `fullName` or `phone`, or sets `status` to anything
but `DELETED`, or deletes without `WHERE status <> 'DELETED'`. The Express
side's conditional suspend and reinstate are in `admin.customer.service.ts`
(DailyBread#56).

## Merchant Management Part 1: column-split writers (interim, PLAN G-1)

Go owns the merchant and outlet **lifecycle**; Express keeps the rest of these
rows until their capabilities move (`docs/merchant/PLAN.md` §G-1). Neither
writes the other's columns.

| Table | Go writes (merchant module) | Express writes, interim | Ends |
|---|---|---|---|
| `MerchantAccount` | `status`, `suspensionReason`, `suspendedAt`, `suspensionUntil` (derived from `MerchantSuspension`), `bannedAt`, `banReason`, `identityReleasedAt`, `legalEntityId`, `updatedAt` with them | Finance's columns (commission); profile-adjacent fields it already wrote. The INSERT is Go's since Part 2: G-1(a) has ended | Finance |
| `Outlet` | **Merchant** (`merchant/internal/outlets`): the INSERT (only by an approved outlet application since Part 2; always `PENDING_ACTIVATION`; the clearance columns are omitted, so a new row is `PENDING_DOCUMENTS`), the merchant's edits (identity, address, pin, delivery radius and terms), the review columns (`reviewStatus`, `flagReasons`, `flaggedAt`, `reviewedAt`, `adminReviewedBy`, `rejectionReason`: the flag checks and the ERP approve/reject), `isMainOutlet` (first outlet; set-primary; cleared on decommission), and the lifecycle: `status`, `activatedAt`, `activatedByAdminId`, `decommissionedAt`, `decommissionReason`, `decommissionedByAdminId`, `adminSuspendedAt`, `adminSuspendUntil`, `adminSuspensionReason`, `updatedAt` with them. **Compliance** (`compliance/internal/state`, Go) is the ONLY writer of `clearanceStatus` and `clearanceUpdatedAt` (`TestOnlyComplianceWritesClearance`) | **Express, by column:** availability (`merchantDisabledAt`, `temporarilyClosedUntil`) (`adminStatus`, the old compliance marker, has had no writer since Part 3 and is ACTIVE on every row); operating hours are another table. Nothing else (DailyBread `profile-outlet-writes.guard.test.ts`) | The availability split ends with Part 4 |

`Outlet.merchantId` is written only by the INSERT (`TestNoQueryMovesAnOutletToAnotherMerchant`).

## Merchant Management Part 3: documents and compliance (Go only)

Compliance owns the documents, what is asked for, the decisions, the cases and
the inspections. Express keeps no writer, route or job for them.

- **Merchant's records stay Merchant's.** Compliance suspends and lifts through
  `merchant.ApplyComplianceSuspension` / `LiftComplianceSuspension`, in its own
  transaction. It never writes `MerchantSuspension`, `OutletSuspension`,
  `MerchantAccount.status` or `Outlet.status`, and can only lift what it
  applied. Neither module imports the other's internals; `internal/app` wires
  them.
- **`Outlet.clearanceStatus` and `clearanceUpdatedAt`** are written by
  `compliance/internal/state` alone (`TestOnlyComplianceWritesClearance`), in
  the transaction that changed the document, waiver, inspection or requirement,
  and every five minutes for what time alone changes
  (`job:compliance-outlet-clearance`). The column default is
  `PENDING_DOCUMENTS`. The hold and recompute routes of Part 1 are gone.
- **Notifications.** Compliance inserts rows into `MerchantNotification` and
  `AdminNotification` in its own transactions (insert only; a
  reminder is sent once per step because the document row records the last
  one, and a coming requirement is announced once because Compliance reads back
  its own `COMPLIANCE_REQUIREMENT_CHANGED` rows). Express inserts its own and serves both
  inboxes. This ends when Notifications has an owner.

**Exception: Compliance reads and locks Merchant's rows directly.** The rule is
that another module's data is reached through its contract. These queries, all in
`compliance/internal/store/queries`, do not follow it:

| What | Where | Owner |
|---|---|---|
| `MerchantAccount` and `Outlet` read by id (`MerchantSubject`, `OutletSubject`, `OutletIDsOfMerchant`) and paged by the settlement job | `subjects.sql` | Merchant Management |
| `MerchantAccount` and `Outlet` rows locked: `LockMerchantSubject` and `LockOutletSubject` (`FOR UPDATE`), `ShareOutletMerchant` (`FOR KEY SHARE`) | `subjects.sql` | Merchant Management |
| Joins for names, filters and scope: `MerchantAccount`, `Outlet`, `MerchantType`, `OperatingFormat` | `cases.sql`, `documents.sql`, `inspections.sql`, `requirements.sql`, `shared.sql` | Merchant Management |
| `Country` and `City` (time zone, name, inspection policy, whether a city is in a country) | the same files | Geography |

- **Why the locks:** settling a subject reads its facts, documents and waivers,
  then writes its clearance, cases and suspension. Two settlements of one subject
  must run one after the other, always merchant before outlet, in the
  transaction that changed the document.
- **Why the joins:** the ERP's queues are filtered, sorted and paged by merchant,
  outlet and country in one query.
- **What is not excepted:** writes. The only columns of another module's table
  Compliance writes are its own two on `Outlet` (above). New needs go through
  the contract: which application an outlet was approved by
  (`merchant.OutletApproval`) and whom a requirement reaches
  (`merchant.CountReached`).
- **Ends:** with the first slice of Part 4, before Express's outlet readiness
  moves. Merchant then exports `SubjectForSettlement` (facts and lock in one
  call, taking the transaction) and Geography its country and city facts, and
  the first two rows go. The joins of the list queries go when Merchant offers a
  lookup by ids; a list sorted by merchant name is the one that needs a
  decision. Done when no query of Compliance names `MerchantAccount`, `Outlet`
  (except its own two columns), `Country` or `City`, held by a test. It was not
  done with the corrections to Part 3 because a changed lock path must be tested
  against a database, which that pass could not use.

**Express reads that stay until Part 4 or Finance's move:**

| Read | Used for |
|---|---|
| `GET /internal/v1/compliance/outlets/{outletId}/clearance` (`X-Internal-Secret`, never gateway-routed; client `apps/backend/src/lib/compliance`, fails closed) | An outlet's itemised verdict on the pages Express still serves |
| `Outlet.clearanceStatus`, `Outlet.adminStatus` | Selling and go-live filters |
| `OutletInspection` | The inspection status on those outlet pages |
| `MerchantComplianceCase` | The Compliance dot of Express's admin session |
| `DocumentTypeConfig` where the scope is `PAYOUT_ACCOUNT` | Finance: which proof a country asks for |
