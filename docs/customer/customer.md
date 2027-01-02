# Customer Management (`internal/modules/customer`)

Module reference: what runs today. Part 1 moved the customer's own account here from Express: names and phone, suspension, and what the ERP sees of customers. Part 2 moved their addresses and markets. Part 3 added closing an account. The Customer Management architecture (V1.0) is kept by the product owner and is not committed to this repository. For what is built, the decisions recorded here and in Go ADR-0002 are the reference.

A customer is one global account (`ConsumerAccount`), the same in every country. The account comes from the token, never from the request.

| Part | What | State |
|---|---|---|
| 1 | Identity, names and phone, suspension, recreated accounts, the ERP's customers, audit | Implemented |
| 2 | Saved addresses and chosen markets | Implemented. Go is the only writer of `ConsumerAddress` and `ConsumerMarket`; `ConsumerAccount.countryId` is gone |
| 3 | Closing an account, and erasing what it says of the customer | Implemented. Retention periods are not decided: see *Not decided yet* |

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

- Suspending records the email and whether it was verified (`suspendedEmail`, `suspendedEmailVerified`). When the account is closed, whoever closes it, the record stays if the email was verified, and the email is erased if it was not.
- An account created **after** the suspension that has the same **verified** email starts `SUSPENDED`, or becomes so when it verifies the address later. `recreatedFromId` names the earlier account. Nothing else is copied: no name, phone, address or reason.
- Both emails must be verified. One that was not verified at the suspension holds nobody back until Clerk says it is.
- An account that already existed when the other was suspended is never suspended by this.
- A GLOBAL admin reviews and reinstates it. Reinstating an account clears the record wherever that email is held, so later accounts are not caught again. An account already held back stays suspended until it is reviewed itself.
- A deleted account with a record still holds new ones back. *Reinstate* on it lifts only that; the account stays deleted.
- **Limits.** This catches the same verified email and nothing else. Another email gets a new account. It is not a ban on a person, and no copy should say it is.

**Concurrency.** IAM takes a transaction-level advisory lock on each verified email, and only then the row locks. Suspending and reinstating take them in the same order. So a sign-up and a suspension of the same email are one after the other, and asking twice, or out of order, ends the same. An older Clerk event is still skipped by `clerkUpdatedAt`.

## Closing an account

Closing is **final**: there is no recovery window, and nobody can reopen an account. One operation does it (`internal/closure`), whoever asks:

| Cause | Who | Their sign-in at Clerk |
|---|---|---|
| `CUSTOMER` | The customer, in the Customer App | We delete it |
| `SUPPORT` | A GLOBAL admin with `customers:accounts:close`, who must give a reason | We delete it |
| `CLERK` | Nobody here: their Clerk user was deleted (`user.deleted`) | Gone already |
| `EMAIL_RELEASED` | Nobody: somebody signed up with the email, and Clerk confirmed that the earlier user no longer exists (Go ADR-0002 §7) | Gone already |

**What it does**, in one transaction, holding the account:

- **Erases** `email`, `firstName`, `lastName`, `fullName` and `phone`, every address and every market, and empties whatever payload the customer's Clerk events still hold.
- **Keeps** the row (`id`, `externalAuthId`, the dates, `DELETED`), its audit history, and a suspension that was not lifted: its reason, its date, and the email a new account is held back by, **only if it was verified**. That is the one email left, and lifting the restriction erases it. An email nobody had verified holds nobody back, so it goes too.
- Writes one `customer_account.closed`, with the cause and, from an admin, the reason. A reason outlives the account, so it should not say who the customer is; the ERP says so where it is typed.
- Closing one that is closed already writes nothing.

The database holds it too: `ConsumerAccount_erased_when_deleted_check` refuses a `DELETED` row with an email, name or phone, and any other row with no email.

**The customer's own** needs all of these, in this order:

1. `{"acknowledged": true}`, or 400 `ACKNOWLEDGEMENT_REQUIRED`. The app shows what closing means first.
2. That they proved who they are less than 10 minutes ago: the first number of Clerk's `fva` claim. Older, missing or malformed is 403 `REAUTHENTICATION_REQUIRED`, and the app has Clerk ask them (`useReverification`).
3. An account that is not suspended. A suspended customer is told to write to support, who can close it: otherwise a suspension would end by leaving.

**Their sign-in.** The account is closed whatever Clerk answers; from then on every request is refused (`CUSTOMER_DELETED`), whether or not they can still sign in there. The closure enqueues `iam.customer.clerk_delete` in its own transaction and tries it at once. It is retried, at most an hour apart, for as long as it takes, and logs an error once it has failed more often than other messages may. Only Clerk's own word counts: a 404 is checked by asking for the user, and has to be Clerk's `resource_not_found`. The ERP shows each closed account's state (`closure.signIn`: `REMOVED`, `PENDING`, `FAILED`, `UNKNOWN` for one closed before this was kept) and, in the summary for a GLOBAL admin, how many are still retried (`signInRemovalsPending`) and how many were given up on (`signInRemovalsFailed`). It needs `CLERK_CUSTOMER_SECRET_KEY`, of the same Clerk instance as the issuer: a key of another one would truthfully answer that it has no such user. The server compares the two at every start (`iam.CheckClerkInstances`) and refuses to run when they are different; when Clerk cannot be asked it only logs a warning.

**Coming back.** The same email may sign up again, and is a new customer with nothing of the old account. Under a suspension that was not lifted it starts suspended, as any recreated account.

**Clerk's events.** The inbox stores a customer's event without what it said (`payload` is `{}`): which event, of whom, when, and how it went. Nothing read the payload back: Svix sends it again with each retry. An event that comes after the closure, late or twice, changes nothing. Merchants' and admins' events are stored as before.

**Locks.** Emails before the account, as everywhere. A closure waits only for the account; the stored events it empties it takes without waiting, because a delivery being processed holds its event and then wants the account (that delivery has emptied its own event before). Releasing an email takes the emails' locks first and then closes. So whatever else is being done to the account is finished before, or is refused after.

## Routes

Customer App (`auth.Required`, customer realm):

| Route | |
|---|---|
| `GET /api/customer/v1/me` | The account: `id`, `email`, `firstName`, `lastName`, `fullName`, `phone`, `status`, `updatedAt`. The session's `customer` is the same object |
| `PATCH /api/customer/v1/me` | `firstName`, `lastName`, `phone`, `expectedUpdatedAt`. What is left out stays; null or `""` clears. 400 `VALIDATION_ERROR` · `NO_CHANGES` · `MISSING_FIELDS`, 409 `PROFILE_CHANGED` |
| `POST /api/customer/v1/me/close` `{acknowledged}` | Closes the account, for good. 400 `ACKNOWLEDGEMENT_REQUIRED`, 403 `REAUTHENTICATION_REQUIRED` |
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
| `POST /accounts/{id}/close` `{reason}` | `customers:accounts:close`, GLOBAL. 400 `REASON_REQUIRED`, 409 `CUSTOMER_DELETED` |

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

`customer_account.suspended` · `.reinstated` · `.suspended_on_return` · `.restriction_lifted` · `.profile_updated` · `.names_imported` · `.looked_up` · `.closed`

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

### Releasing Part 3

The steps marked **approve** change or erase data for good. Each needs the product owner's yes at the time, for the number of rows counted then, and a backup that is known to restore. Nothing does them by itself. Run the SQL as it stands, in `psql` with `\set ON_ERROR_STOP on`.

1. **Clerk**, in the customer application, before any customer can close an account (step 8):
   - **Self-deletion off. It must be off before release.** Left on, a customer can delete their sign-in in Clerk's own profile, past our page that says what closing means, its confirmation, and the rule that a suspended customer goes to support. The account is then closed only when `user.deleted` arrives.
   - Email codes on, so that one who signs in with Google or Apple can prove it is them.
