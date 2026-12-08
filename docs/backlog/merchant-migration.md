# Backlog — Merchant Management migration to Go

Express routes that belong to the Merchant Management migration and that no other plan moves. Each entry says why it waits and what the port must fix. Route codes are those of `docs/recon/06-geography-recon.md`.

| Route | Express (`apps/backend/src/modules/admin/`) | Why here | Must fix in the port |
|---|---|---|---|
| C2 `GET /api/admin/v1/countries/insights/onboarding` | `services/admin.country.service.ts` `getMerchantOnboardingLeaderboard` | Merchant data (application counts per country) under a `/countries` path; geography plan `02-plan.md` slice 3 leaves it in Express | CITY-scope leak (geography decision 9, recon G-4): a CITY admin gets country-wide figures. Country-wide aggregates are COUNTRY+ and 404 for CITY |
| C14 `GET /api/admin/v1/countries/{ref}/merchants` | `services/admin.country.service.ts` `getCountryMerchantSnapshot` | Merchant data (applications, accounts, users, types) under a `/countries` path | Same CITY-scope leak (G-4); out of scope must be 404, not 403 (G-5) |

Routing: the gateway's country matchers (`deploy/local/Caddyfile`) must keep sending both paths to Express until this migration moves them.
