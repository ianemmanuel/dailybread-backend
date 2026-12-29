# DailyBread: Menu & Catalogue Management Architecture

**Version 0.2, revised 27 December 2026 with the product owner's decisions of that day, and on 29 December 2026 with those of Part 3 (§20.1). Parts 1 to 3 are merged. Part 4 is implemented and waits for two approvals: the names of the first dish types, and the removal of the old tables (`PLAN.md` §21, `../catalogue.md`, `../storefront.md`, `../reasons.md`). Nothing is released.** What the revision changed is in §1.1; what is still open is in §20.4.

v0.1, approved on 26 December 2026, is kept unchanged as the historical reference. It is a PDF the product owner holds; it is not in this repository. This document is the working architecture. Where it goes further than v0.1 or settles something v0.1 left open, it says so. It consolidates v0.1, the Phase 1 reconnaissance, the reconciliation and the implementation blueprint. Implementation detail for Part 1 is in [`PLAN.md`](PLAN.md).

Checked against Go `main` at `2ffe611` and DailyBread `main` at `464a9be`.

## 0. How to read this document

Every rule that is not plain existing behaviour carries one of these labels:

| Label | Meaning |
|---|---|
| **[Approved]** | Approved by the product owner, stated explicitly in v0.1, or settled by an ADR or the Merchant & Outlet plan. The source is named; "27 Dec" is the product owner's decisions of 27 December 2026. |
| **[Settled]** | Settled in this revision at the product owner's request, following the recommendation in `RECONCILIATION.md`, which was accepted on 27 December 2026. |
| **[Recommended]** | A recommendation. **Not approved.** Its decision number (`D-n`) is in §20. |
| **[Evidence needed]** | Cannot be settled from the repositories. |
| **[Existing]** | What the code does today, kept unless stated otherwise. |

"Express backend" is `DailyBread/apps/backend`. "Go backend" is this repository.

## 1. What changed from v0.1 and the blueprint

| Change | Why |
|---|---|
| `AddOn` is a first-class, merchant-owned component | Approved. The blueprint had proposed that an add-on be only a *kind* of group; that is withdrawn |
| Part 1 moves authoring, basic Outlet Offerings and moderation together | Approved. They write the same rows: a merchant edit re-screens the item, and a group verdict changes the item's review status |
| Frontend work ships inside each part | Approved |
| A group may be shared by several items again | v0.1 §4.5. Shared groups existed and were removed in October 2026 for two concrete reasons. §6.6 answers both |
| One per-merchant lock for authoring writes | Replaces the blueprint's "lock groups before items". A lock order cannot stop two saves that are each valid alone and break the price floor together (§16, point 4) |
| Part 1 adds no Go tax module | The blueprint proposed one. The Portal never sends a tax category, so Part 1 can leave tax wholly in Express and avoid a second implementation (§13.3) |
| Limited quantity stays in V1 but arrives with Orders | v0.1 §7.4 includes it as optional. Without orders nothing would count it down (D-6) |

### 1.1 What the revision of 27 December 2026 changed

| Change | Sections |
|---|---|
| Add-ons: both a reusable `AddOn` and add-on groups that refer to it. Approved | §6 |
| Edits to live items apply at once, after the merchant sees the affected items and outlets. Approved | §6.5 |
| Six item types. Approved | §5.2 |
| Ingredients and allergens in Part 1, with a governable list and a per-country review before public launch. Approved | §5.3 |
| A draft needs a name **and a base price**; what activation checks is now listed | §5.1 |
| "Dish type" is back as a platform classification; it had been dropped | §5.2 |
| Four missing rules: group names within an item, one add-on once per item, a group in use cannot be deleted, archived items and shared edits | §6.5, §6.7 |
| The price floor respects a group's maximum | §8 |
| Menus belong to the Merchant; one section order per outlet; a menu selects items, so an item with no section is never hidden | §9, §11.2 |
| Combo component choices are back | §10 |
| What Merchant Management adds for Catalogue is stated; before, this document said nothing changed there | §11.3 |
| Staff may mark items sold out at their outlets, from Part 1 (first settled for Part 2) | §11.4 |
| Approvals carry the version the admin read; groups and add-ons get their own review queue; escalations go to country admins only | §15 |

## 2. Glossary

| Term | Meaning | Physical name today |
|---|---|---|
| **Menu Item** | A Merchant's reusable definition of something it sells | `MenuItem` |
| **Outlet Offering** | One Menu Item sold at one Outlet, with that outlet's price rule and availability | `Meal` |
| **Modifier Group** | A named set of choices with a selection rule and a kind | `ModifierGroup` |
| **Group kind** | The purpose of the group: `VARIANT`, `MODIFIER` or `ADD_ON` | new column |
| **Choice** | One selectable entry of a group. For an `ADD_ON` group it is the association between the group and an add-on | `ModifierOption` |
| **Add-on** | A reusable merchant-owned component, such as "Extra cheese" | `AddOn` (new) |
| **Section** | A named grouping of items | `MenuSection` |
| **Menu** | A Merchant's named, schedulable selection of Menu Items, assigned to outlets | `Menu`, `MenuMeal` (replaced in Part 2) |
| **Allergen** | An entry of the platform's allergen list | `Allergen` (new) |
| **Combo** | A Menu Item composed of other Menu Items | none (Part 2) |
| **Listable / In service / Orderable** | The three levels of "can a customer get this" (§11) | none |

Physical table and column names are permanent (Go ADR-0002 §3.6), so `Meal` stays `Meal`. *Menu Item* and *Outlet Offering* are the words for documents, new code, APIs and screens; *Dish* and *Listing* are the older words for the same two things and leave each screen as Part 1 rebuilds it. [Settled: D-11]

## 3. Ownership boundaries

[Approved: consolidation brief §4; product ADR-0005]