2. **Names.** `go run ./cmd/customernames -apply`, if it was not run after Part 1: it reads the names from the stored Clerk events, which steps 7 and 9 empty.
3. **Count** what was deleted or stored before this Part. All zero: skip step 5.

   ```sql
   -- count: old deleted accounts
   SELECT count(*) AS accounts,
     count(*) FILTER (WHERE num_nonnulls(a."email", a."firstName", a."lastName", a."fullName", a."phone") > 0) AS "sayWho",
     count(*) FILTER (WHERE EXISTS (SELECT 1 FROM "ConsumerAddress" d WHERE d."consumerAccountId" = a."id")) AS "withAddresses",
     count(*) FILTER (WHERE EXISTS (SELECT 1 FROM "ConsumerMarket" k WHERE k."consumerAccountId" = a."id")) AS "withMarkets",
     count(*) FILTER (WHERE a."suspendedEmail" IS NOT NULL AND NOT a."suspendedEmailVerified") AS "unverifiedEmail"
   FROM "ConsumerAccount" a WHERE a."status" = 'DELETED';
   ```

   The database check of step 6 sees only the account's own columns. Addresses, markets and stored events of an old deleted account are found here or not at all.
4. **Stop every old Go instance**, and see that none is left, before the first migration. Old and new must not run side by side: the old one stores what Clerk says of a customer again, fails on a closed account (it has no email to read), cannot mark a customer deleted once step 6 is done, and has no handler for `iam.customer.clerk_delete`, so its worker gives up on those deletions after about 14 hours. Clerk's events are refused meanwhile and sent again.

   Then see that **exactly the two migrations of this Part are pending**. `atlas migrate apply 1` applies whichever comes next, not one that is named. `atlas migrate status --env local` must say:

   - Current Version `20270101184300`
   - Next Version `20270101231806`
   - Pending Files `2`

   Anything else: stop, and release what is missing first, by its own steps above. Only then `atlas migrate apply 1 --env local`: `20270101231806_customer_email_nullable`, which only lets the email be empty.
5. **Erase the old deleted accounts (approve)**, as closing one does now. In one transaction; compare the count with step 3 before committing, or `ROLLBACK`.

   ```sql
   -- erase: old deleted accounts
   BEGIN;
   DELETE FROM "ConsumerMarket" k USING "ConsumerAccount" a WHERE a."id" = k."consumerAccountId" AND a."status" = 'DELETED';
   DELETE FROM "ConsumerAddress" d USING "ConsumerAccount" a WHERE a."id" = d."consumerAccountId" AND a."status" = 'DELETED';
   UPDATE "ConsumerAccount" SET "email" = NULL, "emailVerified" = false, "firstName" = NULL, "lastName" = NULL, "fullName" = NULL, "phone" = NULL,
     "suspendedEmail" = CASE WHEN "suspendedEmailVerified" THEN "suspendedEmail" END,
     "updatedAt" = GREATEST(CURRENT_TIMESTAMP::timestamp(3), "updatedAt" + interval '1 millisecond')
   WHERE "status" = 'DELETED';
   -- look at the counts, then:
   COMMIT;
   ```

   A verified email of a suspension that was not lifted stays, and goes on holding new accounts back. No closure is recorded for these accounts: the ERP says that it is not known how they were closed.
