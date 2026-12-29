# Menu & Catalogue Management: whole-module reconciliation

> **Accepted by the product owner on 27 December 2026.** This report is a record of that day's findings and is not updated. Since then: the decisions of §15 are settled (v0.2 §20), the corrections of §6.3 are in v0.2 and `PLAN.md` (§17 there), and the local development database is up to date (`PLAN.md` §18).
>
> **Files it names that are not in the repositories:** the two architecture PDFs (Menu & Catalogue v0.1, Merchant & Outlet) and `Menu_Catalogue_Reconnaissance_Report.md`, which the product owner keeps. The documentation tidy-up of §14 (`diff-harness.md`, `storage.md`, `apps.md` and the `CLAUDE.md` edits) is separate work, with its own pull requests.

27 December 2026. Checked against Go backend `main` `2ffe611` and DailyBread `main` `464a9be`. No application code, schema, migration or data was changed.

**How to read it.** Statements about code, tables, tests and commits are repository evidence unless marked **Recommendation** or **Assumption**.

- **v0.1** is the architecture PDF, the governing reference. **v0.2** is the refinement of it, still awaiting your approval. **PLAN** is `PLAN.md` in this folder.
- "Express backend" is `DailyBread/apps/backend`; "Go backend" is `backend/`.
- Express's catalogue code is `apps/backend/src/modules/meals`; file names below are relative to it unless a path is given.

## 1. Executive summary

- **None of the new module is implemented.** The work done so far on it is documents: v0.1, v0.2, PLAN and a reconnaissance report. None is committed.
- **A working older catalogue exists in the Express backend.** It has items, per-outlet listings, sections, option groups, menus, photos, moderation and three front ends. It is the only writer of the catalogue tables.
- **The Go backend only reads the catalogue**: three queries and no routes.
- **Much of the old behaviour is worth keeping.** The item/outlet split, the pure rules and the moderation rules already fit the architecture. The main gaps are reusable groups, add-ons, item types, item lifecycle, menu schedules, outlet control of choices, combos, scheduled changes and a merchant audit trail.
- **Four parts still make sense** (§11). I recommend v0.2's four, with four changes.
- **PLAN is not ready to execute.** An earlier review found errors in it that were never written back (§6.3).
- **Nothing blocks approving the direction.** Starting Part 1 needs four product decisions and a development-database update (§15).

## 2. Documents and plans reviewed

| Document | Standing |
|---|---|
| `backend/docs/menu/…Architecture_v0.1.pdf` | **Governing.** Untracked in git |
| `backend/docs/menu/…Architecture_v0.2.md` | Refinement with decisions D-1 to D-17. "For product-owner approval". Untracked |
| `backend/docs/menu/PLAN.md` | Part 1 plan. "Not approved; nothing is implemented". Untracked |
| `Menu_Catalogue_Reconnaissance_Report.md` (workspace root) | Reconnaissance. Outside every repository |
| Earlier session record: consolidation brief, then a Part 1 readiness review | You approved `AddOn` as a first-class component there. The review's corrections exist only in that session; they are preserved in §6.3 |
| `backend/docs/merchant/PLAN.md` and its architecture PDF | Merchant and outlet rules, roles, repository working rules. PLAN read in the sections that bear on this module |
| Go ADR-0001 to 0005; product ADR-0004, 0005, 0006 | Module structure, schema ownership, shared-database rules |
| `backend/docs/table-ownership.md` | Lists only `MenuItem` for this module; the other catalogue tables have no recorded owner |
| `DailyBread/docs/meals.md` | Accurate for today's moderation |
| `DailyBread/docs/architecture/PROGRESS.md` | Has no entry for this module |
| `DailyBread/docs/architecture/deferred.md` | Lists menu hours as deferred. v0.1 §5.3 now includes menu schedules, so this is superseded |
| `DailyBread/docs/architecture/terminology.md` | Uses Dish and Listing; the architecture uses Menu Item and Outlet Offering |
| All `CLAUDE.md` files and `apps/customer-app/AGENTS.md` | §14 |

## 3. Actual implementation status across both repositories

Classes: **1** implemented and verified · **2** implemented, not adequately verified · **3** partial · **4** planned only · **5** abandoned or superseded · **6** unknown.

"Verified" means automated tests passed today. The smoke scripts and a signed-in browser walk were not run, because they write to the development database. So anything whose only proof is a smoke script is class 2.