| Owner | Owns | What Catalogue asks or tells it |
|---|---|---|
| **Catalogue** (Go) | Menu Items, choices, groups, add-ons, photos, sections, menus, offerings, combos, catalogue moderation, and whether an offering is listable | |
| **Merchant Management** (Go) | Merchant, Outlet, roles, opening hours, pause, readiness, trading | Catalogue answers `SellableListings`; it reads outlet facts through Merchant's contract |
| **Orders** (not built) | Cart, order lifecycle, order snapshots | Catalogue will quote a selection; Orders stores its own copy |
| **Finance** | Commission, fees, settlement, payouts, currency rounding policy | Catalogue supplies list prices in minor units |
| **Pricing & Promotions** (evaluated in Go since Part 3; offers are written in Express) | Offers and which one applies | Catalogue supplies list prices; it never computes a discount |
| **Tax** (evaluated in Go since Part 3; rates are set in Express) | Rates, categories, inclusive or exclusive prices | Catalogue stores `taxCategoryId` and does not interpret it |
| **Delivery & Fulfilment** (Go, since Part 3; so far only this) | Whether an outlet delivers to a point | Nothing: the storefront asks it, and Catalogue knows no radius |
| **Search & Discovery** (Go, part of the storefront) | Finding and ordering outlets and items | Catalogue says what is on sale |
| **Geography** (Go) | Countries, markets, zones, which delivery arrangements are permitted where | Placement of an outlet in an admin's market |
| **Meal Plans** (Express today) | Plans and subscriptions | They reference offerings by `Meal.id`, which never changes |
| **IAM** (Go) | Identity, admin roles, permissions and scope | |
| **Compliance** (Go) | Documents and suspensions of merchants and outlets | No direct link |

`SellableListings` is called *by* Merchant. Catalogue's implementation must therefore never call Merchant's trading or readiness, or the two would call each other for ever.

## 4. Entity relationships

```
MerchantAccount
 ├── MenuSection
 ├── AddOn ─────────────────────────────┐
 ├── ModifierGroup (kind)               │
 │     └── ModifierOption (a choice) ───┘  ADD_ON choices point at an AddOn;
 │                                         VARIANT/MODIFIER choices carry their own text
 └── MenuItem ── MenuItemType, MenuItemImage, cuisines, dietary tags, allergens
       ├── MenuItemModifierGroup ── ModifierGroup     (many to many, ordered)
       └── Meal (offering) ── Outlet                  (one per item and outlet)
```

Every arrow stays inside one Merchant.

- **Groups, choices and add-ons:** the database enforces it with composite foreign keys that carry `merchantId`, the pattern `MenuMeal` already uses with `outletId` (`db/schema/schema.sql`). These are the links that become shareable, so a mistake there would spread.
- **Offerings:** composite foreign keys on `Meal` to the item and to the outlet, both through `Meal.merchantId` (`PLAN.md` §4.4).
- **Sections:** the service checks it, as today, and the isolation tests cover it. A section is a heading and decides nothing, so it has no composite key (`PLAN.md` §4.4 says when to reconsider).

## 5. Menu Item

### 5.1 Lifecycle

`DRAFT → ACTIVE ⇄ ARCHIVED`, plus soft delete. [Approved: v0.1 §6.1]

| State | Merchant sees it | Customers can | Notes |
|---|---|---|---|
| `DRAFT` | Yes | No | May be incomplete: only a name and a base price are required |
| `ACTIVE` | Yes | If listable | Everything required is present |
| `ARCHIVED` | Yes, in the archive | No | Offerings, prices, groups and photos survive; reversible |
| deleted (`deletedAt`) | No | No | The row stays, because plans and later orders refer to it |

- `status` replaces `isArchived`, a boolean that cannot express a draft.
- **Only `DRAFT → ACTIVE`, `ACTIVE → ARCHIVED` and `ARCHIVED → ACTIVE` exist.** An active item never returns to draft.
- **A draft needs a base price** because `MenuItem.basePriceMinor` is NOT NULL and every reader, offers included, relies on it.
- **Activating and restoring run the same checks:** a name, a price above zero, an item type, every group on it valid and possible to satisfy, and the price floor (§8). A photo, a description, an allergen declaration and an outlet are not required. A missing requirement is named in the answer.
- **A draft may be offered at outlets**, so a merchant can prepare everything and switch it on once. It is never listable, so it counts for nothing in readiness or trading.
- **A draft is screened like any item but enters the review queue only when it is activated.** Admins do not review unfinished work.
- An item may be active and offered nowhere. Today it cannot exist without an outlet (`resolveSelectedOutlets` in `lib/menu.rules.ts`), which joins two lifecycles v0.1 separates. The Portal says "Not sold at any location yet".
- The platform's own axis (`adminStatus`: `ACTIVE`, `SUSPENDED`, `BANNED`) and content review (`reviewStatus`) stay independent of the merchant's status. [Existing]

### 5.2 Fields and classifications

- **Kept:** name, description, portion size, preparation minutes, base price, up to 6 photos, up to 3 cuisines, up to 6 dietary tags, section, position. Existing limits are unchanged.
- **New: item type.** [Approved: v0.1 §4.2 and 27 Dec, D-17] Prepared Meal, Drink, Bakery, Side, Dessert, Other.
  - It is a platform table, `MenuItemType`, not an enum, so another type is data. Merchants choose from it and never add to it.
  - The ERP adds, renames, orders and withdraws types from Part 1. A type is never deleted; an item keeps a withdrawn type until it is next edited.
  - A type guides the form. It never imposes a template. [Approved: v0.1 §4.1]
  - Items that predate it have none, and the merchant picks one at the next edit. The system does not guess.
- **Platform classifications** are separate from item type: cuisine, dietary tag and **dish type**. [Approved: v0.1 §4.2] Cuisine and dietary tag exist. Dish type is the form the food takes (a soup, a wrap): one list for every country, up to three on an item, never required, and customers filter by it. Part 4 added it with its administration; its first names wait for approval.
- **New: ingredients**, free text, screened like the description.