6. `atlas migrate status --env local` again: one pending file, `20270101231807`. Then `atlas migrate apply --env local`: `20270101231807_customer_account_closure`, the check. It fails, and changes nothing, if step 5 was needed and not done.
7. **The new Go**, and then `go run ./cmd/admincatalog sync -apply`, for `customers:accounts:close`. Super admins get it; anybody else has to be granted it. In production set `CLERK_CUSTOMER_SECRET_KEY` from the same Clerk instance as `CLERK_CUSTOMER_ISSUER`: the server refuses to start when Clerk says that they are not.
8. The gateway (`/me/close`; restart it, or it goes on with the old file), the ERP, then the Customer App.
9. **Empty the stored events that belong to no open account (approve).** Those of an open account are emptied when it closes; these never would be. They are the customer events that still hold a payload and whose Clerk user has no account, or a deleted one, or is not known. First count them, by kind:

   ```sql
   -- count: orphaned payloads
   SELECT e."type", e."status", COALESCE(a."status"::text, 'no account') AS account, count(*), min(e."createdAt") AS first, max(e."createdAt") AS last
   FROM "ClerkWebhookEvent" e LEFT JOIN "ConsumerAccount" a ON a."externalAuthId" = e."clerkUserId"
   WHERE e."realm" = 'customer' AND e."payload" <> '{}' AND (a."id" IS NULL OR a."status" = 'DELETED')
   GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;
   ```

   Then, with the approved number in place of `-1`, which refuses and changes nothing when it is not exactly that:

   ```sql
   -- empty: orphaned payloads
   DO $$
   DECLARE approved bigint := -1; n bigint;
   BEGIN
     UPDATE "ClerkWebhookEvent" e SET "payload" = '{}', "updatedAt" = CURRENT_TIMESTAMP
     WHERE e."realm" = 'customer' AND e."payload" <> '{}'
       AND NOT EXISTS (SELECT 1 FROM "ConsumerAccount" a WHERE a."externalAuthId" = e."clerkUserId" AND a."status" <> 'DELETED');
     GET DIAGNOSTICS n = ROW_COUNT;
     IF n <> approved THEN RAISE EXCEPTION 'would empty % events, approved %: nothing was changed', n, approved; END IF;
   END $$;
   ```

   The rows stay: which event, of whom, when, and how it went. Merchants' and admins' events are not touched. Running it again with 0 is the check that it is done.

Going back after the first closure needs the column's `NOT NULL` put back, which a closed account does not allow: go forward instead.

### A sign-in that could not be deleted at Clerk

A `PENDING` deletion is retried by itself; while it fails, its `lastError` says why. A `FAILED` one is not. The topic has no attempt limit, so it fails only on a message that cannot be read, or because an old Go's worker gave up on it (step 4). The ERP counts the two apart (`signInRemovalsPending`, `signInRemovalsFailed`).

```sql
-- look: failed deletions
SELECT "id", "key" AS "accountId", "attempts", "failedAt", "lastError" FROM "OutboxMessage"
WHERE "topic" = 'iam.customer.clerk_delete' AND "failedAt" IS NOT NULL AND "processedAt" IS NULL ORDER BY "failedAt";
```

First remove the cause. Then have them tried again; the worker takes them within seconds:

```sql
-- requeue: failed deletions
UPDATE "OutboxMessage" SET "failedAt" = NULL, "attempts" = 0, "nextAttemptAt" = CURRENT_TIMESTAMP, "updatedAt" = CURRENT_TIMESTAMP
WHERE "topic" = 'iam.customer.clerk_delete' AND "failedAt" IS NOT NULL AND "processedAt" IS NULL;
```

It is safe to repeat: a user who is gone already counts as deleted only on Clerk's own word. Each message names a user whose account is closed for good, so none can be wrong to deliver. One that cannot be read fails again at once: delete that user in the Clerk dashboard, by the account's `externalAuthId`.

**Express keeps** the hero promotion of `/api/customer/v1`, and still asks Geography over `/internal/v1`: `point-policy` for the clocks of its offers, and `markets` for its promotions.

## Not decided yet

No period is set for any of these, and nothing removes them. They need the product owner, with legal advice.

- How long the email of a suspended account (`suspendedEmail`), closed accounts, their audit rows and the emptied Clerk events are kept.
- Dropping `fullName`. Closing an account empties it there; the column stays until its removal is approved.

## Set by hand in the customer Clerk application

First and last name: on, not required. Self-deletion: off, so that closing has one way in, which says what it means; an account deleted at Clerk anyway is closed here all the same. Email codes: on (they prove who it is before an account is closed). Sign-up tested once with each social provider, because a provider may send one name, or none.