| Capability | Where | Class |
|---|---|---|
| Item, price, option, menu and moderation rules (pure functions) | Express `lib/*`, 11 test files | **1** |
| Item, section, group, listing and menu services (database side) | Express `services/*` | **2**: smoke scripts only |
| Photos: upload, clean, publish | Express `images.service.ts` | **2** |
| Moderation, sanctions, escalation | Express `moderation.service.ts`, `escalations.service.ts` | **2**: rules tested, writes by smoke script |
| Admin route permissions | Express route manifest test | **1** |
| Portal, ERP and customer screens | §3.1 | **2**: type-checked, some component tests, not walked today |
| Customer storefront, discovery and cart pricing | Express `modules/customer` | **2**; pricing arithmetic is **1** |
| Go catalogue reads (`HasFlaggedMeals`, `SellableListings`, `OutletCuisines`) | Go `internal/modules/meals` | **1** |
| Outlet menus (`Menu`, `MenuMeal`) | Express `menus.service.ts` | **3**: no schedule, no publication, customers never see them |
| Variants | Generic option group | **3**: no distinct kind |
| Outlet pricing | `Meal.priceMinorOverride` | **3**: inherited or exact, no adjustment |
| Item lifecycle | `MenuItem.isArchived` | **3**: no draft |
| Item types, add-ons, combos, allergens, schedules, limited quantity, scheduled changes, outlet control of choices, merchant audit | None | **4** |
| Shared option groups (first version) | Removed by DailyBread migration `20261003090000_meal_owned_option_groups` | **5** |
| Whether any production database holds catalogue data | None found | **6** |

### 3.1 Where the code is

- **Go:** `internal/modules/meals/meals.go` (wiring, "No routes yet") and `internal/store/queries/{listings,nav}.sql`. The gateway sends no menu or meals route to Go.
- **Express:** about 8,500 lines with tests. `menu.service.ts` (1,167 lines), `moderation.service.ts` (790), `listings.service.ts` (592), `modifierGroup.service.ts` (522) and `menus.service.ts` (430) hold most of it. Mounted at `/merchant/v1/menu` and `/admin/v1/merchants/meals`.
- **Portal:** `apps/merchant-dashboard/components/{meals,menus}/**`, `lib/queries/menu.ts`.
- **ERP:** `apps/erp/app/(dashboard)/meals/**`, `components/merchants/listings/**`, `MealModerationActions.tsx`, `ModifierGroupModerationActions.tsx`.
- **Customer App:** `components/{meal,storefront}/**`. There is no cart screen.
- **Tables:** `backend/db/schema/schema.sql`, from line 1136 (`MenuSection`) to line 2087 (`ModifierOption`). There is no Order table and no Cart table.

### 3.2 History

- **Express catalogue:** built 12 September to 8 October. Commits `8c85bed`, `9faa0c1`, `6b70607`, `c51a190`, `70e171a`, `b01ded4`, `33c622d`, `8d1956d`, `d4a5c18`.
- **Go reads:** `a14191f` (navigation dot) and `a8663e4` (merchant Part 4).
- **Branches:** only `main` in both repositories. No open pull requests and no stashes.

## 4. Work completed and verified

**Checks run today**

| Check | Result |
|---|---|
| Go build, vet, lint | Pass, 0 lint issues |
| Go tests with a real database | 743 passed, 4 skipped. The suite left no rows behind |
| Express, ERP and Portal unit tests | 1,053, 151 and 118 passed |
| TypeScript type-check, all apps | 5 of 5 pass |
| All 21 migrations on an empty database | Apply cleanly |
| Prisma description against that database | No difference |
| Latest CI on both `main` branches | Green |
| Smoke scripts, signed-in browser walk, frontend lint | **Not run** |

**What can be relied on**

- The item/outlet split. `MenuItem` belongs to the merchant, `Meal` is that item at one outlet, and one outlet's sold-out does not affect another.
- The pure rules and their tests (§7).
- The Go contract that Merchant Management uses to decide whether an outlet has something to sell.
- The Go foundations a new module needs: identity and scope, audit, outbox, private storage, text screening.

**Not real progress:** v0.2 and PLAN are proposals. Neither records any implementation.

## 5. Incomplete and partially completed work

