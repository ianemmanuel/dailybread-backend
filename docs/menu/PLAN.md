# Menu & Catalogue Management: plan and progress record

**Status: Part 4 (Governance Completion and Legacy Retirement) implemented 29 December 2026 on the branch `catalogue-part-4` of both repositories; not merged, and the removal of the old tables waits for approval (§21).** Part 3 merged 29 December 2026 (§20). Part 2 merged 29 December 2026 (Go #63, DailyBread #97; §19). Part 1 merged 27 December 2026 (Go #62, DailyBread #96). Nothing is released or deployed. What runs: `../catalogue.md`, `../storefront.md`. What the implementation changed from this plan: §18.

- **Architecture:** [`DailyBread_Menu_and_Catalogue_Management_Architecture_v0.2.md`](DailyBread_Menu_and_Catalogue_Management_Architecture_v0.2.md), cited as "arch §n". Decisions `D-n` are in arch §20.
- **Checked against:** Go `2ffe611`, DailyBread `464a9be`.
- **Revised with:** the product owner's decisions of 27 December 2026 and `RECONCILIATION.md` §6.3. §17 lists what changed.
- **Part 1 is one assignment:** one branch and one pull request per repository, with its tests, review and fixes, as Merchant Parts 1 to 4 were. §12 is a working order inside it, not a set of phases.
- **Rules that apply throughout:** `docs/merchant/PLAN.md` § *Before any part* (paired pull requests, one transaction per write, sole-writer tests, 404 for out-of-scope ids).
- §1 to §18 are Part 1. Part 2 is recorded in §19, Part 3 in §20 and Part 4 in §21.

| § | Contents |
|---|---|
| 1 | Goal and boundaries |
| 2 | Verified starting point |
| 3 | What happens to existing code and tables |
| 4 | Database changes and migrations |
| 5 | Go module |
| 6 | HTTP endpoints and authorization |
| 7 | Writes: transactions, audit, outbox, images, moderation |
| 8 | Express changes |
| 9 | Portal |
| 10 | ERP |
| 11 | Tests and acceptance criteria |
| 12 | Working order and pull requests |
| 13 | Cutover, rollback, recovery |
| 14 | Destructive-operation gates |
| 15 | Blockers |
| 16 | Checklist |
| 17 | What the revision of 27 December 2026 changed |
| 18 | What the implementation changed, and the Part 1 record |
| 19 | Part 2 record |

## 1. Goal and boundaries

**Part 1 is done when** a Merchant Admin authors items, photos, allergens, groups, add-ons, sections and basic offerings through Go; an admin moderates them through Go; and no Express code writes those tables.

**In:** `MenuItem`, `MenuItemType`, `MenuItemImage`, `MenuItemCuisine`, `MenuItemDietaryTag`, `MenuSection`, `ModifierGroup`, `ModifierOption`, `MenuItemModifierGroup`, `AddOn`, `Meal`, `MealEscalation`, and the allergen tables: `Allergen`, `AllergenCountry`, `CountryAllergenReview`, `MenuItemAllergen`, `AddOnAllergen`.

**Out, and still in Express:**

| Capability | Moves in |
|---|---|
| `Menu`, `MenuMeal` and their screens | Part 2 (replaced) |
| Customer storefront, discovery, `/cart/price` | Part 3 |
| Offers (`Discount*`) and tax calculation | Their own modules |
| Cuisine and dietary-tag administration, the reason library | Done in Part 4, with dish types (§21) |
| Showing allergens to customers, and the country launch gate | Part 3 |
| Staff marking a choice or an add-on sold out at their outlet; the merchant-wide switch becoming the author's | Part 2 (arch §11.4) |
| Meal plans | Their own module |

## 2. Verified starting point

27 December 2026.

| Check | Result |
|---|---|
| Local development database | `localhost:5432/dailybread`. **All 21 migrations applied**, 0 pending; the four of merchant Parts 2 to 4 were applied today (§18) |
| Catalogue, merchant and outlet rows there | None |
| `pnpm db:check` against it | Clean, exit 0 |
| Go with a real database | Build, vet, lint pass. 743 tests pass, 4 skipped. The suite leaves no rows: tests that must commit use a throwaway database they create |
| TypeScript | Type-check passes. Vitest: Express 1,053, ERP 151, Portal 118 pass |
| CI on both `main` branches | Green |
| Not run | Smoke scripts, a signed-in browser walk, frontend lint |
| Production | No deploy workflow and no GitHub deployment in either repository. **This does not prove there is no production database** (D-14) |

## 3. Existing code and tables

### 3.1 Tables

| Table | Part 1 | Writer after Part 1 |
|---|---|---|
| `MenuItem` | Modified: `status`, `typeId`, `ingredients`, `allergensDeclaredAt`. `isArchived` unused, dropped later (§4.3) | Go |
| `Meal` | Unchanged | Go |
| `ModifierGroup` | Modified: `kind`, constraints | Go |
| `ModifierOption` | Modified: `merchantId`, `addOnId`, two columns become nullable | Go |
| `MenuItemModifierGroup` | Modified: `merchantId`; a group may be on many items | Go |
| `MealEscalation` | `cityId` becomes nullable and is no longer written: it is a leftover of the old City model and grants nothing | Go |
| `MenuSection`, `MenuItemImage`, `MenuItemCuisine`, `MenuItemDietaryTag` | Unchanged structure | Go |
| `AddOn`, `MenuItemType`, the five allergen tables | New | Go; the item types and the starting allergens are rows of the migration |
| `Menu`, `MenuMeal` | Untouched | Express until Part 2 |
| `AdminActionReason` | Read by Go | Express until Part 4; Go since (§21) |

### 3.2 Go

| Today | Part 1 |
|---|---|
| `internal/modules/meals` (three reads) | Renamed `internal/modules/catalogue`, the name product ADR-0005 gives the module |
| `SellableListings`, `OutletCuisines`, `HasFlaggedMeals` | Kept, same signatures. The comment "TEMPORARY: Express owns the rule" is removed |
| `internal/app/modules.go`, `outlets.go` | The `outletCatalogue` adapter points to the renamed module |

### 3.3 Express, `apps/backend/src/modules/meals`

| File | Part 1 |
|---|---|
| `services/menu.service.ts` | Deleted, **after two things move out of it**: `presignMealImage` and `discardMealImage` go to `images.service.ts` (menu logos still use them), and the tax settings of `getMenuContext` go to `/menu-pricing` (§8.2) |
| `services/modifierGroup.service.ts`, `lib/dishGroups.ts` | Deleted |
| `services/moderation.service.ts` | Deleted except `hasFlaggedMealsForCountries`, if still used at cutover |
| `services/listings.service.ts`, `services/escalations.service.ts` | Deleted |
| `services/operations.service.ts` | Overview deleted; the reason reads stay |
| `services/images.service.ts`, `lib/images.rules.ts` | Kept for menu logos only, until Part 2 |
| `services/menus.service.ts` | Kept until Part 2. **Edited:** it reads `isArchived` at lines 89 and 115 (§8.1) |
| `modules/merchant/services/merchant.discount.service.ts` | Not Catalogue's, stays. **Edited:** it reads `isArchived` at line 123 (§8.1) |
| `lib/visibility.ts` | Kept and edited (§8.1) |
| `lib/menu.rules.ts` | Only `effectiveListPriceMinor` and what customer code imports |
| `lib/pricing/**` | Kept: offers and tax |
| `scripts/backfill/meal-images.ts` | Deleted: a finished one-off that writes `MenuItemImage` and that the guard tests do not cover |

The rules in the deleted files are **ported with their unit tests**, not reinvented: `normalizeSelectionRule`, `assertGroupCannotZeroOutDish`, `planMealImages`, `nextDishReview`, `mealStatusTransition`, `listingControlPatch`, `resolveOrdering`, `groupContentKey`, and the duplicate group name check in `dishGroups.ts`.

**One rule changes as it is ported.** `assertGroupCannotZeroOutDish` ignores `maxSelect`: in a pick-one group with choices of −200 and −150 it counts −350 and can refuse a legitimate price. The Go rule is arch §8's, with that case as a test.

## 4. Database changes

**One migration for the switch, and one clean-up later.** Both are edits to `db/schema/schema.sql`, then `atlas migrate diff`, then read and corrected by hand. The SQL below is the **intended result, not a migration file**. It was run on 27 December 2026 on a throwaway database built from the 21 migrations, with a few invented rows: it applied, the backfill was right, and nine forbidden rows were refused. The Prisma side has not been tried.

One migration is enough because Go takes over in the same window that applies it. An additive migration ahead of it would have no user, and its Prisma description would not match its foreign keys.

### 4.1 `catalogue_foundation`: new types and tables

```sql
CREATE TYPE "MenuItemStatus"    AS ENUM ('DRAFT', 'ACTIVE', 'ARCHIVED');
CREATE TYPE "ModifierGroupKind" AS ENUM ('VARIANT', 'MODIFIER', 'ADD_ON');
CREATE TYPE "AllergenPresence"  AS ENUM ('CONTAINS', 'MAY_CONTAIN');

CREATE TABLE "MenuItemType" (
  "id"        text NOT NULL DEFAULT (gen_random_uuid())::text PRIMARY KEY,
  "code"      text NOT NULL,                       -- unique
  "name"      text NOT NULL,
  "position"  integer NOT NULL DEFAULT 0,
  "status"    "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- rows: PREPARED_MEAL, DRINK, BAKERY, SIDE, DESSERT, OTHER

CREATE TABLE "AddOn" (
  "id"                  text NOT NULL DEFAULT (gen_random_uuid())::text PRIMARY KEY,
  "merchantId"          text NOT NULL,             -- MerchantAccount, ON DELETE RESTRICT
  "name"                text NOT NULL,
  "description"         text NULL,
  "priceMinor"          integer NOT NULL,          -- CHECK 0..100000000
  "isAvailable"         boolean NOT NULL DEFAULT true,
  "allergensDeclaredAt" timestamp(3) NULL,
  "archivedAt"          timestamp(3) NULL,
  "reviewStatus"        "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons"         text[] NULL,
  "flaggedAt"           timestamp(3) NULL,
  "reviewedAt"          timestamp(3) NULL,
  "reviewedByAdminId"   text NULL,
  "rejectionReason"     text NULL,
  "merchantUpdatedAt"   timestamp(3) NULL,
  "createdAt"           timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt"           timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- "AddOn_id_merchantId_key"             UNIQUE ("id", "merchantId")
-- "AddOn_merchantId_name_active_key"    UNIQUE ("merchantId", "name") WHERE "archivedAt" IS NULL
-- "AddOn_reviewStatus_idx"

CREATE TABLE "Allergen" (                          -- the platform list
  "id"          text NOT NULL DEFAULT (gen_random_uuid())::text PRIMARY KEY,
  "code"        text NOT NULL,                     -- unique
  "name"        text NOT NULL,
  "description" text NULL,
  "position"    integer NOT NULL DEFAULT 0,
  "status"      "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt"   timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt"   timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE "AllergenCountry" (                   -- what one country's law asks for
  "countryId"  text NOT NULL,                      -- RESTRICT
  "allergenId" text NOT NULL,                      -- RESTRICT
  "createdByAdminId" text NULL,
  "createdAt"  timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("countryId", "allergenId")
);
CREATE TABLE "CountryAllergenReview" (             -- one approval; ended, never deleted
  "id"                text NOT NULL DEFAULT (gen_random_uuid())::text PRIMARY KEY,
  "countryId"         text NOT NULL,               -- RESTRICT
  "source"            text NOT NULL,               -- the law or guidance relied on
  "approvedByAdminId" text NOT NULL,               -- AdminUser, RESTRICT
  "approvedAt"        timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "endedAt"           timestamp(3) NULL,
  "createdAt"         timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt"         timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- "CountryAllergenReview_countryId_open_key" UNIQUE ("countryId") WHERE "endedAt" IS NULL
-- "MenuItemAllergen" ("menuItemId", "allergenId", "presence") PRIMARY KEY (item, allergen); item CASCADE, allergen RESTRICT
-- "AddOnAllergen"    ("addOnId",    "allergenId", "presence") the same
```

- **Starting allergen rows:** celery, cereals containing gluten, crustaceans, eggs, fish, lupin, milk, molluscs, mustard, nuts, peanuts, sesame, soybeans, sulphur dioxide and sulphites. This is the list of EU Regulation 1169/2011, Annex II, used as a starting point. The migration comment says it is not legally approved for any country, and it creates no `AllergenCountry` and no `CountryAllergenReview` row.
- **"Declared: none"** is `allergensDeclaredAt` set with no allergen rows. **"Not declared"** is `allergensDeclaredAt` null. No CHECK can span the two tables, so Go writes them together and a test holds it.

### 4.2 `catalogue_foundation`: changed tables, backfill and constraints

In this order, in the same migration:

```sql
ALTER TABLE "MenuItem"
  ADD "status" "MenuItemStatus" NOT NULL DEFAULT 'DRAFT',
  ADD "typeId" text NULL,                          -- MenuItemType, RESTRICT
  ADD "ingredients" text NULL,
  ADD "allergensDeclaredAt" timestamp(3) NULL;
-- "MenuItem_id_merchantId_key" UNIQUE ("id", "merchantId")
UPDATE "MenuItem" SET "status" = CASE WHEN "isArchived" THEN 'ARCHIVED' ELSE 'ACTIVE' END::"MenuItemStatus",
  "updatedAt" = CURRENT_TIMESTAMP;

ALTER TABLE "ModifierGroup" ADD "kind" "ModifierGroupKind" NOT NULL DEFAULT 'MODIFIER';
-- "ModifierGroup_id_merchantId_key" UNIQUE ("id", "merchantId")

ALTER TABLE "ModifierOption"
  ADD "merchantId" text NULL,
  ADD "addOnId" text NULL,
  ALTER "name" DROP NOT NULL,
  ALTER "priceDeltaMinor" DROP NOT NULL,
  ALTER "priceDeltaMinor" DROP DEFAULT;            -- null means "the add-on's own price"; 0 must be said
UPDATE "ModifierOption" o SET "merchantId" = g."merchantId", "updatedAt" = CURRENT_TIMESTAMP
  FROM "ModifierGroup" g WHERE g."id" = o."groupId";
ALTER TABLE "MenuItemModifierGroup" ADD "merchantId" text NULL;
UPDATE "MenuItemModifierGroup" x SET "merchantId" = i."merchantId"
  FROM "MenuItem" i WHERE i."id" = x."menuItemId";
-- both "merchantId" columns SET NOT NULL

ALTER TABLE "MealEscalation" ALTER "cityId" DROP NOT NULL;

-- sharing: DROP INDEX "MenuItemModifierGroup_groupId_key", replaced by a plain index on "groupId"
-- names:   DROP INDEX "ModifierOption_groupId_name_key", replaced by
--          "ModifierOption_groupId_name_live_key" UNIQUE ("groupId", "name") WHERE "deletedAt" IS NULL
--          "ModifierOption_groupId_addOnId_live_key" UNIQUE ("groupId", "addOnId") WHERE "deletedAt" IS NULL

-- isolation: composite foreign keys, replacing the single-column ones
--   MenuItemModifierGroup ("menuItemId","merchantId") -> MenuItem      ("id","merchantId") CASCADE
--   MenuItemModifierGroup ("groupId","merchantId")    -> ModifierGroup ("id","merchantId") CASCADE
--   ModifierOption        ("groupId","merchantId")    -> ModifierGroup ("id","merchantId") CASCADE
--   ModifierOption        ("addOnId","merchantId")    -> AddOn         ("id","merchantId") RESTRICT

-- rules
ALTER TABLE "ModifierGroup" ADD CONSTRAINT "ModifierGroup_selection_check" CHECK (
  "minSelect" >= 0 AND "maxSelect" >= 1 AND "minSelect" <= "maxSelect"
  AND ("kind" <> 'VARIANT' OR ("minSelect" = 1 AND "maxSelect" = 1))
  AND ("kind" <> 'ADD_ON'  OR "minSelect" = 0));
ALTER TABLE "ModifierOption" ADD CONSTRAINT "ModifierOption_choice_check" CHECK (
  ("addOnId" IS NULL AND "name" IS NOT NULL AND "priceDeltaMinor" IS NOT NULL)
  OR ("addOnId" IS NOT NULL AND "name" IS NULL AND "isAvailable"
      AND ("priceDeltaMinor" IS NULL OR "priceDeltaMinor" >= 0)));
```

| Change | Why | What it touches |
|---|---|---|
| `MenuItem.status`, new rows start as `DRAFT` | `isArchived` cannot express a draft | Every existing row is set from `isArchived`, one to one |
| `MenuItem.typeId`, nullable | Governed types | Existing items have none; Go requires one to activate, restore or save |
| `ModifierGroup.kind` | Purpose of a group | Existing groups become `MODIFIER`; their behaviour is unchanged |
| Nullable name and price on a choice | A choice may be an add-on (arch §6.2) | No row changes. Prisma's types become nullable, so the compiler lists every reader to fix |
| `merchantId` on two tables, composite foreign keys | The database refuses a cross-merchant link (arch §4). Offerings follow in §4.4 | Fails if one exists: the preflight finds it first |
| Drop unique `groupId` | It forbids sharing a group (v0.1 §4.5) | No data |
| Live-only name index | A deleted choice still holds its name; Express works around it with "(removed …)" names | No data. Old placeholder names stay on deleted rows |
| `CHECK`s | Rules hold even if a service is wrong | Fails if a row violates them: preflight |

Rules the database cannot hold are enforced in Go under the merchant lock and tested: an add-on choice sits only in an `ADD_ON` group; the price floor; names compared without case; group names unique within an item; one add-on once per item.

**Preflight**, read-only; every query must return no row:

```sql
-- 1. links across merchants
SELECT x.* FROM "MenuItemModifierGroup" x JOIN "MenuItem" i ON i."id" = x."menuItemId"
  JOIN "ModifierGroup" g ON g."id" = x."groupId" WHERE i."merchantId" <> g."merchantId";
-- 2. impossible selection rules
SELECT "id" FROM "ModifierGroup" WHERE "minSelect" < 0 OR "maxSelect" < 1 OR "minSelect" > "maxSelect";
-- 3. offerings at another merchant's outlet
SELECT m."id" FROM "Meal" m JOIN "MenuItem" i ON i."id" = m."menuItemId"
  JOIN "Outlet" o ON o."id" = m."outletId" WHERE o."merchantId" <> i."merchantId";
```

Any row is a defect to be understood with the product owner. The migration does not repair it silently.

### 4.3 `catalogue_foundation_contract`, after acceptance

- `ALTER TABLE "MenuItem" DROP COLUMN "isArchived"`. **Destructive**; its own approval (§14). Until then a guard test asserts that nothing reads the column.
- `ON DELETE CASCADE` becomes `RESTRICT` on `MenuItem.merchantId`, `ModifierGroup.merchantId`, `MenuSection.merchantId`, `Meal.menuItemId`, `Meal.outletId`. It waits because test and smoke clean-ups delete merchants and rely on the cascade; they are changed to delete in order first. It must land before Orders exists.

### 4.4 `offering_merchant`: an offering inside one merchant

`20261227142637_offering_merchant`, added in the review before the pull requests. `Meal` was the one catalogue link whose two sides could belong to different merchants without the database noticing: only the service and preflight query 3 checked it.

- `Meal` gets `merchantId`, filled from its item, then `NOT NULL`.
- `Meal_menuItemId_merchantId_fkey` and `Meal_outletId_merchantId_fkey` replace the two single-column foreign keys, still `CASCADE`. Their targets, `(id, merchantId)` on `MenuItem` and `Outlet`, already existed.
- No row, id or other column changes but `updatedAt`. Withdrawn offerings are held to it too: history refers to them.
- It fails, changing nothing, over an offering at another merchant's outlet. An item or an outlet that is offered can no longer be moved to another merchant either.
- Go writes the column; the Express backend only reads the table.

**Sections are left to the service, on purpose** (assessed 27 December 2026). `MenuItem.sectionId` is the one catalogue link the database does not hold to one merchant. A composite key would work, and is not worth its extra index and stricter foreign key:

- **One way in.** Only Go writes the column. Creating, saving and reordering all take the section with `SectionForUpdate`, by id **and** merchant, locked in the same transaction; another merchant's is a 404. Nothing changes a section's merchant. `TestCatalogueIsolation` tries all three.
- **Little to lose.** A section is a heading. A wrong one could not change what is sold, where, at what price or who sees it, as a wrong offering could. The item would stand under the other merchant's heading.
- **Reconsider** when another writer appears, or when a section starts to decide something (a schedule, a price, visibility: Part 2 or 3). To check a database, this must return no row:

```sql
SELECT i."id" FROM "MenuItem" i JOIN "MenuSection" s ON s."id" = i."sectionId"
WHERE s."merchantId" <> i."merchantId";
```

### 4.5 sqlc

- The module's entry in `sqlc.yaml` moves to `internal/modules/catalogue/internal/store/{queries,sqlc}`.
- Query files: `items.sql`, `images.sql`, `groups.sql`, `addons.sql`, `taxonomy.sql`, `sections.sql`, `offerings.sql`, `impact.sql`, `moderation.sql`, `escalations.sql`, `admin.sql`, `sellable.sql`.
- `sellable.sql` changes one condition: `NOT d."isArchived"` becomes `d."status" = 'ACTIVE'`.

## 5. Go module

```
internal/modules/catalogue/
  catalogue.go     contract, Module, New, route table with policies
  deps.go          the interfaces below, and Use… methods
  internal/
    rules/         pure: limits, selection, price floor, impact, review and status transitions
    items/  groups/  addons/  sections/  offerings/     merchant handlers and services
    taxonomy/      item types; the allergen list, a country's entries and its review
    images/        staging, decode, resize, publish, clean up
    moderation/    screening, verdicts, sanctions, escalations, admin reads
    storefront/    the purge outbox handler
    store/         Write, Tx (Audit, Enqueue, MerchantLock), queries, sqlc
```

`internal/store` copies the shape of `merchant/internal/store/write.go`, which is private to its module.

**What it needs from others.** Catalogue declares the interfaces; `internal/app` supplies them, as for Compliance.

| Need | From | Exists? |
|---|---|---|
| Policies: read, author, outlet availability, all-outlets availability | Merchant, `internal/access` | Gate exists; **four exported policies are new** (arch §11.3) |
| A merchant's outlets: id, name, address, status | Merchant | `OutletIDsOf`, `OutletFactsOf` exist; **a list is new** (arch §11.3) |
| Outlet points of a country, for market admins | Merchant `OutletLocations` | Yes |
| Which market a point is in | Geography `PointPolicyIn` | Yes |
| Country currency: code, symbol, minor-unit digits | Geography `Country` | **`CountryFacts` has no currency; add it** |
| Who may receive an escalation | IAM | **New: country admins only.** `AdminsHolding` also returns global admins, whom today's rule never offers (`eligibleRecipientsWhere`) |
| Outbox, moderation, object storage | `platform/*` | Yes; storage needs a **public bucket** (§7.4) |

**Dependency rules:**

- Catalogue never calls Merchant's trading or readiness (arch §3).
- Admin lists need the merchant's name and country to filter and page. They join `MerchantAccount` and `Outlet` read-only in SQL, as `HasFlaggedDish` already does. This is an exception to "another module's data only through its contract", so it is recorded in `docs/table-ownership.md`. Every other read uses the contract.

## 6. HTTP endpoints

### 6.1 Merchant, `/api/merchant/v1/catalogue`

| Method and path | Purpose | Policy |
|---|---|---|
| `GET /context` | Currency, outlets, sections, types, tags, allergens for the country, limits. **No tax settings** (§8.2) | read |
| `GET /items` · `GET /items/{itemId}` | List with filters; detail | read |
| `POST /items` | Create; may include offerings | author |
| `PUT /items/{itemId}` | Shared definition, photos, ordered group ids | author |
| `POST /items/{itemId}/status` | Activate, archive, restore. Activate and restore run the checks of arch §5.1 | author |
| `DELETE /items/{itemId}` | Soft delete | author |
| `PUT /items/order` | Order within a section | author |
| `PUT /items/{itemId}/offerings` | Which outlets, and each price. Each change carries what the merchant saw there: offered or not, and the price | author |
| `GET`, `POST /modifier-groups` · `GET`, `PUT`, `DELETE /modifier-groups/{groupId}` | Group library | read / author |
| `POST /modifier-groups/{groupId}/impact` | Preview; writes nothing | author |
| `GET`, `POST /add-ons` · `GET`, `PUT /add-ons/{addOnId}` | Add-on library | read / author |
| `POST /add-ons/{addOnId}/impact` · `/archive` · `/restore` | | author |
| `GET`, `POST /sections` · `PATCH`, `DELETE /sections/{sectionId}` · `PUT /sections/order` | Sections | read / author |
| `POST /images/uploads` · `DELETE /images/uploads/{uploadId}` | Staged photo | author |
| `PATCH /outlets/{outletId}/offerings/{offeringId}/availability` | Sold out at one outlet | outlet availability |
| `PATCH /modifier-options/{optionId}/availability` · `PATCH /add-ons/{addOnId}/availability` | Sold out everywhere | all-outlets availability |

- **read** = `outlets.read`; **author** = `menu.manage`; **outlet availability** = `listings.availability.manage` for the outlet in the path; **all-outlets availability** = the same permission and a member who covers every outlet.
- The merchant must be `ACTIVE`. That is today's rule and the default of `Gate.Permission`.
- The outlet is in the path so the existing `OutletPermission` gate applies, instead of a scope check inside a handler.

### 6.2 Admin, `/api/admin/v1/catalogue`

| Method and path | Permission |
|---|---|
| `GET /overview` · `/items` · `/items/export` · `/items/{itemId}` | `merchants:meals:read` |
| `POST /items/{itemId}/approve` · `/send-back` | `merchants:meals:moderate` |
| `POST /items/{itemId}/status` | `merchants:meals:enforce` |
| `GET /modifier-groups` · `/modifier-groups/{groupId}` (the review queue, with "used by") | `merchants:meals:read` |
| `POST /modifier-groups/{groupId}/approve` · `/send-back` | `merchants:meals:moderate` |
| `GET /add-ons` | `merchants:meals:read` |
| `POST /add-ons/{addOnId}/approve` · `/send-back` | `merchants:meals:moderate` |
| `GET /offerings` · `/offerings/{offeringId}` | `merchants:meals:read` |
| `POST /offerings/{offeringId}/hide` · `/unhide` | `merchants:meals:moderate` |
| `POST /offerings/{offeringId}/suspend` · `/reinstate` | `merchants:meals:enforce` |
| `GET /offerings/{offeringId}/escalation-recipients` · `POST …/escalate` | `merchants:meals:moderate` |
| `GET /escalations` · `POST /escalations/{id}/resolve` | read / moderate |
| `GET /item-types` · `GET /allergens` · `GET /countries/{countryId}/allergens` | `settings:food_tags:read` |
| `POST /item-types` · `PATCH /item-types/{typeId}` · `POST /allergens` · `PATCH /allergens/{allergenId}` | `settings:food_tags:write`, global scope. An allergen on a country's list cannot be withdrawn: `ALLERGEN_IN_USE` (409) |
| `PUT /countries/{countryId}/allergens` | `settings:food_tags:write`, that country in scope. Ends an open approval |
| `POST /countries/{countryId}/allergens/approve` | `settings:allergens:approve` (**new key**), that country in scope. Needs the source and the entries the admin read: a changed list is `409 CATALOGUE_CHANGED`, an empty one is refused |

- Item, group and add-on verdicts and sanctions also need country or global scope: 403 `DISH_WIDE_ACTION_NEEDS_COUNTRY_SCOPE`.
- Sanctions carry the state the admin saw; a changed one is `409 STATUS_CHANGED`.
- **Approve and send-back carry the `updatedAt` the admin read.** Changed content is `409 CATALOGUE_CHANGED` and nothing is decided. A merchant's edit between the read and the verdict can then never be approved unseen.
- The new key is added to the Go permission catalog and synced with `task admincatalog`.

### 6.3 Error codes

- **Kept from Express:** `INVALID_PRICE`, `INVALID_RULE`, `DUPLICATE_MEAL_NAME`, `TOO_MANY_GROUPS`, `REQUIRED_GROUP_UNSATISFIABLE`, `OPTIONS_ZERO_OUT_DISH`, `MODIFIER_GROUP_UNRESOLVED`, `MEAL_BANNED`, `ESCALATION_ALREADY_PENDING`, `IMAGE_TOO_SMALL` and the others the ported rules raise.
- **New:** `CATALOGUE_CHANGED` (409, stale save), `IMPACT_CONFIRMATION_REQUIRED` and `IMPACT_CHANGED` (409), `ITEM_INCOMPLETE` (400, activation), `DUPLICATE_ADD_ON_NAME` (409), `ADD_ON_ARCHIVED` (409), `DUPLICATE_ADD_ON_ON_ITEM` (409, the same add-on through two groups), `GROUP_IN_USE` (409, delete), `OFFERING_CHANGED` (409, stale offerings save).
- `DUPLICATE_GROUP_NAME` is kept from Express.

## 7. Writes

### 7.1 One transaction per write

1. Validate the input. Process new photos (no transaction open).
2. Begin. For authoring, take `pg_advisory_xact_lock` for `catalogue:<merchantId>`.
3. Re-read what the rules depend on. For **every active item the change reaches**, check the floor, group names, one add-on once, and that compulsory groups can be satisfied. Recompute the impact if the edit is shared. Draft and archived items are checked when they are activated or restored.
4. Conditional update on `updatedAt`; no row means `409 CATALOGUE_CHANGED`. Offerings compare the expected state instead (arch §7).
5. Recompute the review status of affected items (`nextDishReview`).
6. Write the `AuditLog` row, any `MerchantNotification`, any outbox event. Commit.
7. After commit: dispatch the outbox; delete replaced photos, best effort.

The merchant lock is needed because two saves can each pass the price floor and break it together. Authoring by one merchant is rare enough that serialising it costs nothing noticeable. Admin group verdicts take it too, because they move item statuses.

### 7.2 Sold out

- No merchant lock, except for a choice in a compulsory group, which could make items impossible to order.
- The request states the value the person saw. Setting the value it already has succeeds, so a double tap is harmless.

### 7.3 Audit

| Actor | Actions |
|---|---|
| Admin | Existing names, unchanged: `menu_item.{approved,sent_back,suspended,banned,reinstated,unbanned}`, `modifier_group.{approved,sent_back}`, `meal.{hidden,unhidden,suspended,reinstated}`, `meal_escalation.{created,resolved}`. New: `add_on.{approved,sent_back}`, `menu_item_type.{created,updated}`, `allergen.{created,updated}`, `country_allergens.{changed,approved,approval_ended}` |
| Merchant user (new) | `menu_item.{created,updated,status_changed,deleted}`, `meal.{offered,withdrawn,price_changed,availability_changed}`, `modifier_group.{created,updated,deleted}`, `modifier_option.availability_changed`, `add_on.{created,updated,archived,restored,availability_changed}`, `menu_section.{created,renamed,deleted,reordered}` |

- A shared edit records the ids of the affected items in `metadata`. An allergen change records before and after in full.
- **One row for each entity changed.** An item with its photos, tags, allergens and group links is one entity, so saving it is one row. An offerings save that changes three outlets is three rows, because the ERP reads history per offering. A test asserts the count.
- **The ERP's offering history splits by actor.** `listings.service.ts` reads the last 20 rows of the offering. The new read returns admin decisions and merchant activity as two lists, so sold-out changes cannot push decisions out.

### 7.4 Images

Same behaviour as today: JPEG, PNG or WebP up to 5 MB; shortest side at least 600 px; longest side reduced to 1600 px; the original kept privately; staged uploads published before the transaction and removed if it fails.

| Step | How |
|---|---|
| Upload | Presigned, size-bound `PUT` to `staging/…` (`objectstore.StagingKey`, `PresignPutSized`) |
| Check | `Head` for the size, then the image header for type and dimensions (at most 40 megapixels) **before** decoding pixels |
| Decode and resize | Go standard library plus `golang.org/x/image` (WebP decoding, scaling). Apply the photo's EXIF rotation, which the standard library ignores. Flatten transparency onto white |
| Publish | **JPEG** master to the public bucket. Neither the standard library nor `golang.org/x/image` encodes WebP, and the libraries that do need C or are small third-party projects (ADR-0007 confirms the choice). The storefront's image optimiser already serves AVIF and WebP from any master |
| Existing masters | Stay WebP and keep their keys. No reprocessing |

- **Needs Go ADR-0007**: rule 9 requires one for the new dependency, and Go ADR-0005 covers only the private bucket.
- **Needs configuration**, with Express's names: `R2_PUBLIC_ENDPOINT`, `R2_PUBLIC_BUCKET_NAME`, `R2_PUBLIC_ACCESS_KEY_ID`, `R2_PUBLIC_SECRET_ACCESS_KEY`, `R2_PUBLIC_CDN_URL`. Unset: uploads answer 503 `STORAGE_NOT_CONFIGURED`, everything else works.
- At most two decodes at once per process: a 40-megapixel photo takes about 160 MB in memory.

### 7.5 Moderation

- Screening uses `platform/moderation.ScreenText` over item name, description, portion size and ingredients (all of them in a draft too, which enters the queue only when activated); group name, description and choice names; add-on name and description. Only changed text is screened.
- A new group or add-on whose text matches unresolved content inherits the hold.
- `HasFlaggedMeals` keeps its name and signature and counts flagged groups and add-ons as well as items.
- Reasons are read from `AdminActionReason`, the country's own row before the global one (pattern: `merchant/internal/store/queries/review.sql`).
- Add-on verdicts reuse the notification types `MEAL_OPTIONS_APPROVED` and `MEAL_OPTIONS_REJECTED` and the group send-back reasons. No enum value or seed is added.

### 7.6 Storefront purge

The topic `catalogue.storefront.purge` has one handler. It calls the storefront's `/api/revalidate` with the tag `city-inventory`. It needs `CUSTOMER_APP_URL` and `STOREFRONT_REVALIDATE_SECRET`; unset, it acknowledges and logs once, as Express does. Ordinary merchant edits rely on the 60-second revalidation.

## 8. Express changes

### 8.1 What stays keeps working

| Where | Change |
|---|---|
| `lib/visibility.ts` | `isArchived: false` becomes `status: "ACTIVE"` |
| `services/menus.service.ts` | Reads `status`. Drafts are left out of the items a menu can pick; the answer's `isArchived` is derived from `status`, so its screens do not change |
| `merchant.discount.service.ts` | `isArchived: false` becomes `status: "ACTIVE"` |
| `customer.storefront.service.ts` (`presentGroups`) and `customer.cart.service.ts` | One shared `presentChoice`: name and price from the add-on when there is one. A choice is dropped if its add-on is archived or not visibly reviewed, and unavailable if the add-on is. An `ADD_ON` group with no choices left is dropped; `maxSelect` is capped to what remains |

The wire shape (`id`, `name`, `priceDeltaMinor`, `isAvailable`) does not change, so the **Customer App needs no change in Part 1**. Items without a section still show under "More".

### 8.2 One new read

`GET /api/merchant/v1/menu-pricing?menuItemIds=…`, gated like the current menu reads:

- **always** the tax settings that `/menu/context` returns today, which the item form previews with (`MealForm.tsx:424`);
- for the ids given, the offer and tax figures per item and outlet, from the existing `priceAtOutlet` and tax code.

### 8.3 Removed, and what must not be

Removed: every route under `/merchant/v1/menu` except `/menus*` and `/images*` (menu logos), and every route under `/admin/v1/merchants/meals` except `/menus*` and `/reasons*`.

**`/menu/context` goes only when all its readers have moved.** They are more than the item form: the item list, arrange, options and item pages, both offers pages, the outlet application page and `lib/merchant/outlet-applications.ts`, and `MenuForm.tsx`. They take currency, outlets and lists from Go's `/catalogue/context`; the item form takes tax from `/menu-pricing`.

### 8.4 Guard

`modules/meals/catalogue-writes.guard.test.ts`, after `merchant-writes.guard.test.ts`: no source under `apps/backend/src` or `packages/database/src` writes the Go-owned tables or reads `isArchived`. The Go tables join `soleWriters` in `iam/internal/archtest/writers_test.go`.

## 9. Portal (`apps/merchant-dashboard`)

| Area | Change |
|---|---|
| `lib/queries/menu.ts` (527 lines), `lib/merchant/menu.ts`, `app/api/menu/**` | Point to `/catalogue`; `expectedUpdatedAt` on saves; pricing from `/menu-pricing` |
| Every reader of `getMenuContext` and `useMenuContext` (§8.3) | Go's `/catalogue/context`; tax from `/menu-pricing` |
| `components/meals/MealForm.tsx` | Type, ingredients, allergens, draft and activate, ordered group picker; names the outlets and prices an edit reaches. **Offerings become their own save** |
| `lib/menu/media.ts` | Item photos upload through Go; menu logos still through Express |
| `ModifierGroupSheet.tsx`, `ModifierLibrary.tsx`, `lib/menu/option-groups.ts` | Kind; for `ADD_ON`, pick add-ons with an optional group price; "used by" list; shared editing |
| New: add-on library | List, create, edit (with allergens), archive, restore, sold out |
| New: allergen picker | "Contains", "may contain", "none"; "not declared" until answered. Says that an item's declaration covers its own choices |
| New: impact dialog | Used by groups and add-ons |
| `MealOutletAvailability.tsx`, `MealLifecycleActions.tsx`, `MealReviewNotice.tsx`, `MealOptionGroupIssues.tsx` | New endpoints; add-on verdicts |
| `MealDiscountNotice.tsx` | Reads `/menu-pricing` |
| `MenuArranger.tsx` | Same behaviour, new endpoints |
| `components/menus/**` | Unchanged; still Express |

A 409 keeps what the merchant typed and offers to reload.

## 10. ERP (`apps/erp`)

| Area | Change |
|---|---|
| `app/(dashboard)/meals/{page,dishes,listings}`, `app/api/merchants/meals/**`, `app/api/meals/{listings,escalations}/**` | Point to `/api/admin/v1/catalogue` |
| `MealModerationActions.tsx`, `ModifierGroupModerationActions.tsx`, `ListingControls.tsx`, `EscalationResolveButton.tsx` | New paths; expected state |
| Item page | Group kind; add-ons with their verdict; "shared with N items" |
| New: group and add-on review queues | Approve, send back, "used by"; the version read is sent with the verdict |
| New: item types, under Food tags | Add, rename, order, withdraw |
| New: allergens, under Food tags | The platform list; a country's entries; approval with its source. States plainly when a country is not approved |
| Outlet page: listings, `OutletMenusPanel`, `OutletMealPlanReadiness` | Listings from Go; menus still Express |
| `meals/reasons/**` | Unchanged; still Express |

## 11. Tests and acceptance criteria

### 11.1 Tests

- **Rules:** the ported Express unit cases, plus kinds, group prices, floor (including the pick-one case of §3.3), activation, duplicate names, one add-on once, and impact as table tests.
- **Schema:** each `CHECK` and foreign key refuses the row it exists for, including a cross-merchant add-on.
- **Migration:** on an empty database **and** on a scripted legacy one: archived items, a deleted choice whose name is reused, an orphan group, an item with ten groups, sanctions, an open escalation. Also a run that must fail on a cross-merchant link and change nothing.
- **Listable parity:** one shared fixture set. Go's `SellableListings` and Express's `SELLABLE_MEAL_WHERE` give the same ids, and the migration leaves the set unchanged.
- **Customer parity:** the full storefront, item detail and `/cart/price` **responses** before and after on the same fixtures, compared byte for byte, not only ids.
- **Audit:** one row per changed entity (§7.3), none for a refused or unchanged one.
- **Allergens:** "none" and "not declared" stay distinct through save, read and edit; a withdrawn allergen still shows where declared; changing a country's entries ends its approval.
- **Concurrency:** two saves that together break the floor (one must fail); stale `updatedAt`; a verdict on content edited since it was read; an offerings save against a price changed meanwhile, and one that succeeds although the item was marked sold out meanwhile; impact changed between preview and save; archiving an add-on while it is being added to a group.
- **Authorization:** `TestEveryRouteHasAnExplicitPolicy`, `TestEveryAdminRouteHasAPermission`, `TestIsolationMatrix` extended to every new route, for three merchant roles and three admin tiers.
- **Readiness and trading:** a draft does not satisfy readiness; a sold-out item still does; a caller's uncommitted write is seen.
- **Images:** rotated, transparent, oversized-by-pixels, truncated and mislabelled files.
- **Portal and ERP:** unit tests for the impact dialog, kinds and 409 handling.
- **Smoke scripts:** `meals.smoke`, `meals.adminModeration.smoke` and `meals.listings.smoke` retire with the code they test. `customer.meals`, `customer.cityBrowse`, `admin.scope`, `meals.menus` and `meals.reasons` get new fixtures.

### 11.2 Acceptance

1. A Merchant Admin creates a draft without an outlet, completes it, activates it and offers it at two outlets at different prices.
2. "Extra cheese" is created once, used in two groups on three items, repriced with a correct preview, and one group keeps its own price.
3. A shared edit without its impact key is refused by the API, not only by the Portal.
4. No sequence of saves produces a price of zero or below at any outlet.
5. Flagging an add-on hides that choice only. Flagging a group takes its items off sale.
6. An Outlet Manager marks an item sold out at their outlet, gets 404 for another outlet and 403 for a price.
7. Merchant B gets 404 for every id of Merchant A.
8. A market admin sees only items sold in their market and cannot act item-wide.
9. Every merchant and admin write leaves the audit rows of §7.3.
10. The storefront shows the same items, prices and choices before and after the cutover.
11. No Express source writes a Go-owned table, and every screen that used `/menu/context` still works.
12. An item is saved with "contains milk", "may contain nuts"; another with "none"; a third shows "not declared". The ERP shows the same three answers.
13. An admin with the new permission approves a country's allergen list with its source; changing the list ends the approval.
14. An admin cannot approve an item, group or add-on the merchant edited after the admin opened it.
15. A market admin's escalation offers country admins only.
16. A global admin adds an item type in the ERP and a merchant can pick it; no merchant route can create one.

## 12. Working order and pull requests

Part 1 is **one branch, `catalogue-part-1`, and one pull request in each repository**, linked to each other. The order below is how the work is built inside them. Nothing is merged, released or reported as a stage on the way.

1. **Rules.** Go ADR-0007 (public media and the image library). Rename `meals` to `catalogue`. Port the pure rules with their tests. No behaviour changes.
2. **Contracts.** Merchant's policies and outlet list, Geography's currency, IAM's country-admin recipients.
3. **Schema.** The migration, `schema.prisma`, preflight, legacy fixtures.
4. **Merchant side in Go.** Items, images, allergens, groups, add-ons, impact, sections, offerings.
5. **Admin side in Go.** Queues, verdicts, sanctions, escalations, item-type and allergen administration.
6. **Express.** Reader changes, `/menu-pricing`, removals, guard.
7. **Portal and ERP.**
8. **Whole-part verification** (§11), review, fixes, documents.

**Merging**

- Go first, then DailyBread (`CLAUDE.md`, *Schema rules* 5). DailyBread's CI builds its database from Go `main`, so it cannot be green before the Go merge. Until then the pair is proven locally: a database built from the Go branch, `pnpm db:check`, both suites and the walk.
- Between the two merges, `main` in both repositories together would contain two writers. Keep it to minutes and do not run or release that combination.
- **The clean-up of §4.3 is a small second pair**, after acceptance and with its own approval, because it drops a column.

## 13. Cutover, rollback and recovery

### 13.1 Cutover, one maintenance window

For the local development database, which holds no catalogue row, steps 1 to 6 are run as written and take minutes. For any other database:

**Before:** merchant Parts 1 to 4 are released there by their own records; rehearsal done on a populated scratch copy; configuration of §7.4 and §7.6 set.

1. Run the preflight (§4.2). Any row stops the cutover.
2. Stop Express and Go.
3. Take a database dump and check that it restores into a scratch database.
4. Save the set of listable offering ids.
5. `atlas migrate apply --tx-mode all`, so that both catalogue migrations are applied or neither is (by default Atlas commits each file, and a bad row found by the second would leave the first). Then `task admincatalog -- sync`, read it, then `-apply`.
6. Compare the listable set with step 4: it must be identical.
7. Release Go, Express, Portal, ERP and gateway together.
8. Check: create, edit and archive an item; approve a flagged one; open its storefront page; run the readiness check on one outlet.
9. Reopen.

### 13.2 Going back

| When | How |
|---|---|
| After the migration, before reopening | Restore the dump of step 3 and release the previous versions |
| After reopening | **Fix forward.** Restoring would lose merchants' changes. A read-only stop is available by answering 503 to catalogue writes at the gateway |

Pointing the gateway back to Express after the migration is **not** a rollback: Express cannot write groups under the new constraints and does not know drafts or add-ons.

## 14. Destructive-operation gates

Each needs the product owner's explicit approval. Approving this plan does not grant it.

| Gate | Operation | State |
|---|---|---|
| **G1** | The four merchant migrations on the local development database | **Approved and done**, 27 December 2026 |
| **G2** | `catalogue_foundation` on the local development database: rewrites rows (none today), replaces two indexes and three foreign keys | **Approved and done**, 27 December 2026 |
| **G2b** | `offering_merchant` on the local development database: adds a column, replaces two foreign keys with stricter ones | **Approved and done**, 27 December 2026 |
| **G3** | `catalogue_foundation` and `offering_merchant` on any other database | At that time |
| **G4** | Drops `Menu`, `MenuMeal`, `MenuItem.isArchived` and `MealEscalation.cityId` (§21.9) | **Not approved.** No such migration exists |
| **G5** | Restoring a dump over a database | At that time |

No step resets a Docker volume, truncates a table, deletes a merchant's row or removes an existing photo.

## 15. Blockers

**Nothing blocks the start of Part 1.**

| # | Item | Stops | Cleared by |
|---|---|---|---|
| **B1** | The development database was four migrations behind | Nothing now | Done, 27 December 2026 |
| **B2** | Decisions D-4, D-4b, D-4c, D-5, D-13, D-17 | Nothing now | Product owner, 27 December 2026 |
| **B4** | D-14: is there a production database? | Any database but the local one | Product owner |
| **B5** | Credentials for a public bucket in Go | Uploading photos in the walk (§11.2). Everything else can be built and tested without them, with the store faked | Product owner puts the five values of §7.4 in `backend/.env`. Express's local `.env` already has all five set, under the same names |
| **B6** | Each country's allergen list | Opening that country to customers, never Part 1 | Someone qualified for that country |

## 16. Checklist

- [x] **1.0** Decisions recorded; architecture v0.2 and this plan corrected; development database up to date (27 December 2026)
- [x] **1.1** ADR-0007; module rename; rules ported with their tests
- [x] **1.2** Contract functions: policies, outlets, currency, escalation recipients
- [x] **1.3** Migrations (§4.2, §4.4) and `schema.prisma`; rehearsed on an empty and a populated scratch database
- [x] **1.4** Image pipeline and public bucket
- [x] **1.5** Items, allergens, offerings, sections
- [x] **1.6** Groups and add-ons, with impact
- [x] **1.7** Moderation queues, sanctions, escalations, admin reads, item-type and allergen administration
- [x] **1.8** Audit, outbox, storefront purge
- [x] **1.9** Express: retained readers, `/menu-pricing`, removals, guards
- [x] **1.10** Portal
- [x] **1.11** ERP
- [ ] **1.12** Automated tests cover the acceptance criteria; criterion 10 is covered by the rehearsal of §18. The signed-in walk was done on 27 December 2026 (§18). **Open:** one real photo upload (B5). If a production database exists (B4), the rehearsal is repeated on a copy of it before its cutover
- [x] **1.13** Review and fixes; `table-ownership.md`, `docs/catalogue.md` (new module reference), `DailyBread/docs/meals.md`, `terminology.md`, `PROGRESS.md`, all three `CLAUDE.md` files
- [ ] **1.14** Both pull requests merged (open). Local database migrated (G2): done 27 December 2026, after a dump and a rehearsal
- [ ] **1.15** Clean-up pair (G4), after acceptance

## 17. What the revision of 27 December 2026 changed

Every item of `RECONCILIATION.md` §6.3, and where it went.

| Problem | Corrected in |
|---|---|
| Removing `/menu/context` broke the item form and the menu form, and seven more readers found since | §6.1, §8.2, §8.3, §9 |
| Menu-logo upload lived in a file the plan deletes | §3.3 |
| A draft with only a name cannot be stored | arch §5.1: name and base price |
| Retained Express code still read `isArchived` | §3.3, §8.1, §8.4 |
| A pull request would have failed `db:check`; the cutover pair omitted `schema.prisma` | §4, §12: one migration, one pair |
| Missing rules: duplicate group names, one add-on once, activation, drafts at outlets, stale offerings, groups in use | arch §5.1, §6.7, §7; §4.2, §6.3, §7.1 |
| Verdicts carried no version | §6.2 |
| Shared groups had no queue; the dot counted items only | §6.2, §7.5, §10 |
| Escalations would have gone to global admins | §5 |
| Merchant activity would have hidden admin decisions | §7.3 |
| The migration did too much in the cutover | §4: constraints in one step; `RESTRICT` moved to the clean-up |
| Tests compared ids only | §11.1 |
| "Some database tests commit rows" was wrong | §2 |
| The price floor ignored a group's maximum | §3.3; arch §8 |
| `MealEscalation.cityId` would have forced Go to write a retired value | §3.1, §4.2 |
| Allergens were optional | §4.1, §6, §9, §10, §11 |
| Pull requests read as phases | Header, §12 |

## 18. What the implementation changed (27 December 2026)

- **Staff availability is in Part 1**, for offerings, by the product owner's authorization. `STAFF` gained `listings.availability.manage`; routes that reach every outlet use `Gate.EveryOutlet`, which refuses staff whatever their scope.
- **A withdrawn cuisine or dietary tag may stay** on an item that has it, as an allergen may. Refusing it blocked every later save of that item.
- **Reason actions are the audit verbs** (`menu_item.sent_back`, …), as the reason library already stores them.

### Development database (27 December 2026)

All of it is the **local development database only**, with the product owner's approval, after a dump and a rehearsal each time. None of it is a deployment.

- The four migrations of merchant Parts 2 to 4: 17 of 21 applied became 21.
- `20261227120043_catalogue_foundation`: 22.
- `20261227142637_offering_merchant`: 23 of 23. No existing row changed.

The database holds no merchant, outlet or catalogue row. `pnpm db:check` exits 0 and no constraint is unvalidated.

### Rehearsal on representative legacy data (27 December 2026)

Disposable databases on the local server, filled through the pre-Part-1 Prisma client: 14,558 rows, 3 merchants in 2 countries, 2,019 items in every state, 2,021 groups, meal plans, a menu, discounts, escalations and audit rows. It is made-up data, not a copy of a live database.

- **Valid data:** every preflight query returned nothing. The migration applied (42 statements, under a second). No row was lost, no id changed, and only `updatedAt` moved on `MenuItem` and `ModifierOption`. Every meal-plan, menu, discount and audit reference still resolved. No unvalidated constraint, no invalid index; Atlas and `db:check` found no drift.
- **Customer parity (criterion 10):** 280 storefront, item, discovery and `/cart/price` answers, recorded with the old Go and Express backends before and the new ones after, were byte-identical. Turning one item into a draft changed 54 of them, so the comparison does see differences.
- **Listable parity:** Go's `SellableListings` and Express's `SELLABLE_MEAL_WHERE` counted the same offerings at every outlet.
- **Invalid data:** a cross-merchant group link, a minimum above the maximum and a maximum of 0 each stopped the migration, which left the schema and the rows as they were. It applied once the row was repaired.
- **`offering_merchant` (§4.4)** then filled the merchant of all 4,038 offerings, changed nothing else but `updatedAt`, and kept every meal-plan, menu and escalation reference. An offering at another merchant's outlet stopped it. With Atlas's default the first migration stayed applied; with `--tx-mode all` neither did. After the row was repaired both applied.
- **What merchants will notice:** an item already on the menu needs an item type at its next save, and a group whose maximum is above its number of choices must have it lowered.

### Signed-in walk (27 December 2026)

In a browser, against a disposable database, with real development sign-ins. No defect was found in the catalogue.

- **Merchant Portal, as a Merchant Admin:** an item saved as a draft, offered at one of three outlets at the inherited price, put on the menu, marked sold out there and made available again.
- **Storefront:** the item appeared at that outlet only, at that price, and showed as sold out. `POST /cart/price` refused it while sold out and accepted it afterwards.
- **ERP, as a super admin, read only:** the item, its price, its outlet and its review state.
- **Not walked:** photo upload, option groups and add-ons, the Outlet Manager and `STAFF` roles, and ERP decisions. Automated tests cover them, photo upload with a fake store.
- **The build was the one before `offering_merchant` (§4.4)**, on a database without it. That change rests on its own tests (`TestOfferingMerchantMigration`, `TestCatalogueConstraints`) and the rehearsal above.

**A real photo upload: verified 29 December 2026 (§19).** Go needs the five `R2_PUBLIC_*` values of §7.4, for a bucket confirmed to be development-only, and the private bucket must let the Portal's origin `PUT` with a `Content-Type`. Without them adding a photo answers 503 `STORAGE_NOT_CONFIGURED`.

## 19. Part 2 record: Outlet Catalogue Management (29 December 2026)

What runs: `../catalogue.md`. The product owner's decisions of 28 December 2026 are in the architecture document (arch §20). One branch per repository, `catalogue-part-2`; merged as Go #63 (`a26d019`) and DailyBread #97 (`733a856`).

### What it added

- **Outlet prices:** the item's price, the outlet's own, or an amount or a percentage more or less. Half-up to the smallest unit; refused below one unit or above the ceiling.
- **Sold out at one outlet** for a choice or an add-on, as well as an item, and until a time if wanted. The time is read from the clock, so nothing has to run for the item to come back.
- **Sections in one outlet's own order**, shared by its menus.
- **Menus** that belong to the merchant and are assigned to outlets, with weekly and special-date hours, and draft, published and retired states.
- **Combos** with slots: a fixed price, and upcharges for choices.
- **Scheduled changes** of a price or of a menu's publication: one pending per value, carried out by a job, checked again when due. One that no longer works changes nothing, and the merchant is told.
- **A reason for closing an outlet**, in the Merchant module.
- **Customers saw no menu and no combo** until Part 3.

### Migration `20261228202009_outlet_catalogue`

It adds, and drops nothing. Existing menus, their items and their pictures are copied into the new tables with their ids. `Menu`, `MenuMeal` and `MenuItem.isArchived` stay until their removal is approved (§21.9).

- **Rehearsed** on an empty database, on one filled with legacy menus and related rows, and against invalid data, where it stopped and changed nothing (`TestOutletCatalogueMigration`).
- **Applied to the local development database only**, after a dump: 24 of 24 migrations. The 117 tables that existed before held the same rows afterwards. No constraint is unvalidated, no index invalid, and `pnpm db:check` exits 0. That database holds no merchant, outlet, item or menu, so the copying of menus is proved by the rehearsal, not there.

### Signed-in walk (29 December 2026)

Real development sign-ins in a browser set to Tokyo time, a disposable database, outlets in Nairobi and Lagos.

- **Merchant Admin:** an outlet price by percentage, a combo, a menu with hours at two outlets, publishing it by hand and scheduling it, sections arranged at one outlet, an outlet closed with a reason and reopened. A scheduled outlet price was carried out within 30 seconds of its time. One made impossible after it was scheduled failed, changed nothing and said why.
- **Outlet Manager and `STAFF`, at one outlet:** a choice sold out, then until 17:00 the next day on the outlet's clock, then back. The other outlet answered 404. Writing menus, scheduling and arranging answered 403, and so did closing the outlet for `STAFF`.
- **ERP, with read permissions only:** menus, scheduled changes, an item, a combo, outlet prices and an outlet's menus.
- **Found and fixed:** the Portal's menus page crashed once a menu existed; its availability route dropped the closing reason; and a failed scheduled change could be missed, because the Portal has no notifications page yet. Meals and Scheduled changes now show it for a week.
- **Real uploads, to the development buckets:** an item photo and a menu picture, from the browser through Go to the public address. Both were there after a reload, and the ERP and the storefront route served the item's. The files hold no metadata (the photo sent had a location in it). A picture too small was refused. Taking both off deleted the public files.
- **Also walked:** a scheduled publication, carried out 8 seconds after its time; special-date hours; the closing reason in the ERP; and the storefront route, which shows no menu, combo or closing reason.
- **Walked afterwards, and passed:** an add-on sold out at one outlet and not at another.
- **Not walked in Part 2:** the customer app's own pages (Express's smoke scripts ran against the new schema). Part 3 walked them (§20).