### 5.3 Allergens

[Approved: v0.1 §3.3 and 27 Dec, D-13: data model and supporting functionality in Part 1]

**The list is governable.**

- `Allergen` is a platform list (code, name, description, status), written only by Go and managed in the ERP from Part 1. An entry is withdrawn, never deleted.
- The starting rows are the fourteen allergens of EU Regulation 1169/2011, Annex II. **[Evidence needed]** They are a starting point, not a legal statement for any country.

**Each country is reviewed on its own.**

- `AllergenCountry` holds the entries a country's law asks for. Until a country has any, merchants there see the whole active list.
- `CountryAllergenReview` records who approved that country's list, when, and the source relied on. Changing the country's entries ends the approval. An empty list cannot be approved, and the approval carries the list the admin read, so a list changed meanwhile is never approved unseen.
- A platform entry cannot be withdrawn while a country's list contains it. The country decides first.
- **A country without an approved review must not open to customers.** Part 1 records the review. Since Part 3 the approval is a condition of opening the country to customers, and customers see the declarations. A country that was already open is not closed by the rule: its page in the ERP says that the approval is missing (§20.1).

**What a merchant declares**, on an item and on an add-on:

- each allergen as "contains" or "may contain";
- or "none", which is an answer.
- **"Not declared" and "declared: none" are different and are shown differently.** A customer must never read silence as safety.
- An item's declaration covers its own variants and modifier choices, and the form says so. An add-on declares its own, because it is reused.
- An allergen already declared keeps showing even if the platform or the country withdraws the entry.
- Whether declaring is compulsory is part of each country's review. The system never fills in a declaration.

## 6. Groups, choices and add-ons

### 6.1 The model

[Approved, 27 Dec: reusable `AddOn` components **and** add-on groups that refer to them (D-4, D-4a). The schema below is the engineering design of it]

An add-on group is a specialised modifier group. It has its own name, order, maximum and, if wanted, its own prices, but each of its choices refers to an `AddOn` and never repeats the definition. Something genuinely sold on its own is a Menu Item, not an add-on.

| Kind | Purpose | Its choices are | Selection rule |
|---|---|---|---|
| `VARIANT` | Pick the version: Small or Large | Text owned by the group | Exactly one |
| `MODIFIER` | Adjust it: spice level, no onions | Text owned by the group | Any valid minimum and maximum |
| `ADD_ON` | Add optional extras | References to `AddOn` | Minimum always 0 |

- `VARIANT` and `ADD_ON` rules are database constraints.
- An `ADD_ON` group is always optional because v0.1 §4.6 defines add-ons as optional extras. A compulsory choice is a `MODIFIER`.
- The group still sets its own rule: how many a customer may take, from one up to the number of choices.
- The minimum of zero has a large benefit: **selling out, archiving or withholding an add-on can never make an item impossible to order.**

### 6.2 Schema: adapt `ModifierOption`

`ModifierOption` becomes the choice row for all three kinds.

```
AddOn                                   ModifierOption (existing, adapted)
  id                                      id                ← unchanged ids
  merchantId                              groupId
  name, description                       merchantId        ← new
  priceMinor        ≥ 0                   addOnId           ← new, null unless ADD_ON
  isAvailable       merchant-wide         name              ← null when addOnId is set
  archivedAt                              priceDeltaMinor   ← null = the add-on's own price
  review columns, as ModifierGroup        isAvailable, position, deletedAt
```

A `CHECK` allows exactly two shapes:

- **Own choice:** no `addOnId`; has its own name and price difference (which may be negative).
- **Add-on choice:** has `addOnId`; **no name of its own**; price either null (use the add-on's) or a group price ≥ 0.

An add-on choice stores no copy of the name, so renaming the add-on renames it everywhere and nothing can drift.

**Alternatives considered:**

| Option | Verdict |
|---|---|
| **A. Adapt `ModifierOption`** (chosen) | One choice table and one choice id for carts and orders. Existing ids survive. Cost: two nullable columns, held in shape by a `CHECK` |
| B. A separate `ModifierGroupAddOn` table | Cleaner rows, but every reader, the cart and every order line must handle two tables and two kinds of id |
| C. Turn every choice, including "Small" and "No onions", into a reusable component | Uniform, but it creates a component library full of text nobody reuses: the second product-management system the brief rules out |

### 6.3 The eight questions

1. **Ownership and isolation.**
   - An add-on belongs to one Merchant. Outlets of that Merchant use it; another Merchant's id is 404.
   - Composite foreign keys make a cross-merchant link impossible even if service code is wrong.
2. **Lifecycle.**
   - Active, or archived (`archivedAt`). Archiving is reversible. Restoring is refused while another active add-on holds the name.
   - There is no delete. Order history and audit can always resolve the row.
   - There is no draft. An add-on that is in no group is already invisible.
   - "Sold out" is separate: `isAvailable`, merchant-wide in Part 1 and per outlet from Part 2.
3. **Reuse.**
   - One add-on can be in many groups, and one group on many items. An add-on appears once per group.
   - Items never attach an add-on directly. It is always reached through a group, which gives it a heading, an order and a limit.
   - Add-ons do not nest. [Approved: v0.1 §4.7]
4. **Can the association carry outlet-specific price or availability?**
   - **Price: no.** v0.1 §4.7 and §12.2 exclude outlet-specific option pricing from V1. The association may carry a **group** price shared by every outlet, so "Extra cheese" can cost more on a family pizza. [Approved: 27 Dec, D-4b]
   - **Availability: per outlet, but on the add-on, not the association.** If Westlands runs out of cheese, it is out in every group. A Part 2 row for the outlet and the add-on says so once. An outlet cannot hide an add-on in one group and sell it in another.
5. **What a shared edit does.** It applies immediately everywhere the component is used (§6.5).
   - A name, description or archive change reaches every group that contains the add-on.
   - A price change reaches only the groups without their own price.
   - Orders already placed do not change.
6. **Impact preview and validation.** Always shown; enforced by the server when more than one Menu Item is affected (§6.5).
7. **Order snapshots.** Orders copies values and keeps ids only for reference (§14). A later rename or price change cannot alter a receipt.
8. **Is `ModifierOption` kept?** Yes, for every kind. For `VARIANT` and `MODIFIER` it is unchanged. For `ADD_ON` it becomes the association. No existing row is converted into an add-on (§17).

### 6.4 Moderation of add-ons

Add-on names and descriptions are screened like group text. **What a bad verdict does is different.** [Approved with the add-on decision: 27 Dec, D-4c]

| Flagged or sent back | Effect |
|---|---|
| Menu Item | The item is not listable [Existing] |
| Modifier Group, any kind | Every item using it is not listable [Existing] |
| Add-on | **Only that choice is withheld.** Items stay on sale |

The existing rule blocks the item because a hidden required group would make it impossible to order correctly. An add-on is always optional, so that reason does not apply, and one badly worded extra on forty items should not close forty items. An `ADD_ON` group with nothing left to show is not shown.

`SellableListings` therefore needs no knowledge of add-ons.

### 6.5 Changing live and shared things

[Approved: 27 Dec, D-5] An edit to a live item or a shared component takes effect at once, after three things: the merchant has seen which items and outlets it may affect, the change has been validated, and moderation has run. There is no draft copy of a live item and no version history. Orders are unaffected, because Orders keeps its own copy (§14).

**One item.** The form names the outlets that sell it and shows each resulting price before saving.

**A group or add-on used by more than one Menu Item:**

1. The Portal posts the proposed change to an `…/impact` endpoint. It answers which items and outlets change, old and new prices, any item that would fall to zero or below, and an `impactKey`.
2. The merchant confirms, and the save carries that key.
3. The save recomputes the impact inside its transaction. If the key no longer matches, it answers `409 IMPACT_CHANGED` and writes nothing.

The preview and the save run the same function, so they cannot disagree.

**What is validated.** Every rule in §6.7 and §8, for every linked item that is active. Draft and archived items are listed in the preview but do not block the save, because activating or restoring checks them again (§5.1).

**Sold out is not an edit.** It has no preview.

To change one item only, the merchant creates a separate group. The Portal already prefills a new group from an existing one, and that stays. There is no server-side copy tool: v0.1 §12.2 defers one.

### 6.6 Why sharing is safe this time

Shared groups were removed by DailyBread's migration `20261003090000_meal_owned_option_groups` (now only in git history). The header of `modifierGroup.service.ts` gives the reasons:

| Problem then | Answer now |
|---|---|
| A price per dish was impossible | A group price for add-ons; a separate group, prefilled from the first, when one item must differ |
| An edit silently reached dishes the merchant was not looking at | The impact preview is enforced by the server, not only by the Portal |
| It could push a cheaper dish below zero, unseen | Every save checks the price floor for **every** linked item at **every** outlet that offers it |

### 6.7 Limits

- 10 groups per item, 30 choices per group. [Existing]
- **Group names are unique within an item**, ignoring case. [Existing: `DUPLICATE_GROUP_NAME`] The library may hold two groups called "Size", because each lists the items that use it.
- **An add-on reaches an item through one group only.** Two add-on groups on one item cannot both contain "Extra cheese", or a customer could take it twice at two prices. Checked when a group is attached and when an add-on is put in a group.
- **A group in use cannot be deleted.** It is first removed from its items; removing it from one leaves the others alone. [v0.1 §4.5]
- A new group is saved before an item can use it. If the item then fails to save, the group stays in the library.
- One of each choice per order line; no quantities on a choice, no nested groups, no conditional rules. [Approved: v0.1 §4.7]

## 7. Outlet Offerings

- One row per item and outlet (`Meal_outletId_menuItemId_key`), never deleted. Withdrawing sets `deletedAt`; offering again revives the same row and id, because `MealPlanMeal` refers to it. [Existing]
- **What belongs to the outlet:** offered or not, price rule, sold out or not, and from Part 2 its section placement and which variants, options and add-ons it has. Everything else is shared. [Approved: v0.1 §3.3]
- **Saving offerings states what the merchant saw** (offered or not, and the price) for each outlet it changes. If that is no longer true the save is refused. The row's `updatedAt` is not used, because a kitchen marking something sold out would then block every price edit.
- An item can be offered at an outlet that is not trading yet. Readiness requires a listable offering *before* activation.
- An item cannot be newly offered at a decommissioned outlet.
- The platform's controls on one offering, hide and suspend, are separate from the merchant's own. [Existing]

## 8. Pricing

- Integer minor units; the scale comes from the currency, never assumed to be 2.
- **Price modes** [Approved: v0.1 §7.1]: inherited, exact, or an adjustment (fixed or percentage). One at a time. Part 1 has inherited and exact, which exist today as `priceMinorOverride`; Part 2 adds adjustments.
- **Rounding** [Recommended: D-16]: half up to the smallest unit; a result below one minor unit is refused. v0.1 §7.2 gives rounding policy to Finance, so Finance confirms it.
- Choice price = the group's price if set, else the add-on's price; or the choice's own difference.
- **The floor:** no legal selection may bring an item to zero or below at any outlet that offers it, checked at the lowest outlet price, or at the base price when no outlet offers it.
  - Per group, the cheapest legal selection is its `minSelect` cheapest choices, plus any further negative ones **up to `maxSelect`**.
  - Today's `assertGroupCannotZeroOutDish` ignores the maximum, so it can refuse a legitimate price in a pick-one group with two negative choices. The port corrects it.
- Catalogue answers the **list price**. Offers and tax are applied by their owners.

## 9. Sections and menus

Sections and menus belong to Catalogue. [Approved: consolidation brief §4]

### 9.1 Sections

Three levels, each overriding the one before only where it says something:

| Level | Sets | Part |
|---|---|---|
| Merchant | The sections, their names and default order | 1 (exists) |
| Menu Item | The item's default section and its place in it, or no section | 1 (exists) |
| Outlet | Whether a section is shown, its order, and which section an offering sits in. Unset means "as the merchant has it" | 2 |

- **One arrangement per outlet, shared by all its menus.** [Settled: D-3] A merchant with three menus arranges each outlet once, not three times.
- An item with no section is shown last, under "More". [Existing]
- Hiding a section at an outlet hides its offerings there. An item with no section cannot be hidden this way.

### 9.2 Menus (Part 2)

- **A menu is a Merchant definition, assigned to one or more outlets.** [Settled: D-1] "Breakfast, 7 to 11" is maintained once for twenty outlets. An outlet may have several. [Approved: v0.1 §5.3]
- Its schedule is the menu's own, and an outlet may have a different one.
- **A menu selects Menu Items, not sections.** Sections only group what a menu shows. The Portal can add a whole section in one step.
- At an outlet, a menu shows only the items that outlet offers.
- Lifecycle: Draft, Published, Retired. [Approved: v0.1 §6.2] The state exists from Part 2, and since Part 3 it decides what customers see (§11.2).
- **An outlet that never published a menu sells everything it offers, always.** From its first published menu, its published menus say what it sells. [Approved: 29 Dec, B]
- Only the merchant's authors change menus, their assignment and outlet arrangements. Outlet managers and staff change availability only. [Approved: v0.1 §3.3]
- The old `Menu` and `MenuMeal` were owned by an outlet and read by no customer route. Part 2 replaced them; they are dropped once that is approved (`PLAN.md` §21.9).

## 10. Combos (Part 2)

- A combo is its own Menu Item that references component items, with required and optional slots. [Approved: v0.1 §5.4]
- Combo price is its own fixed price plus slot upcharges. [Recommended: D-12b; v0.1 leaves it open]
- A combo is unavailable at an outlet when any required slot has no available component there. An optional slot is simply not offered. [Recommended: D-12a]
- A combo cannot contain a combo. [Recommended: D-12c; v0.1 §5.4 only avoids *deeply* nested bundles]
- A component may offer its own variants and modifiers inside the combo, one level deep. [v0.1 §5.4: "may be supported where appropriate"; detail settled at the start of Part 2]

## 11. Availability and sellability

### 11.1 Three questions

| Level | Question | Uses the clock | Used by |
|---|---|---|---|
| **Listable** | Could a customer be shown this offering? | No | Readiness, trading, moderation screens |
| **In service at T** | Is it on a menu being served at T? | Yes, the outlet's time zone | Storefront, Orders |
| **Orderable at T** | In service, not sold out, compulsory choices possible, and the outlet accepting orders at T | Yes | Storefront, cart, Orders |

T is the time of **fulfilment**, not of browsing. [Approved: v0.1 §8.4]

### 11.2 Listable, exactly

**From Part 1:** the offering is not withdrawn, is `ACTIVE` for the platform and is not hidden; its item is not deleted, is `ACTIVE` for the merchant and for the platform, and has a visible review status; and no live group on it has an invisible one.

That is today's rule with one change: `status = 'ACTIVE'` in place of `NOT isArchived`. The change cannot alter any existing item's result, because the backfill maps the two one to one.

**Since Part 3** [Approved: 29 Dec, B; settles D-2], also: its section (if it has one) is not hidden there; a combo's compulsory slots can be filled; and, **once the outlet has published a menu**, the item is on a published menu assigned to it.

- An outlet that never published one needs no menu: the default is a rule and not a generated menu, so there is nothing to keep in step with what the outlet offers. `OutletCatalogue` marks the outlets that have.
- The mark stays when the last menu is retired: nothing is on sale then, and the merchant is told before it happens.
- At the release, an outlet with a menu published during Part 2 is marked, and its items on no published menu leave the marketplace. For every other outlet the change adds only combos and takes away only what is in a hidden section.

A sold-out item is still **listable**. An outlet that sells out of everything at 21:00 must not lose its readiness.

### 11.3 The contract that must not change

```go
func (*Module) SellableListings(ctx context.Context, db DB, outletIDs []string) (map[string]int, error)
```

`internal/modules/catalogue/catalogue.go`. It counts listable offerings per outlet; an outlet with none is absent; it reads on the **caller's** connection, so a caller inside a transaction sees its own writes. Two consumers rely on it:

- `merchant/internal/trading/trading.go`: an outlet with nothing to sell is `NothingToSell`.
- `merchant/internal/readiness/checks.go`: the catalogue check, `Required` by default (`readiness/rules.go`).

The name, signature and transaction semantics are kept. `trading` and `readiness` are not changed. The only new effect is that **a draft does not count**.

**What Merchant Management adds for Catalogue in Part 1**, in its root package and without changing any behaviour:

- four route policies over its existing gate: read, author, availability at one outlet, availability at every outlet;
- a list of a merchant's outlets with name, address and status.

Geography adds the currency (code, symbol, minor-unit digits) to `CountryFacts`.

### 11.4 Who controls what

| Control | Owner |
|---|---|
| Opening hours, holidays, outlet pause | Merchant Management [Approved] |
| Menu schedule | Catalogue |
| Sold out: offering, choice, add-on | Catalogue |

- An outlet pause needs a reason and an audit record (v0.1 §8.3). `OutletAvailabilityOverride` has no reason column. That is a Merchant Management change, scheduled with Part 2.
- **Staff and availability.** [Settled: D-7] `STAFF` may mark offerings, choices and add-ons sold out or back **at the outlets in their scope**. They change no shared definition and no price.
  - Two approved documents disagreed. `docs/merchant/PLAN.md` §A.4 and §G.0 record the product owner's decision of 20 December 2026, "STAFF: Orders only"; v0.1 §3.3 and §7.4, approved on 26 December, give outlet staff local availability. The later document governs, and §A.4 is amended.
  - **Pausing an outlet stays with managers.** v0.1 §8.3 lets *authorised* staff pause and leaves who is authorised to the existing permissions, which give it to Merchant Admins and Outlet Managers.
  - **It takes effect in Part 1 for offerings.** The product owner moved it from Part 2 when authorizing Part 1 (27 December 2026): outlet-specific, auditable and reversible. A choice or an add-on can still only be switched off for every outlet at once, which is a shared change and not a local one, so staff may not do that, whatever their scope. Their own outlet's choices and add-ons follow in Part 2.
  - In Part 2 the switch for every outlet becomes the author's (`menu.manage`), and everyone else works at their own outlet.

## 12. Authorization

No new permission system or role, and one new admin permission key (allergen approval).

| Merchant action | Permission (`merchant/internal/access/access.go`) | Holders |
|---|---|---|
| Read the catalogue | `outlets.read` | All three roles |
| Author items, groups, add-ons, sections, prices, offerings | `menu.manage` | Merchant Admin |
| Sold out at one outlet | `listings.availability.manage`, outlet in scope | Merchant Admin, Outlet Manager, Staff |
| Sold out merchant-wide: a choice or add-on | `listings.availability.manage` **and** covers every outlet, never Staff. From Part 2: `menu.manage` | Merchant Admin, Outlet Manager. From Part 2: Merchant Admin |

`STAFF` holds `listings.availability.manage` from Part 1 (§11.4).

| Admin action | Permission | Scope |
|---|---|---|
| Read | `merchants:meals:read` | Global, country, or items sold in the admin's market |
| Approve, send back, hide, escalate | `merchants:meals:moderate` | Item-wide actions need country or global scope |
| Suspend, ban, reinstate | `merchants:meals:enforce` | Same |
| Read item types, the allergen list and a country's entries | `settings:food_tags:read` | Existing key |
| Change item types or the allergen list; set a country's allergens | `settings:food_tags:write` | Global for the lists; the country for its entries [the existing catalog pattern] |
| Approve a country's allergen list | `settings:allergens:approve` (**new**) | Global or country. Separate, because it is a legal statement |

- The acting merchant comes from `iam.ActingMerchant(r)`, never from the request. An id outside the caller's scope is 404.
- An item-wide action by a market admin is 403, because they can see the item and the action would reach other markets. [Existing: `assertDishWideAuthority`]

## 13. Applications and APIs

### 13.1 Responsibilities

- **Portal (Merchant App):** items, add-ons, groups, sections, offerings, sold out. Shows moderation verdicts. Always shows the effect of a shared change before saving.
- **ERP:** review queues (items, groups, add-ons), sanctions, escalations, read-only catalogue. Admins never edit merchant content. [Existing]
- **Customer App:** displays what the backend returns; computes no price and no availability.

### 13.2 Routes

New prefixes, as Geography did: `/api/merchant/v1/catalogue/**` and `/api/admin/v1/catalogue/**`. The gateway then needs one matcher, and an old client cannot reach a half-moved API. The endpoint list for Part 1 is in `PLAN.md` §6.

- Every update carries `expectedUpdatedAt`; a stale one is `409 CATALOGUE_CHANGED`.
- Product ADR-0003 asks for OpenAPI per capability, but neither repository has an OpenAPI file, and `PROGRESS.md` lists its location as open. Contracts are therefore TypeScript types in `packages/types`, checked by Go tests against shared JSON fixtures, until that is settled.

### 13.3 Offers and tax in the Portal

The catalogue's own routes return catalogue facts, currency and list prices only.

One narrow read serves them, `GET /api/merchant/v1/menu-pricing`: the country's tax settings always, and the offer and tax breakdown for the item ids asked for. It was Express's until Part 3; it is Go's now, from the code that prices for customers, so each number has one implementation.

Go never writes `taxCategoryId` in Part 1. The merchant form does not send it, and existing values are preserved.

### 13.4 Events

The outbox carries only events with a real consumer.

| Topic | Consumer | When |
|---|---|---|
| `catalogue.storefront.purge` | Handler in Catalogue that calls the customer app's `/api/revalidate` | A sanction, verdict, hide or archive; since Part 3 also a menu published, retired, or saved while published |

Readiness needs no event: Merchant's reconciler re-reads `SellableListings` every minute.

## 14. Contracts with Orders and Meal Plans

**Orders** (future; there is no such module). Part 3 built what Orders will ask, `storefront.Module.Quote`; its guarantees, and what Orders must do with it, limited quantities included, are in `../storefront.md` § *The quote*:

- Orders asks for a selection to be validated and priced at a fulfilment time, inside its own transaction. The storefront answers: Catalogue does not know offers, tax or delivery.
- It stores its own copy per line: `mealId`, `menuItemId`, item name, base price, quantity; and per choice: `optionId`, `groupId`, group kind, group name, `addOnId` if any, **choice name and price as charged**.
- Copied values are the record. Ids are references for reporting, and no foreign key cascades into order history.
- Catalogue rows an order may reference are never hard-deleted.

**Meal Plans:** `Meal.id` stays stable and a withdrawn offering is still resolvable. What a plan does about a withdrawn or archived item is Meal Plans' decision. `MealPlanMeal` is not changed; its cascade cleanup stays a separate item needing approval.

## 15. Moderation and audit

### 15.1 Kept as it is

[Approved to migrate in Part 1; behaviour Existing]

- **Screening** never refuses a save; a hit flags the content, and flagged content is not listable. Only changed text is re-screened.
- **Verdicts:** approve, or send back with a reason. A verdict carries the version (`updatedAt`) the admin read; if the content has changed since, it answers 409 and nothing is decided. **[New]** The merchant's text change re-opens the review. The transition rules are `lib/moderation.rules.ts` (`nextDishReview`, `mealStatusTransition`).
- **Copies cannot launder a verdict** (`UNRESOLVED_COPY_FLAG`): text identical to unresolved content inherits its hold. This extends to add-ons.
- **Sanctions:** suspend and ban an item; hide and suspend one offering. Reasons come from the governed library (`AdminActionReason`).
- **Escalation:** market admin to country admin, one open at a time. Global admins see every escalation but are never offered as recipients, as today.
- **Names of menus and sections** [Approved: 29 Dec, D] are screened the same way since Part 3, and held by themselves: customers read a neutral heading, and what is under it stays on sale.
- **[New] Queues.** Items, groups and add-ons each have a queue, because a shared group belongs to no single item. The ERP's navigation dot counts all three.

### 15.2 Audit

- Admin actions keep their audit names (`menu_item.approved`, `meal.hidden`, `modifier_group.sent_back` and so on), because the ERP's history reads them.
- **New: merchant edits are audited.** Today Express records them only in application logs. v0.1 §11.5 requires who, what, when, before and after. The row is written in the same transaction as the change, one for each item, offering, group, add-on or section changed.
- An offering's history in the ERP shows admin decisions and merchant activity separately. It shows the last twenty rows today, and a kitchen's sold-out changes would push the decisions out.

## 16. Database design

Part 1's exact columns, constraints and migrations are in `PLAN.md` §4. Principles:

1. **Expand and switch together, contract later.** One migration adds, backfills and constrains, in the same window in which Go takes over. No column is dropped until nothing reads it.
2. **Isolation in the database:** composite foreign keys with `merchantId`.
3. **Business history is not cascaded away.** Deleting a Merchant or Outlet row would today delete its items and offerings. These foreign keys become `RESTRICT` in the later, contracting migration, before Orders exists. No code path deletes those rows in normal operation; test clean-ups do, and are changed first.
4. **Concurrency.**
   - A conditional update on `updatedAt` answers 409 to a stale save.
   - Authoring writes that span rows also take `pg_advisory_xact_lock` for the merchant. Without it, "lower the item's price" and "deepen the group's discount" could each pass the floor check and together break it.
   - Marking something sold out takes no lock unless it could make a compulsory group impossible.
5. **Derive, do not store:** no stored effective price, no listable flag, no usage counts.

**Tables**

| Part | New | Changed |
|---|---|---|
| 1 | `AddOn`, `MenuItemType`, `Allergen`, `AllergenCountry`, `CountryAllergenReview`, `MenuItemAllergen`, `AddOnAllergen` | `MenuItem`, `ModifierGroup`, `ModifierOption`, `MenuItemModifierGroup`, `MealEscalation` (`cityId` nullable) |
| 2 | Merchant-owned menus with their state, items, outlet assignment and schedules; outlet sections; outlet availability of choices and of add-ons; combo slots; scheduled changes | `Meal` (price mode, section override) |
| 3 | `OutletCatalogue` (the outlets that sell by their menus) | `CatalogueMenu`, `MenuSection` (the review of their names) |
| 4 | `DishType`, `MenuItemDishType` | `AdminActionReason` and the country lists of cuisines and tags (`updatedAt`); foreign keys that refuse to delete history. Drops of retired columns and tables are a migration of their own, not yet approved |

The Part 2 table shapes are deliberately not fixed here. They depend on D-12.

## 17. Data migration

- Ids of `MenuItem`, `Meal`, `ModifierGroup` and `ModifierOption` are preserved, and so are customer URLs.
- Conversion is in place. Nothing is copied to new tables.
- `status` is derived from `isArchived`. Every existing group becomes `MODIFIER`: a group that asks for exactly one choice may be a size or a sauce, and guessing would misstate the merchant's menu. The merchant can relabel it `VARIANT` when its rule is exactly one.
- No existing choice becomes an add-on automatically. The Portal lets the merchant do it.
- **Production data [Evidence needed: D-14].** The development database holds no catalogue row, which proves nothing about production. The repositories suggest that nothing is deployed: no deploy workflow, no GitHub deployments, and `docs/merchant/PLAN.md` says so. But `PROGRESS.md` also mentions a rehearsal on "a copy of live data". The product owner must confirm. The migration is written to be correct on populated data either way.

## 18. Scheduling, caching and jobs

- Menu schedules are **evaluated** from the clock and the outlet's time zone, never applied by a job. A missed job can then not leave breakfast on all day.
- Scheduled changes (Part 2) need a job, `job:catalogue-scheduled-changes`, single-flight, one transaction per change.
- Merchant edits reach the storefront by its timed revalidation (60 seconds). Sanctions, verdicts, hides, archives and changes of a published menu also purge it at once.

## 19. The four parts

| Part | Delivers | Gate to leave it |
|---|---|---|
| **1. Catalogue Foundation** | Go owns items, types, allergens, groups, add-ons, sections, basic offerings and moderation; administration of types and allergens; Portal and ERP moved | No Express write to a catalogue table except `Menu`/`MenuMeal`; the listable set, and what customers see, are unchanged |
| **2. Outlet Catalogue Management** | Merchant-owned menus with schedules and state, outlet sections, price adjustments, per-outlet choices and add-ons (staff availability included), sold out until a time, combos, scheduled changes, the pause reason (in Merchant Management) | Express `Menu` retired. **Not released to customers before Part 3** |
| **3. Publication and Marketplace Integration** | Publication takes effect, the new listable rule, customer reads in Go with allergens, the country allergen gate, the contract for Orders including limited quantity | Every rule that moved gives the figures Express gave; what changes in the listable set is known and told (§11.2) |
| **4. Governance Completion and Legacy Retirement** | Administration of cuisines, dietary tags and dish types; ERP oversight; removal of Express code and old columns | No Express catalogue code |

**Customer reads** stayed in Express until Part 3, which moved them to Go in one step. [Approved: 27 Dec, the four parts; 29 Dec, A]

**Release gates for every part:** both CI suites green; `pnpm db:check` green; migrations rehearsed on a populated scratch database; sole-writer tests in both repositories; a signed-in walk through the Portal and the ERP.

## 20. Decisions

### 20.1 Decided by the product owner, 27 December 2026

| # | Decision |
|---|---|
| **D-4**, **D-4a** | Both a reusable `AddOn` entity and add-on groups that refer to it. An add-on is not a Menu Item by default. Stored by adapting `ModifierOption` (§6.2, engineering) |
| **D-4b** | An add-on group sets its own selection rule and may set its own price for an add-on, shared by all outlets |
| **D-4c** | A flagged or sent-back add-on hides that choice only |
| **D-5** | Live edits apply at once, after showing affected items and outlets, validating, and moderating. No versioned copies |
| **D-13** | Ingredients and allergens in Part 1. Governable list; each country's declarations reviewed and approved before public launch |
| **D-17** | Prepared Meal, Drink, Bakery, Side, Dessert, Other; extensible by the platform |
| Parts | The four parts of §19 |

**28 December 2026, when Part 2 was authorized:**

| # | Decision |
|---|---|
| **D-12a** | A combo is unavailable at an outlet when a compulsory slot has no available component there |
| **D-12b** | A combo has its own fixed price, plus upcharges for slot choices |
| **D-12c** | No combo in a combo, and no groups on the combo itself. A component keeps its own options at their own prices |
| **D-16** | Half up to the smallest unit, as Finance's rates are rounded; below one unit or above the price ceiling is refused |
| Combos and customers | Combos stay out of the sellable rule, in Go and in Express, until Part 3 |
| Scheduled changes | One waiting change per value. A change of every outlet is one instant, on the clock of one of the merchant's outlets; a change at one outlet is on that outlet's |
| **D-8** | The pause reason ships in Part 2, in Merchant Management |

**29 December 2026, when Part 3 was authorized:**

| # | Decision |
|---|---|
| **A** (D-15) | Customer reads of the menu and catalogue move to Go in one cutover. Go is the only backend that evaluates them |
| **B** (D-2) | An outlet that has not published a menu keeps selling everything it offers. Once it publishes one, its published menus say what it sells |
| **C** | A minimal Delivery & Fulfilment module owns whether an outlet delivers to a point. The radius rule moves unchanged |
| **D** | Names of menus and sections are screened as items are. A held name is replaced by a neutral heading; the items stay on sale |
| **E** | An item outside its menus' hours is shown with its next serving time where that is known, and is never orderable now |
| **F** (D-6) | Limited quantity: the contract with Orders only. No stock, reservation or deduction |
| **G** | A quote detects a changed price, and the customer confirms it. A price from a client is never used |
| **H** | A country's allergen list is approved before the country opens to customers, inside the existing country readiness |

Settled while building it, within those decisions:

- Retiring an outlet's last menu leaves nothing on sale, and the merchant is told first. The default does not come back.
- Prices and offers are those of the moment of the quote, also for a later delivery. Trading, menus and "sold out until" are judged at the time of delivery, up to 30 days ahead.
- A component of a combo has to be sold at the outlet, and need not be on a menu by itself.
- The allergen gate stops a country from opening. It does not close one that is open.

### 20.2 Settled in this revision

The product owner accepted the reconciliation and asked for these to be resolved. Each follows its recommendation there.

| # | Question | Settled as |
|---|---|---|
| **D-1** | Who owns a menu? | The Merchant, who assigns it to outlets (§9.2) |
| **D-3** | Sections arranged per outlet or per menu? | Per outlet, one arrangement (§9.1) |
| **D-6** | Limited quantity? | Stays in V1 and is delivered with Orders, the only thing that can count it down. Part 3 fixes the contract. "Sold out until a time" is in Part 2 |
| **D-7** | May staff mark items sold out? | Yes, at their outlets, from Part 1. Pausing stays with managers (§11.4). **This amends the earlier "STAFF: Orders only"** |
| **D-11** | Which words? | Menu Item and Outlet Offering; tables keep their names (§2) |

### 20.3 Settled before

| # | Decision | Source |
|---|---|---|
| **D-4d** | No add-on price per outlet; availability per outlet, on the add-on | v0.1 §4.6, §4.7, §12.2 |
| **D-8** | The outlet pause belongs to Merchant Management; it gains a reason in Part 2 | Consolidation brief §4; v0.1 §8.3 |
| **D-9** | Moderation, sanctions and escalation are kept and move in Part 1 | Consolidation brief |
| **D-10** | Pricing & Promotions evaluates offers; Catalogue supplies list prices | Product ADR-0005; v0.1 §12.2 |
| **D-15** | Customer reads move to Go in Part 3 | Accepted parts |

### 20.4 Still open

| # | Question | Recommendation | Needed |
|---|---|---|---|
| **D-14** | Is there a production database? | Assume none, but migrate as if there were (§17). If there is one, a rehearsal on a copy becomes a release gate | Before the change reaches any database but the local one |
| Allergens | What does each country's law require? **[Evidence needed]** | Someone qualified reviews each country (§5.3) | Before that country opens to customers |

## 21. Not in V1

- Stock and inventory [Approved: v0.1 §7.5]. Limited quantity is not inventory; it is in V1 and arrives with Orders (D-6)
- Outlet-specific prices for choices or add-ons
- Quantities on a choice, nested groups, conditional rules, nested combos
- Add-ons sold on their own, with their own listing, stock or order life
- Drafts or version history of live items
- Bulk import and export by merchants; translations
- Suggested or automatic pricing
- Changes to Meal Plans, Finance, Tax or delivery
