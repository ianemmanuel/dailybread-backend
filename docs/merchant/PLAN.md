# Merchant & Outlet Management — plan and progress record

Status: **rev 2, approved. Part 1 closed 2026-12-22** (see *Part 1 closure*). **Parts 2 and 3 merged 2026-12-22 and 2026-12-23** (Go #59 and #60, DailyBread #92 and #93), not deployed (see their records). **Part 4 merged 2026-12-24** (Go #61, DailyBread #94), not deployed (see *Part 4 record*). **The implementation of Parts 1–4 is complete and merged; no part is deployed, and nothing is verified in production.** What is left before release: *Part 4 record*, *Outstanding*.
- After approval, Part 1 is implemented in one autonomous run.
- Parts 2–4 each start from their own go-ahead.

**Source of truth for the business model:** `DailyBread — Merchant & Outlet Management Architecture.pdf` (v1.0, 9 November 2026, in this folder; cited as "the architecture", §n). Two corrections (§A.1) and the membership decisions (§A.4) amend it. Where this plan and the architecture disagree, the architecture wins unless §A records the change.

This file is the permanent progress record: tick an item, and add its PR numbers, when it merges.

| Section | Contents |
|---|---|
| §A | What we are building, reconciled with the architecture |
| §B | What Express does today |
| §C | Gaps (`M-n`) |
| §D | The Go structure |
| §E | The checklists |
| §F | Order and interim states |
| §G | Decisions: those that need Emmanuel (`G-n`), and implementation decisions this plan takes (`I-n`) |

## Before any part

**Read:**
- the architecture PDF and this file;
- the workspace `CLAUDE.md`, `backend/CLAUDE.md` and `DailyBread/CLAUDE.md`;
- `docs/iam.md` and `docs/geography.md` in both repositories;
- Go ADR-0001, ADR-0002 §2.6 and ADR-0003 §5;
- product ADR-0004, ADR-0005 and ADR-0006;
- `docs/table-ownership.md` and `DailyBread/docs/architecture/PROGRESS.md`.

**Always:**
- **A schema change is one piece of work:**
  - edit `db/schema/schema.sql`;
  - write the Atlas migration;
  - edit `schema.prisma` and get a green `pnpm db:check`;
  - update Express;
  - open paired PRs, Go first.
- **A new Go-only table** goes into `TestGoIsTheSoleWriterOf` and into an Express write guard (pattern: `admin-identity-writes.guard.test.ts`).
- **Every Go write commits in one transaction:**
  - the row change, as a conditional update on `updatedAt` (409 on zero rows);
  - its `AuditLog` row;
  - its outbox event.

  Dispatch after commit. The pattern is `geography/internal/areas/writes.go`.
- **A new outbox topic** gets an acknowledging handler in the same slice.
- **Routes:**
  - an out-of-scope opaque id is **404**;
  - every route has an explicit policy;
  - the merchant comes from `iam.ActingMerchant(r)`, never from the client;
  - a route moving to Go gets a Caddy `@go` matcher by method and path, and the route-manifest snapshot is updated;
  - `/internal/*` is never routed.
- **Dev data** may be corrected or deleted: no production data-porting strategy is needed. Still ask before running a destructive operation on the dev volume.
- **No secret-shaped literals.** The repository is public.
- **Change control (architecture §11):** code that differs from the architecture is mapped (§B, §C) and corrected toward the architecture. It never redefines it. A change to the business model is recorded in §A and needs Emmanuel.

---

## A. Architecture summary

### A.1 Corrections to the architecture

1. **Country isolation** (strengthens §1.1, §2.1 and §10). A merchant account is bound to one country.
   - Operating in another country means onboarding again as a new merchant with a different email.
   - Merchant accounts in different countries are completely independent: no shared users, outlets, documents, balances, reporting or administration.
   - A **LegalEntity reference may be shared** (§2.2); nothing else is.
   - Consequences in this plan:
     - one active membership per login (A.4);
     - `MerchantAccount.businessEmail` stays globally unique;
     - no cross-country view in the Merchant Portal;
     - a LegalEntity shown in the ERP lists only the merchants inside the admin's scope.
2. **Source of truth** (replaces the sentence in §9). Not "PostgreSQL/Prisma remains the application source of truth", but **PostgreSQL, with schema managed by Atlas in the Go backend, is the application source of truth.**
   - Clerk remains the authentication and identity provider.
   - The ERP and the Merchant Portal never become a second source of truth (§8).

### A.2 Governing principles (§1)

1. A merchant is an independent business identity within one country's marketplace.
2. Merchant approval and outlet approval are separate processes.
3. **Approval, account status, operational readiness and trading availability are four different concepts.** Each has one representation, and none is inferred from another.
4. Compliance, financial and geographic restrictions are respected everywhere.
5. One authoritative owner per domain; other modules consume its contract or events.
6. Countries and regulatory environments differ by configuration, never by country-specific code.

### A.3 Domain model (§2)

| Concept | Rules | Lifecycle |
|---|---|---|
| **Merchant** (`MerchantAccount`) | A business or customer-facing brand in one country. It has its own account, profile and classifications, its own users and permissions, its own application history and its own lifecycle. It **needs at least one outlet to become operational**, but it may stay approved with no outlets indefinitely: no INACTIVE status, and no automatic suspension | ACTIVE ⇄ SUSPENDED; ACTIVE or SUSPENDED → **BANNED**. SUSPENDED means temporarily restricted by an authorised platform **or compliance** action. BANNED means permanently barred |
| **LegalEntity** | Optional reference to the real company or legal person. No parent hierarchy is required. Several independent merchants may reference one (across countries too, A.1). Sharing **never** merges accounts, outlets, operations, orders, balances or reporting. A problem with one merchant never automatically suspends related merchants: broader enforcement is an explicit compliance decision. The data must state the real legal facts. **No legal-entity document scope and no shared documents** | — |
| **Outlet** | A physical or operational location belonging to **exactly one** merchant. It has its own address and location, operating information and schedule, contact and presentation overrides, compliance and inspection records, service-area eligibility, readiness and availability. **No transfer through a profile edit**; any future transfer is a designed, audited process | PENDING_ACTIVATION → ACTIVE ⇄ SUSPENDED; PENDING_ACTIVATION, ACTIVE or SUSPENDED → **DECOMMISSIONED**. DECOMMISSIONED is not a daily closure. Orders, documents, financial records and audit are retained. **Reopening requires an authorised reassessment or a new registration** |
| **MerchantApplication**, **OutletApplication** | Separate application types on one review lifecycle (§4.3). Approving a merchant application creates the merchant account, **activated**. Approving an outlet application creates the outlet in PENDING_ACTIVATION, unless policy permits immediate activation | DRAFT → SUBMITTED → UNDER_REVIEW → APPROVED; UNDER_REVIEW → NEEDS_REVISION → SUBMITTED; SUBMITTED or UNDER_REVIEW → REJECTED; DRAFT or SUBMITTED → WITHDRAWN **where policy permits** |
| **Supporting records** (§2.5) | Merchant and outlet profiles; membership and permissions; document types, requirements and **requirement snapshots**; submissions, versions and verification history; inspections and outcomes; **readiness checks**; **schedules and availability overrides**; **audit events and relevant communications** | — |

### A.4 Membership (Emmanuel's approved decisions; final)

- **A merchant has members.** A solo merchant is a merchant with one MERCHANT_ADMIN member; there is no single-user implementation.
- **Clerk is identity only.** No Clerk Organizations. Membership, roles and permissions are owned by our database.
- **Member records:**
  - **merchant members:** merchant, the member's Clerk identity (how it is keyed: G-2), `role`, `status` **INVITED / ACTIVE / REMOVED**, `outletScope` **ALL / RESTRICTED**;
  - **member outlets:** many-to-many between restricted members and outlets;
  - **invitations:** email, role, outlet scope, token hash, expiry, invited by.

  Physical names follow the permanent naming rule: `"MerchantMember"`, `"MerchantMemberOutlet"`, `"MerchantInvitation"`, camelCase columns.
- **One active merchant membership per login**, enforced by a unique partial index. No merchant switcher.
- **Approving a merchant application makes the applicant MERCHANT_ADMIN.**
- **Fixed roles in code, mapped to permission codes. No custom roles:**

  | Role | Authority |
  |---|---|
  | MERCHANT_ADMIN | Merchant-wide administrator: full authority, including member management, profile and outlets (replaces the earlier OWNER and ADMIN, decision of 2026-12-20) |
  | OUTLET_MANAGER | Schedules, availability and orders for the outlets in scope |
  | STAFF | Orders, and marking items sold out or back, **one outlet at a time**, at the outlets in scope. **Amended 2026-12-27** by the product owner; in force since Menu & Catalogue Part 1 |

- **Rules:**
  - the last active MERCHANT_ADMIN cannot be removed or demoted;
  - a suspended or banned merchant locks out all members (the session still resolves, to show the state);
  - accepting an invitation needs a signed-in login with a verified email that matches the invitation;
  - every member and role change is audited;
  - restricted outlet access is enforced server-side (out of scope is 404).
- **What follows from one active membership per login:**
  - an invitation cannot be accepted by a login that has an active membership or a non-terminal application;
  - a login with an active membership cannot start a merchant application.
- **Outlets operate semi-independently:** each has its own schedule, availability, compliance and service area.
- **Deferred:** custom roles, SSO, a multi-merchant switcher.

### A.5 Profiles (§3)

| Information | Owner | Outlet behaviour | Today |
|---|---|---|---|
| Business type | Merchant | — | `MerchantType` (the ERP calls it "merchant categories") |
| **Business categories** (discovery) | Merchant | Overrides: inherit, add, exclude | **Does not exist** (G-6) |
| Cuisine | Merchant | Overrides: inherit, add, exclude | `Cuisine` (country-enabled) on the merchant profile |
| **Operating format** (how an outlet operates) | Outlet | — | **Does not exist** (G-6) |
| Operating hours | Outlet | Optional merchant defaults | `OutletOperatingHours` |
| Contact details | Merchant | Outlet overrides | Public contact on the profile, business contact on the account, phone and email on `Outlet` |
| Brand identity | Merchant | Optional outlet presentation overrides | Profile name, tagline, logo, cover |
| Address and location | Outlet | — | `Outlet` |

- Overrides are **explicit**: inherit, add or exclude. No merchant-level value silently applies to every outlet.
- **Public information is distinguishable from internal administrative and compliance information** in the model and in every projection.

### A.6 Onboarding and review (§4)

**Merchant onboarding:**
1. The applicant creates and submits an application. It holds no outlet.
2. It enters the merchant review queue.
3. Business information and documents are assessed.
4. The application is approved, sent back for revision, or rejected.
5. Approval creates the account, ACTIVE, with the applicant as MERCHANT_ADMIN.
6. The Portal opens and the merchant can register outlets.

**Outlet registration:**
- Only an **approved and eligible** merchant can submit; otherwise the application cannot enter the normal queue.
- There is a separate outlet queue.
- Outlet information, documents and **any required inspection** are assessed.
- The application is approved, sent back for revision, or rejected.
- Approval → PENDING_ACTIVATION while readiness requirements remain → ACTIVE once activation requirements are met.
- Additional outlets use the same process, and applications are reviewed independently and concurrently.

**Application rules:**
- Revision requests **identify the specific information or evidence** to correct.
- Resubmission preserves earlier submissions and decisions.
- Rejection is terminal for that application, subject to appeal. A new application is allowed under **anti-bypass controls**.

**Governance (§4.4):**
- separate ERP queues, review contexts and teams;
- one reusable engine;
- **manual assignment** (automatic assignment is deferred);
- one authorised reviewer approves a standard case;
- **high-risk or exceptional cases may require senior or second-person approval** (universal two-person approval is deferred);
- queue access ≠ approval permission;
- rejections need reasons;
- appeals go to an authorised reviewer, **preferably different** from the original decision-maker;
- **overrides need justification and audit, and cannot bypass legally mandatory requirements**;
- configurable SLAs: queue wait, reviewer processing, applicant revision wait, inspection time, total.

### A.7 Documents, verification, inspections (§5)

- **Scopes:** exactly MERCHANT and OUTLET. Each merchant provides its own documents.
- **Requirements vary by:**
  - country and relevant **jurisdiction** (G-7);
  - business type and **outlet operating format**;
  - scope, mandatory or optional;
  - validity and expiry;
  - **verification method** (manual by default; external and hybrid supported);
  - severity, grace, notifications and enforcement action;
  - effective dates.

  More specific jurisdictions supplement or override broader ones through an **explicit hierarchy**, which never accidentally drops a national requirement.
- **Snapshots:** the applicable requirements are frozen at submission. Configuration changes never silently alter an application in progress. An authorised admin may explicitly request re-evaluation.
- **Type, requirement and submission are separate concepts.**
  - Submission states: UPLOADED → PENDING_REVIEW → VERIFIED, plus REJECTED, EXPIRED and REPLACEMENT_PENDING.
  - Kept: versions, file references, submitter, timestamps, decisions, reviewers and reasons.
  - Files live in secure object storage; the database holds metadata, ownership, references, state and audit.
- **Expiry and enforcement are configurable per requirement:**
  - actions: warn, restrict new orders, **suspend the outlet**, **suspend the merchant**;
  - an outlet-level issue affects that outlet; a merchant-level issue may affect the merchant and its outlets;
  - a timely, complete replacement gets **limited** review protection, never indefinite;
  - non-expiring documents are supported;
  - **expiry is distinct from invalidity for another reason.**
- **Inspections:** a separate outlet-level activity with requirements, scheduling, **assignments, evidence, findings, notes** and outcomes. States: not required / required / scheduled / in progress / passed / failed.

### A.8 Readiness, activation, availability (§6–§7)

- **Approval ≠ able to take orders.** Readiness may include:
  - merchant eligibility;
  - complete outlet information;
  - compliance documents and required inspections;
  - an operational service zone;
  - order-operation readiness (menu or catalogue, pricing, order handling);
  - mandatory financial onboarding prerequisites.
- **Readiness is configurable by country, jurisdiction, business type and outlet format.**
- **Activation** is automatic for straightforward cases, or manual where policy requires review, an inspection or a compliance decision.
- **Finance confirms the financial prerequisites.** Payout eligibility is a separate financial decision and never by itself makes a compliant outlet inactive.
- **Zones:** an outlet may be registered and reviewed in a future zone, and cannot become operational until the zone is enabled.
- **Trading availability is separate from lifecycle.** It is computed from:
  - the schedule;
  - the merchant-controlled mode: **AUTO** (the default; follows the schedule), **FORCE_OPEN**, **FORCE_CLOSED**;
  - higher-priority platform, compliance and geographic restrictions.

  The Portal may show one open/closed control while the backend keeps the distinction.
- **Overrides:**
  - force-open expires at the next scheduled close, and force-closed at the next scheduled open;
  - a longer **explicitly defined** period is allowed within platform policy;
  - returning to AUTO restores the schedule;
  - an override cannot bypass a merchant or outlet suspension, a compliance restriction, a non-operational zone or another mandatory restriction.
- Hours, capacity, stock, staffing or a merchant's pause are **not lifecycle changes**.
- **Effective order acceptance is derived, never a manually editable status.** Orders check operational eligibility **and** current availability.

### A.9 Ownership (§8), events and audit (§9)

| Module | Owns | Go | Today |
|---|---|---|---|
| Merchant Management | Merchant and outlet identity, profiles, applications, review orchestration, lifecycle, readiness coordination (and availability, as part of the outlet) | `merchant` | Go (Parts 1–4) |
| Compliance & Risk | Requirement policies, verification, inspection outcomes, compliance state, enforcement decisions | `compliance` | Go (Part 3) |
| Financial Management | Financial onboarding, financial accounts, balances, settlement, payout eligibility | `finance` (TEMPORARY read copy) | Express, inside the merchant and admin modules |
| Geography | Countries, cities, regions, service areas, zones and their operational status. Here: Country → MarketplaceArea → OperationalZone, plus City and GeographicRestriction (Go ADR-0003). **Reused; no parallel hierarchy** | `geography` | Go |
| Orders & Checkout | Order and catalogue workflows; consumes eligibility and availability. In this codebase the catalogue (Dish, Listing) is the **Meals** module; Orders has no model yet | `meals` / — | Express (meals) |
| Delivery, Subscriptions & Meal Plans, Customer | Consume eligibility and availability; discovery | — | Express |
| ERP, Merchant Portal, Customer App | Interfaces, never sources of truth | — | Turborepo |
| Notifications | Delivery of configured notifications | — | Express |
| IAM (repository module) | Merchant-user identity: Clerk link, person-level state | `iam` | Go |

- **Merchant Management never invents compliance or financial decisions.** It consumes them when deciding readiness and eligibility.
- **Events (transport = the outbox; naming follows Geography):**
  - merchant approved, suspended, banned;
  - outlet approved, activated, suspended, decommissioned;
  - availability changed;
  - compliance restriction changed;
  - zone operational changed (exists: `geography.operational_zone.changed`);
  - financial readiness changed (Finance; Express until Finance moves).
- **Audit:** submissions, assignments, decisions, document changes, verification, inspections, appeals, overrides, lifecycle changes, **access to sensitive documents**. Other modules never keep competing lifecycle statuses.

### A.10 Deferred (§10)

- a cross-country account hub;
- legal-entity documents and shared documents;
- automatic reviewer assignment;
- universal two-person approval;
- automatic suspension for having no outlets;
- a CLOSED lifecycle status;
- a second geography hierarchy;
- country code branches;
- custom roles, SSO and a merchant switcher (A.4).

### A.11 Go conventions this work follows

- **Module layout:** the root package is contract and wiring only (`TestModuleRootIsContractOnly`); the implementation lives in `internal/`.
- **Interfaces:** declared by the consumer, implemented by the owner, wired in `internal/app`.
- **SQL:** sqlc in `internal/store/queries`; quoted PascalCase tables, camelCase columns, `TEXT` ids, `TIMESTAMP(3)`; every UPDATE sets `updatedAt`.
- **Writes:** optimistic lock on `updatedAt`; audit and outbox in the same transaction; idempotent handlers.
- **Admin routes:** `iam.Permission(...)` plus country/market scope, with 404 out of scope.
- **Merchant routes:** `iam.ActingMerchant(r)` plus this plan's permission policies.
- **Errors:** the `httpx` error envelope.
- **Ported routes** keep their Express path and response shape.
- **Dependencies:** `go.mod` holds `pgx` only; new platform code uses the standard library (I-2).

### A.12 Reconciliation with the architecture (section by section)

| Architecture | Where this plan covers it | Notes |
|---|---|---|
| §1 Principles | A.2 | — |
| §2.1 Merchant | A.3; items 1.1, 1.6; 4.1 (operational needs ≥1 operational outlet) | Express bans are reversible and person-level (M-4) |
| §2.2 LegalEntity | A.3; items 1.1, 1.6, 2.3 | Rev 1 wrongly deferred it. Express's per-country unique registration and tax numbers contradict "several merchants may share one" (M-49) |
| §2.3 Outlet | A.3; items 1.1, 1.8, 2.5 | Includes no-transfer, retention, and reopening by reassessment or new registration |
| §2.4 Applications | A.6; Part 2 | — |
| §2.5 Supporting records | §D tables | Communications: G-1(c) |
| §3 Profiles | A.5; items 1.7, 1.9 | Business categories and operating format are missing today (G-6) |
| §4.1–4.3 Workflows and states | A.6; items 2.3–2.6 | Itemised revision requests; WITHDRAWN by policy |
| §4.4 Governance | A.6; items 2.1, 2.2, 2.6, 2.7 | High-risk criteria and anti-bypass rules: G-8 |
| §5.1–5.3 Documents | A.7; items 3.1–3.4 | Jurisdiction: G-7 |
| §5.4 Expiry and enforcement | A.7; item 3.5 | Compliance can suspend outlets and merchants; Merchant applies the lifecycle change (I-4) |
| §5.5 Inspections | A.7; item 3.6 | — |
| §6 Readiness and activation | A.8; items 1.8 (interim manual activation), 4.1–4.5 | — |
| §7 Availability | A.8; items 4.6–4.9 | Express publish, deactivate and the 7-day closure are replaced (I-8) |
| §8 Ownership | A.9, §D | — |
| §9 Events and audit | A.9; items 1.4, 2.x, 3.x, 4.x | Source-of-truth sentence corrected (A.1) |
| §10 Deferred | A.10 | — |
| §11 Change control | "Before any part" | — |

---

## B. Inventory of existing behaviour

Paths are short forms:
- `m/` = `apps/backend/src/modules/merchant/services/`;
- `a/` = `apps/backend/src/modules/admin/services/`;
- `c/` = `apps/backend/src/modules/customer/services/`;
- `jobs/` = `apps/backend/src/jobs/merchant/`.

P1–P4 = the Part that does it.

**Identity and access**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Merchant session `/auth/session` | Already Go: `merchant/internal/session` | Lifecycle from `MerchantAccount.userId`, then the application; go-live status | `merchant/internal/session` | Port with improvements (P1): through membership; adds role, permissions and outlet scope |
| Merchant request context | `middlewares/loadMerchantContext.ts`, `helpers/auth/merchantAuth.ts` | One login = one account (`userId @unique`). States NOT_STARTED…BANNED. Every login has full authority | IAM `TenantResolver`, implemented by `merchant/internal/access` | Replace (P1). Express's copy reads `MerchantMember` until its last merchant route moves |
| `TenantResolver` / `ActingMerchant` | Go `iam/internal/realms/merchant`, `merchant/internal/store/tenants.go` | Always `{OWNER, all outlets}` (Part 1 renames the role MERCHANT_ADMIN) | `merchant/internal/access` | Replace (P1). The IAM interface was built for this (ADR-0002 §2.6) |
| `StaffRole` enum | `schema.prisma` | Unused | — | Retire (P1) |
| Merchant ban | `a/admin.merchant.service.ts` `banMerchant` / `unbanMerchant`; `ClerkMerchantStateService` | Sets `MerchantUser.isBanned` and `isActive=false`; soft-deletes payout accounts; best-effort Clerk ban; **reversible** | `merchant/internal/merchants` (merchant status BANNED, terminal) | Replace (P1); person and Finance consequences: G-4, G-5 |

**Applications and review**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Merchant application (merchant side) | `m/merchant.application.service.ts` | One application per login, ever; no withdraw. Create checks neither country onboarding readiness nor merchant-type enablement. Editing a NEEDS_REVISION application resets it to DRAFT and clears the notes. Change-scope hard-deletes documents. No legal-entity capture | `merchant/internal/applications` | Replace (P2) |
| Application queue and decisions (ERP) | `a/admin.merchant.service.ts` | List, export, get, review, approve (REVIEW+APPROVE), reject, needs-revision, claim, reassign, escalate, eligible reviewers. 403 out of scope. Unconditional writes; audit outside the transaction. Approval creates the account and moves documents, with no profile and no member. Reject increments `revisionCount` | `merchant/internal/review` + `applications` | Replace (P2) |
| Reviewer caseload | Go: `iam.ReviewerCaseload` | Open merchant applications per reviewer | Same | Port with improvements (P2): include outlet applications |
| Appeals | `a/admin.merchant.appeal.service.ts` | Logged by an admin only. Subjects APPLICATION_REJECTION / ACCOUNT_SUSPENSION / ACCOUNT_BAN | `merchant/internal/review` | Replace (P2); ban appeals: G-4 |
| Outlet application | — | None: outlets are live on creation | `merchant/internal/applications` | New implementation (P2) |

**Merchant identity and lifecycle**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Suspend / reinstate | `a/admin.merchant.service.ts` | Unconditional write. Deactivates every payout account (Finance's table); reinstate leaves them off. `suspensionUntil` is stored and never lifted. Audit outside the transaction | `merchant/internal/merchants` | Port with improvements (P1): suspension records (I-4); Finance: G-5 |
| Account list, get, export (ERP) | `a/admin.merchant.service.ts` | 403 out of scope | `merchant/internal/merchants` | Port with improvements (P1): 404; members and legal entity on the detail page |
| Legal identity | Columns on `MerchantAccount`; `@@unique([companyRegNumber, countryId])`, `@@unique([taxRegistrationNumber, countryId])` | Per account; **two brands of one company in a country collide** | `merchant/internal/merchants` (LegalEntity) | Replace (P1) |
| Commission rate and history | `a/admin.merchant.commission.service.ts` | Writes `MerchantAccount.commissionRateBps` and the history table | Finance | Investigate further: Finance's, outside Parts 1–4; interim exception G-1 |
| Payout accounts, verification, hold | `m/merchant.payout.service.ts`, `a/admin.merchant.payout.service.ts` | Finance data inside the merchant module; writes `MerchantAccount.payoutHold*` | Finance | Investigate further: as the row above; Part 4 reads prerequisites through an interface |

**Profiles**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Merchant profile get / put | `m/merchant.profile.service.ts`, `lib/moderation/*` | Text screen (bad-words, impersonation, duplicate name in the country) sets FLAGGED. Tags replaced wholesale. Media keys checked as the merchant's own. Orphaned media deleted best-effort. No audit, no lock | `merchant/internal/profiles`, `internal/moderation` | Port with improvements (P1) |
| Profile media | `m/merchant.profile.service.ts`, `lib/r2` | R2 presigned PUT and delete | `platform/objectstore` (I-2) | Port as-is (P1) |
| Publish / unpublish, merchant go-live | `m/merchant.profile.service.ts` (Go ports the read in its session) | `canGoLive` = a verified payout account + a clear profile + one selling outlet. `isPublished` is a **manually editable acceptance switch** | P1 `profiles`; P4 `readiness`, `availability` | Port as-is (P1), then Replace (P4, I-8) |
| Profile moderation (ERP) | `a/admin.merchantProfile.service.ts` | List, export, get, approve, reject | `merchant/internal/profiles` | Port with improvements (P1) |
| Stale-flag notices | `jobs/merchant-ops-notifications.job.ts` | Writes `MerchantProfile.staleNotifiedAt` | — | Investigate further: interim exception G-1 |
| Food tags | `m/merchant.profile.service.ts` | Country-enabled cuisines and dietary tags | `profiles`, through the meals contract | Port as-is (P1) |
| Business categories, operating format | — | Missing | `profiles`, `outlets` | New implementation (P1), G-6 |
| Outlet profile overrides | — | The outlet has its own name, phone and email; nothing is inherited; public versus internal is unmarked | `profiles` | New implementation (P1) |

**Outlets**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Create outlet | `m/merchant.outlet.service.ts` `createOutlet` | Merchant ACTIVE; city in the merchant's country; Go registration eligibility; radius; clearance from CRITICAL documents; moderation flags; first outlet is main; **live immediately**; no audit | `merchant/internal/outlets` | Port with improvements (P1, interim ACTIVE, §F); Replace (P2) |
| Update outlet | `updateOutlet` | Blocked while suspended or banned. A pin move re-asks Geography. Re-flags. No audit or lock (`Outlet` has no `updatedAt`). `merchantId` is not writable through the API | `outlets` | Port with improvements (P1) |
| List, get, cities | `merchant.outlet.service.ts` | Every outlet of the account | `outlets` | Port with improvements (P1): filtered by outlet scope |
| Deactivate / reactivate | `merchantDisabledAt` | Indefinite, reversible merchant pause | P1 as-is; P4 `availability` | Port as-is (P1) as availability, not lifecycle; Replace (P4) |
| Close temporarily / reopen | `temporarilyClosedUntil`, `lib/outlet/temporaryClosure.ts` | At most 7 days | P1 as-is; P4 `availability` | Port as-is (P1); Replace (P4) with FORCE_CLOSED |
| Set primary | `isMainOutlet` | One main outlet | `outlets` | Port as-is (P1) |
| Operating hours | `PUT /outlets/:id/operating-hours` | Replaces the open-ended week; one window per day; overnight allowed | P1 as-is; P4 `availability` | Port as-is (P1); Replace (P4) |
| Outlet moderation (ERP) | `a/admin.outlet.service.ts` approve / reject | `reviewStatus`: content moderation, not lifecycle | `outlets` | Port with improvements (P1) |
| Suspend / reinstate / ban / unban (ERP) | `a/admin.outlet.service.ts` | `adminStatus`; ban is reversible; `adminSuspendUntil` is never lifted | `outlets` | Replace (P1): suspension records; ban → decommission; unban → reassessment (I-6) |
| List, get, export (ERP) | `a/admin.outlet.service.ts` | Embeds go-live and meal-plan readiness | `outlets` | Port with improvements (P1) |
| Decommission | — | `deletedAt` is never set; `Meal` and `MealPlan` cascade on Outlet delete | `outlets` | New implementation (P1) |
| Activation | — | None | `outlets` | New implementation (P1 manual and interim; P4 configurable and automatic) |
| Outlet reads for Geography | Go `merchant/internal/store/outlets.go` | Locations, counts by city, status counts | Same | Port with improvements (P1): new status |

**Documents and compliance**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Document types (ERP) | `a/admin.documentType.service.ts` | Scopes MERCHANT / OUTLET / CITY; per country with an optional city; merchant-type allowlist; severity, grace, `enforcedFrom`; no format, method or overridability | `compliance/internal/requirements` | Replace (P3) |
| CITY scope and `OutletDocumentInheritance` | `admin.documentType.*` | Configurable but dead (nothing writes an inheritance row); contradicts §5.1 | — | Retire (P3) |
| Application documents | `m/merchant.document.service.ts` | Requirements resolved live, with no snapshot | `compliance/internal/documents` | Replace (P3) |
| Account documents | `m/merchant.accountDocument.service.ts` | Status, presign, upsert | `compliance/internal/documents` | Replace (P3) |
| Outlet documents and clearance | `m/merchant.outletDocument.service.ts`, `a/admin.outletDocument.service.ts` | Clearance from CRITICAL documents; approving a document auto-reinstates SUSPENDED_COMPLIANCE. Writes `Outlet` | `compliance` | Replace (P3); interim G-1(b) |
| Verification (ERP) | `a/admin.merchant.service.ts`, `a/admin.outletDocument.service.ts` | Manual; signed URLs not audited | `compliance/internal/documents` | Replace (P3) |
| Expiry and enforcement jobs | `jobs/document-expiry.job.ts`, `jobs/outlet-compliance.job.ts`, `jobs/compliance-case-sync.job.ts` | Reminders 60/30/14/7/3/1 days. A CRITICAL outlet document past grace auto-suspends the outlet. Case sync | `compliance/internal/enforcement` | Replace (P3) |
| Cases, waivers, notices | `a/admin.merchant.compliance*.service.ts` | Claim, escalate, reassign, waive, revoke, notify | `compliance` | Replace (P3) |
| Inspections | `a/admin.outletInspection.service.ts`; `Country.outletInspectionPolicy` | SCHEDULED / IN_PROGRESS / PASSED / FAILED / WAIVED / CANCELLED; photos | `compliance/internal/inspections` | Replace (P3) |

**Readiness and availability**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Outlet go-live status | `getOutletGoLiveStatus` | Blockers. `isAcceptingOrders` = cleared and published. **Ignores hours** | `merchant/internal/readiness` | Port as-is (P1, as interim activation readiness); Replace (P4) |
| Meal-plan readiness | `getOutletMealPlanReadiness` | Cleared + the Go `mealPlans` capability + inspection per country policy | `readiness` | Replace (P4) |
| Sellable outlets | `c/customer.visibility.ts` `sellableOutletWhere` | A SQL copy of go-live, plus merchant ACTIVE, published, and one sellable meal | Merchant contract | Replace (P4) |
| Open-at check | `c/customer.discovery.ts` `isOpenAt` (cart, storefront, discovery) | **No hours = open**; area timezone | `merchant/internal/availability` | Replace (P4) |

**Elsewhere**

| Existing feature | Express location | Current behaviour | Go destination | Action |
|---|---|---|---|---|
| Notifications | `MerchantNotification` / `AdminNotification` inserts in about ten services; `lib/email/mailer.ts` | Email plus inbox rows, fire-and-forget | Notifications | Investigate further: G-1(c), I-3 |
| KPIs | `admin/kpi` | Reads status columns | Express | Port as-is: queries updated in P1 |
| Merchant types | `a/admin.merchantType.service.ts`, `meta` | CRUD, adoption, stats | — | Investigate further: outside Parts 1–4 |
| C2 and C14 country insights | `admin.country.*` | Stay in Express (`docs/backlog/merchant-migration.md`); scope leak | — | Investigate further (backlog) |
| Discounts, menu | `m/` discounts; `modules/meals` | Marketing's and Meals' | — | Investigate further: outside Parts 1–4; permission gates in P1 |

---

## C. Gap analysis

**Missing domain models**
- **M-1** No membership (`userId @unique`); `StaffRole` is unused.
- **M-2** No OutletApplication.
- **M-3** No outlet lifecycle. State is spread across:
  - `adminStatus`, `merchantDisabledAt`, `deletedAt` (never set);
  - `reviewStatus` (moderation), `clearanceStatus` (compliance), `temporarilyClosedUntil` (availability).

  There is no PENDING_ACTIVATION, DECOMMISSIONED or activation.
- **M-4** BANNED is a person flag (`MerchantUser.isBanned`), not a merchant status, and it is reversible.
- **M-5** No WITHDRAWN, no revision history and no itemised revision requests. A rejected applicant can never apply again.
- **M-6** No outlet profile overrides, no public/internal marking, **no business categories, no operating format**.
- **M-7** No LegalEntity.
- **M-8** Documents:
  - no snapshot or hierarchy;
  - no REPLACEMENT_PENDING;
  - no verification method;
  - no notion of a legally mandatory (non-overridable) requirement;
  - expiry is not distinguished from invalidity;
  - inspection states differ (WAIVED and CANCELLED; no assignments or findings).
- **M-9** No schedule-plus-mode model: no FORCE_OPEN, a 7-day closure cap, no boundary expiry, no merchant default hours.
- **M-10** No readiness model; activation is implicit.
- **M-11** No SLAs, no outlet queue, no senior or second approval, no appeal-reviewer preference, no justified overrides.

**Incorrect ownership boundaries**
- **M-12** Merchant suspend and ban write Finance's `MerchantPayoutAccount`.
- **M-13** Finance data (payout accounts, holds, commission) lives in the merchant module and on `MerchantAccount`.
- **M-14** Compliance cases, waivers, inspections and verification live in the merchant and admin modules.
- **M-15** Compliance code writes the outlet's lifecycle columns itself.
  - Under the architecture, Compliance **decides** enforcement (including suspending an outlet or merchant), and Merchant Management **applies** the lifecycle change.
  - Restricting new orders is a separate compliance restriction, consumed by availability.
- **M-16** Customer code re-implements go-live and hours rules in SQL and in three services. That is a competing version (§9).
- **M-17** `MerchantProfile`, `MerchantAccount` and `Outlet` each have several Express writers (G-1).

**Behaviour that differs from the architecture**
- **M-18** Outlets go live on creation (§2.4, §4.2).
- **M-19** Go-live ignores hours; no hours means open; `isPublished` is a manual acceptance status (§7).
- **M-20** Merchant and outlet bans are reversible (§2.1); an outlet ban is not a lifecycle state at all (§2.3).
- **M-21** Timed suspensions are never lifted.
- **M-22** No check of country onboarding readiness or merchant-type enablement at application.
- **M-23** Editing a NEEDS_REVISION application returns it to DRAFT and drops the notes.
- **M-24** Reject increments `revisionCount`.
- **M-25** A merchant ban bans the person's Clerk user.
- **M-49** Unique `(companyRegNumber, countryId)` and `(taxRegistrationNumber, countryId)` forbid two merchants sharing a legal entity in a country (§2.2).

**Missing authorization**
- **M-26** 403 `SCOPE_FORBIDDEN` where the rule is 404.
- **M-27** No merchant roles or permissions.
- **M-28** No outlet-level enforcement.

**Missing audit**
- **M-29** Express audit is outside the transaction.
- **M-30** No audit of merchant outlet, profile, hours and closure writes.
- **M-31** `AuditLog`'s only actor is `adminUserId` (FK `AdminUser`). `AuditLogArchive.adminUserId` is NOT NULL while `AuditLog.adminUserId` is nullable: check the archive job.
- **M-32** Sensitive-document access is not audited.

**Missing events and contracts**
- **M-33** No merchant or outlet events.
- **M-34** One outbox handler per topic: a second Go consumer needs fan-out first. Readiness and availability are derived on read, so Parts 1–4 need no Merchant handler for Geography's topics.
- **M-35** No contracts for Customer, Delivery, Meal plans or Orders (no `Order` model yet).
- **M-36** Express imports the merchant barrel across modules.

**Missing database constraints**
- **M-37** `Outlet` has no `updatedAt`.
- **M-38** Unconditional status writes.
- **M-39** No `UNIQUE("id","merchantId")` on `Outlet` for composite FKs.
- **M-40** `MerchantStatus` lacks BANNED.
- **M-41** `Meal` and `MealPlan` cascade on Outlet delete: decommissioning must never delete.
- **M-42** Hours replaced by delete and recreate, with no history.

**Missing tests**
- **M-43** Needed:
  - database tests for every write;
  - concurrency tests (last MERCHANT_ADMIN, invitation tokens, transitions);
  - isolation-matrix rows;
  - archtest and guard entries;
  - pure-function tables (permissions, effective profile, readiness, availability, requirement hierarchy).

**Migration and data-porting concerns**
- **M-44** Dev data needs backfills: a MERCHANT_ADMIN member per `MerchantAccount.userId`; LegalEntity rows from account legal fields; outlet status from the old fields (I-6).
- **M-45** Express merchant routes that remain need a membership-aware context and permission gates.
- **M-46** Go has no object storage (I-2) and no mailer (I-3).
- **M-47** `PROGRESS.md` said geography slice 13 is unmerged, but `main` has #57 and #90 (corrected 2026-12-24). The dev database is stopped, so `20261219120000` is unverified (item 1.0).
- **M-48** Part 2 approves outlets into PENDING_ACTIVATION before Part 4 builds readiness. Part 1 therefore builds the activation transition with an interim readiness check (§F).

---

## D. Proposed Go module structure

```
internal/modules/merchant/
  merchant.go          contract + wiring; implements iam.TenantResolver,
                       iam.MerchantSessions, iam.MerchantNavFlags,
                       iam.ReviewerCaseload and Geography's MerchantCountries /
                       OutletLocations / CityOutlets; topics and payloads
  internal/
    store/             sqlc; the write transaction helper (lock, audit, outbox)
    access/            roles, permission codes, the fixed role→permission table,
                       TenantResolver over MerchantMember, policies
                       Permission(p) and OutletPermission(p)
    members/           members, invitations (P1)
    merchants/         account identity, LegalEntity, lifecycle, suspensions,
                       ERP reads (P1)
    profiles/          merchant profile, business categories, cuisines, outlet
                       overrides, pure Effective(), public/internal projections,
                       ERP moderation (P1)
    moderation/        text screening ported from lib/moderation (P1)
    outlets/           outlet identity, operating format, lifecycle,
                       suspensions, decommission, activation (P1)
    session/           existing; rewritten over membership (P1)
    applications/      MerchantApplication, OutletApplication, reassessment (P2)
    review/            the review engine (P2)
    readiness/         configurable checks and the activation reconciler (P4;
                       the P1 interim check lives here)
    availability/      schedules, overrides, pure Effective() (P4)

internal/modules/compliance/   requirements/ documents/ inspections/
                               enforcement/ (P3)
internal/modules/finance/      FinancialPrerequisites(merchantID), read-only,
                               TEMPORARY (P4)
internal/platform/objectstore/ presigned PUT/GET/DELETE (I-2) (P1)
internal/platform/mail/        SMTP, log-only when unset (I-3) (P1)
```

**Contracts (declared by the consumer, wired in `internal/app`):**

| Consumer → owner | Interface | Part |
|---|---|---|
| IAM → Merchant | `TenantResolver`, `MerchantSessions` (exist; new implementation) | P1 |
| Geography → Merchant | `MerchantCountries`, `OutletLocations`, `CityOutlets` (exist; exclude DECOMMISSIONED) | P1 |
| Merchant → Geography | `RegistrationEligibility`, `PointPolicy` (exist; in-process) | P1, P4 |
| Merchant → IAM | a verified-email lookup for invitation acceptance (`clerkapi` behind an IAM contract) | P1 |
| Merchant → Meals | country-enabled cuisines (P1); catalogue readiness (P4) | P1, P4 |
| Merchant → Compliance | `ApplicationRequirements`, `FreezeRequirements`, `ApplicationApproved`, `OutletClearance`, `OutletInspectionValid`, `ComplianceState` (`compliance.go`) | P2, P3 |
| Compliance → Merchant | `ApplySuspension` / `LiftSuspension` (source COMPLIANCE) (I-4) | P3 |
| Merchant → Finance | `FinancialPrerequisites` | P4 |
| Customer, Delivery, Meal plans, Orders → Merchant | `OutletTrading(ids, at)`: operational eligibility + effective availability; `SellableOutlets(market, at)` | P4 |

**Routes:**

| Prefix | Audience | Policy |
|---|---|---|
| `/api/merchant/v1/…` | Merchant realm | `NotBanned()` + `access.Permission(...)`, ported paths unchanged |
| `/api/admin/v1/merchants/…`, `/api/admin/v1/outlets/…`, `/api/admin/v1/legal-entities/…` | Admin realm | Existing admin permission codes plus scope; new codes only for new capabilities |
| `/internal/v1/merchant/…` | — | None (G-1) |

**Tables:**

| Table | Owner | Writer |
|---|---|---|
| `MerchantMember`, `MerchantMemberOutlet`, `MerchantInvitation` (+ `MerchantInvitationOutlet`) | Merchant | Go only (P1) |
| `LegalEntity`; `MerchantSuspension`, `OutletSuspension`; `BusinessCategory` (+ country enablement, merchant and outlet links); `OperatingFormat` (+ country enablement); `OutletProfile` (+ override joins) | Merchant | Go only (P1) |
| `MerchantAccount` | Merchant | Go (P1), except Finance's columns, and the INSERT until 2.4 (G-1(a)) |
| `MerchantProfile` + tag joins | Merchant | Go (P1), except `staleNotifiedAt` (G-1(a)) |
| `Outlet`, `OutletOperatingHours` | Merchant | Go (P1), except the interim compliance columns until 3.7 (G-1(b)) |
| Application, review, appeal and SLA tables | Merchant | Go only (P2) |
| Requirement, snapshot, submission, inspection, enforcement, case and waiver tables | Compliance | Go only (P3) |
| Schedule, override and readiness-policy tables | Merchant | Go only (P4) |

---

## E. Checklists

Every item is **pending**. Each lists the packages it touches (**Packages**), what must exist first (**Depends**) and how it is verified (**Verify**).

**Done for every item means:**
- `task check` and the DailyBread tests pass;
- `pnpm check-types` and `pnpm db:check` pass;
- gitleaks is clean;
- `docs/table-ownership.md` is updated where a writer changes;
- `PROGRESS.md` and this file are updated.

### Part 1 — Foundation

**Status (closed 2026-12-22; developed on the `merchant-part-1` branches).** `[x]` done, `[~]` partly done (the gap is named in *Part 1 record* below), `[ ]` not started.

#### Part 1 record

**Built (Go backend).**

| Item | What |
|---|---|
| 1.1 | Migration `20261220182650_merchant_foundation`, every table of 1.1 including the profile tables (no writer yet), the backfill (MERCHANT_ADMIN member per account owner, LegalEntity per account with legal details, `Outlet.status` from the old columns), `AuditLog.merchantUserId`; DailyBread `schema.prisma` |
| 1.2 | `internal/access`: the fixed role → permission table (MERCHANT_ADMIN, OUTLET_MANAGER, STAFF; fixture `testdata/permissions.json`), the TenantResolver over ACTIVE membership, `Permission` / `OutletPermission` (404 outside scope), a suspended or banned merchant refused everywhere but the session (`StoreStatus`: an ended timed suspension is over at once). Session adds `membership {role, permissions, outletScope, outletIds}` |
| 1.4 | `store.Write`: mutation, `AuditLog` row (merchant-user or admin actor) and outbox message in one transaction; topics `merchant.merchant.changed`, `merchant.outlet.changed`, `merchant.member.changed`, acknowledged by a logging handler until a consumer exists |
| 1.5 | `internal/members`: list, invite (IAM verified-email contract, `platform/mail`, SMTP_* / MERCHANT_APP_URL), resend, revoke, preview, accept, change role, change outlet scope, remove, leave. The last ACTIVE MERCHANT_ADMIN cannot be removed, demoted or leave (409 `LAST_MERCHANT_ADMIN`; every membership change locks the `MerchantAccount` row first) |
| 1.6 | `internal/merchants`: suspend (PLATFORM record, optional end), reinstate (PLATFORM only; a COMPLIANCE record keeps it SUSPENDED: 409 `COMPLIANCE_SUSPENSION_OPEN`), ban (terminal, closes open records), unban (409 `BAN_IS_TERMINAL`); status derived from open records; the per-minute expiry job (`job:merchant-suspension-expiry`, advisory lock) chained with outlets. LegalEntity create, link (same jurisdiction), unlink, get (only in-scope merchants listed). New admin permission `merchants:legal_entities:manage` (catalog synced) |
| 1.8 | `internal/outlets`: suspend, reinstate, decommission (`ban` is its alias; terminal; never deletes; `isMainOutlet` cleared), unban (409 `DECOMMISSION_IS_TERMINAL`), manual activation PENDING_ACTIVATION → ACTIVE refused with the interim readiness blockers and Geography's ordering verdict (`geography.CapabilityOrdering` through `PointPolicy`). Country-wide admin scope only (MARKET → 404). Geography's outlet reads exclude DECOMMISSIONED |
| 1.10 | Gateway matchers `@goMerchantTeam`, `@goMerchantLifecycle` (`deploy/local/Caddyfile`, validated with `caddy validate`, every moved path probed to Go, neighbours still Express); writer archtest entries; `table-ownership.md` rows and the column split |

**Built (DailyBread).** Express resolves the merchant from ACTIVE membership (`loadMerchantContext`; an applicant with no membership row at all for its approved account is its MERCHANT_ADMIN until Go reconciles it); role gates on every merchant route it still serves (`requireMerchantPermission`, `requireOutletPermission` 404, outlet lists filtered by scope), the permission table copied from the Go fixture and held equal by `TestFixtureIsTheTable`; the eight Express lifecycle routes and their services removed (route manifest updated); every sellable-outlet reader (customer visibility, KPIs, finance city counts, go-live, profile counts) requires `Outlet.status` ACTIVE; banned counts read `MerchantAccount.status`; the compliance job writes only the `adminStatus` marker; Express-created outlets start PENDING_ACTIVATION (the interim ACTIVE is removed; Go's manual activation is the way live). ERP: terminal ban (no Unban), outlet Activate / Suspend / Reinstate / Decommission on `Outlet.status`, new proxies. Guard test: Express never writes the Go-only merchant tables.

**Completed in the completion pass (2026-12-21).**
- **1.9 Outlet profile overrides (Go):** `internal/profiles`: pure `Resolve` (inherit / ADD / EXCLUDE; a stale override changes nothing), `Source`, a `PublicView` with no override or source field (reflection test). `GET`/`PUT /api/merchant/v1/outlets/{outletId}/profile` (`outlets.read` / `outlets.profile.manage`, out-of-scope or another merchant's outlet is 404, decommissioned outlets 403 `OUTLET_DECOMMISSIONED`), ERP read `GET /api/admin/v1/merchants/outlets/{outletId}/profile` (country-wide scope). Optimistic lock on `updatedAt` (409 `VERSION_CONFLICT`), media keys must be the merchant's own, additions must be ACTIVE and enabled in the country and new to the merchant, exclusions must be on it; audit `outlet.profile_changed` and `merchant.outlet.changed` in the write's transaction. Gateway matcher `@goOutletProfile`. **Not built:** the dashboard and ERP editing screens (the API is complete).
- **1.6 ERP account directory (Go):** list, export (CSV, 5000 rows) and one account on Express's paths and shapes, MARKET and out-of-scope 404 (out of scope was Express 403 `SCOPE_FORBIDDEN`: a declared change, the workspace invariant). Documents, payout accounts, compliance issues and duplicate flags are Compliance's and Finance's data, so they stay in Express at `GET /accounts/:id/operations`; the ERP page merges the two. New admin permission key `merchants:accounts:export` (already in the catalog). Matcher `@goMerchantDirectory`.
- **1.3 Role-aware navigation:** the dashboard filters links by the session's `membership.permissions` and pages call `requirePermission` (server-side refusal stays in Express and Go). **1.5 Team page and invitation acceptance** in the dashboard.
- **OUTLET_MANAGER regression (fixed):** Express's `/menu` required `menu.manage` for every write, so a manager could not 86 a dish. The two availability routes moved to their own router gated by the narrow, already-held `listings.availability.manage`; a restricted manager's meal toggle is narrowed to their outlets (404 otherwise), the modifier-option toggle is merchant-wide so it needs ALL scope. `menu.manage` is not granted; the Go table, the Express mirror and the equality test are unchanged because the permission already existed. Tests: `menuAvailability.gate.test.ts`, `menu.availability.test.ts`.
- **Outlet creation:** the interim ACTIVE is removed; a new outlet is PENDING_ACTIVATION and goes live only through Go's activation (readiness blockers and Geography's ordering verdict).
- **Harness:** `session-diff` excuses exactly the merchant session's `membership` (once in Go, never in Express, the approved shape, every other byte compared; unit-tested) and its cleanup now removes MerchantMember/Invitation rows. Go's `merchantAccount` key order was changed to Express's.
- **Test stability:** the two tests calling the expiry job retry when another package holds its advisory lock (found by running all packages in parallel).

**Verification actually run (2026-12-21).**
- Go: build, vet, `go test ./...` (three consecutive full runs green after the lock fix), `golangci-lint run ./internal/...` 0 issues, `gofmt` clean, `atlas migrate status` at `20261220182650` with 0 pending (no migration was added in this pass), writer archtest incl. the OutletProfile tables, gitleaks (no leaks in either repository's branch commits).
- DailyBread: Express vitest 86 files / 1064 tests; ERP 17 / 76; merchant-dashboard 10 / 74; `tsc` clean (Express build, ERP, dashboard; stale `.next` lines excluded); `pnpm db:check` "No difference detected".
- `caddy validate` of the Caddyfile; unauthenticated gateway probes: `/members`, `/outlets/{id}/profile`, `/accounts`, `/accounts/{id}/suspend` reach Go; `/outlets` and `/accounts/{id}/operations` reach Express.
- **`task session-diff`** (both backends up, dev Clerk, 0 rows and 0 Clerk users left): all 31 session cases and the identity matrices match byte for byte except the declared `membership`. **609 country-route diffs remain (C1 countries, C3 country, P7 onboarding countries): Express answers its catch-all 404 for those reads, so they compare nothing. None of my changes touches those Express routes; I did not run the same harness on `main` to prove it was the same before, and the fixture also asks for `FINANCE_PROVIDER_SECRET__SESSIONDIFF_HARNESS__PLACEHOLDER` on both backends, which I did not set.** The run exits non-zero for that reason: treat the harness as not green until the country matrix is fixed or retired.

**Not run, needs a person or real Clerk sign-ins (manual steps).** A scripted authenticated gateway pass does not exist for merchants, and creating one needs real merchant Clerk users. To do by hand at `http://localhost:8080` with the dev Clerk instance and the existing test accounts: (1) as an ACTIVE merchant's admin open Settings → Team, invite a second address (with `SMTP_*` set the link is emailed; without it nothing is sent and the link is not logged: copy it from the Team dialog, which shows it), sign up/in as that address and open the link: the member appears ACTIVE with the invited role; (2) invite a OUTLET_MANAGER limited to one outlet, sign in as them: Team/Payouts/Documents links are absent; 86 a dish of the assigned outlet works, of another outlet answers 404, `PATCH /menu/meals/{id}` (edit) answers 403; (3) in the ERP suspend the merchant (the dashboard locks except the session), reinstate; (4) decommission an outlet (it disappears from customer reads; its meals stay); (5) create an outlet in the dashboard (PENDING_ACTIVATION), try Activate in the ERP before the blockers are cleared (refused with the reasons), then after. CI has not run (nothing is pushed).

**Completed in the enabling-capabilities pass (2026-12-21): 1.7 and 1.8.**

*Platform capabilities (new, minimum for Merchant).*
- `platform/moderation`: bad-words 4.0.0's 749-word list compiled to one alternation, Express's tokeniser, 4000-unit truncation, "(obscured term)" fallback, the 40-brand impersonation check with leetspeak and edit distance. **Parity is proven** against the Express provider's own output over ~300 inputs (`testdata/golden.json`, `TestParityWithExpress`). Meals stays on Express moderation: the duplication is temporary and accepted.
- `platform/objectstore` (AWS SDK for Go v2, ADR-0005): signed PUT with the content type signed, signed GET, delete; the profile key `profile-media/{logo|cover}/{merchantId}/{uuid}.ext` and its ownership check (traversal 400, foreign or malformed 403). Unconfigured (`R2_*` unset) uploads answer 503 `STORAGE_NOT_CONFIGURED`; nothing else breaks.
- **Compliance clearance (Go)** (`compliance/internal/clearance`): the rule (required, in-force, CRITICAL outlet types need an APPROVED, unexpired current document; `enforcedFrom`; merchant-type link wins), `Check` (live), `Recompute`, `Hold`, `Reconcile`; audit and the `compliance.outlet_clearance.changed` outbox topic in the writing transaction. Migration `20261220230401` makes the column default fail closed.

*Merchant profile (1.7)* on Express's paths: `GET`/`PUT /profile`, `go-live-status`, `food-tags`, new `business-categories`, `media/presign`, `DELETE media`, `publish`, `unpublish`; ERP `POST /merchants/profiles/{merchantId}/approve|reject`. Behaviour kept from Express: re-screen only when displayName/tagline/description/story change; flags set FLAGGED with distinct `flagReasons` and `flagDetails`; a fresh edit clears the rejection and the stale clock; the same-country case-insensitive duplicate name; tags validated against the country's enabled tags with the 5 / 8 caps; orphaned media deleted best-effort after the commit; publish gates (`PROFILE_UNDER_REVIEW`, `PROFILE_REJECTED`, then the go-live status); reject force-unpublishes. New: business categories (cap 5, country-enabled), the `updatedAt` optimistic lock (409 `VERSION_CONFLICT` when sent), a moderation failure can never become approval (nothing is saved on error).
- **Flag notification bridge.** Go emits `merchant.profile.flagged` in the profile's transaction (only when the flag set changes, as Express did). It writes no Express notification table. Express's `profile-flag-delivery.job.ts` (every minute, single-flight) reads those outbox rows and calls the existing `notifyAdminsProfileFlagged`, recording each in the Express-owned `ProfileFlagDelivery` (claimed before notifying: at most once; delay up to a minute). **Migration bridge, removed when the fan-out moves to Go.**

*Outlet registration and editing (1.8)* on Express's paths: `POST /outlets`, `PATCH /outlets/{id}`, `POST /outlets/{id}/set-primary`; ERP `POST /merchants/outlets/{outletId}/approve|reject`. Kept: merchant ACTIVE (403 `ACCOUNT_INACTIVE`), the city checks (`CITY_COUNTRY_MISMATCH`, `CITY_INACTIVE`), the delivery-radius rule (`NOT_A_NUMBER`/`TOO_SMALL`/`TOO_LARGE`, null clears), **Geography's registration eligibility in process** (422 with Geography's strongest reason; 503 `GEOGRAPHY_UNAVAILABLE`, never allowed on error; re-asked only when the pin moves), the flag checks (name/bio moderation, `DUPLICATE_NAME_IN_CITY`, `DUPLICATE_COORDINATES` within 0.00045°), first outlet is main (serialised on the merchant row), update refusals (`OUTLET_DECOMMISSIONED`, `OUTLET_SUSPENDED`, `OUTLET_SUSPENDED_COMPLIANCE`), a fresh edit clears a rejection. Always `PENDING_ACTIVATION`; the INSERT omits the clearance columns and Compliance decides after the commit (a failure leaves it closed). **Manual activation reads Compliance's LIVE verdict**, and a Compliance that cannot answer is 503 `CLEARANCE_UNAVAILABLE`, never approval. Audit and `merchant.outlet.changed` in each write's transaction.

*The clearance failure-safety solution* (Express still runs the document workflows): hold-before-write, recompute-after-commit, a fail-closed default, a reconcile that only ever closes quickly and opens after the lease, and live activation. Go is the only writer; there is no Go → Express call. Details: `table-ownership.md` (*Outlet clearance across the two backends*).

*Express retired:* profile save, media, publish, unpublish, food-tag options, `GET /profile` and `go-live-status` routes (the go-live and media-signing helpers other modules import remain); outlet create, update, set-primary and the flag checks; the ERP outlet and profile approve/reject; the whole Express clearance rule (`merchant.outletClearance.ts`) and `recomputeOutletClearance`'s database writes. *Express keeps:* outlet reads, cities, availability (`merchantDisabledAt`, `temporarilyClosedUntil`), operating hours, the `adminStatus` compliance marker (cron and approval), `MerchantProfile.staleNotifiedAt`, the outlet-document and inspection workflows (Part 3), the ERP profile and outlet list/get/export reads, meals moderation, the notification fan-out. Held by `profile-outlet-writes.guard.test.ts`.

*Gateway:* matchers `@goMerchantProfile`, `@goOutletCreate`, `@goOutletEdit`, `@goOutletPrimary` (method and path), `@goMerchantReview`; `caddy validate` passes.

*Deviations from the plan, declared.* (1) The ERP outlet list, get and export, cities, availability and hours stay in Express (no writer-ownership reason to move them, and the plan's "as-is" for availability and hours). (2) The Express→Go internal exception is extended to Compliance's three routes. (3) A profile `PUT` may carry `updatedAt` for the lock; clients that omit it are last-write-wins, as today. (4) `GET /profile` gains `businessCategoryIds`. (5) Out-of-scope ERP decisions are 404 (Express: 403 `SCOPE_FORBIDDEN`), the workspace invariant.

**Verification actually run for 1.7 and 1.8.** See the final report of the pass; the commands are in `README`-free form: Go `go build`, `go vet`, `go test ./...`, `golangci-lint`; DailyBread Express vitest and `tsc`; `pnpm db:check`; `caddy validate`; the Express guard.

**Manual signed-in steps still required** (no Clerk walkthrough was attempted). At `http://localhost:8080` with the dev Clerk accounts: (1) as a merchant admin open the profile page, save a clean profile (AUTO_APPROVED), upload a logo (needs the `R2_*` variables on the Go backend), save, replace it and confirm the old object is gone; (2) save a tagline containing a listed word: the profile is FLAGGED, publish answers `PROFILE_UNDER_REVIEW`, an ERP admin with `merchants:profiles:moderate` receives the in-app notice and email within about a minute, approves it, and publish then works once a verified payout account and an active outlet exist; reject unpublishes a live profile and the merchant sees the notification; (3) create an outlet in the dashboard (PENDING_ACTIVATION, main on the first), edit it, move the pin outside the marketplace area (422 with Geography's code), set another outlet primary; (4) upload an outlet document, replace an approved one and confirm the outlet closes at once; ERP-approve it and confirm it clears; stop the Go backend and confirm a replacement upload answers 503; (5) activate in the ERP: refused while documents are missing (reasons listed), allowed once cleared; (6) ERP approve and reject a flagged outlet.

**Final gap assessment (2026-12-21).** Judged against the architecture document (PDF, §2.3, §3), not the plan's own item text.

1. **1.9 editing screens: not required for Part 1.** §3 requires the *model*: "Outlet overrides must be explicit. The model should support inheritance, additions and exclusions", public information distinguishable from internal, and outlet-specific contact and presentation overrides (§2.3). It names no screen. The model, resolver, public/internal projections, audit and the ERP and merchant APIs are built and tested (1.9 record above). The screens are a client of that API and the first reader of an override is the customer storefront (4.9), so they are **deferred** to land with 4.9 (or the first merchant who needs an override). Until then an override is written through the API.
2. **Business-category and operating-format CRUD: not required now.** §3 makes them *information with a default owner* (categories: merchant with outlet overrides; format: outlet) and requires no administration screen; G-6's "ERP-managed" was this plan's recommendation. Part 1 needs the rows to **exist** so the profile and outlet can reference them, and that is met by a seed. Added: `seedBusinessTaxonomy` (10 business categories, 5 operating formats; idempotent on `code`, never re-activates a withdrawn row; part of `pnpm db:seed:merchant`; run on the dev database). **Per-country enablement is deliberately not seeded** (the food-tag convention): until an admin or a SQL insert enables a category for a country, `GET /profile/business-categories` offers none and a save naming one is refused. Admin CRUD and enablement screens are **deferred** to where readiness and discovery first need them (requirements 3.1, readiness 4.1, discovery 4.9).
3. **OUTLET_MANAGER UX: fixed.** The meals list no longer shows "Add a meal" (header or empty state), and the navbar's "Add meal" and "Add plan" quick actions are hidden, to a member without `menu.manage`; the meal's own page already left out the form. Display only: every route still refuses the writes (the existing gates and `menuAvailability.gate.test.ts` are unchanged). Unknown permissions still show everything, as the sidebar does.
4. **Session-diff country matrix: pre-existing, not caused by this branch.** Run twice with the same Express and the same harness, once with the Go backend built from this branch and once from `main`: **identical country results (C1 67 match / 320 diff; C3 50 / 250; P7 4 / 26)**. Cause: Express no longer serves the country reads at all (they are the Go backend's since geography slice 3, `72ba575`, with Express's country writes and City deleted in slices 4 and 11; on `main` `admin.country.routes.ts` has no GET and `meta/routes/v1/index.ts` says `GET /countries` is Go's), so the harness's Express side is the catch-all 404 and compares nothing; the matrix has been unable to pass since those slices. Every session and identity case matches except the declared `membership` (and, with `main`'s Go, the merchant `merchantAccount` key order, which this branch aligned to Express). The harness also asks for the finance placeholder variable on both backends; it was set on both and the fixture still reports readiness reasons it cannot produce, which is the same on `main`. **Not fixed (unrelated).** Recommended: retire the country matrix, or compare Go against a golden fixture, in its own change.

**Required versus deferred.**

| Item | Status | Why |
|---|---|---|
| 1.7 profile, 1.8 registration/editing/review, Compliance clearance, moderation, storage | **Done** | Part 1 scope |
| Signed-in walkthrough (steps above) | **Required, outstanding** | Needs a person and real dev-Clerk sign-ins; the only unproven path is the browser-to-gateway-to-Go chain with real tokens |
| CI on both repositories (paired PRs, Go first) | **Required, outstanding** | Nothing is pushed |
| Business-category and operating-format rows in the dev database | **Done** (seed) | Replaces CRUD for Part 1 |
| 1.9 override screens (dashboard, ERP) | Done in 4.9 (the ERP's is read only) | Architecture requires the model, which is built |
| Category / format CRUD and per-country enablement screens | Deferred | See item 2; until then enablement is a SQL insert |
| Dashboard business-category selector on the profile page | Deferred with the above | Useless until categories are enabled for a country |
| Session-diff country matrix | Pre-existing; separate change | Item 4 |
| Moderation duplication, notification bridge, Express document workflows | Accepted temporary | Retired by Notifications, Part 3 |

**Outstanding verification.**
- The signed-in walkthrough (*Manual signed-in steps* above), including R2 credentials on the Go backend for the media steps.
- CI on both repositories after the paired PRs.
- Session-diff has been run against this branch and against `main`'s Go backend; Express was not rebuilt from `main`: the country routes it would have answered do not exist there either (checked in the source), and the one country-area change on this branch is the ban count in `getCountryMerchantSnapshot`.

**Part 1 completion checklist.**
- [x] 1.1 migrations and backfill; 1.2 access; 1.4 `store.Write` (audit and outbox in one transaction)
- [x] 1.3 role-aware navigation; 1.5 members and invitations (API and pages)
- [x] 1.6 merchant lifecycle, legal entities; ERP account directory
- [x] 1.7 merchant profile, media, publish/unpublish, moderation, ERP approve/reject
- [x] 1.8 outlet registration, editing, set-primary, ERP approve/reject, lifecycle, live-clearance activation
- [x] 1.9 outlet profile overrides: model, resolver, projections, API
- [x] Compliance clearance: single writer, fail-closed, reconcile; Express hold/recompute
- [x] Platform moderation (parity-proven) and object storage (ADR-0005)
- [x] 1.10 gateway matchers validated; writer archtests and Express guards; route manifest
- [x] Reference rows for categories and formats exist (seed)
- [x] OUTLET_MANAGER UX
- [x] Go and Express suites, lint, `tsc`, `db:check`, gitleaks green
- [ ] Signed-in walkthrough (a person)
- [ ] CI on both repositories (after push)
- Deferred, not blocking: 1.9 screens, taxonomy CRUD and enablement, profile category selector, country matrix retirement.

**With the two unchecked boxes done, Part 1 is complete.** Nothing else blocks Part 2.

#### Part 1 closure (2026-12-22)

Emmanuel decided to merge Part 1 after green CI, Go first. Where this section and the record above disagree about what is outstanding, this section wins.

**Signed-in gateway check.** With a development super admin, the ERP's account list and CSV export answered through the gateway from Go (200; Express no longer has those routes). No business data was created. The merchant-realm half (a signed-in login with no membership is refused) was not run: the merchant app was signed out.

**Deferred until before the first country launch.** Every country in the dev database was INACTIVE, with 0 merchants, applications and outlets, so none of these could run. Required before launch:
- invite, accept and restricted OUTLET_MANAGER, including a real invitation link;
- suspend and reinstate a merchant; decommission an outlet;
- profile save, flag, approve and reject; logo upload and replacement in R2; publish;
- outlet create, edit, pin move and set-primary; ERP approve and reject;
- outlet document replacement closing and reopening the outlet; activation refused, then allowed.

**Deployment (nothing has been deployed; there is no deploy workflow).**
1. Release Go, Express, the apps and the gateway routes together: each depends on the others' new shapes.
2. `atlas migrate apply`, which runs in order `20261220182650_merchant_foundation` (hand-written backfill; drops the per-country registration and tax number uniques; adds an enum value), `20261220230401_outlet_clearance_fails_closed`, `20261220234206_profile_flag_delivery_bridge`. There is no down migration: fix forward.
3. `task admincatalog -- sync`, read it, then `-apply` (it refuses removals until they are confirmed: Part 4, step 4).
4. `pnpm db:seed:merchant` (business categories and operating formats).
5. Set `MERCHANT_APP_URL` (the default is for development only), `SMTP_*` and `R2_*` on Go.
6. Verify: `atlas migrate status` has 0 pending, `pnpm db:check` is clean, `/ready` answers on Go, Express is healthy, and the gateway reaches both.

**Membership key (verified against G-2).** The architecture PDF does not name `clerk_user_id`. `MerchantMember.merchantUserId` references `MerchantUser.id` (G-2 option (a), adopted by G.0); the Clerk id stays IAM's `MerchantUser.externalAuthId`. Consequence: one indirection member → MerchantUser → Clerk id, IAM unchanged, FK RESTRICT. Status INVITED / ACTIVE / REMOVED with CHECKs and one ACTIVE membership per login. Not changed.

**Part 1 is functionally complete.** What remains is the signed-in walkthrough and CI (checklist above); the deferred items do not block Part 2.

**Where Part 2 starts.** 1.7 and 1.8 are done: 2.5 (OutletApplication) and 2.4 (approval creates the merchant) write the outlet and profile rows that 1.7–1.9 own. Then 2.1 begins in a new package `merchant/internal/review` with the case, decision and SLA model, writing through `store.Write` (audit + `merchant.*.changed` events, actor helpers `store.Admin` / `store.MerchantUser`), and checks admin authority with `iam.AdminAuthorityOf` as `internal/merchants` and `internal/outlets` do. 2.4 retires the reconciliation fallback in `loadMerchantContext` and the G-1(a) INSERT exception.


- [x] **1.0 Preconditions.**
  - Packages: none (read-only).
  - Depends: approval of this plan; answers to G-1 to G-6.
  - Verify: `atlas migrate status` is clean (M-47); `PROGRESS.md` matches `main`; baseline suites green.
- [x] **1.1 Schema foundation.** One Atlas migration, plus `schema.prisma`.
  - **Membership:**
    - `MerchantMember`: merchant, member identity per G-2, role, status INVITED / ACTIVE / REMOVED, `outletScope`, invitation, `joinedAt`, `removedAt`, `removedBy`, `updatedAt`;
    - `MerchantMemberOutlet`, with a composite FK to `Outlet(id, merchantId)`;
    - `MerchantInvitation` + `MerchantInvitationOutlet`: lower-cased email, role and scope as offered, `tokenHash` UNIQUE, `expiresAt`, `invitedBy`, status PENDING / ACCEPTED / REVOKED (expiry derived) (I-5).
  - **Identity:**
    - `LegalEntity` (legal name, registration and tax numbers, jurisdiction of registration; unique per jurisdiction);
    - `MerchantAccount.legalEntityId` (nullable);
    - drop the two per-country legal uniques on `MerchantAccount` (M-49).
  - **Lifecycle:**
    - `MerchantStatus` + BANNED;
    - `MerchantSuspension` and `OutletSuspension` (source PLATFORM / COMPLIANCE, reason, start, optional end, lift) (I-4);
    - `Outlet.status` (PENDING_ACTIVATION / ACTIVE / SUSPENDED / DECOMMISSIONED), `Outlet.updatedAt`, the decommission and activation columns;
    - `UNIQUE("id","merchantId")` on `Outlet`.
  - **Profile:** `BusinessCategory` and `OperatingFormat` reference tables with country enablement (G-6); `Outlet.operatingFormatId` (nullable until 2.5); `OutletProfile`.
  - **Audit actor column** (I-1).
  - **Constraints:**
    - one ACTIVE membership per member identity (partial unique);
    - unique `(merchantId, member)` while not REMOVED;
    - a PENDING invitation is unique per `(merchantId, email)`.
  - **Backfill:** MERCHANT_ADMIN members; LegalEntity rows; outlet status (I-6).
  - Depends: 1.0; G-2, G-3, G-6.
  - Verify:
    - `atlas migrate diff` is empty and `db:check` is green;
    - a database test for each constraint;
    - archtest entries and Express guards.
- [x] **1.2 Access model.**
  - Packages: `merchant/internal/access`, `store`, `session`, `merchant.go`.
  - Content:
    - the role → permission table (G-3);
    - `TenantResolver` over ACTIVE members;
    - a suspended or banned merchant resolves, but every route except the session refuses;
    - `Permission` and `OutletPermission` (404 outside scope);
    - the session payload adds `role`, `permissions` and `outletScope`.
  - Depends: 1.1.
  - Verify:
    - a role × permission table test;
    - policy and 404 route tests;
    - the session shape is additive only;
    - `TestModuleRootIsContractOnly`.
- [~] **1.3 Express on membership** (M-45).
  - Packages: DailyBread `loadMerchantContext.ts`, `merchantAuth.ts`, a `requireMerchantPermission(code)` gate on every remaining Express merchant route, merchant-dashboard navigation by permission.
  - The permission table is mirrored from one fixture file (the finance-readiness precedent).
  - Depends: 1.2.
  - Verify: DailyBread route tests per role; the fixture test fails on divergence.
- [x] **1.4 Write path, audit, events.**
  - Packages: `merchant/internal/store`; topics in `merchant.go`; acknowledging handlers.
  - Topics, with the action in the payload:
    - `merchant.merchant.changed`: suspended, reinstated, banned, legal_entity_linked, profile_changed, published, unpublished;
    - `merchant.outlet.changed`: created, updated, activated, suspended, reinstated, decommissioned, moderated;
    - `merchant.member.changed`: invited, invitation_revoked, joined, role_changed, scope_changed, removed.
  - Depends: 1.1; I-1.
  - Verify:
    - a failing audit insert rolls back the write;
    - same-transaction enqueue;
    - idempotent redelivery.
- [~] **1.5 Members and invitations.**
  - Packages: `merchant/internal/members`, `platform/mail`, the IAM verified-email contract.
  - Routes: list; invite; resend; revoke; accept; change role; change outlet scope; remove; leave.
  - Rules: all of A.4, and who may manage whom (G-3).
  - Merchant-dashboard Team page and acceptance page.
  - Depends: 1.2, 1.4; G-2, G-3.
  - Verify:
    - concurrency tests (the last two MERCHANT_ADMINs removed at once; one token accepted twice; accept racing a revoke);
    - isolation rows;
    - audit for each change.
- [~] **1.6 Merchant identity and lifecycle.**
  - Packages: `merchant/internal/merchants`.
  - **ERP actions:**
    - suspend (platform; optional end time) and reinstate;
    - ban (terminal);
    - account list, get, export (404 out of scope).
  - **LegalEntity:** create, link and unlink in the ERP. A shared entity lists only in-scope merchants, and is never shown to another merchant.
  - **No Finance writes** (G-5).
  - Express write paths removed; guards added.
  - Depends: 1.4; G-4, G-5.
  - Verify:
    - a transition table: BANNED terminal; overlapping suspensions, where lifting one keeps SUSPENDED;
    - timed-lift tests (I-4);
    - a lockout test across every merchant route;
    - Caddy matchers, route manifest, gateway pass.
- [x] **1.7 Merchant profile.** (done 2026-12-21; see *Part 1 record*)
  - Packages: `merchant/internal/profiles`, `moderation`, `platform/objectstore`.
  - Port, keeping Express paths: get, put, media, publish, unpublish (as-is until P4), food tags, and ERP moderation.
  - Add business categories (G-6), the optimistic lock and audit.
  - Depends: 1.4; G-6.
  - Verify:
    - moderation fixtures ported from Express;
    - another merchant's media key is refused;
    - a stale write gives 409.
- [x] **1.8 Outlets: identity and lifecycle.** (registration, editing, primary and review done 2026-12-21; list, get, cities, availability and hours deliberately stay Express's, see *Part 1 record*)
  - Packages: `merchant/internal/outlets`, `readiness` (interim check).
  - **Port** (Express paths kept):
    - create (interim ACTIVE, §F), update, list, get, cities, set primary;
    - deactivate, reactivate, close and reopen, as availability, as-is;
    - operating hours as-is;
    - ERP list, get, export, approve, reject (moderation).
  - **New:**
    - operating format (G-6);
    - platform suspend and reinstate (suspension records);
    - **decommission**: terminal; with reason; never deletes; listings hidden by status;
    - **manual activation**, PENDING_ACTIVATION → ACTIVE, gated by the interim readiness (Express's outlet go-live blockers, ported).
  - **Interim compliance suspension** read from the G-1(b) columns.
  - `merchantId` is never written after create.
  - Express customer visibility, KPIs and Geography's `OutletLocations` read the new status.
  - Depends: 1.4; G-1, G-6.
  - Verify:
    - transition tables (§2.3 exactly);
    - pin-move eligibility;
    - outlet-scope 404s;
    - decommission keeps `Meal` rows;
    - a test that no query updates `Outlet.merchantId`;
    - customer discovery unchanged for ACTIVE outlets.
- [x] **1.9 Outlet profile overrides.** (model, resolver, projections and API done; the editing screens are deferred to 4.9, see *Final gap assessment*)
  - Packages: `merchant/internal/profiles`.
  - `OutletProfile` (contact and presentation overrides) and category and cuisine overrides (INHERIT / ADD / EXCLUDE). A pure `Effective()`. Public and internal projections.
  - Dashboard and ERP editing. Customers see it in 4.9.
  - Depends: 1.7, 1.8.
  - Verify: inheritance, addition and exclusion tables; internal fields never in a public projection.
- [~] **1.10 Cutover and final verification.**
  - Covers:
    - Caddy matchers, route manifest, isolation rows;
    - writer archtest and Express guards;
    - Express services retired;
    - `table-ownership.md` exceptions recorded (G-1);
    - this file ticked.
  - Depends: 1.1–1.9.
  - Verify:
    - full Go and DailyBread suites, `db:check`, gitleaks;
    - a scripted gateway pass: solo owner; invite → accept → restricted manager; suspension lockout; decommission; manual activation.

### Part 2 — Applications and review

- [x] **2.1 Review engine.**
  - Packages: `merchant/internal/review`.
  - Content:
    - a case (subject, queue, risk);
    - manual assignment history;
    - decisions with reasons;
    - **itemised revision requests** (field or evidence);
    - revision rounds;
    - appeals;
    - **justified overrides** (refused for legally mandatory requirements);
    - SLA policy and clocks derived from timestamps.
  - Depends: Part 1.
  - Verify: transition tables per subject; SLA clock tests.
- [x] **2.2 Queues, teams, permissions.**
  - Separate merchant and outlet queues and contexts.
  - Queue access ≠ approval.
  - Senior or second-person approval for cases flagged high-risk per G-8 (second ≠ first).
  - Depends: 2.1; G-8.
  - Verify: permission matrix; the second approver differs from the first.
- [x] **2.3 MerchantApplication.**
  - WITHDRAWN where policy permits.
  - History kept (M-23).
  - Legal details captured for LegalEntity linking.
  - Create checks country onboarding readiness and merchant-type enablement (M-22).
  - Refused for a login with an active membership.
  - **Anti-bypass controls** per G-8.
  - Depends: 2.1; G-8.
  - Verify: transitions; history across revisions; a disabled type gives 422.
- [x] **2.4 Approval creates the merchant.** One transaction:
  - the account (ACTIVE);
  - the MERCHANT_ADMIN member;
  - the profile shell;
  - the LegalEntity link;
  - documents re-anchored through Compliance's contract;
  - the event (approved).

  Ends the G-1(a) INSERT exception.
  - Depends: 2.3.
  - Verify: concurrent approve and reject has one winner; the applicant's session becomes MERCHANT_ADMIN.
- [x] **2.5 OutletApplication.**
  - Only for an ACTIVE, eligible merchant (else it never enters the normal queue).
  - Geography registration eligibility.
  - Operating format required.
  - Required inspections read through Compliance's contract (Express data until Part 3).
  - Approval → PENDING_ACTIVATION, or ACTIVE where policy permits and the interim readiness passes.
  - **Reassessment application** to reopen a DECOMMISSIONED outlet (I-6).
  - The P1 create-live path is retired.
  - Depends: 2.1, Part 1.
  - Verify: no outlet trades without approval; concurrent applications are independent.
- [x] **2.6 Reasons and appeals.**
  - Reason codes required.
  - Appeals default to a different authorised reviewer; assigning the original decision-maker needs a recorded justification.
  - Ban appeals per G-4.
  - Depends: 2.1; G-4.
  - Verify: reason required; same-reviewer justification recorded.
- [x] **2.7 SLA tracking.**
  - Queue wait, processing, revision wait, inspection, total.
  - ERP breach views.
  - Depends: 2.1, 2.2.
  - Verify: clock tests across revisions.
- [x] **2.8 Cutover.** Express application and appeal routes retired; ERP and dashboard updated.
  - Depends: 2.2–2.7.
  - Verify: full suites; a gateway pass (apply → revise → approve → owner; outlet apply → approve → activate).

#### Part 2 record (2026-12-22, `part-2` in both repositories; merged as Go #59 and DailyBread #92, not deployed)

**Built as planned, with these choices:**
- One engine (`merchant/internal/review`) serves both kinds of application. Claiming starts the review. Deciding needs the case and the current submission: `submissionId` is required on every decision (400 `MISSING_FIELDS`; 409 `APPLICATION_CHANGED` when it is not the latest).
- High risk needs a recommendation, then an approval by another admin. A match with a banned business makes a case high-risk; it never rejects it. While the ban stands, approval is refused (`BANNED_BUSINESS`).
- An overturned rejection stays `REJECTED` and allows one new application, prefilled and linked.
- **An overturned ban** (G-4) releases the business's identity, and only that: `MerchantAccount.identityReleasedAt` is set in the appeal's own transaction, the merchant stays `BANNED`, its memberships end, and the login may apply again with its original login, email and phone, prefilled and linked to the appeal. The new application still matches the ban, so it needs two people. The three unique keys (`userId`, `businessEmail`, `businessPhone` + country) skip released rows only: an upheld ban, or no appeal, holds them for good, and two live merchants can never share one. There is no unban.
- **Outlet anti-bypass** (G-8): a submission and every approval compare an outlet application with the merchant's own decommissioned outlets and rejected outlet applications, by place (within about 150 m, or the same address in the city) or by name in the city. A match is shown to the reviewers and makes the case high-risk; it never rejects.
- **The original decision-maker** (I-9) is recorded on each appeal. The migration fills it for existing appeals from decisions, suspensions and the audit trail (archive and Vendor-era names included). Where nothing reliable names one it stays empty, and whoever resolves the appeal must justify it (`ORIGINAL_DECIDER_UNKNOWN`).
- An approved outlet is always `PENDING_ACTIVATION`; inspections and activation come after. "ACTIVE where policy permits" (2.5) was not built.
- SLA clocks are derived from timestamps. There are no targets and no breach views (2.7), by decision.

**Not built, by decision:** `ReviewSlaPolicy`; automatic assignment; MARKET reviewers (404); and:
- **Requirement snapshots → Part 3 (3.2).** A submission freezes the fields and documents sent, not the requirements. Those are read live, so a document type changed by an admin changes what an application in progress must provide. 3.2 must freeze them, for applications already in progress too.
- **Appeals of rejected outlet applications.** The merchant applies again; the outlet anti-bypass check sends that application to two people.

**Limits:**
- Withdrawal is possible only from `DRAFT` and `SUBMITTED`.
- A ban recorded on the login itself, before Part 1 (`MerchantUser.isBanned`), is not a merchant ban: overturning its appeal releases nothing, because those columns are IAM's. The dev database had no merchants at all on 2026-12-20.
- Merchant documents uploaded before the expiry date became required keep an empty one until they are replaced.
- An appeal cannot lift a compliance suspension.
- Document decisions on an application now need the reviewer to hold the case.
- The Portal sends no terms version, so the ERP shows "Not captured".

**Verified** on scratch databases: the migration on an empty and on a representative legacy database, both suites, and a scripted run through a local gateway, Go and Express with a local identity issuer.

**Deployment, one maintenance window** (Go PR first, then DailyBread):
1. `atlas migrate apply` (`20261222103217_merchant_applications_review`).
2. Release Go, Express, the ERP, the Portal and the gateway together: an older Express writes tables Go now owns.
3. `task admincatalog -- sync`, read it, then `-apply` (it refuses removals until they are confirmed: Part 4, step 4), then `pnpm db:seed:admin` (action reasons) and `pnpm --filter @repo/db db:seed:merchant` (operating formats).
4. Go needs `MERCHANT_APP_URL`, `SMTP_*` and `R2_*`.
5. In each country: enable operating formats, and grant the new review permissions to at least two reviewers (high-risk cases need two people).

### Part 3 — Documents and compliance

- [x] **3.1 Requirements.**
  - Packages: `compliance/internal/requirements`.
  - **Types and requirements by:**
    - country and jurisdiction (G-7);
    - business type and operating format;
    - scope MERCHANT / OUTLET;
    - mandatory, and **legally mandatory (non-overridable)**;
    - validity;
    - verification method MANUAL / EXTERNAL / HYBRID (manual implemented);
    - severity, grace, notifications, enforcement;
    - effective dates.
  - An explicit hierarchy, as a pure function.
  - Depends: Part 2; G-7.
  - Verify: hierarchy tables (national requirements are never dropped).
- [x] **3.2 Snapshots.**
  - Frozen at submission; explicit, audited re-evaluation.
  - In-flight applications are snapshotted when 3.2 ships (a Part 2 dependency: until then their requirements are read live, see *Part 2 record*).
  - Depends: 3.1.
  - Verify: a configuration change leaves the snapshot unchanged.
- [x] **3.3 Submissions and versions.**
  - States UPLOADED → PENDING_REVIEW → VERIFIED, plus REJECTED / EXPIRED / REPLACEMENT_PENDING.
  - **Invalidation is distinct from expiry.**
  - Non-expiring documents.
  - Versions, submitter, reviewers, reasons.
  - Object storage; **access audit**.
  - Depends: 3.1.
  - Verify: transitions, versions, access audit rows.
- [x] **3.4 Verification.** The manual ERP queue; reasons.
  - Depends: 3.3, 2.1.
  - Verify: permission and scope tests.
- [x] **3.5 Expiry and enforcement.**
  - Per requirement: warn / restrict new orders / suspend outlet / suspend merchant.
  - Outlet issues affect the outlet; merchant issues may affect the merchant and its outlets.
  - **Limited** replacement protection.
  - Suspensions applied through Merchant's contract (source COMPLIANCE, I-4).
  - The event `compliance.restriction.changed`.
  - A job with an advisory lock.
  - Depends: 3.3.
  - Verify:
    - clock tests at each boundary;
    - idempotent reruns;
    - a compliance lift never lifts a platform suspension.
- [x] **3.6 Inspections.**
  - Requirements, scheduling, assignments, evidence, findings, notes.
  - States not required / required / scheduled / in progress / passed / failed.
  - Express WAIVED becomes a justified override; CANCELLED returns to required.
  - Depends: 3.1.
  - Verify: transitions; requirement-driven inspection.
- [ ] **3.7 Merchant integration.** *Built, and consumed by readiness and availability since Part 4. Open: dropping the G-1(b) columns, in the contract migration.*
  - `ComplianceState` consumed by readiness and availability.
  - The G-1(b) interim columns are dropped.
  - Depends: 3.5, 3.6.
  - Verify: a restricted outlet cannot take orders and its lifecycle is unchanged; a compliance-suspended outlet is SUSPENDED.
- [x] **3.8 Cases, waivers, retirements.**
  - Port cases and waivers.
  - Retire the CITY scope and `OutletDocumentInheritance`, and the Express jobs.
  - Depends: 3.5.
  - Verify: full suites; gateway pass.

#### Part 3 record (2026-12-23, `part-3` in both repositories; merged as Go #60 and DailyBread #93, not deployed)

Go's Compliance now owns documents, requirements, decisions, cases, waivers and inspections. Express has no writer, route or job left for them (DailyBread `compliance-writes.guard.test.ts`).

**Which requirement applies** (`compliance/internal/rules/resolve.go`, pure):
1. A version counts when it is in force and its city, business type and operating format are each the subject's own or "any".
2. Per document type, the most specific version decides everything. A city outranks a business type, which outranks an operating format (weights 4, 2, 1, so no two combinations tie).
3. Every other matching version marked **legally mandatory** is a floor under that answer. The result is required and legally mandatory, has at least that version's severity, enforcement action and warning period, is verified in every way any of them asks for, asks for an expiry date if any of them does, and has no grace period.

So a specific rule can add to the law or replace a commercial rule, and can never remove or soften what the law requires. An edit writes a new version. Since when a document has been asked for is the start of the current unbroken run over all matching versions, so an edit, or a hand-over between a broad and a narrow rule, restarts nobody's clock. A requirement that ended and came back, or whose type was put back to use (`DocumentTypeConfig.activatedAt`), starts a new one.

**When it is enforced** (`rules/judge.go`, pure; days are the country's calendar days):
- A verified document holds to the end of its last day. A replacement under review changes nothing about it.
- A document that never was there, or that lacks the expiry date its requirement asks for, leads to the action after the grace period. That period runs from when the requirement **first applied to this merchant or outlet**: its introduction, or the approval that brought the subject into being, whichever is later. One its application was already judged by gets no grace from approval.
- A complete submission made before that deadline holds the action off while we review it, for at most 30 calendar days after the deadline. The end is fixed: sending it again moves nothing. Seven days before it, the case is escalated and the country's document reviewers are told, once. It is still not a verified document: the subject reads ACTION_NEEDED, and an outlet not yet trading is not cleared by it.
- What the law requires has no grace and neither protection, whatever a rule or an input says.
- After expiry the action waits for the grace period. If a replacement was submitted before the expiry, it waits for that review too, at most 30 days after the expiry, and not for what the law requires.
- An invalidated document has neither grace nor protection.
- A waiver holds the action off while it lasts, never for what the law requires, and the issue stays visible.
- The actions are WARN, RESTRICT_ORDERS, SUSPEND_OUTLET and SUSPEND_MERCHANT. All but WARN close the outlet's clearance. RESTRICT_ORDERS does only that: the outlet stays ACTIVE and cannot sell.

**Choices:**
- A city is a scope for outlet requirements only (G-7). Existing `CITY` document types stay readable and are listed in the ERP under "Needs a new scope"; nothing new can use it.
- A submission freezes its requirements in `ApplicationRequirementSet`. Re-evaluation writes a new set, needs `merchants:applications:reevaluate_requirements` and a justification, and is audited.
- A document without the expiry date its requirement asks for is not approved, neither in an application nor afterwards (`EXPIRY_MISSING`). Those already approved become an issue with the rule's own severity and action. For rules older than Part 3 the demand counts from the migration, because Express never acted on it.
- An approval that would suspend the merchant in the same breath, over a requirement without grace that its application was never judged by, is refused (`REQUIREMENTS_CHANGED`): re-evaluate first. The frozen set stays what the application is judged by; the live requirements are what the merchant owes.
- **Changing the rules on merchants who already trade** (`requirements/impact.go`, `rules/tighten.go`). Two kinds of change need a justification of at least 20 characters, the number of merchants and outlets reached acknowledged as shown, and notice. Both are in the audit entry.
  - *Loosening the law:* `settings:documents:legal_policy` besides write, and 24 hours. Until then adding the requirement back leaves no gap. A type is not deactivated, nor its scope changed, while a legal requirement of it stands.
  - *Tightening:* whatever can stop somebody the rules could not, or sooner. That is a heavier action, any less grace, optional becoming required, an expiry date newly asked for, a new requirement or type, putting a type back to use, or ending a lenient rule that covered a harder one. It takes 14 calendar days in the country's time. If the change is to a legal requirement, it takes the legal policy permission and 24 hours instead.
  - What the change does is worked out by resolving the requirements before and after it for every kind of merchant and outlet, not by comparing fields. A change that reaches nobody live, stops nobody, or only warns is immediate.
  - Without a start day the change starts as soon as it may; an earlier day is refused. A scheduled change cannot be brought forward past its notice, and can be called off at any time.
  - Every route that makes such a change answers what it would do with `?preview=true`, and then writes nothing.
  - Notice moves when a version starts, for everybody alike. Who joins meanwhile is asked for what stands, then for what comes. Frozen sets do not change.
- What the law requires has zero grace in the database too (`DocumentRequirement_legal_grace_check`).
- **Two ways back for an application.** Sending a *document* back says the file will not do: it cannot be approved until a new version is uploaded (`NEW_VERSION_REQUIRED`). Returning the *application* asks a question: a document that was not itself sent back is resubmitted and approved as it is.
- Document history, hashes and internal notes need `merchants:documents:view` or `:review`; reviewing an application is not enough.
- An inspector cancels their own visit or an unassigned one. Another inspector's takes `merchants:inspections:waive` and a reason, and so does giving it to anybody else. Moving only its date does not.
- **Merchants are told of a coming change** (`rules/coming.go`, `state/announce.go`). The settlement that sends the expiry reminders also announces, within five minutes and to each merchant or outlet that will be asked for more than what stands then, what changes, from when, what to do and what happens otherwise. The same rule decides whom to tell and which changes take notice.
  - It uses the notices there were: a `MerchantNotification` row (`COMPLIANCE_REQUIREMENT_CHANGED`) and its email through the outbox. What has been announced is read back from those rows under the subject's lock, so each change is announced once per merchant (or per outlet, for an outlet requirement). They must not be deleted while the change is still to come.
  - A new day or new terms replace what was announced; a change that is called off is said to be; who joins during the notice is told on approval.
  - It decides nothing. The version starts on its day whether or not anybody was told.
  - The documents page shows the change, and takes the document from the day it is announced: a requirement that is not in force yet is optional until then. Otherwise a merchant told of a new document could not send it before the day it stops them.
- **Inside a transaction nothing goes back to the pool.** A settlement looks up whom to tell on its own connection (`iam.AdminsHoldingIn`); `TestTransactionsTakeNoSecondConnection` refuses the other way anywhere in Compliance. Activating an outlet asks Compliance and Geography on the transaction that holds the outlet (`TestActivationsNeedOneConnectionEach`). Every writer locks merchant, outlets, documents, cases, in that order, a reminder about a case included.
- Files are sealed: Go ADR-0006.
- A compliance suspension is Merchant's record with source `COMPLIANCE`, applied and lifted through Merchant's contract. Lifting it never lifts a platform suspension.
- A merchant suspended **only** over its documents can still open its documents page. Any other suspension or ban closes it.
- An override at approval cannot cover a document that is legally mandatory, CRITICAL, or would suspend the merchant.
- Payout proofs are Finance's: new table `PayoutAccountProof`, written by Express.
- EXTERNAL and HYBRID verification can be configured; only manual review is implemented.

**Temporary, and when each goes** (Part 4 unless noted):

| Kept | Why | Goes when |
|---|---|---|
| ~~`GET /internal/v1/compliance/outlets/{outletId}/clearance` and Express's `lib/compliance`; Express's read of `OutletInspection`~~ | | **Gone** (Part 4) |
| Express reads `MerchantComplianceCase` | The Compliance dot of Express's admin session | That session read moves |
| Express's Finance reads the `PAYOUT_ACCOUNT` rows of `DocumentTypeConfig`; its seed creates them | Finance has not moved | Finance moves |
| `Outlet.adminStatus`: ACTIVE on every row since the migration; never written, and since Part 4 never read by Express | Kept by decision | A separately approved contract migration |
| The old payout rows in `MerchantDocument`, `DocumentTypeMerchantType`, `OutletDocumentInheritance`, the `CITY` scope and `SUSPENDED_COMPLIANCE` enum values, `OutletInspection`'s old photo column | Expand first, contract later | A separately approved contract migration |

**Limits:**
- Files stored before Part 3 have a hash from the day the backfill ran, not from their upload.
- The migration marks no requirement as legally mandatory, because that was never recorded. **Someone must mark them** in the ERP before the first country launch.
- Nothing consumes `compliance.document.changed` or `compliance.outlet_clearance.changed` yet; both are acknowledged.
- The settlement job reads every live merchant and outlet each run. Measure it before the first large country; nothing about it is known to be wrong.
- The database refuses UPDATE and DELETE on `DocumentDecision` and `ApplicationRequirementSet` (triggers). It does not refuse TRUNCATE, nor the table's owner switching a trigger off. `AuditLog` is still held by the code only: its archive job must be settled first.
- Those triggers are in the migration only, because the free Atlas has no functions in `schema.sql`. `atlas migrate diff` neither sees nor drops them; `TestAppendOnlyRecords` holds them.
- The number an admin sees before a tightening is everyone the rule can reach, not who would fail it.
- **Notices of a coming change reach merchants by email only, and only with `SMTP_*` set.** The merchant app's inbox is still a placeholder page (Notifications); without SMTP the documents page is the only place that says it. Set `SMTP_*` before the first ordinary tightening on live merchants.
- An outlet requirement is announced per outlet, as reminders are, so a merchant with many outlets gets as many emails.
- An ordinary loosening is immediate, so undoing one made by mistake takes the 14 days.
- Submitting, approving and moving an outlet (Merchant's `checkRegistration`) still asks Geography whether outlets may register there on a second connection, inside the write's transaction. Under more of them at once than there are connections they fail with 503 and leave nothing. It should read on its own, as activation now does.
- Orders do not exist yet, so RESTRICT_ORDERS acts through clearance only.

**Verified** 2026-12-23 on disposable databases: the Go suite with its database-backed tests, the Express, ERP and Portal suites, `pnpm db:check` against an Atlas-built database, and the migration on an empty and on a representative legacy database. Settlements and outlet activations were run with more of them than connections, and a reminder was made to overlap a settlement in both orders.
Then the whole system ran together: the development R2 bucket, the gateway's own Caddyfile, Go, Express, and the built ERP and Portal in a browser (upload, copy, opening, refusals, retries after a storage failure; review, send-back, replacement, cases, waivers, inspections, a tightening from its preview to the merchants' emails, and a merchant suspended over its documents). Identity came from a local issuer, not Clerk, and mail went to a local catcher.
**Not verified:** Go's race detector (it needs a C compiler), Clerk's own sign-in in front of these screens, a real mail server, the backfill command on real data.

**Deployment, one maintenance window** (Part 2 first; Go PR first, then DailyBread):
1. Stop the Express backend: the old one writes tables Go now owns.
2. `atlas migrate apply` (`20261222230957_merchant_documents_compliance`).
3. `task admincatalog -- sync`, read it, then `-apply` (four new permissions; it refuses removals until they are confirmed: Part 4, step 4), and grant them.
4. Release Go, then `task compliancebackfill` (needs `R2_*`; run it again until it exits 0; it exits 1 while files wait for a hash).
5. Release Express, the ERP, the Portal and the gateway together. The clearance contract and the document routes changed on both sides.
6. In R2, expire objects under `staging/` after one day, and let the Portal and the ERP upload from the browser (CORS: `PUT` from both origins, with `Content-Type`).
7. In the ERP: give each document type under "Needs a new scope" an outlet requirement, and mark what the law requires.

To go back after step 2, restore the database: Express's old code does not know the new suspension records or the payout proofs' table.

### Part 4 — Readiness, activation and availability

- [x] **4.1 Readiness.**
  - Packages: `merchant/internal/readiness`.
  - Pure checks: merchant eligibility, outlet information, compliance, zone, order readiness, finance.
  - Policy configured by country, jurisdiction, business type and operating format.
  - A merchant is operational when at least one outlet is.
  - Depends: Part 3.
  - Verify: table tests per check and policy.
- [x] **4.2 Finance prerequisites.** `FinancialPrerequisites` (TEMPORARY read); payout ineligibility never deactivates.
  - Depends: 4.1.
  - Verify: a fixture shared with Express Finance.
- [x] **4.3 Catalogue and order readiness.** Meals contract.
  - Depends: 4.1.
  - Verify: contract tests.
- [x] **4.4 Operational zone.** `PointPolicy`: zone ACTIVE and ordering effective; future-zone registration allowed.
  - Depends: 4.1.
  - Verify: zone-state tests.
- [x] **4.5 Activation.**
  - Automatic for straightforward cases; manual where policy requires.
  - After the triggering write, plus a reconciler with an advisory lock.
  - Replaces the P1 interim check.
  - Depends: 4.1–4.4.
  - Verify: idempotent reconciler; manual activation refused when not ready.
- [x] **4.6 Schedules.**
  - A weekly schedule (overnight), merchant defaults with explicit inheritance, history (M-42).
  - AUTO with no schedule is closed (I-8).
  - Depends: Part 1.
  - Verify: inheritance and timezone tests.
- [x] **4.7 Overrides.**
  - AUTO / FORCE_OPEN / FORCE_CLOSED.
  - Boundary expiry; an explicit longer period within the policy maximum (configuration).
  - No bypass of a suspension, restriction or zone.
  - Express pause and closure migrate here (I-8).
  - A single open/closed control in the Portal.
  - Depends: 4.6.
  - Verify: boundary and DST tests.
- [x] **4.8 Effective availability.**
  - Pure: lifecycle × suspensions × compliance × geography × schedule × override × time.
  - Event `merchant.outlet.availability_changed`.
  - Depends: 4.5, 4.7.
  - Verify: an exhaustive table.
- [x] **4.9 Consumer contracts.**
  - `OutletTrading` and `SellableOutlets` for Customer, Delivery, Meal plans and Orders.
  - Express cart, storefront, discovery and meal-plan readiness switched to them.
  - Duplicates retired (M-16).
  - Effective outlet profile shown to customers.
  - Depends: 4.8.
  - Verify: discovery, cart and storefront tests; a grep finds one implementation.
- [x] **4.10 Retire publish and go-live.**
  - `isPublished` and go-live are replaced by readiness, activation and availability (§7).
  - Depends: 4.9.
  - Verify: full suites; `PROGRESS.md`.

#### Part 4 record (2026-12-24; merged as Go #61 (`a8663e4`) and DailyBread #94 (`9fee29b`), not deployed)

Go decides whether an outlet is ready, activates it, holds its hours and its merchant's open/closed choice, and answers whether it trades. Express has no outlet, hours, session or go-live route left, and no writer of an outlet (DailyBread `profile-outlet-writes.guard.test.ts`).

**Choices:**
- **Two answers, never one.** `operational` is whether an outlet may trade at all, with every reason it may not; `acceptingOrders` is whether it is open now. One calculation gives both (`merchant/internal/trading`, `availability`) to the ERP, the Portal, the customer pages and Go's other modules (`OutletTrading`, `SellableOutlets`).
- **What no policy can lift:** an active merchant with a public profile in good standing, opening hours, cleared documents, an area that takes orders. A policy states the rest: activation (automatic or manual), payout account, catalogue, inspection. It covers a country, narrowed by city, business type or operating format; of all that cover an outlet the strictest level stands. "Jurisdiction" is the country and city.
- **Being paid and being allowed to trade are separate (decided 2026-12-24).** Without a policy, a missing or unverified payout account is shown and holds nothing back: an outlet that is otherwise ready activates by itself. `REVIEW` leaves such an outlet to an admin. `REQUIRED` stops it from activating, and must name the law or regulation that demands it (`financeLegalBasis`, 10 to 500 characters, on the audit record; the API and a CHECK refuse a policy in force without it, and refuse one on any other level; one that ended before the law was asked for stays on record as it was). The software cannot tell whether a citation is right: whoever sets it answers for that. No level stops an outlet that is already trading. Finance owns verification, payout eligibility and payout execution.
- **An outlet activates by itself** when nothing blocks it and nothing needs a person: after the event that changed it, and every minute (`job:merchant-activation`). An admin activates the rest, never past a blocker; what they decided in spite of is on the audit record.
- **Hours:** one window a day, on the clock of the outlet's market; a close at or before the open is after midnight. An outlet follows its merchant's week or sets its own. AUTO without hours is closed.
- **An override lasts until the schedule next opens or closes.** A chosen longer period needs `MERCHANT_OVERRIDE_MAX`; unset, none can be chosen.
- **The old pause is honoured, not converted:** an outlet deactivated or closed until a day before Part 4 stays closed (`PAUSED`) until its merchant next chooses, which clears it. Nothing sets it any more.
- **Publishing is gone and has no replacement.** A merchant sells as soon as one of its outlets may trade. `MerchantProfile.isPublished` was not turned into an override, because it said nothing about an outlet; it is inert.
- **An outlet's own profile** (1.9) is now edited in the Portal and shown, read only, in the ERP. Customers see it, so **its words are screened like the outlet's own**, into the outlet's one review (`merchant/internal/screening`): a flagged outlet does not trade until an admin approves it. An image is deleted only when neither the merchant nor any outlet shows it. An outlet can add only a cuisine its country offers.
- **The storefront** asks Go over `POST /internal/v1/customer/outlets/trading`: the Customer module's route, not a merchant one. It fails closed (503 `OUTLETS_UNAVAILABLE`).
- Compliance reads no other module's tables any more (`docs/table-ownership.md`). How many payout proofs a document type has, it asks of Finance. When Finance cannot answer, a change of scope is refused; every other save of a document type is made and answered as made, with the count unknown (`documentCount` null).

**Decisions needed (Emmanuel).** Each has a safe default in place:
1. ~~Is a verified payout account a mandatory prerequisite (§6), and where?~~ **Decided 2026-12-24:** no, unless a country's law says so (*Choices*). No country has a documented requirement yet, so none is `REQUIRED`.
2. **The longest override a merchant may choose** (`MERCHANT_OVERRIDE_MAX`). Default: only until the next scheduled change.
3. **Merchants that are unpublished today but have active outlets** become visible at release. List them first (step 1) and decide each: a merchant that must stay hidden is suspended, or closes its outlets.

**Temporary, and when each goes:**

| Kept | Goes when |
|---|---|
| `POST /internal/v1/customer/outlets/trading` and Express's `lib/outlets` | Customer browsing moves to Go |
| `MerchantProfile.isPublished`, `publishedAt`; `Outlet.adminStatus`; the old pause columns (`merchantDisabledAt`, `temporarilyClosedUntil`), once no outlet is `PAUSED` | A separately approved contract migration |
| Finance's prerequisites and its count of payout proofs are read from Express's payout tables (`finance`, TEMPORARY) | Finance moves |

**Limits:**
- Business categories still have no ERP screen; a country offers none until a row is inserted.
- An outlet has one opening window a day.
- A dish's visibility still has Express's own rule for the dish and listing; only the outlet's half is Go's.
- `cmd/sessiondiff` no longer compares merchant sessions: Express does not serve them.
- Nothing consumes `compliance.outlet_clearance.changed`; the minute reconciler sees what it changed.
- The Portal's outlet pages no longer show how many meals an outlet sells: that is the Meals module's, and the outlet answer does not carry it.

**Verified** 2026-12-24 on disposable databases built by Atlas: the Go suite with its database-backed tests, lint, `sqlc diff`; the Express, ERP and Portal suites, type checks, builds and `pnpm db:check`; Express's smoke scripts against a running Go backend. Then the built customer app, the gateway's own Caddyfile, Go and Express together: an outlet open, forced closed, suspended (404 and gone from the feed), restored, and Go stopped (503).
The corrections of the same day (payout account default, legal basis, Finance's proof count) were checked the same way: both suites, the new migration on an empty database and over one already on `20261224101816`, and the policy SQL of step 5 below. The migration over a database that already has policies, and the statements of step 3, are held by `TestFinanceBasisMigration`.
**Not verified:** the ERP and Portal screens signed in, in a browser (they need Clerk); Go's race detector; real object storage; the migration on a copy of live data.

**Outstanding** (none of it is code of Part 4):
- [ ] Rehearse the migrations, and the release steps below, on a copy of live data.
- [ ] A signed-in walkthrough of the ERP and the Portal in a browser (a person; Clerk).
- [ ] Decide each country's readiness policies, and decisions 2 and 3 above.
- [ ] Release Parts 1, 2 and 3, each by its own record, then Part 4 by the steps below. No migration of Part 4 has been applied to a shared database.

**Deployment, one maintenance window** (Parts 2 and 3 first; Go PR first, then DailyBread):
1. List what changes for customers, and settle it with the merchants:
   - unpublished merchants with active outlets: `SELECT m."id", m."legalBusinessName" FROM "MerchantAccount" m JOIN "MerchantProfile" p ON p."merchantAccountId" = m."id" WHERE NOT p."isPublished" AND EXISTS (SELECT 1 FROM "Outlet" o WHERE o."merchantId" = m."id" AND o."status" = 'ACTIVE' AND o."deletedAt" IS NULL);`
   - active outlets without hours, which will be closed: `SELECT o."id", o."name" FROM "Outlet" o WHERE o."status" = 'ACTIVE' AND o."deletedAt" IS NULL AND NOT EXISTS (SELECT 1 FROM "OutletOperatingHours" h WHERE h."outletId" = o."id" AND h."isActive" AND NOT h."isClosed");`
   - waiting outlets, which Go activates by itself from its first minute if nothing blocks them. **A missing payout account does not hold them.** `SELECT c."code", o."id", o."name", m."legalBusinessName" FROM "Outlet" o JOIN "MerchantAccount" m ON m."id" = o."merchantId" JOIN "Country" c ON c."id" = m."countryId" WHERE o."status" = 'PENDING_ACTIVATION' AND o."deletedAt" IS NULL ORDER BY 1, 3;`
   - decide, per country, whether outlets start by themselves (no policy), an admin starts each (`activation` MANUAL), or an admin looks at those without a verified payout account (`finance` REVIEW). `finance` REQUIRED only with the law that asks for it, in writing.
   - on a database that already has `20261224101816`, find the law behind each policy the preflight of step 3 lists. This can take days; do it before the window.
2. Stop the Express backend and Go. The old Express writes hours and availability, which are Go's now. **Go stays stopped until step 6.**
3. **Preflight, then migrate, with Go stopped.** `20261224122418` refuses to run while a policy in force has `finance` REQUIRED: such a policy names no law. It then fails with `OutletReadinessPolicy_finance_basis_check` and changes nothing.
   - Does the table exist? `SELECT to_regclass('public."OutletReadinessPolicy"');` Empty means there is no policy yet: go on to the migration.
   - Otherwise: `SELECT p."id", c."code", p."cityId", p."merchantTypeId", p."operatingFormatId", p."activation", p."catalogue", p."inspection", p."reason", p."createdAt", a."email" FROM "OutletReadinessPolicy" p JOIN "Country" c ON c."id" = p."countryId" LEFT JOIN "AdminUser" a ON a."id" = p."createdByAdminId" WHERE p."finance" = 'REQUIRED' AND p."endedAt" IS NULL ORDER BY 2, 1;` No row: go on to the migration.
   - For each row, the person who answers for that country decides, and is named below:
     - **A law requires it, and it can be cited:** end the policy here, and replace it after the migration (step 5) with the same policy naming that law.
     - **No law can be cited:** the policy cannot stand as REQUIRED. That person chooses what replaces it: `finance` REVIEW (an admin looks at each outlet without a verified account), `activation` MANUAL (an admin starts every outlet), or nothing. It is their decision, recorded as the reason below, never the operator's.
     - **Nobody has decided:** do not end the policy and do not migrate. The release waits. Never write a made-up or placeholder law, never change `finance` on the row, and never delete the row, to get past this.
   - End a decided policy, one at a time, with a second person reading it. It must return one row; none means the id or the email is wrong, or it has ended. Nothing is activated meanwhile, because Go is stopped:
     ```sql
     WITH old AS (
       SELECT p.*, a."id" AS "by" FROM "OutletReadinessPolicy" p, "AdminUser" a
       WHERE p."id" = 'the policy' AND p."endedAt" IS NULL AND a."email" = 'the admin who decided' AND a."status" = 'active'
     ), ended AS (
       UPDATE "OutletReadinessPolicy" p SET "endedAt" = now(), "updatedAt" = now(), "updatedByAdminId" = old."by" FROM old WHERE p."id" = old."id" RETURNING p."id"
     )
     INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
     SELECT old."by", 'outlet_readiness_policy.ended', 'OutletReadinessPolicy', old."id", jsonb_build_object('before', to_jsonb(old) - 'by'), jsonb_build_object('via', 'release', 'reason', 'what was decided')
     FROM old JOIN ended ON ended."id" = old."id" RETURNING "entityId";
     ```
   - Run the preflight again: no row. **Keep the list: step 5 is not done until every policy ended here has its replacement**, or a recorded decision that it needs none.

   Then `atlas migrate apply` (`20261224101816_outlet_readiness_availability`, then `20261224122418_outlet_readiness_finance_basis`, after Part 3's `20261222230957`).
4. Sync the permission catalog, in three steps:
   - `task admincatalog -- sync` changes nothing and lists what it would do. For Part 4 alone that is `settings:outlet_readiness:read` and `:manage`, added. A database that missed earlier syncs shows theirs too.
   - Read every **removal**. The ones expected on a database last synced before geography slice 12 are the role-pool rows of the retired `settings:zones:set_level` (`super_admin`, `operations_admin`, `merchant_ops`). Stop if there is one you cannot explain.
   - `task admincatalog -- sync -apply`. If the list has removals it refuses and changes nothing; then, and only after reading them, `task admincatalog -- sync -apply -confirm-removals`.
   - Super admins receive the new permissions here. Everybody else is granted them in the ERP after step 6.
5. **Configure the policies while Go is stopped.** The ERP cannot do it: its screen needs Go, and Go activates the backlog within a minute of starting; no setting delays that. Run this once per policy, by hand, with a second person reading it. It must return one row; none means the country code or the admin's email is wrong.
   ```sql
   WITH policy AS (
     INSERT INTO "OutletReadinessPolicy" ("countryId", "activation", "finance", "financeLegalBasis", "reason", "createdByAdminId")
     SELECT c."id", 'MANUAL', NULL, NULL, 'Why this country needs it', a."id"
     FROM "Country" c, "AdminUser" a
     WHERE c."code" = 'XX' AND a."email" = 'the admin who decided' AND a."status" = 'active'
     RETURNING *
   )
   INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
   SELECT "createdByAdminId", 'outlet_readiness_policy.created', 'OutletReadinessPolicy', "id", jsonb_build_object('after', to_jsonb(policy)), '{"via": "release"}'
   FROM policy RETURNING "entityId";
   ```
   The three values after the country are `activation`, `finance` and `financeLegalBasis`, with `NULL` for what is not stated. For an admin to look only at outlets without a verified payout account they are `NULL, 'REVIEW', NULL`; where a law requires the account, `NULL, 'REQUIRED', 'the law and its section'`. **Where a country has not been decided, insert the policy above as it is** (MANUAL): nothing starts there without an admin, and it is ended in the ERP once decided. An activation cannot be undone, only suspended.
   **For a policy ended in step 3**, this instead: it carries over the city, business type, format and other levels. For a replacement without a law, write what was decided in place of `'REQUIRED', 'the law and its section'` (`'REVIEW', NULL` or `NULL, NULL`), and `'MANUAL'` in place of `p."activation"` where that was chosen. If nothing at all is left to state, there is no replacement to insert.
   ```sql
   WITH policy AS (
     INSERT INTO "OutletReadinessPolicy" ("countryId", "cityId", "merchantTypeId", "operatingFormatId", "activation", "catalogue", "inspection", "finance", "financeLegalBasis", "reason", "createdByAdminId")
     SELECT p."countryId", p."cityId", p."merchantTypeId", p."operatingFormatId", p."activation", p."catalogue", p."inspection", 'REQUIRED', 'the law and its section', 'Why this country needs it', a."id"
     FROM "OutletReadinessPolicy" p, "AdminUser" a
     WHERE p."id" = 'the policy ended in step 3' AND p."endedAt" IS NOT NULL AND a."email" = 'the admin who decided' AND a."status" = 'active'
     RETURNING *
   )
   INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
   SELECT "createdByAdminId", 'outlet_readiness_policy.created', 'OutletReadinessPolicy', "id", jsonb_build_object('after', to_jsonb(policy)), jsonb_build_object('via', 'release', 'replaces', 'the policy ended in step 3')
   FROM policy RETURNING "entityId";
   ```
   Check before going on: `SELECT c."code", p."cityId", p."activation", p."finance", p."financeLegalBasis", p."catalogue", p."inspection", p."reason" FROM "OutletReadinessPolicy" p JOIN "Country" c ON c."id" = p."countryId" WHERE p."endedAt" IS NULL ORDER BY 1;`
6. Release Go, Express, the ERP, the Portal, the customer app and the gateway together. `INTERNAL_API_SECRET` must match in Go and Express: without it every customer page is unavailable.
7. In the ERP, compare *Outlets → Readiness* with the decisions of step 1, and the outlets activated since the start with its list. From here policies are changed there only.

To go back: the migration only adds, so the old Express should still run on it (not tried), but it does not know hours or overrides set since.

---

## F. Implementation sequence and interim states

1. **Before Part 1:** G-1 to G-6 answered.
   - G-7 is needed before Part 3, and G-8 before Part 2.
2. **Part 1 order** (one commit series per slice, paired PRs, Go first):
   - 1.0 → 1.1 → 1.2 → 1.3 → 1.4;
   - then 1.5, 1.6, 1.7, 1.8;
   - then 1.9 → 1.10.

   Express keeps serving every route not yet switched. No table gets two writers outside a recorded G-1 exception.
3. **Part 2 → Part 3 → Part 4.**
   - Part 2 reads Express documents and inspections through TEMPORARY Compliance contracts.
   - Part 3 needs the review engine.
   - Part 4 needs Compliance's real state.
4. **What Part 1 provides for later parts:**
   - members and permissions;
   - the write, audit and event path;
   - LegalEntity (anti-bypass, 2.3);
   - operating format and categories (requirements 3.1, readiness 4.1);
   - suspension records (compliance enforcement 3.5);
   - the activation transition (2.5, 4.5);
   - object storage (3.3).
5. **Interim states.** These are explicit and time-boxed, never silent:

| Interim | Why | Ends |
|---|---|---|
| Outlets created directly, as ACTIVE, with selling still gated by Express's go-live checks | There is no OutletApplication before Part 2 | 2.5 |
| ~~Activation is manual only, gated by Express's go-live blockers~~ Ended by Part 4 | Readiness is Part 4 | 4.5 |
| ~~Close, reopen, deactivate, hours and publish ported as-is~~ Ended by Part 4 | Availability is Part 4 | 4.7, 4.10 |
| ~~Express compliance writes `clearanceStatus` and the compliance-suspension marker~~ Ended by Part 3; the column stays until the contract migration | Compliance is Part 3 | 3.7 |

6. Parts 2–4 each need Emmanuel's go-ahead.

---

## G. Decisions

### G.0 Confirmed for Part 1 (2026-12-20)

- **Roles (Emmanuel, explicit).** Exactly three fixed roles: **MERCHANT_ADMIN**, **OUTLET_MANAGER**, **STAFF**.
  - MERCHANT_ADMIN replaces both OWNER and ADMIN and is the merchant-wide administrator.
  - OUTLET_MANAGER keeps schedules, availability and orders for the outlets in scope; STAFF keeps orders, and marks items sold out at the outlets in scope (amended 2026-12-27, §A.4).
  - The last active MERCHANT_ADMIN cannot be removed or demoted.
  - No custom roles and no role-management UI.
- **G-1 to G-6 are adopted as recommended below** by the Part 1 authorization ("apply the confirmed interim ownership boundaries from PLAN.md"; "do not reopen settled decisions").
  - G-3 is restated for the three roles: every capability that rev 2 gave to OWNER or ADMIN belongs to MERCHANT_ADMIN.
  - G-5's Finance side is limited to Merchant no longer writing payout accounts. Finance's own payout rules stay Express's, untouched (no new Express business logic).
- **G-7 and G-8** remain open; they are needed only before Parts 3 and 2.

### G.1 Decisions that need Emmanuel

The architecture and the approved membership decisions do not settle these. Each has a recommendation.

- **G-1 Shared-table exceptions during the handover** (architecture: ADR-0004 shared-database rules).
  - **(a)** Express keeps:
    - the `MerchantAccount` INSERT at application approval until 2.4;
    - Finance's columns (`commissionRateBps`, `payoutHold*`) until Finance moves;
    - `MerchantProfile.staleNotifiedAt`.

    Go creates the MERCHANT_ADMIN member for an account Express approved, by reconciliation on session resolution (the IAM first-request precedent).
  - **(b)** Until 3.7, Express compliance keeps writing `Outlet.clearanceStatus` and `clearanceUpdatedAt`, plus the compliance-suspension marker (`adminStatus` reduced to ACTIVE / SUSPENDED_COMPLIANCE). Go reads them as Compliance's interim state. Compliance suspension stays a real suspension (§5.4); only its writer is interim.
  - **(c)** Go becomes a second insert-only writer of `MerchantNotification` and `AdminNotification`, the `AuditLog` precedent, so Go-originated actions communicate (§2.5).

  **Recommend (a)–(c), all recorded in `table-ownership.md`.**

  The alternative is Express calling new `/internal/v1/merchant` write routes, which widens the workspace's one recorded Express → Go exception.
- **G-2 Member identity key.** Two approved decisions disagree:
  - the membership decision names `clerk_user_id`;
  - Go ADR-0002 §2.6 says `TenantResolver` takes IAM's `merchantUserId` and that memberships change "the Merchant module's implementation, not IAM".

  **Options:**
  - **(a)** key members by `MerchantUser.id`. The Clerk id stays IAM's (`externalAuthId`), Clerk is still identity only, and IAM is unchanged;
  - **(b)** store the Clerk id in the merchant module, which means changing IAM's interface.

  **Recommend (a).** Either way an INVITED member has no identity until acceptance.
- **G-3 Authority the four roles do not state.** **Recommend:**

  | Capability | Roles | Scope |
  |---|---|---|
  | Menu and dishes | MERCHANT_ADMIN | Merchant |
  | Listing availability (sold out) | MERCHANT_ADMIN, OUTLET_MANAGER | Outlet |
  | Discounts | MERCHANT_ADMIN | Merchant |
  | Payouts and finance | MERCHANT_ADMIN | Merchant |
  | Documents and compliance | MERCHANT_ADMIN | Merchant |
  | Outlet applications (P2) | MERCHANT_ADMIN | Merchant |
  | Decommission request, LegalEntity view | MERCHANT_ADMIN | Merchant |

  **Management rights:**
  - only a MERCHANT_ADMIN manages members (invites, changes role or scope, removes);
  - MERCHANT_ADMIN is always scope ALL (enforced by CHECK).

  The role names were superseded on 2026-12-20 (G.0).
- **G-4 Ban appeals and the people behind a banned merchant.** BANNED is terminal (§2.1: settled), so the ERP unban is retired. Open:
  - **(a)** Are ACCOUNT_BAN appeals kept? If one is upheld, what happens? **Recommend:** keep them; an upheld appeal lifts the anti-bypass block so the business may apply again. It never reverses BANNED. **Decided 2026-12-22:** yes, with its original login, email and phone (*Part 2 record*).
  - **(b)** Does a merchant ban still ban the owners' identities in our database and in Clerk, as Express does? **Recommend:** no. Membership lockout covers every member, and IAM's person-level ban stays a separate, explicit ERP act. A banned member's ACTIVE membership still blocks that login from joining or applying elsewhere.
- **G-5 Finance's reaction to suspension and ban.** Merchant must stop writing payout accounts (§8: settled). Finance's rule replaces it (Express suspend deactivates them; ban soft-deletes them). **Recommend:**
  - payout eligibility is derived from merchant status (held while SUSPENDED or BANNED);
  - payout accounts are left untouched;
  - an Express Finance change in the same piece of work.
- **G-6 Business categories and operating formats** (§3, §5.2, §6). Neither exists. The ERP's "merchant categories" are business types (`MerchantType`). **Recommend:**
  - both as ERP-managed, country-enabled reference data, like `Cuisine`;
  - categories have merchant values with outlet overrides;
  - format is on the outlet.

  **Confirm** that business categories are a new discovery taxonomy, separate from business type and dietary tags. The initial values can be entered in the ERP.
- **G-7 Jurisdiction** (§5.2, §6; needed before Part 3). Requirements and readiness vary by "relevant jurisdiction", and the existing geography must be reused (§8). **Recommend:** a jurisdiction is a **City** (country → city), as Express's document types use `cityId` today. Marketplace areas and zones are commercial, not regulatory.
- **G-8 Review policy inputs** (§4.3–4.4; needed before Part 2):
  - what marks a case high-risk or exceptional (senior or second approval);
  - the anti-bypass controls for a new application after rejection or ban;
  - when withdrawal is permitted.

  **Recommend:**
  - **High-risk:** reviewer-flagged, plus configurable triggers such as an anti-bypass match or a prior ban on a linked LegalEntity.
  - **Anti-bypass:** match on email, phone, registration and tax numbers within the country and LegalEntity; a match routes the case to senior review, it does not refuse.
  - **Withdrawal:** allowed from DRAFT and SUBMITTED for every country by default.

### G.2 Implementation decisions this plan takes

These are documented here and not escalated. Object to any of them before Part 1.

- **I-1 Audit actor.**
  - Add a nullable `AuditLog.merchantUserId` (FK `MerchantUser`) with CHECK at most one actor, the same on `AuditLogArchive`.
  - System actions keep `SYSTEM_USER_ID`.
  - Express's audit service is unchanged.
  - The archive's NOT NULL against nullable actors is fixed in the same change (M-31).
- **I-2 Object storage.** `platform/objectstore`: SigV4 presigning with the standard library, tested against AWS's published vectors, and the same R2 settings as Express. No new dependency.
- **I-3 Email from Go.** `platform/mail` over `net/smtp`, using Express's `SMTP_*` settings, log-only when unset. Templates are ported with their flows.
- **I-4 Suspensions as records.**
  - `MerchantSuspension` and `OutletSuspension` (source PLATFORM / COMPLIANCE, reason, optional end).
  - The stored lifecycle status is SUSPENDED while any record is active, and is maintained by its single writer in the same transaction, so Express readers keep reading one column.
  - An end time lifts automatically: a reconciler writes the status, audit and event (M-21).
  - Lifting one source never lifts another.
  - Compliance applies and lifts its own records only through Merchant's contract (3.5).
- **I-5 Invitations.**
  - Inviting creates a `MerchantMember` (INVITED, no identity yet) and a `MerchantInvitation`.
  - The member row holds the current role and scope.
  - The invitation records what was offered, the token hash, expiry and inviter, and is immutable: a change means revoke and reissue.
  - Acceptance binds the identity and sets ACTIVE in one transaction.
- **I-6 Express outlet and merchant states mapped to the architecture.** These follow from §2.1, §2.3 and §7:

  | Express | Becomes |
  |---|---|
  | Outlet `adminStatus` SUSPENDED | A PLATFORM suspension |
  | Outlet SUSPENDED_COMPLIANCE | A COMPLIANCE suspension (G-1(b) until 3.7) |
  | Outlet BANNED | DECOMMISSIONED (reason kept) |
  | Outlet unban | Reassessment application (2.5) |
  | `merchantDisabledAt` | Availability (a merchant's pause; §7 says it is not lifecycle) |
  | `reviewStatus` | Content moderation |
  | Existing dev outlets | ACTIVE, or as mapped above; never PENDING_ACTIVATION |

- **I-7 LegalEntity is in Part 1** (§2.2 is core model). Only legal-entity documents and the cross-country hub are deferred.
- **I-8 Availability semantics.**
  - AUTO with no schedule is not trading ("follow the configured schedule"), and a schedule is part of complete outlet information.
  - Readiness configuration grain is §6's: country, jurisdiction, business type, outlet format.
  - Override length is bounded by a configured platform maximum; the merchant's indefinite pause becomes an explicit period.
  - `isPublished` is retired, because effective acceptance may not be a manually editable status.
  - These change Express behaviour in Part 4, as the architecture requires.
- **I-9 Appeal reviewer.** "Preferably different" is a default: the engine proposes other reviewers, and choosing the original decision-maker needs a recorded justification.

### G.3 Rev 1 → rev 2 decision log

| Rev 1 | Rev 2 | Why |
|---|---|---|
| G-1 Writer handover | G-1 (a) | Kept; an architecture exception |
| G-2 Audit actor | I-1 | An implementation detail of a settled audit requirement |
| G-3 Object storage | I-2 | Technical; §5.3 settles secure object storage |
| G-4 Notifications and email | G-1 (c), I-3 | The shared-table part is architecture; the mailer is implementation |
| G-5 Ban semantics | G-4 | BANNED terminal is settled by §2.1. Only appeals and person-level consequences remain |
| G-6 Payout side effect | G-5 | Stopping the write is settled by §8; Finance's rule is business |
| G-7 Outlet state mapping | I-6 | Settled by §2.3 and §7 |
| G-8 Compliance suspension | G-1 (b), I-4 | **Corrected:** rev 1 dropped compliance suspension, contradicting §5.4 |
| G-9 LegalEntity | I-7 | **Corrected:** rev 1 deferred core model; §2.2 includes it |
| G-10 (a) member key | G-2 | A genuine conflict between two approved decisions |
| G-10 (b) drop INVITED | I-5 | **Corrected:** rev 1 changed an approved decision; INVITED is kept |
| G-10 (c) acceptance rule | A.4 | Follows from one active membership |
| G-11 Unstated permissions | G-3 | Kept; business authority |
| G-12 Part 4 policy | I-8 | Settled by §6 and §7 |
| — | G-6, G-7, G-8 | New: gaps the architecture exposes and the codebase lacks |