### Before release

- **The five `R2_PUBLIC_*` values** (§18) in the environment it is released to. Without them an upload answers 503 `STORAGE_NOT_CONFIGURED`; everything else about a menu works without a picture.
- **If a production database exists:** a rehearsal on a copy of it. Whether one exists is still open (D-14).
- **Express and Go are released together with the migration**, because Express's menu writers are gone.

### Settled by Part 3

- Menu names and descriptions are screened as item text is (§20).

## 20. Part 3 record: Publication and Marketplace Integration (29 December 2026)

What runs: `../storefront.md` (API, quote contract, delivery boundary, allergen gate, module ownership) and `../catalogue.md`. The product owner's decisions A to H: arch §20.1. One branch per repository, `catalogue-part-3`.

### What it added

- **Publication takes effect.** Until an outlet publishes a menu it sells everything it offers; from then on its published menus say what it sells. One rule decides what is on sale, and explains it to merchants and admins.
- **Customer reads in Go:** discovery, an outlet, an item, and combos, with menus, serving times, allergens and what is sold out. Modules `storefront`, `delivery`, `promotions` and `tax`; none of them owns a table.
- **A selection quote** that validates and prices, and tells a changed price from a changed selection. In process it is the contract for Orders.
- **Delivery reach** in one place, the radius rule unchanged.
- **Names of menus and sections** screened, held, and reviewed in the ERP (*Menu names*).
- **The allergen gate** in Geography's country readiness.
- **Customer app:** menus on an outlet's page, next serving times, allergens, combos, a price from the backend for every selection, and a changed price that waits for the customer's yes. No basket and no checkout.
- **Portal:** what customers see at each outlet and why; what publishing or retiring will change, before it is done.
- **ERP:** *Menu names*, the new reasons an offering is not on sale, and the allergen approval on a country's page. No new role or permission.

