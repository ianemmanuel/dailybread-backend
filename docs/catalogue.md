# Catalogue (`internal/modules/catalogue`)

Module reference: what runs today. Why it is so, and what comes next: `docs/menu/` (architecture v0.2, and `PLAN.md` for Parts 1 to 4). Go is the **only writer** of the catalogue tables (`docs/table-ownership.md`); the Express backend reads them only for the pages where offers are written, the count of items in a tax category, and the ERP's mark that something waits for review. What customers see of the catalogue, and at what price: `docs/storefront.md`.

| Word | What | Table |
|---|---|---|
| Menu item | What a merchant sells, defined once | `MenuItem` |
| Outlet offering | One item at one outlet: offered or not, price rule, sold out, its section there | `Meal` |
| Option group | Choices, shared by any of the merchant's items: `VARIANT`, `MODIFIER` or `ADD_ON` | `ModifierGroup`, `ModifierOption` |
| Add-on | An extra with its own price, allergens and review, shared by groups | `AddOn` |
| Combo | A menu item (`isCombo`) made of slots; one item is picked for each. Its own price plus what a pick adds | `ComboSlot`, `ComboSlotItem` |
| Menu | A merchant's selection of items, served at the outlets it is given to, always or at set times | `CatalogueMenu`, `CatalogueMenuItem`, `…Outlet`, `…Window`, `…Date` |
| Outlet arrangement | The order of the sections at one outlet, and which are hidden: one for all its menus | `OutletSection` |
| Sold out here | A choice or an add-on one outlet is out of. No row: it has it | `OutletChoiceSoldOut`, `OutletAddOnSoldOut` |
| Scheduled change | A price, or a menu published or retired, at a set time | `CatalogueScheduledChange` |
| Cuisine, dietary tag | What an item is found by; each country offers its own of them | `Cuisine`, `DietaryTag`, `…Country` |
| Dish type | The form the food takes. One list for every country, up to three on an item, never required | `DishType`, `MenuItemDishType` |
| An outlet that sells by its menus | Marked by the first menu it publishes, for good. No row: it sells everything it offers | `OutletCatalogue` |

## Packages (`internal/`)

| Package | What |
|---|---|
| `rules` | The pure rules: limits, prices, selections, the price floor, transitions, how a review follows an edit, what blocks an offering |
| `core` | What the others share: the merchant's lock, the shared-change engine (`Change.Shared`), the views, the ports to other modules |
| `items`, `offerings`, `groups`, `addons`, `sections` | The merchant app's routes |
| `outletmenu` | One outlet's menu: sections, choices and add-ons sold out there |
| `menus` | Menus, their status and schedules, and what publishing or retiring one changes for customers (`impact.go`) |
| `serving` | Whether a menu, and so an item, is served at an instant on an outlet's clock, until when, and when next. Pure but for `load.go` |
| `shelf` | What outlets sell, as the storefront reads it: the one read model of customers |
| `scheduled` | Scheduled changes and the job that makes them (`job:catalogue-scheduled-changes`, every 30 seconds) |
| `moderation` | The ERP's queues (items, groups, add-ons, menu and section names), verdicts, sanctions, offering controls and escalations |
| `taxonomy` | Item types, dish types, allergens, and each country's allergen list with its approval |
| `foodtags` | Cuisines and dietary tags, the countries that offer them, cuisine photographs, and the public cuisine pages |
| `images` | Photos: staged privately, re-encoded, then public (Go ADR-0007) |
| `storefront` | The outbox topic that tells the customer app something was taken down |

Routes: `catalogue.go`, under `/api/merchant/v1/catalogue` and `/api/admin/v1/catalogue`. The gateway sends all of both to Go (`@goCatalogue`), with the public `/api/customer/v1/catalog/cuisines` (`@goCuisines`).

## Rules to keep

