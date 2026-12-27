# Catalogue (`internal/modules/catalogue`)

Module reference: what runs today. Why it is so, and what comes next: `docs/menu/` (architecture v0.2, and `PLAN.md` for Parts 1 to 4). Go is the **only writer** of the catalogue tables (`docs/table-ownership.md`); the Express backend reads them for the storefront, carts, meal-plan menus and offers until those move.

| Word | What | Table |
|---|---|---|
| Menu item | What a merchant sells, defined once | `MenuItem` |
| Outlet offering | One item at one outlet: offered or not, own price, sold out | `Meal` |
| Option group | Choices, shared by any of the merchant's items: `VARIANT`, `MODIFIER` or `ADD_ON` | `ModifierGroup`, `ModifierOption` |
| Add-on | An extra with its own price, allergens and review, shared by groups | `AddOn` |

## Packages (`internal/`)

| Package | What |
|---|---|
| `rules` | The pure rules: limits, prices, selections, the price floor, transitions, how a review follows an edit, what blocks an offering |
| `core` | What the others share: the merchant's lock, the shared-change engine (`Change.Shared`), the views, the ports to other modules |
| `items`, `offerings`, `groups`, `addons`, `sections` | The merchant app's routes |
| `moderation` | The ERP's queues, verdicts, sanctions, offering controls and escalations |
| `taxonomy` | Item types, allergens, and each country's allergen list with its approval |
| `images` | Photos: staged privately, re-encoded, then public (Go ADR-0007) |
| `storefront` | The outbox topic that tells the customer app something was taken down |

Routes: `catalogue.go`, under `/api/merchant/v1/catalogue` and `/api/admin/v1/catalogue`. The gateway sends all of both to Go (`@goCatalogue`).

## Rules to keep

- **One author at a time.** Every change to a merchant's catalogue holds the merchant's advisory lock (`core.Env.Change`), because two saves that are each fine alone can break the price floor together. Marking an offering or an add-on sold out does not take it.
- **Nothing is free.** On the menu, the lowest price of an item (cheapest outlet price plus the cheapest valid choices) stays above zero, whichever side the change comes from.
- **A shared change is confirmed.** Saving a group or an add-on that more than one item uses needs the `impactKey` of exactly that change with exactly that effect. The preview runs the save and rolls it back, so the two cannot disagree. `IMPACT_CONFIRMATION_REQUIRED`, `IMPACT_CHANGED`.
- **Versions.** A definition is saved with `expectedUpdatedAt` (`CATALOGUE_CHANGED`); an offering with the state that was seen (`OFFERING_CHANGED`); a verdict with the version the admin read, so nobody approves words they did not see. `updatedAt` always moves forward.
- **Sold out is not an edit.** It has its own routes, no save touches it, and repeating it succeeds.
- **Moderation never refuses a save.** Flagged words are held: a flagged item or group takes its items off sale, a flagged add-on only that choice. A draft is in no queue until it is put on the menu.
- **Three allergen answers.** `null` is not declared, `[]` is none, a list is a declaration. They are never merged.
- **What was withdrawn since may stay.** An item keeps an allergen, cuisine or dietary tag it already has; it cannot be newly chosen. A withdrawn item type must be replaced at the next save.
- **Nothing crosses merchants.** The groups of an item, the add-ons of a group and the outlet of an offering are held by composite foreign keys on `merchantId`, so the database refuses what a service would get wrong. An item's section is checked by the service.
- **Nothing is removed that history points at.** Items, groups, choices and offerings are marked deleted, add-ons are archived. Offering an item again brings the same `Meal` row back, with the platform's controls still on it.
- **"Can be shown to a customer" has three copies that must agree:** `store/queries/sellable.sql`, `rules.Blockers` and Express's `modules/meals/lib/visibility.ts`. `TestCatalogueBlockersAgree` holds the first two together.

## Who may do what

| Action | Admits |
|---|---|
| Read | Every member (`outlets.read`); offerings only at the outlets they cover |
| Write the menu | Merchant Admin (`menu.manage`) |
| Sold out at one outlet | Whoever covers it (`listings.availability.manage`): Merchant Admin, Outlet Manager and **Staff**. Another outlet is 404 |
| A choice or an add-on sold out everywhere | Whoever covers every outlet, **never Staff** (`Gate.EveryOutlet`) |
| ERP: verdicts, hide, escalate / suspend, ban | `merchants:meals:moderate` / `merchants:meals:enforce` |
| ERP: item types, allergens, country lists / approving a list | `settings:food_tags:write` / `settings:allergens:approve` |

- Staff availability is the product owner's decision of 27 December 2026. Each change is an audit row naming the member, the offering and the outlet, and marking it available again reverses it.
- A market admin sees items sold at outlets Geography places in their market now, and acts on offerings. An act on an item, a group or an add-on reaches other markets, so it is 403.
- Reason actions are the audit verbs (`menu_item.sent_back`, `meal.hidden`, …), as `AdminActionReason.appliesTo` stores them. An add-on is sent back with a group's reasons.

## Configuration

| Variables | Without them |
|---|---|
| `R2_PUBLIC_*` (all five or none) and the private bucket | Adding a photo answers 503 `STORAGE_NOT_CONFIGURED`; everything else works |
| `CUSTOMER_APP_URL`, `STOREFRONT_REVALIDATE_SECRET` | The customer app notices a take-down by itself, within a minute |

## Still to do

- **Contract migration (gate G4):** `MenuItem.isArchived` is unused and still in the database. Dropping it needs its own approval.
- **`Menu` and `MenuMeal`** stay with Express until Part 2 replaces them.
- **Allergens** are collected but not shown to customers, and no list is enforced when a country opens, until Part 3.