### Migration `20261228231018_customer_menus`

It adds the review columns of `CatalogueMenu` and `MenuSection` and the table `OutletCatalogue`, and drops nothing. An outlet that has a published menu when it runs is marked as selling by its menus; one whose menus were only published and retired in the past is not.

- **Rehearsed** on an empty database, on a populated one (`TestCustomerMenusMigration`), and on a populated copy of the Part 2 walk's database.
- **Applied to the local development database only:** 25 of 25. `pnpm db:check` finds no difference.

### Express: what went and what stays

- **Gone:** the discovery, outlet, meal and `/cart/price` routes, `/menu-pricing`, the delivery radius, the visibility rule, list prices, cart and line pricing, and `lib/outlets`. The internal routes they used are gone from Go: `/internal/v1/customer/outlets/trading`, `/internal/v1/geography/{delivery-policy,market}`.
- **Stays** (`../storefront.md` § *What Express keeps*): the writing of offers and tax settings, cuisines, hero promotions, the customer's account, addresses and markets. One internal route was added for the offer pages, `POST /internal/v1/merchants/selling`; it is narrower than the one it replaced.
- **No table was dropped.** `Menu`, `MenuMeal` and `MenuItem.isArchived` wait for approval (§21.9).

### Tests

- **Rules that moved** give the figures Express gave: cases written by the Express code before it was deleted (`../storefront.md` § *Fixtures*).
- **On a database** (`internal/app/storefront_test.go`): menus and what they govern, the explanation held equal to the rule, held names, prices, changed prices, every problem of a selection, an address and what reaches it, what is never in a public answer, a quote inside a caller's transaction, two publications at once, the allergen gate.
- **Pure:** serving times (boundaries, past midnight, both clock changes, special dates), reach, offers, tax, ranking.
- **DailyBread:** Express, Portal and ERP suites, the customer app's rule scripts, `db:check`, and the four builds.