- **Menus.** An outlet can name a set of its listings. There is no schedule, no publication state, and no customer reads them.
- **Merchant edits leave no audit trail.** They appear only in application logs. v0.1 §11.5 requires an audit.
- **No stale-save protection.** Two people editing one item overwrite each other silently (`updateMenuItem` updates by id only).
- **Option groups cannot be shared.** The database enforces one item per group (`MenuItemModifierGroup_groupId_key`).
- **The sellable rule exists twice:** `lib/visibility.ts` in Express and `listings.sql` in Go, which is marked temporary.
- **Go has no public image pipeline.** It uses the private bucket only and has no image-processing library.
- **The plan's corrections were never applied** (§6.3).

## 6. Differences between implementation and approved architecture

### 6.1 Against v0.1

| Area (v0.1) | Today | Verdict |
|---|---|---|
| Merchant-owned Menu Items (§3) | `MenuItem` | **Satisfies** |
| Independent Outlet Offerings (§3) | `Meal` | **Satisfies**; needs more outlet controls |
| Shared versus outlet-specific information (§3.3) | Followed for what exists | **Satisfies**; incomplete |
| Sections, reusable across outlets (§5.2) | `MenuSection` is merchant-owned | **Minor correction**: outlets cannot order or hide them |
| Selection rules: required, minimum, maximum (§4.4) | `validateSelection`, `normalizeSelectionRule` | **Satisfies**; one defect, below |
| Item types (§4.2) | None | **Missing** |
| Classifications (§4.2) | Cuisine and dietary tag; no "dish type" | **Partial**. v0.2 also dropped dish type |
| Variants (§4.3) | A generic group | **Substantial correction** |
| Reusable modifier groups (§4.5) | One item per group; reuse is a copy | **Substantial correction** |
| Add-ons (§4.6) | None; merchants imitate them with options | **Missing** |
| Ingredients and allergens (§3.3) | None. v0.2 treats allergens as an open decision; v0.1 already lists them | **Missing** |
| Outlet price: inherited, exact, adjustment (§7.1) | Inherited and exact | **Partial** |
| Outlet availability of variants, options and add-ons (§3.3, §7.3) | `isAvailable` on the shared option, so it affects every outlet | **Wrong level** |
| Sold out (§7.4) | Item at an outlet, manual | **Partial**: no "until" time |
| Limited quantity (§7.4, "optional") | None | **Missing**. v0.2 proposes deferring it, which departs from v0.1 |
| Item lifecycle Draft/Active/Archived (§6.1) | Archived flag only | **Partial** |
| Menus with schedules and publication (§5.3, §6.3) | Unscheduled, unpublished, outlet-owned | **Substantial correction** |
| Scheduled changes (§6.3) | None | **Missing** |
| Combos (§5.4) | None | **Missing** |
| Trading hours separate from menu schedules (§8.1) | Hours belong to Merchant Management in Go | **Satisfies** |
| Pause ordering with a reason (§8.3) | Pause exists in Merchant Management; `OutletAvailabilityOverride` has no reason column | **Minor correction**, made in that module |
| Audit (§11.5) | Admin actions only | **Substantial correction** |

### 6.2 Boundaries, ownership and duplication

- **Wrong backend:** everything except three reads is in Express.
- **Mixed response:** Express's item response carries offers and tax, which belong to Pricing & Promotions and to Tax.
- **Duplicated sellable rule:** §5.
- **Deleting a merchant or outlet row would delete its catalogue**, through cascading foreign keys. `MealPlanMeal` also cascades from `Meal`. No code path found does this in normal operation.
- **Two approved documents disagree about staff.** Merchant `PLAN.md` §A.4 gives STAFF orders only; v0.1 §3.3, §7.4 and §8.3 let staff operate availability.
- **A price-floor defect.** `assertGroupCannotZeroOutDish` (`lib/modifiers.ts:205`) ignores the maximum selection. In a pick-one group with options −200 and −150 it counts −350, so it can refuse a legitimate price. It never allows a bad one. Fix it when the rule is ported.

### 6.3 Errors in PLAN and v0.2 to correct before Part 1

**These would break something**

