# Customer Management (`internal/modules/customer`)

Module reference: what runs today. Part 1 moved the customer's own account here from Express: names and phone, suspension, and what the ERP sees of customers. Part 2 moved their addresses and markets. The Customer Management architecture documents (V1.0, V1.1 and, for Part 2, V1.2) are kept by the product owner and are not committed to this repository. For what is built, the decisions recorded here and in Go ADR-0002 are the reference.

A customer is one global account (`ConsumerAccount`), the same in every country. The account comes from the token, never from the request.

| Part | What | State |
|---|---|---|
| 1 | Identity, names and phone, suspension, recreated accounts, the ERP's customers, audit | Implemented |
| 2 | Saved addresses and chosen markets | Implemented. Go is the only writer of `ConsumerAddress` and `ConsumerMarket`; `ConsumerAccount.countryId` is gone |
| 3 | Account closure, retention, privacy requests | Not started. See *What Part 3 decides* |

## Names and phone

- `firstName` and `lastName` are DailyBread's. Both are optional: a missing name never blocks sign-up, sign-in or an order. There is no display name.
- Clerk gives them **once**, when the account is created. A later `user.updated` never touches them, and the Customer App hides Clerk's own name section, so there is one place to edit a name.
- `fullName` is the name as it was kept before there were two. Nothing writes it any more. Clients show it whole where the two are missing, and never cut it up. **Dropping the column needs the product owner's separate approval.**
- `phone` is contact information. Nobody has verified it, and no screen or response says otherwise. A changed number is stored with its country code (E.164); no country is assumed. A number saved earlier stays as it was until it is changed.

### Names kept before Part 1

`go run ./cmd/customernames` (dry run; `-apply` writes) fills in the two names from Clerk's own pair: from the stored webhooks and from Clerk now. It takes a pair only when it reads exactly as `fullName`, and only when no other pair does too. Everybody else completes their own. It never replaces a name, never changes `fullName`, prints numbers only, and can be run again. Undoing it is clearing the two columns on the accounts with a `customer_account.names_imported` audit row.

The same run records which emails Clerk has verified, for accounts from before that was kept. **Run it with `-apply` right after the migration**: until then those accounts count as unverified.

## Suspension

`ACTIVE`, `SUSPENDED`, `DELETED`. The status is DailyBread's, and **Clerk is never told** (Go ADR-0002 §2.7): no ban, and no session is ended. A suspended customer can still sign in, and is then refused on every signed-in customer route (IAM's resolver, which reads the row on each request). A change to addresses or markets looks again once it holds the account, so a suspension also stops one that was already let in. Express serves no signed-in customer.

- **What the customer is told:** 403 `CUSTOMER_SUSPENDED`, that the account is suspended, and who to contact (`CUSTOMER_SUPPORT_EMAIL`, required in production). Never the reason: it is not selected on those paths. A deleted account answers `CUSTOMER_DELETED` and is never called suspended.
- **Who may:** a GLOBAL admin with `customers:accounts:suspend` or `customers:accounts:reinstate`. A reason is required to suspend. It is internal, and is kept on the account and in the audit log.
- **What this does not do:** a suspended customer keeps a valid Clerk session, and can still change their email, password and devices at Clerk. They can browse what is public. Anything new that accepts a customer's token must go through the realm's Authenticator, or a suspension will not reach it.

### Recreated accounts

The exception to Go ADR-0002 §2.9 (a new Clerk identity is always a new, clean account).

- Suspending records the email and whether it was verified (`suspendedEmail`, `suspendedEmailVerified`). A suspended customer who later deletes their Clerk user keeps that record.
- An account created **after** the suspension that has the same **verified** email starts `SUSPENDED`, or becomes so when it verifies the address later. `recreatedFromId` names the earlier account. Nothing else is copied: no name, phone, address or reason.
- Both emails must be verified. One that was not verified at the suspension holds nobody back until Clerk says it is.
- An account that already existed when the other was suspended is never suspended by this.
- A GLOBAL admin reviews and reinstates it. Reinstating an account clears the record wherever that email is held, so later accounts are not caught again. An account already held back stays suspended until it is reviewed itself.
- A deleted account with a record still holds new ones back. *Reinstate* on it lifts only that; the account stays deleted.
- **Limits.** This catches the same verified email and nothing else. Another email gets a new account. It is not a ban on a person, and no copy should say it is.

