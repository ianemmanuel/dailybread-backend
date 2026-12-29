# Reasons (`internal/modules/reasons`)

Module reference: what runs today. Why the platform acted: the controlled reasons an admin chooses from when they refuse, hold or take something down, and the one rule of what may be given. It is the only writer of `AdminActionReason`.

It covers the moderation of the catalogue and the review of merchant and outlet applications. Suspensions, bans and refunds of merchants have their own words and are not here.

## The contract

`reasons.Resolve(ctx, db, Choice)` checks what an admin gave for an action and answers with what the action keeps and the merchant is told. It reads on the caller's connection, so the check and the decision are one transaction. Catalogue and Merchant Management both use it; neither reads the table.

| Rule | Refused with |
|---|---|
| The reason belongs to the action, and to the country or to every country | `INVALID_REASON_CODE`, `REASON_NOT_APPLICABLE` |
| A country's version of a code replaces the platform's there. Switched off, it uncovers the platform's again | |
| A predefined reason carries its own text. A catalogue decision takes no other words with it | `MERCHANT_MESSAGE_ONLY_FOR_OTHER` |
| A reviewer of an application may write their own words, which the applicant sees instead of the reason's text | `MESSAGE_TOO_LONG` over 1,000 characters |
| "Other" needs an explanation of at least 20 characters, and is not for a market admin | `OTHER_NEEDS_EXPLANATION`, `OTHER_REASON_NOT_ALLOWED` (403) |

**A past decision is never rewritten.** It keeps its own copy of the code and the words, so editing or switching off a reason changes only what is decided next.

## Routes (`/api/admin/v1/action-reasons`, gateway `@goReasons`)

| Route | Admits |
|---|---|
| `GET` list, `GET /{reasonId}` | `settings:action_reasons:write` or a permission to read or review what they are used on. Another country's reasons are not listed, and are 404 |
| `GET /choices?action=&countryId=` | Whoever may decide that action: exactly what the picker shows |
| `POST`, `PATCH /{reasonId}` | `settings:action_reasons:write` **and** the permission of every action the reason is for |

- A code is made from the label and never edited. A country's version takes the code of the platform reason it replaces, one per country. `OTHER` is reserved.
- A save carries the version that was read (`REASON_CHANGED`, 409).
- There is no delete: a reason is switched off.
- `appliesTo` holds the audit verbs of the actions (`menu_item.sent_back`, `merchant_application.rejected`, …). The list is `library/choose.go`.

The platform's starting reasons come with the migration `20261229121537_catalogue_governance`.