1. PLAN removes `/menu/context`. The item form takes its tax preview from it (`MealForm.tsx:424`), and the retained menu form takes its outlets and currency (`MenuForm.tsx:45`). Menu-logo upload also lives in a file PLAN deletes.
2. A draft with only a name cannot be saved: `MenuItem.basePriceMinor` is NOT NULL.
3. Code that stays in Express still reads `isArchived` (`menus.service.ts:89,115`, `modules/merchant/services/merchant.discount.service.ts:123`), so the column cannot be left stale.
4. Pull request 2b would fail the schema check, because it describes a foreign key that arrives only in the next migration.
5. The cutover pair omits its `schema.prisma` edit.

**These are gaps in the rules**

- Missing: group names unique within an item; the same add-on reaching an item through two groups; what an item needs to be activated; whether a draft can be offered; stale-save checks on offerings.
- Approve and send-back carry no version, so an admin can approve text they did not see.
- Shared groups need their own review queue. The ERP's flag dot counts only items.
- Escalations go to country admins today. The planned query would add global admins.
- Merchant sold-out rows would push admin actions out of the ERP's 20-row listing history.

**These are drift from v0.1**

- "Dish type" and combo component choices were dropped.
- The section rule in v0.2 §11.2 would hide items that have no section. The storefront shows them under "More" today.
- v0.2 says the Merchant contract is unchanged, but PLAN adds functions to it.

**Simplifications**

- Most constraint changes can move into the first, additive migration, leaving the cutover with only a backfill and NOT NULL.
- PLAN §2 says some database tests commit rows to the development database. Today's run found that the ones that commit use throwaway databases.

## 7. Existing functionality to retain

| Keep | Why |
|---|---|
| Tables `MenuItem`, `Meal`, `MenuSection`, `ModifierGroup`, `ModifierOption`, and their ids | They fit the model; offers, meal plans and customer links refer to them |
| Pure rules in `lib/`: `menu.rules`, `modifiers`, `dishGroups`, `listings.rules`, `moderation.rules`, `images.rules` | Tested; port them with their tests |
| Moderation behaviour: flags never refuse a save, send back with a reason, re-screen changed text, copies cannot escape a verdict | v0.2 decision D-9 records this as approved |
| Sanctions, one open escalation at a time, governed reasons | Working ERP workflow |
| Admin audit action names | The ERP's history reads them |
| Photo rules: re-encode everything, store keys, never URLs | A security boundary |
| The meaning of `SellableListings` | Decides whether outlets trade |
| Portal and ERP screens | Adapt them; a rewrite is not needed |

## 8. Functionality requiring migration from Express to Go

| Capability | Part | Go destination |
|---|---|---|
| Items, photos, tags, sections, option groups | 1 | Catalogue module |
| Basic offerings: at which outlets, price override, sold out | 1 | Catalogue module |
| Moderation, sanctions, escalations, flag dot | 1 | Catalogue module |
| Public image pipeline | 1 | Platform package, after an ADR |
| Menus | 2 | Replaced by a new design, not ported |
| Storefront, discovery and item detail reads | 3 | Catalogue, with the Customer module |
| Selection validation and list pricing for the cart | 3 | Catalogue contract; the basket belongs to Orders |
| Cuisine, dietary tag and action-reason administration | 4 | Catalogue for the tags. The reason library is shared, so its owner must be named |

**Stays out of this module:** offers (`merchant.discount.service.ts`), tax calculation, meal plans, delivery.

Items, groups, offerings and moderation must switch together. They share tables and transactions, and the rule is one writer per table.

## 9. Functionality requiring modification or retirement

**Modify**

- `ModifierGroup`: add a kind (variant, modifier, add-on) and allow many items.
- `MenuItem`: add type, lifecycle status, ingredients and allergens.
- Shared `ModifierOption.isAvailable`: keep it as the merchant-wide switch, and add an outlet-level one.
- `Meal`: add price modes and a section override.
- Item deletion becomes archiving wherever an order could refer to the item.

**Retire**

- Outlet-owned `Menu` and `MenuMeal`, after Part 2.
- `MenuItem.isArchived`, once nothing reads it.
- `MealEscalation.cityId` (NOT NULL), left over from the old City model.
- The option-copy flow in `ModifierLibrary.tsx`, once groups are shared.
- Express `modules/meals`, piece by piece as each part lands.
- The duplicate sellable rule, in Part 3.

## 10. Remaining implementation scope