### Signed-in walk (29 December 2026)

A browser, a disposable database since dropped, real development sign-ins: Merchant Admin in the Portal, Super Admin in the ERP, the customer app signed out.

- **Publication:** an outlet without a menu showed everything it offers; the first publication named what customers would stop seeing, then did that; several menus together; retiring them one by one, the last with the warning that nothing is left to sell. The outlet then left the marketplace and its page answered 404, while the merchant's other outlet, which never had a menu, sold everything still.
- **Serving times:** a breakfast item greyed with its next serving time, and quoted for that time.
- **Prices:** a variant and an add-on, a combo with an upcharge and a choice inside a part, tax and delivery. A price raised while the page was open was announced, and used only after "Use the new price".
- **Sold out while the page was open:** the price became "sold out" and offered to reload.
- **Delivery:** with a pin in the centre, an outlet 12 km away left the list, and its own page and its item said that it does not deliver there. A city without outlets says so.
- **Held name:** the menu was called "Menu" for customers with its items on sale; the ERP sent it back; the Portal showed the reason.
- **Allergens:** declared and undeclared ones on an item; a country open without an approved list says so, and approving the list cleared it. The list was test data in the disposable database.
- **Not walked, covered by automated tests only:** the refusal to open a country without the approval; the hold of a section's name, and a clean new name lifting a hold; Outlet Manager and Staff in a browser; a signed-in customer's saved address; clock changes; a scheduled publication seen by a customer.
- **Changed after the walk, and not seen in a browser since:** the small print under a price while a new one waits, and the words "Allergen list not approved" on a country's page.

