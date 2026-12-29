# Storefront (`internal/modules/storefront`): what customers read, and what a selection costs

Module reference: what runs today. Why it is so: `docs/menu/` (architecture v0.2; `PLAN.md` §20 is the record of Part 3). Go is the **only** backend that decides what a customer is shown, whether it can be had, and what it costs. Express has none of these routes or rules left.

**There are no orders, no checkout and no payment.** A quote reserves nothing. What a future Orders module may rely on is § *The quote, and what Orders may rely on*.

## Who answers what

The storefront owns no table. It asks, and composes:

| Module | Answers | It is not |
|---|---|---|
| Merchant Management | Which outlets are operational, whether one takes orders at an instant (hours, pause, special dates), its profile, delivery fee and minimum order | |
| Catalogue (`internal/shelf`, `internal/serving`) | What an outlet sells, on which menus, at which list price, and what is sold out or served at an instant | aware of delivery, offers or tax |
| **Delivery** (`internal/modules/delivery`) | Whether an outlet delivers to a point, who may bring it, and about how long it takes | couriers, dispatch, slots or fees |
| Geography | Markets, the placement of a point, countries, permitted delivery arrangements | |
| **Promotions** (`internal/modules/promotions`) | Which offer applies to a price now, and what it takes off | the authoring of offers, which is Express's |
| **Tax** (`internal/modules/tax`) | The tax in, or on, an amount | the setting of rates, which is Express's; nor what is owed, which is Finance's |
| Customer | A signed-in customer's own address | |

Search & Discovery is `storefront/internal/discovery`: it finds, narrows and orders. It holds no rule about what may be sold. There is no search engine and no index.

## Routes

Customer routes are public (`auth.Public`). A signed-in customer is known only to find their own saved address; another customer's is 404. The gateway sends them to Go (`@goStorefront`).

| Route | Answers |
|---|---|
| `GET /api/customer/v1/discovery/outlets` · `/discovery/meals` | What reaches a point: `?addressId=`, or `?latitude=&longitude=` |
| `GET /api/customer/v1/discovery/cities/{slug}/outlets` · `/meals` | What a market has. No delivery promise is made |
| `GET /api/customer/v1/outlets/{outletId}` | One outlet: its menus, sections, items and hours. `?fulfilAt=` and a point are optional |
| `GET /api/customer/v1/meals/{mealId}` | One item at one outlet, in full: photos, groups, add-ons, combo parts, allergens |
| `POST /api/customer/v1/selection-quotes` | What a selection costs, and what is wrong with it |
| `GET /api/merchant/v1/menu-pricing` | The Portal's preview: the country's tax, and the offers running on the merchant's items |
| `POST /internal/v1/merchants/selling` | For Express's offer pages only: which of up to 200 merchants sell at all. Never routed by the gateway. It ends when those pages move |

- **Filters** of the feeds: `search`, `cuisineId`, `dietaryTagId`, `dishTypeId`, `openNow`, `hasOffer`, `freeDelivery`, `maxDeliveryMinutes`, `minRating`, `sort` (`RELEVANCE`, `DISTANCE`, `RATING`, `DELIVERY_TIME`), `page`, `pageSize` (up to 50). A value that cannot be read is ignored, so an edited link still opens.
- **Nothing internal is in an answer:** no review state, flag, admin field, membership or reason why something is not shown. An outlet or an item that may not be shown is 404, whatever the reason (`TestCustomerAnswersArePublic`).
- **Bounds:** one feed weighs up to 2,000 outlets and 5,000 items. What is over is left out, and a warning is logged. That is the signal to build an index.
- The response types are in DailyBread's `packages/types/src/domain/customer.ts`.

## What a customer sees

Four questions, never merged:

| Question | Decided by |
|---|---|
| **Is it listed?** | Below. No clock is read |
| **Can it be had at T?** | `isAvailable`, with `unavailableReason` when not |
| **When can it be had?** | `soldOutUntil`, `servedUntil`, `nextServedAt`: null when nobody can know |
| **Does it reach me?** | `deliversHere`, only when there is a point |

**T** is when the order would be had: now, or `fulfilAt`, up to 30 days ahead. Trading, menus and "sold out until" are judged at T. Prices and offers are those of now: nobody is quoted a price that has not begun.

### Listed

One statement decides it, `ListableOfferings` (`catalogue/internal/store/queries/sellable.sql`). The feeds, the pages, the quote, readiness and trading all read it. `rules.Blockers` explains it to merchants and admins, and `TestBlockersExplainListable` holds the two equal. An offering is listed when:

1. it is offered, and neither hidden nor sanctioned; its item is active, and its words and those of its groups are cleared;
2. its section is not hidden at that outlet;
3. for a combo, every compulsory part has something the outlet sells (a component need not be on a menu by itself);
4. **the outlet never published a menu, or a published menu of that outlet has the item.**

### Menus, and an outlet that has none

- **Until an outlet publishes its first menu, everything it offers is on sale, always.** Nothing disappears because nobody made a menu.
- **From its first published menu, its published menus say what it sells.** `OutletCatalogue` records that moment (`menusSince`), in the transaction that publishes. It is never undone: retiring the last menu leaves nothing to sell, and does not put everything back on sale. The Portal says so before the merchant confirms.
- An outlet given a menu that is already published counts from then.
- **A menu that has nothing the outlet sells** lists nothing there. A menu with no item cannot be published.
- **Scheduled publication and retirement** go through the same code as doing it by hand, when due.
- **Archived, sanctioned, withdrawn or held content** is never listed for being on a menu still.
- **Several menus:** an item is served when any published menu it is on is. An outlet's own schedule for a menu replaces the menu's. The clock is the outlet's; hours may run past midnight; special dates replace their day; clock changes follow `platform/schedule`.
- **Outside its hours** an item stays on the outlet's page with `OUTSIDE_SERVING_HOURS` and `nextServedAt`. A quote refuses it for now, and accepts it for a time when it is served.

### Not available

One reason is given, the most lasting: `OUT_OF_STOCK` (sold out, or a compulsory choice is), then `OUTSIDE_SERVING_HOURS`, then `OUTLET_CLOSED`. The pages show such items. The dish feeds leave out what is sold out or not being served, and keep the dishes of a closed outlet, which are said to be closed.

### Names that are held

- A menu's name and description and a section's name are screened when they are saved, by the screening items already use. A hit holds the **words**, not what is under them.
- Until an admin clears them customers read "Menu" or "Other items", and no description. The items stay on sale.
- ERP *Menu names* (`/api/admin/v1/catalogue/labels`) approves them or sends them back with a reason, under the permissions of item moderation, with an audit row. New words are screened again. The name of a held label, used for another, is held as well. Drafts are in no queue.

### Allergens

- What was declared is shown, "contains" and "may contain" apart. `null` is "not declared" and is said to be so; `[]` is "none". An add-on, and each part of a combo, shows its own.
- **A country cannot open to customers without an approved allergen list.** Geography asks Catalogue when customer operations are marked ready, and when a country that is ready is activated: 400 `ALLERGENS_NOT_APPROVED`. Approval stays where it was (`settings:allergens:approve`, with its source; `docs/catalogue.md`).
- **A country already open is not closed** by the rule, nor when its list changes and the approval ends: taking a market away from its customers is a decision for a person. Its page says "Open without an approved allergen list". Closed once, it needs the approval to open again.
- No list ships with the code, and none was approved for a real country.

## Delivery reach

`delivery.Module.Reach` is the only place that says whether an outlet delivers to a point. The rule is Express's, moved unchanged:

- within the outlet's `deliveryRadiusKm`: 10 km when it chose none, never under 0.5 or over 30; great-circle distance;
- and Geography permits platform or merchant delivery between the two points.

It has no route and no table. The radius is a column of the outlet, which Merchant Management keeps. City is never the boundary. What Delivery & Fulfilment grows into is added to `delivery.Outlet` and `delivery.Reach`: callers keep asking the same question.

## Prices

In this order, all in minor units, rounded half up:

1. **List price:** the item's, the outlet's own, or an amount or a percentage more or less (`rules.PriceRule`).
2. **Plus what is chosen:** variants, modifiers and add-ons; for a combo, each pick's upcharge and its own choices.
3. **Less one offer.** Offers never stack. Each line takes its best, or the order takes the one on orders when that is worth more; it is then spread over the lines to the last unit.
4. **Tax** of what is left, included or added, as the country says. `null` when the country set no rate: nothing is guessed.
5. **The delivery fee** of the outlet. The minimum order is measured on food alone.

A price in a request is not read.

## The quote, and what Orders may rely on

```go
func (m *storefront.Module) Quote(ctx context.Context, db DB, s Selection, now time.Time) (Quote, error)
```