1. **Shared definitions:** types, lifecycle, ingredients, allergens, variants, reusable groups, add-ons, impact preview before a shared edit.
2. **Outlet control:** price adjustments, availability of each choice and add-on, sold out until a time, section order and display.
3. **Menus:** reusable menus, weekly and special schedules, publication, combos, scheduled changes.
4. **Customer side:** eligibility at the fulfilment time, storefront and discovery from Go, the contract Orders will use.
5. **Governance:** platform taxonomy, ERP oversight, merchant audit history.
6. **Retirement** of the Express catalogue.

Everything v0.1 §12.2 defers stays out, as do promotions and delivery areas.

## 11. Recommended four-part structure

**Recommendation.** Keep v0.2's four parts, with four changes:

- allergens and ingredients move firmly into Part 1, since v0.1 §3.3 includes them;
- menus get their Draft/Published/Retired state in Part 2, so the table is not reshaped in Part 3;
- "dish type" and combo component choices return;
- limited quantity stays in V1, with its contract in Part 3 and the counting delivered with Orders.

Three parts would mean merging outlet work with the customer cutover. That puts the largest build and the riskiest switch in one release.

### Part 1: Catalogue Foundation

- **Objective:** Go becomes the only authority for shared product definitions and basic offerings.
- **Scope:** items, types, lifecycle, ingredients, allergens, photos, classifications, sections, variants, reusable groups, add-ons, basic offerings (outlets, inherited or exact price, sold out), moderation, sanctions, escalation.
- **Domain responsibilities:** validity of an item and its groups; the price floor; the effect of a shared edit; review state; the sellable count for Merchant Management.
- **Depends on:** IAM, Merchant & Outlet, Geography (admin reach), the country's currency.
- **Backend:** rename `meals` to `catalogue`; port the rules with tests; services with audit, stale-save checks and events; public image pipeline; merchant and admin routes.
- **Frontend:** Portal item, group, add-on, section and offering screens with impact preview; ERP queues for items, groups and add-ons.
- **Data:** one additive migration, a cutover with a backfill, then a later column drop. All ids preserved.
- **Complete when:** no Express code writes these tables; the sellable set is identical before and after; every write has one audit row; both apps have been walked through signed in; the Express write code is deleted.
- **Depends on other parts:** none.

### Part 2: Outlet Catalogue Management

