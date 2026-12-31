# Customer Management (`internal/modules/customer`)

Module reference: what runs today. Part 1 moved the customer's own account here from Express: names and phone, suspension, and what the ERP sees of customers. The Customer Management architecture documents (V1.0 and V1.1) are kept by the product owner and are not committed to this repository. For what is built, the decisions recorded here and in Go ADR-0002 are the reference.

A customer is one global account (`ConsumerAccount`), the same in every country. The account comes from the token, never from the request.

| Part | What | State |
|---|---|---|
| 1 | Identity, names and phone, suspension, recreated accounts, the ERP's customers, audit | Implemented |
| 2 | Address book and chosen markets move from Express | Not started. Express still writes `ConsumerAddress`, `ConsumerMarket` and `ConsumerAccount.countryId` |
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

`ACTIVE`, `SUSPENDED`, `DELETED`. The status is DailyBread's, and **Clerk is never told** (Go ADR-0002 §2.7): no ban, and no session is ended. A suspended customer can still sign in, and is then refused:

- by Go, on every signed-in customer route (IAM's resolver);
- by Express, on every customer route it still serves (`loadCustomerContext`).

Both read the row on each request, so a suspension takes effect on the next one.

- **What the customer is told:** 403 `CUSTOMER_SUSPENDED`, that the account is suspended, and who to contact (`CUSTOMER_SUPPORT_EMAIL`, the same value in both backends, required in production). Never the reason: it is not selected on those paths. A deleted account answers `CUSTOMER_DELETED` and is never called suspended.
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
| `GET /api/customer/v1/me` | The account: `id`, `email`, `firstName`, `lastName`, `fullName`, `phone`, `countryId`, `status`, `updatedAt`. The session's `customer` is the same object |
| `PATCH /api/customer/v1/me` | `firstName`, `lastName`, `phone`, `expectedUpdatedAt`. What is left out stays; null or `""` clears. 400 `VALIDATION_ERROR` · `NO_CHANGES` · `MISSING_FIELDS`, 409 `PROFILE_CHANGED` |

ERP (`/api/admin/v1/customers`, gateway `@goCustomers`):

| Route | Permission |
|---|---|
| `GET /summary` | `customers:profiles:read` |
| `GET /accounts`, `GET /accounts/{id}`, `GET /accounts/{id}/history` | `customers:profiles:read` |
| `POST /lookup` `{email}` or `{phone}` | `customers:profiles:read` |
| `POST /accounts/{id}/suspend` `{reason}` | `customers:accounts:suspend`, GLOBAL |
| `POST /accounts/{id}/reinstate` | `customers:accounts:reinstate`, GLOBAL |

**Changed from Express, on purpose:** the profile has two names and needs a version; `suspensionReason` is never sent to a customer; a suspension answers with the customer rather than `sessionsRevoked`; `GET /admin/v1/kpis/customers` is gone (nothing called it, and it counted everyone for every admin).

## Which customers an admin sees

Decided here, before anything is searched, counted or paged:

| Scope | Sees |
|---|---|
| GLOBAL | Everyone, deleted accounts included |
| COUNTRY | Customers who chose a market in the country, or have an address there |
| MARKET | Customers who chose the market, or have an address Geography places in it |

- `ConsumerAccount.countryId` is a hint from the first address. It never gives access.
- Anybody else's id is 404, the same as one that does not exist. A visible customer whom the admin may not suspend is 403 `CUSTOMER_SCOPE_FORBIDDEN`.
- **The lookup** is the one way past the scope: the whole email or the whole phone number, never part of one. It shows who that is and how they stand, says whether the admin may open them, and is audited before it answers. A phone number is not unique, so it may find up to five.
- Orders will be a further connection when they exist.

## Audit

The one `AuditLog`. A customer's own change has them as the actor (`AuditLog.consumerAccountId`; at most one of the three actors is set). Entity `ConsumerAccount`:

`customer_account.suspended` · `.reinstated` · `.suspended_on_return` · `.restriction_lifted` · `.profile_updated` · `.names_imported` · `.looked_up`

Profile changes record **which fields** changed, never what they said. A lookup records whether it was by email or phone and what it found, never what was typed.

## Tables

`ConsumerAccount` has three writers on disjoint columns; the list, and the tests that hold it, are in `docs/table-ownership.md`.

## What Part 3 decides

- How long a suspension's email, the suspended and deleted accounts, their audit rows and the stored Clerk webhooks (`ClerkWebhookEvent.payload` holds names and emails) are kept. Nothing removes them today, and Part 1 sets no period.
- Closing an account. Until then self-deletion stays switched off in the customer Clerk application.
- Dropping `fullName`, if approved by then.

## Set by hand in the customer Clerk application

First and last name: on, not required. Self-deletion: off. Sign-up tested once with each social provider, because a provider may send one name, or none.