**Concurrency.** IAM takes a transaction-level advisory lock on each verified email, and only then the row locks. Suspending and reinstating take them in the same order. So a sign-up and a suspension of the same email are one after the other, and asking twice, or out of order, ends the same. An older Clerk event is still skipped by `clerkUpdatedAt`.

## Routes

Customer App (`auth.Required`, customer realm):

| Route | |
|---|---|
| `GET /api/customer/v1/me` | The account: `id`, `email`, `firstName`, `lastName`, `fullName`, `phone`, `status`, `updatedAt`. The session's `customer` is the same object |
| `PATCH /api/customer/v1/me` | `firstName`, `lastName`, `phone`, `expectedUpdatedAt`. What is left out stays; null or `""` clears. 400 `VALIDATION_ERROR` · `NO_CHANGES` · `MISSING_FIELDS`, 409 `PROFILE_CHANGED` |
| `GET /api/customer/v1/addresses` | Every address, newest first, each with its market and today's serviceability |
| `POST /api/customer/v1/addresses` | `label`, `addressLine1`\*, `addressLine2`, `city`\*, `postalCode`, `deliveryInstructions`, `latitude`\*, `longitude`\*, `isDefault`. 201; or 200 with the one already saved |
| `PUT /api/customer/v1/addresses/{id}` | The same fields, **the whole address as it is to be**, and `expectedUpdatedAt`\* |
| `PATCH /api/customer/v1/addresses/{id}/default` | The default of the market it is in |
| `DELETE /api/customer/v1/addresses/{id}` | Gone for good |
| `PUT /api/customer/v1/markets/{slug}` `{isDefault?}` | The customer says the market is theirs |
| `DELETE /api/customer/v1/markets/{slug}` | And that it no longer is. 200 when it was not |

ERP (`/api/admin/v1/customers`, gateway `@goCustomers`):

| Route | Permission |
|---|---|
| `GET /summary` | `customers:profiles:read` |
| `GET /accounts`, `GET /accounts/{id}`, `GET /accounts/{id}/history` | `customers:profiles:read` |
| `POST /lookup` `{email}` or `{phone}` | `customers:profiles:read` |
| `POST /accounts/{id}/suspend` `{reason}` | `customers:accounts:suspend`, GLOBAL |
| `POST /accounts/{id}/reinstate` | `customers:accounts:reinstate`, GLOBAL |

**Changed from Express, on purpose:** the profile has two names and needs a version; `suspensionReason` is never sent to a customer; a suspension answers with the customer rather than `sessionsRevoked`; `GET /admin/v1/kpis/customers` is gone (nothing called it, and it counted everyone for every admin).

## Addresses

- **The pin is the address.** It is required, and the country comes from it. A `countryId` sent along is only compared with it (400 `COUNTRY_MISMATCH`). The written lines are for whoever delivers.
- **Where one may be saved:** inside a listed market of an open country, or 400 `OUTSIDE_COVERAGE`. A paused zone or a restriction does not stop a save, because those pass. The pin is looked at again only when it moves, so an address can still be corrected after its market closed.
- **Limits**, in characters: label 40, lines 200, city 100, postal code 20, `deliveryInstructions` 300 (optional, may have several lines). 20 addresses for one customer (`TOO_MANY_ADDRESSES`).
- **The same address twice** is the same pin and the same text in every field. Saving it again answers the one that is there. Another label or instruction makes it another address. Editing one into an exact copy of another is 409 `ADDRESS_ALREADY_SAVED`.
- **Versions.** `updatedAt` is the version, and never repeats. An edit made from an older one is 409 `ADDRESS_CHANGED` and writes nothing; the client reads again and lets the customer look before they save.
- **Deleting** removes the row. Whatever needs an address later (an order) keeps its own copy.
- An address of somebody else is 404 `ADDRESS_NOT_FOUND`.

The market of an address is never stored: it is where Geography places the pin today.

## Markets: looking, choosing and the default

- **Looking at a city is not choosing it.** The Customer App remembers the last city on the device and tells nobody. A market becomes the customer's when they say so (`PUT /markets/{slug}`), and `ConsumerMarket.chosenAt` is when they first did.
- A `ConsumerMarket` row with no `chosenAt` is there only for an address: it holds that market's default address. It goes with the last address in the market. A chosen one stays.
- *Your cities* is both: the markets chosen and the markets with an address (`isChosen` tells them apart).
- **Taking one back** is refused while an address is saved there (409 `MARKET_HAS_ADDRESSES`). Removing the default market leaves no explicit default.
- **Where signing in lands** (`defaultMarketSlug`): the explicit default (`isDefault`, at most one); else the market chosen, or given an address, most recently; else the newest address's market. Choosing a market therefore lands there unless a default is set, and only `isDefault: true` moves a default.
- **Each market has its own default address:** the one set, else the newest there. An address whose pin moves to another market takes no default with it, and leaves none behind.
- A market no longer listed is not offered and cannot be chosen (404 `MARKET_NOT_FOUND`). Its row is kept.