- **Objective:** each outlet runs its own version of the shared catalogue.
- **Scope:** price adjustments, availability of choices and add-ons, sold out until a time, section order and display, reusable menus with weekly and special schedules and publication state, simple combos with component choices, scheduled changes.
- **Domain responsibilities:** one price mode at a time; schedules read on the outlet's clock; combos never nested; a scheduled change that is no longer valid fails visibly.
- **Depends on:** Geography (the outlet's timezone), Merchant (hours, pause), Finance (rounding).
- **Backend:** the new tables and services; one single-flight job for scheduled changes; schedules are evaluated, not applied by a job.
- **Frontend:** Portal outlet catalogue, menu builder, schedule editor, combo builder; ERP read-only view.
- **Data:** new tables. Existing outlet menus are converted, or dropped if you confirm none exist.
- **Complete when:** an outlet manager can do every local action and no shared one; Express menus are retired; menus do not yet change what customers see.
- **Depends on:** Part 1.

### Part 3: Publication and Marketplace Integration

- **Objective:** customers see published, scheduled catalogue served by Go.
- **Scope:** publication takes effect, one eligibility rule for "now" or a fulfilment time, storefront, discovery and item detail in Go, price and selection validation contract, limited-quantity contract.
- **Domain responsibilities:** the single sellable rule, shared by trading, storefront and Orders.
- **Depends on:** Merchant (trading), Geography (delivery policy), Pricing & Promotions (offers), Tax. Orders consumes it later.
- **Backend:** read models, customer routes, the contract for Orders and Meal Plans.
- **Frontend:** Customer App moves to the new reads; Portal shows "what customers see now".
- **Data:** every outlet gets a default, always-on menu, so none goes dark.
- **Complete when:** old and new sellable sets, prices and responses compare equal for the default menu; Express has no customer catalogue read; the old and new rule are one.
- **Depends on:** Parts 1 and 2.

### Part 4: Governance Completion and Legacy Retirement

Implemented; the record is `PLAN.md` §21.

- **Objective:** finish platform control and remove the old catalogue.
- **Scope:** administration of item types, cuisines, dietary tags and dish types; action reasons; ERP oversight and audit history; removal of old code and columns.
- **Domain responsibilities:** platform taxonomy; merchants choose from it and never create it.
- **Depends on:** IAM (permission keys). Every other reader of cuisines (merchant profile, discovery) must switch at once.
- **Backend:** taxonomy writers in Go; deletion of Express `modules/meals`.
- **Frontend:** ERP taxonomy and history screens.
- **Data:** column and table drops, each needing your approval.
- **Complete when:** no Express catalogue code remains, `table-ownership.md` names Go for every catalogue table, and the documents match the code.
- **Depends on:** Parts 1 to 3.

## 12. Dependencies and module integration

**The module stays inside the Go modular monolith.** It is a new module beside `merchant` and `geography`, replacing the read-only `meals`. It needs no service, broker or internal HTTP of its own.

| Module | Catalogue receives | Catalogue gives |
|---|---|---|
| IAM | Actor, permissions, admin scope | Flag dot; new permission keys, if any, added to IAM's permission list first |
| Merchant & Outlet | Merchant and outlet facts, roles, outlet access, hours, pause | Sellable count and cuisines per outlet |
| Geography | Market reach for admins, outlet timezone | Nothing |
| Finance and Tax | Currency scale, rounding, tax category | List prices |
| Pricing & Promotions | Nothing | List prices and item ids |
| Orders (future) | Nothing | Validate and price a selection at a fulfilment time. Orders keeps its own copy of names and prices |
| Meal Plans | Nothing | Stable `Meal.id`; a withdrawn offering stays readable |
| Compliance | Nothing directly; Merchant already combines it | Nothing |

**Conventions to follow**

| Topic | Convention | Example |
|---|---|---|
| Module boundary | Root package is contract and wiring; everything else is internal | `TestModuleRootIsContractOnly` |
| Cross-module calls | The caller declares an interface; the app wires it | `internal/app/modules.go`, `outlets.go` |
| Writes | One transaction for change, audit row and event; events sent after commit | `merchant/internal/store/write.go` |
| Stale saves | Conditional update on `updatedAt`, 409 on no row | `ErrStale`, same file |
| Merchant authority | Permission, then outlet access, from the database | `merchant/internal/access` |
| Out of scope | 404, never 403 | Workspace `CLAUDE.md` |
| Queries | sqlc over pgx, one entry per module | `sqlc.yaml` |
| Schema | Edit `db/schema/`, generate and read an Atlas migration, pair with a DailyBread pull request, Go first | `backend/CLAUDE.md` |
| Sole writer | Checked by a test in both repositories | `iam/internal/archtest/writers_test.go` |

**Two integration risks**

- `SellableListings` decides whether an outlet trades. An error there closes outlets, so the set must be compared before and after every switch.
- DailyBread's CI can only test against Go `main`. The gap between two paired merges must stay short.

## 13. Data migration and historical integrity risks

| Risk | Handling |
|---|---|
| The development database is 4 migrations behind (17 of 21) | Apply merchant Parts 2 to 4 first, with your approval |
| Unknown production data | Write every migration as if data exists; rehearse on a filled scratch database |
| Cascading deletes would erase catalogue history | Change to RESTRICT before Orders exists |
| Offers and meal plans refer to `MenuItem` and `Meal` ids | Never re-create rows or change ids |
| Existing groups have no kind | Mark all as modifier; merchants relabel. Guessing "variant" would misstate menus |
| `ModifierOption_groupId_name_key` counts deleted rows | Replace it with an index on live rows |
| Two backends writing during a switch | A single maintenance window per switch; reverting the gateway alone is not safe after new writes |
| Orders arrive later | They must copy names and prices as charged. Archived rows stay readable |
| `updatedAt` as the version | Moderation and merchant edits touch the same row, so both need the stale check |

The development database holds no catalogue, merchant or outlet rows, so nothing is at risk there today.

## 14. CLAUDE.md files reviewed and cleanup performed

Nothing is committed. Rule numbers are unchanged, because code comments cite them. A script checked that every named item in the old files still exists in the new files or their documents. The names that are gone are listed below or are package paths the code itself shows.

| File | Before | After | What changed and why |
|---|---|---|---|
| `DailyBread/CLAUDE.md` | 36.6 KB | 24.9 KB | Moved detail out, fixed stale statements |
| `backend/CLAUDE.md` | 26.5 KB | 21.7 KB | Moved detail out, shortened the layout, fixed stale statements |
| Workspace `CLAUDE.md` | 7.6 KB | 7.8 KB | Two corrections. **Not in any git repository** |
| `apps/customer-app/CLAUDE.md` | 1 line | unchanged | Generated by Next.js |

**Stale or wrong statements fixed**

- Express was called "the authority for everything".
- Exact test and lint-warning counts, which go out of date.
- An "open hole" in merchant-type assignment. The country check already refuses market admins, whose country list is empty.
- An investigation note about a merchant 401, moved to `docs/meals.md`.
- Paths that no longer exist (`customer.visibility.ts`, `lib/format/money.ts` in Express).
- "Seven partial unique indexes"; ADR-0006 now lists more.
- "ADR-0004" meant two different documents; each mention now says Go or product.
- The internal Express-to-Go calls also cover outlets, not only geography.
- The note that an audit redesign is a separate session, which was task-specific.

**Detail moved to module documents**

| To | What |
|---|---|
| `DailyBread/docs/iam.md` | Full admin permission model, Clerk set-up, customer moderation |
| `DailyBread/docs/storage.md` (new) | Buckets, uploads, payout identifiers |
| `DailyBread/docs/apps.md` (new) | ERP, Portal and Customer App specifics |
| `DailyBread/docs/meals.md` | Today's Express catalogue rules, action reasons |
| `backend/docs/diff-harness.md` (new) | How the Express/Go comparison tools work |

`DailyBread/docs/geography.md` and `backend/docs/sessiondiff-cases.md` had one pointer each corrected.

**Seen and left alone:** `backend/.github/pull_request_template.md` cites schema rule 6 and should cite rule 5; `deferred.md` and `PROGRESS.md` need a menu entry when Part 1 is approved.

## 15. Genuine blockers and decisions requiring attention

**Needed before Part 1 starts**

| # | Issue | Consequence | Recommended |
|---|---|---|---|
| 1 | **Add-ons.** You earlier approved a first-class, reusable `AddOn`. This assignment calls add-ons "a distinct kind of modifier group" | They fit together, but the second alone would make "Extra cheese" a separate copy in every group | Confirm both: an add-on group whose choices point to reusable add-ons, never Menu Items. A group may set its own price (D-4, D-4b), and a flagged add-on hides only that choice (D-4c) |
| 2 | **Edits to live items** (D-5) | Drafts of live items need versioned copies of items, groups and add-ons | Edits apply at once, after showing which items are affected. Drafts only for new items |
| 3 | **Item types** (D-17) | Part 1 needs a starting list | The six in v0.1: Prepared meal, Drink, Bakery, Side, Dessert, Other |
| 4 | **Allergens** (D-13) | v0.1 includes them. The declared list has legal weight per country, and I have not researched it | Build the structure in Part 1; you supply or approve the list before public launch |
| 5 | **Development database** is 4 migrations behind | Part 1 cannot be built or walked through against it. The migrations rewrite rows | Approve applying merchant Parts 2 to 4, following their deployment steps |

**Needed later**

| # | Issue | Recommended | By |
|---|---|---|---|
| 6 | Is there a production database? Neither repository shows a deployment, which does not prove there is none | Tell me; if yes, rehearse on a copy | Part 1 cutover |
| 7 | Public-bucket credentials for the Go backend | You place them in the ignored `.env` | Part 1 images |
| 8 | May staff mark items sold out? Two approved documents disagree (D-7) | Yes for sold out; pausing stays with managers | Part 2 |
| 9 | Limited quantity (D-6). v0.2 defers it; v0.1 includes it | Keep it in V1, delivered with Orders, since nothing can count down before then | Part 2 |
| 10 | Who owns a menu (D-1), and section order per outlet or per menu (D-3) | The merchant owns it and assigns it to outlets; one section order per outlet | Part 2 |
| 11 | Must an item be on a published menu to sell (D-2)? | Yes, with a default always-on menu | Part 3 |

**One thing to know before committing:** both GitHub repositories are public. Committing the architecture PDFs, v0.2, PLAN or this report publishes them.

## 16. Recommended next action

1. Review this report and settle decisions 1 to 4 in §15.
2. Have me correct v0.2 and PLAN with the items in §6.3 and your answers. This is documents only.
3. Approve the development-database update (decision 5).
4. Authorise Part 1 as one assignment. Its first step should be the module rename and the port of the pure rules with their tests, which changes no behaviour and no data.

Part 1 has not been started.