### Release

**In this order,** because the customer app reads routes that only the new Go backend has, and Express has lost them:

1. `atlas migrate apply`.
2. `task screenlabels`, once: it screens the names of the menus and sections there already are.
3. Go, the gateway's routing (`@goStorefront`), Express and the three apps, together.

- **What merchants will notice:** an outlet with a menu published during Part 2 starts selling by it at the release, and its items on no published menu leave the marketplace. Tell those merchants first. The Portal's outlet page lists the items.
- **Going back** is the previous version of all of them together. The migration can stay: the old code reads none of it.
- **Before a country opens:** its allergen list has to be reviewed by someone qualified and approved. None is.
- The `R2_PUBLIC_*` values and D-14 of §19 still hold.
- **A local gateway that is already running** needs `docker compose restart gateway` to read the new routing.

### Left for later

- **Orders:** baskets, checkout, limited quantities (contract only), and what a customer sees of an order.
- ~~The foreign keys that would delete catalogue history become `RESTRICT`~~: done in Part 4 (§21.6).
- ~~The administration of cuisines, dietary tags and reasons~~: done in Part 4. The old tables and columns wait for approval (§21.9).
- **Offer and tax administration** stay in Express until those capabilities move. The merchants-selling route goes with them.
- **An index for discovery**, when a market outgrows 2,000 outlets or 5,000 items in one feed. The limit is logged when it is reached.