## How a change is made

One transaction: lock the account (`FOR UPDATE`), look again whether it may be used, read its addresses and markets, ask Geography **on the same transaction**, change, audit, and compose the answer from what that Geography answer said. So two requests of one customer run one after the other (which is what holds the limit of 20, the duplicates and the single defaults), and what was committed is never reported as failed. The constraints are behind it: one default market (partial unique index), one row per market, and a default address that must be the same customer's (`ConsumerMarket_defaultAddressId_consumerAccountId_fkey`).

## Which customers an admin sees

Decided here, before anything is searched, counted or paged:

| Scope | Sees |
|---|---|
| GLOBAL | Everyone, deleted accounts included |
| COUNTRY | Customers who chose a market in the country, or have an address there |
| MARKET | Customers who chose the market, or have an address Geography places in it |

- **Chose** means `chosenAt`. A market row that is only there for an address gives nothing by itself; the address does, by where it is.
- An address counts for its country's admins also after its market closed.
- **One customer's page** shows the markets they chose or have an address in and how many addresses they saved (`savedAddressCount`), both only as far as the asking admin's own area. It never shows an address: no label, line, instruction or point.
- Anybody else's id is 404, the same as one that does not exist. A visible customer whom the admin may not suspend is 403 `CUSTOMER_SCOPE_FORBIDDEN`.
- **The lookup** is the one way past the scope: the whole email or the whole phone number, never part of one. It shows who that is and how they stand, says whether the admin may open them, and is audited before it answers. A phone number is not unique, so it may find up to five. A deleted account is never found this way; a global admin finds it in the list, by status.
- Orders will be a further connection when they exist.

## Audit

The one `AuditLog`. A customer's own change has them as the actor (`AuditLog.consumerAccountId`; at most one of the three actors is set). Entity `ConsumerAccount`:

`customer_account.suspended` · `.reinstated` · `.suspended_on_return` · `.restriction_lifted` · `.profile_updated` · `.names_imported` · `.looked_up`

Profile changes record **which fields** changed, never what they said. Entities `ConsumerAddress` and `ConsumerMarket`:

`customer_address.created` · `.updated` · `.deleted` · `.default_set` · `customer_market.chosen` · `.default_set` · `.removed`

They record the market's id and, for an edit, which fields changed; never what an address says, its instructions or where it is. They are not part of the history the ERP shows, which is the account's. A lookup records whether it was by email or phone and what it found, never what was typed.

## Tables

`ConsumerAccount` has three writers on disjoint columns; the list, and the tests that hold it, are in `docs/table-ownership.md`.

`ConsumerAddress` and `ConsumerMarket` are written here only (`TestWritesOnlyItsColumns`).

### Releasing Part 2

Two migrations, with the new versions between them:

1. `20270101184155_customer_addresses` only adds: `deliveryInstructions`, `chosenAt`, the checks and keys. The versions before Part 2 keep working on it. `chosenAt` is filled for markets a customer made their default, and for no other: an older row may only mean that they looked at the city.
2. The new Go and Express, the gateway and the Customer App, in that order.
3. `20270101184300_customer_country_retired` drops `ConsumerAccount.countryId` and the old default-address key. **Only when nothing of the old versions runs any more**: the old Go and Express read the column. `atlas migrate apply 1` stops after the first.

Going back after step 3 needs the column put back (nullable, empty is enough).

**Express keeps** the hero promotion of `/api/customer/v1`, and still asks Geography over `/internal/v1`: `point-policy` for the clocks of its offers, and `markets` for its promotions.

## What Part 3 decides

- How long a suspension's email, the suspended and deleted accounts, their audit rows and the stored Clerk webhooks (`ClerkWebhookEvent.payload` holds names and emails) are kept. Nothing removes them today, and Part 1 sets no period.
- Closing an account. Until then self-deletion stays switched off in the customer Clerk application.
- Dropping `fullName`, if approved by then.

## Set by hand in the customer Clerk application

First and last name: on, not required. Self-deletion: off. Sign-up tested once with each social provider, because a provider may send one name, or none.