`POST /selection-quotes` is the same function. A selection names an outlet, the lines (offering, quantity, choices, parts), and optionally a time, a point, and the `key` of the quote the customer agreed to.

- **Every problem is told at once**, each with its line, group, choice and part, and with the time it ends by itself when that is known. HTTP 200: a selection that cannot be had is an answer. Codes: `EMPTY_SELECTION`, `OUTLET_CLOSED`, `OUTLET_DOES_NOT_DELIVER`, `ITEM_NOT_SOLD_HERE`, `ITEM_SOLD_OUT`, `ITEM_OUTSIDE_SERVING_HOURS`, `CHOICE_NOT_ON_ITEM`, `CHOICE_UNAVAILABLE`, `REQUIRED_CHOICE_MISSING`, `TOO_MANY_CHOICES`, `PART_NOT_OFFERED`, `PART_UNAVAILABLE`, `REQUIRED_PART_MISSING`, `BELOW_MINIMUM_ORDER`.
- **Refused outright:** 404 `OUTLET_NOT_FOUND`; 400 `SELECTION_TOO_LARGE`, `INVALID_QUANTITY`, `INVALID_FULFILMENT_TIME`.
- **`lines` are those that can be had.** The totals are of the whole selection only when `orderable` is true.
- **`review`** compares the quote with the key that was sent. It never uses the key as a price: one that was made up only makes the customer be asked again.

| `review` | Means | The customer app |
|---|---|---|
| `NONE` | No key was sent | Shows the price |
| `SAME` | The same selection at the same price | |
| `PRICE_CHANGED` | The same selection, another price | Shows both, and waits for the customer to accept the new one |
| `DIFFERENT_SELECTION` | Something else was selected | Shows the price |

A renamed dish or a new photo is not a new price. A changed tax rate, offer or delivery fee is.

**Guaranteed:** everything in a quote was true together at `quotedAt`, on the connection it was read on (the HTTP route reads in one read-only snapshot).

**Not guaranteed:** that any of it is true an instant later. So whoever takes an order:

1. quotes the selection again **inside its own `REPEATABLE READ` transaction**, with the key the customer agreed to;
2. refuses unless `orderable` and `review` is `SAME`;
3. stores **that** quote: ids, names, amounts, rates, offer and currency are all in it, so an order never looks its history up in the catalogue.

A change that commits while that transaction runs does not change what it read. The order is then as of its snapshot, a moment before the change. If that is ever not enough, the order also locks what it relies on.

**Limited quantities are not implemented.** Nothing counts stock, and nothing is deducted or reserved. The contract for when something may run out by number: its owner takes the quantities of the quote's lines in step 1's transaction, by a conditional update that fails when too few are left, and gives them back when the order is cancelled. A quote never promises a quantity.

## Freshness

Every read is live. The customer app keeps a page for up to 60 seconds. Publishing or retiring a menu, a verdict, a sanction or an archive purges it at once, and so, within a few seconds, does a merchant or an outlet that is suspended or closed (`catalogue.storefront.purge`). Cuisines are kept for an hour under a tag of their own, purged when an admin changes one. A quote is never cached.

## What Express keeps

Customer accounts, addresses, chosen markets and the hero promotion; **writing** offers (merchant and ERP) and their lifecycle labels; **writing** tax settings and categories. For those pages it keeps small copies of how an offer and a rate read (below). It prices nothing for customers and decides nothing about availability.

## Fixtures

The rules that moved were proved by cases the **Express code wrote** before it was deleted, so Go gives the same figures:

| Fixture | Holds | Also in DailyBread |
|---|---|---|
| `delivery/internal/reach/testdata/cases.json` | Distance, radius, estimate | |
| `promotions/internal/offers/testdata/cases.json` | Which offers apply, win and take off what | `apps/backend/src/modules/offers/testdata/cases.json`, for the offer pages |
| `tax/internal/rates/testdata/cases.json` | Tax of an amount | |
| `storefront/internal/discovery/testdata/ranking.json` | The order of results | |
| `catalogue/internal/rules/testdata/prices.json` | List prices | `apps/merchant-dashboard/lib/menu/testdata/prices.json`, for the Portal's preview |

Two copies are one file: change both together. Express can no longer write the others; a change of rule is a change of the case, by hand.

## Limits to know

- **The word list decides what is held.** It has false positives, and mild words are not on it.
- A reason for sending back is shared with option groups, so one may say "This dish" about a menu's name.
- Ratings are 0 until there are reviews.