## 21. Part 4 record: Governance Completion and Legacy Retirement (29 December 2026)

The names of the first dish types were approved on 29 December 2026 (§21.4). One thing waits for the product owner: **the removal of the old tables and columns** (§21.9). Until it is settled the module is not complete.

### 21.1 What it added

- **Cuisines and dietary tags** are the Go backend's: their administration, their countries, the cuisine photographs, and what customers read of them.
- **The reasons for admins' decisions** are a module of their own (`../reasons.md`), asked by catalogue moderation and by the review of merchant and outlet applications.
- **Dish types** (§21.4), from the ERP to the customer's filter.
- **History** in the ERP for items, offerings, option groups, add-ons and menus, including what was removed (§21.5).
- **Deletion safety** (§21.6), and a purge of the customer app when a merchant or an outlet stops trading.
- A scheduled change that found its value already so says that (`NO_EFFECT`), and no longer reads as applied.

### 21.2 Migration `20261229121537_catalogue_governance`

It adds, and drops no table and no column. Every `DROP` in it is a constraint or an index replaced in the same transaction.

- It **refuses to run**, changing nothing, where a reason names a country that does not exist or two platform-wide reasons share a code. Those are data to look at, not to repair silently.
- It puts in the starting cuisines, dietary tags and platform reasons that Express's seed used to, where they are missing. What is there already is left as it is.
- Tested on an empty database, on a filled one, and against data it must refuse (`TestCatalogueGovernanceMigration`).
- Not applied to the shared development database: Express on `main` still writes some of these tables.