- **One author at a time.** Every change to a merchant's catalogue holds the merchant's advisory lock (`core.Env.Change`), because two saves that are each fine alone can break the price floor together. Marking an offering or an add-on sold out does not take it.
- **Nothing is free.** On the menu, the lowest price of an item (cheapest outlet price plus the cheapest valid choices) stays above zero, whichever side the change comes from.
- **A shared change is confirmed.** Saving a group or an add-on that more than one item uses needs the `impactKey` of exactly that change with exactly that effect. The preview runs the save and rolls it back, so the two cannot disagree. `IMPACT_CONFIRMATION_REQUIRED`, `IMPACT_CHANGED`.
- **Versions.** A definition is saved with `expectedUpdatedAt` (`CATALOGUE_CHANGED`); an offering with the state that was seen (`OFFERING_CHANGED`); a verdict with the version the admin read, so nobody approves words they did not see. `updatedAt` always moves forward.
- **Sold out is not an edit.** It has its own routes, no save touches it, and repeating it succeeds.
- **"Until" is read from the clock.** An item, choice or add-on is back once its time has passed, with no job to run and nothing to clear. `until` is a time on the outlet's clock (`2027-01-02T09:00`), which Go turns into an instant.
- **One price rule per offering:** the item's price, its own (`EXACT`), an amount more or less (`FIXED`), or a percentage (`PERCENTAGE`, in basis points). `rules.PriceRule.List` rounds half up to the smallest unit, as Finance's rates do, and nothing below one unit or above the ceiling is accepted, now or when the item's price changes later. The Portal's preview is held to it by one fixture (`rules/testdata/prices.json`, the same file as the Portal's `lib/menu/testdata/prices.json`).
- **An outlet cannot run out of a compulsory group:** the last choice it needs is refused with "mark the item sold out". When a shared edit leaves too little at an outlet, the edit is allowed and the offering says what is `missing`.
- **A combo is never inside a combo**, has no groups of its own, and is not on sale at an outlet where a compulsory slot has nothing available. Its price floor uses the cheapest pick of each compulsory slot. `isCombo` is set at creation only.
- **A menu's clock is each outlet's own** (from Geography). Special dates replace the week on their day; hours may run past midnight; clock changes follow `internal/platform/schedule`. A country without a time zone cannot serve or schedule at set times (`OUTLET_TIME_UNKNOWN`).
- **One waiting change per value.** Saving by hand over a waiting change needs its id in `acknowledgedChanges` (`409 PENDING_CHANGE` with what is coming); the waiting change still happens. When due it goes through the same checks as a save. If they refuse, it is `FAILED` with the reason, nothing is written, and the merchant gets a `CATALOGUE_CHANGE_FAILED` notification. A change of every outlet has one instant, on the clock of one of the merchant's outlets.
- **Moderation never refuses a save.** Flagged words are held: a flagged item or group takes its items off sale, a flagged add-on only that choice. A draft is in no queue until it is put on the menu.
- **Three allergen answers.** `null` is not declared, `[]` is none, a list is a declaration. They are never merged.
- **What was withdrawn since may stay.** An item keeps an allergen, cuisine or dietary tag it already has; it cannot be newly chosen. A withdrawn item type must be replaced at the next save.
- **Nothing crosses merchants.** The groups of an item, the add-ons of a group and the outlet of an offering are held by composite foreign keys on `merchantId`, so the database refuses what a service would get wrong. An item's section is checked by the service.
- **A slug never changes.** A cuisine, tag or dish type is renamed and keeps its public address.
- **A photograph is replaced, then deleted:** the new one is saved before the old one is queued for deletion.
- **History is read, never edited** (`moderation/history.go`, ERP *Meals → History*): from the audit rows, for what exists and what was removed. A shared change is in the history of the items it touches. Nothing is deleted for its age.
- **A scheduled change that found its value already so** is `NO_EFFECT`, not applied.
- **Nothing is removed that history points at.** The foreign keys refuse it (`RESTRICT`). Items, groups, choices and offerings are marked deleted, add-ons are archived. Offering an item again brings the same `Meal` row back, with the platform's controls still on it.
- **What is on sale is decided once**, by `ListableOfferings` in `store/queries/sellable.sql`: readiness, trading, the feeds, the pages and the quote all read it. `rules.Blockers` explains it (`TestBlockersExplainListable`). The rule, with menus and combos: `docs/storefront.md` § *Listed*.
- **Publishing or retiring says what it does first** (`POST /menus/{menuId}/status/impact`): which outlets start selling by their menus, and which items customers stop seeing. The preview runs the change and rolls it back.
- **The name of a menu or a section is held by itself:** what is under it stays on sale under a neutral heading (`core/labels.go`, `rules.MenuHeading`).

## Who may do what

| Action | Admits |
|---|---|
| Read | Every member (`outlets.read`); offerings only at the outlets they cover |
| Write items, menus, outlet arrangements and scheduled changes | Merchant Admin (`menu.manage`) |
| An item, choice or add-on sold out at one outlet | Whoever covers it (`listings.availability.manage`): Merchant Admin, Outlet Manager and **Staff**. Another outlet is 404 |
| A choice or an add-on sold out everywhere | Merchant Admin (`menu.manage`), since Part 2 |
| ERP: menus, combos and scheduled changes | Read only, `merchants:meals:read` |
| ERP: verdicts, hide, escalate / suspend, ban | `merchants:meals:moderate` / `merchants:meals:enforce` |
| ERP: item types, dish types, cuisines, dietary tags, allergens, country lists / approving a list | `settings:food_tags:write` / `settings:allergens:approve`. A platform-wide list needs global reach; a country's, that country |
| ERP: history | Read only, `merchants:meals:read` |

- Staff availability is the product owner's decision of 27 December 2026. Each change is an audit row naming the member, the offering and the outlet, and marking it available again reverses it.
- A market admin sees items sold at outlets Geography places in their market now, and acts on offerings. An act on an item, a group or an add-on reaches other markets, so it is 403.
- Reason actions are the audit verbs (`menu_item.sent_back`, `meal.hidden`, …), as `AdminActionReason.appliesTo` stores them. An add-on is sent back with a group's reasons. What may be given, and in which country: `docs/reasons.md`.

## Configuration

| Variables | Without them |
|---|---|
| `R2_PUBLIC_*` (all five or none) and the private bucket | Adding a photo, to an item or a menu, answers 503 `STORAGE_NOT_CONFIGURED`; everything else works |
| `CUSTOMER_APP_URL`, `STOREFRONT_REVALIDATE_SECRET` | The customer app notices a take-down by itself, within a minute |

## Still to do

- **The first dish types** need their names approved. Until then the list is empty and nothing about it shows to merchants or customers.
- **Gate G4:** `MenuItem.isArchived` and `MealEscalation.cityId` are unused and still in the database. Dropping them needs its own approval (`docs/menu/PLAN.md` §21.9).
- **`Menu` and `MenuMeal`** have no writer and no reader since Part 2. Each old menu was copied under its own id, as a draft, into the new tables. Dropping the old ones is the same gate.
- **No country's allergen list is approved.** A country needs that before it opens to customers (`docs/storefront.md` § *Allergens*); someone qualified has to review each one.