### 21.3 Cuisines and dietary tags

- A name can change; the **slug never does**, so a customer's link keeps working.
- Saves carry the version that was read. A stale one is 409 and nothing typed is lost.
- A photograph is checked and re-encoded, saved, and only then is the old one queued for deletion.
- Offering a tag in a country needs authority over that country. Outside it the answer is 404.

### 21.4 Dish types

- **What one is:** the form the food takes. It is not the cuisine, not the item type (a drink, a side) and not a dietary promise.
- One list for every country, ordered by hand. An item has up to three, in the merchant's order, and needs none.
- An item without one is sold and found exactly as before. Nothing is filled in for items that exist.
- One that is withdrawn stays on the items that have it for their merchant to see, is no longer shown to customers, and cannot be newly chosen.
- **The first twelve names are approved** and are the migration `20261229135716_dish_type_names`: Burger, Pizza, Sandwich, Wrap, Salad, Soup, Stew & Curry, Rice Dish, Pasta & Noodles, Grill, Savoury Pastry, Platter. It gives none to an item, and leaves alone what an admin already added (`TestDishTypeNamesMigration`). From then on they are renamed, ordered and withdrawn in the ERP.

### 21.5 History

- Read-only, from `AuditLog`, by `GET /api/admin/v1/catalogue/history/{kind}[/{id}]`; ERP *Meals → History*. The Portal has none.
- A change to a shared group or add-on is in the history of the items it touches.
- A market admin sees what is placed in their market. Something deleted, or an archived add-on, that no outlet links to any more has no place, so only country and global admins see it.
- **Nothing is deleted for its age.** Express's audit-archive job, which had a step that deleted rows and was never scheduled, is removed whole. The `AuditLogArchive` table stays, and history reads it too. How long records must be kept is a legal decision nobody has made.

### 21.6 Deletion safety

- Some fifty foreign keys around merchants, outlets, people, documents and the catalogue changed from `CASCADE` to `RESTRICT`. The database refuses to delete what has a history (`TestHardDeletesAreRefused`).
- `CASCADE` is left where a row is only a part of its parent, such as the hours of a menu.
- There is no route that deletes a merchant or an outlet. Suspending, banning and closing are unchanged.
- Fixtures and clean-up scripts delete children first, by name.

### 21.7 Express: what went and what stays

- **Went:** the administration of reasons, cuisines and dietary tags, the public cuisine routes, their services and seeds, and `modules/meals`. Its sole-writer guard moved to `modules/offers` and covers the new tables.
- **Moved inside Express:** the offer rules and outlet clocks, to `modules/offers`; the ERP's waiting mark, to `modules/admin/services/admin.catalogueSignal.service.ts`, which is there only while Express's own session route is (`cmd/sessiondiff` compares it with Go's).
- **Stays, as a transitional exception:** Express reads `MenuItem` for the pages where offers are administered, and to count the items of a tax category. It ends when Offers and Tax move. Express writes no catalogue table.

### 21.8 Release

1. `atlas migrate apply`: both migrations. They are additive: the versions already running keep working.
2. Go.
3. The gateway's routing (`@goCuisines`, `@goReasons`) and Express, together.
4. ERP, Portal, customer app.
5. Verify, signed in.
6. The removal of §21.9, only after its own approval.

- **One short window for steps 2 to 4.** The old ERP calls the Express routes that step 3 removes, and the new ERP calls Go's. Nobody should edit cuisines, tags or reasons in between.

- **Going back** is the previous version of all of them together. The migration can stay.
- **If a production database exists** (D-14, still unanswered), a rehearsal on a copy of it is a condition of the release. If there is none, the first deployment builds the database from empty with the same migrations.

- **The Go backend needs `CUSTOMER_APP_URL` and `STOREFRONT_REVALIDATE_SECRET`** (the customer app's own value). Without them a purge is only logged, and customers read an old page for up to a minute, or an hour for cuisines.
- The local gateway reads its routing at start: `docker compose restart gateway`.

### 21.9 What waits to be removed (gate G4)

`Menu`, `MenuMeal`, `MenuItem.isArchived` and `MealEscalation.cityId`. **Not approved, and no migration for it exists.**

- **Who still names them:** Go's `OldMenuHasImage`, which keeps a photograph that only an old menu names; generated queries that select whole rows; and DailyBread's `schema.prisma`. Express's code names none of them.
- **Order:** a release of the code that names them nowhere; then, once no older version runs anywhere, the migration, in a pull request of its own.
- **Recovery** is a dump of the two tables and the two columns taken just before. Dropping them cannot be undone by going back a version.

### 21.10 The browser walk

Walked on 29 December 2026 on a throwaway database, signed in to the ERP, the Portal and the customer app with development accounts.

| What | Seen |
|---|---|
| Cuisines and dietary tags | Created, renamed, offered in Kenya. After a rename the customer's link was the same |
| Cuisine photograph | Uploaded, shown, replaced, removed. One that is too small is refused |
| A Kenyan admin | Tanzania is 404, singly and in bulk; a platform cuisine cannot be renamed |
| Two people editing | The later save is refused and keeps what was typed |
| Reasons | One reason, in its Kenyan wording, offered by moderation and by application review, and the same code stored by both. A Tanzanian reason is not listed, and is 404 by its address |
| Dish types, with the approved names, in the forms themselves | ERP: all twelve in order; one renamed and back, a taken name refused, reordered, a test one withdrawn. Portal: chosen on two items and on a new one, a fourth refused, there after a reload. Customers: on Meals, Places and Discover each filter left only what has that type, alone and with Offers, and clearing it brought everything back. Items without one were listed, searched and opened as before |
| History | All five kinds, each with something removed |
| Hard deletes | A merchant, an outlet, an item, an admin, a dish type and a cuisine in use: each refused by the database |
| Suspension and closure | An outlet suspended, then closed, and a merchant suspended: customers no longer find them, within a few seconds. Reinstating the outlet brought it back |
| Offers | Created in the Portal, seen by customers, stopped and released in the ERP |
| Parts 1 to 3 | Prices, options, a quote, menus, scheduled changes and the moderation pages |

The merchant's own changes behind the history and the offers were partly sent from the Portal's page by script, through its own routes, rather than typed into its forms.

**What it found, now fixed:** the customer's dish filter did nothing on the meals pages; the first visit after a purge still got the old page; a menu link in the ERP led nowhere; the ERP named the wrong picture format; and a global admin was not offered the country picker when only one country was active.
