# Stage 6, part 1 — Parity report (steps 0–5)

**Date:** 2026-12-03. **Outcome:**
- Steps 0–3 **passed**: the Atlas baseline is a proven parity copy of the Prisma schema.
- Step 4 **failed** at its first check (the `schema.prisma` diff), so execution stopped there, as instructed.
- **Steps 4b–4e and step 5 were not run.**

The cause is **not** the Atlas baseline. `prisma db pull` produces the same unusable schema from today's Prisma-built database. Decision 4 (schema.prisma *produced by* `db pull`) does not work for this schema, and needs your decision (§6).

Nothing touched the dev database or its container (`dailybread-db-1`, port 5432). All work used throwaway Postgres 17.6 containers:

| Container | Port | Role |
|---|---|---|
| `parity-a` | 55431 | **A**: built by `prisma migrate deploy` (all 96 migrations) |
| `parity-b` | 55432 | **B**: built by `atlas migrate apply` (baseline) |
| `parity-dev` | 55430 | Atlas's empty dev database |

They are still running for inspection; §8 shows how to remove them.

---

## 1. Step 0 — Toolchain ✅

| Check | Result |
|---|---|
| Folder rename `dailybread-backend/` → `backend/` | done |
| `pnpm install` | `corepack pnpm install --frozen-lockfile --config.confirmModulesPurge=false` (pnpm **9.0.0**, matching `packageManager`). Lockfile unchanged. See note 1. |
| `prisma --version` | `prisma : 7.2.0` · `@prisma/client : 7.2.0` |
| `prisma validate` | `The schema at prisma\schema.prisma is valid 🚀` |
| `pnpm check-types` | `Tasks: 5 successful, 5 total` |
| vitest | backend `Tests 1147 passed (1147)` · merchant `68 passed` · ERP `48 passed`. Same as the recorded baseline. |
| Atlas | **v1.4.0** (stable), not logged in. Its `.sha256` was verified. The `-latest` URL serves a *canary* (`v1.4.3-…-canary`), so I pinned the stable build. |
| sqlc | **v1.31.1**. The release has no `checksums.txt`; the zip matched GitHub's asset digest `sha256:352711fa…429f`. |

Notes:
1. The global pnpm is **10.18.3**. pnpm 10 skips dependency build scripts (Prisma engines, sharp, esbuild), and its store differs from the existing install, so `corepack` was used. This is now a rule in `DailyBread/CLAUDE.md`.
2. Running the tools rewrote two tracked files: `apps/customer-app/tsconfig.tsbuildinfo` (typecheck) and the route-manifest `.snap` (vitest, CRLF→LF only, content identical). Both were restored and are not committed.
3. **Correction to recon 01:** there are **96** Prisma migrations, not 104. `prisma migrate status` reports "96 migrations found", and there are 96 folders.

## 2. Step 1 — Docs ✅

Commit `74a8ce3` on `DailyBread` branch **`chore/schema-ownership`**, after you approved the diff:
- ADR-0006, with all six hand-written objects;
- ADR-0004 §1 and its snapshot consequence superseded, and §3/§4 updated;
- `DailyBread/CLAUDE.md`;
- `PROGRESS.md` (stages renumbered 5/6/7);
- the `packages/database` README.

The workspace `CLAUDE.md` was updated too; it is outside both repos, so it is not committed.

⚠ **Part of what ADR-0006 and the CLAUDE.md files now say is wrong after §5:** "`schema.prisma` is refreshed by re-introspection (`db pull`)". Correct it after your decision in §6.

## 3. Step 2 — Go repository ✅

Commit `cd7ff39` in `backend/`:
- `go.mod` (module `dailybread/backend`, a local placeholder path; set to `github.com/ianemmanuel/dailybread-backend` in stage 6 part 2);
- `CLAUDE.md` with the requested rules;
- `atlas.hcl`, `sqlc.yaml`;
- `compose.yaml` (Postgres 17.6 on **5442**);
- `docs/recon/01`.

Verification:
- `go build ./...` matched no packages (exit 0).
- `docker compose up` → `PostgreSQL 17.6 (Debian 17.6-2.pgdg13+1)` on 5442, then `down -v`.
- `atlas migrate validate` passed.

**Atlas could not use its own `docker://` dev database on this machine.** It starts the container, then dials a LAN address that isn't this host and times out:

```
Error: timeout: postgres: querying system variables: dial tcp 192.168.100.14:63542: connectex: ...
```

`atlas.hcl` therefore takes `--var dev_url=…`. The default is still `docker://postgres/17.6/dev`; here it was pointed at `parity-dev`.

**Not done as asked:** you said "commit per step, on branches". `backend/` is a brand-new repository, and its three commits are on its only branch, `main`. Say if you want them moved to a feature branch.

## 4. Step 3 — Parity spike ✅ (all four checks)

Commit `328b905` in `backend/`.

How the baseline was produced:
- A was built with `prisma migrate deploy`, and Prisma's own `migrate diff` against A was `No difference detected.`
- `atlas schema inspect` of A (excluding `_prisma_migrations`) became `db/schema/schema.sql`: 2,143 lines, 79 `CREATE TABLE`, 56 `CREATE TYPE`.
- `atlas migrate diff baseline` produced `db/migrations/20261203130018_baseline.sql`, identical statement for statement to `schema.sql`.
- `atlas migrate apply` on B: `1 migration · 430 sql statements · Migration Status: OK`.
- Atlas's revision table lives in its own schema `atlas_schema_revisions`, so `prisma db pull` never sees it.
- `.gitattributes` pins LF so `atlas.sum` survives Windows checkouts; `git ls-files --eol` shows `i/lf w/lf`.

| # | Check | Result |
|---|---|---|
| 1 | `atlas schema diff` A→B and B→A | `Schemas are synced, no changes to be made.` both ways. The free tier notes it "skipped triggers, functions…", which is why check 2 exists. |
| 2 | Normalised `pg_dump --schema-only -n public` | A: 770 statements − 3 `_prisma_migrations` = **767**; B: **767**. **`diff` exit 0, 0 lines.** Covers column order, defaults, every constraint and index name, and any function or trigger. Normalisation removes only comments, `SET` lines, pg_dump's per-run `\restrict` keys and `_prisma_migrations`; no sorting. |
| 3 | sqlc on 3 sample queries | `sqlc generate` exit 0, `go build` and `go vet` ok. The types are `[]PaymentProviderCapability`, `[]PaymentMethodType`, `[]string`, `[]byte` for `jsonb`, and `pgtype.Timestamp` for `TIMESTAMP(3)`. A runtime test against B (rolled back) is in §4.1. |
| 4 | Enum value order, all 56 | `enums A=56 B=56`, then `enum order identical` |

Catalog census, identical on A and B: `tables 79; indexes 375; fks 119; checks 1; user triggers 0; public functions 0; views 0; extensions(non-plpgsql) 0; sequences 0`.

**The six hand-written objects, by name, on B:**
```
INDEX AdminUserScope_one_scope_per_admin       … ("adminUserId") WHERE ("adminUserId" IS NOT NULL)
INDEX ConsumerMarket_one_default_per_customer  … ("consumerAccountId") WHERE "isDefault"
INDEX CountryTaxRate_one_standard_per_country  … ("countryId") WHERE (("isStandard" = true) AND (status = 'ACTIVE'::"GeoStatus"))
INDEX MenuItem_merchantId_name_live_key        … ("merchantId", name) WHERE ("deletedAt" IS NULL)
INDEX MenuSection_merchantId_name_live_key     … ("merchantId", name) WHERE ("deletedAt" IS NULL)
CHECK AdminUserScope_shape_check               CHECK (((("scopeType" = 'GLOBAL'::"AdminScopeType") AND …
```

### 4.1 What Atlas and sqlc couldn't handle

- **Atlas:** nothing in our schema. Every object is free-tier, and the census shows there are no triggers, functions or extensions to lose. The `docker://` dev-database problem (§3) is an environment issue, not a schema one.
- **sqlc:** generation handled everything.
- **pgx can't encode arrays of custom enums out of the box** (runtime test `internal/db/paritycheck`, against B, rolled back):
  ```
  insert: failed to encode args[3]: unable to encode []dbgen.PaymentProviderCapability{"COLLECTION_CARD", "COLLECTION_MOBILE_MONEY"}
  into text format for unknown type (OID 16840): cannot find encode plan
  ```
  The fix is to register each enum and its array type on the connection: `conn.LoadTypes` + `TypeMap().RegisterTypes`, in `pgxpool.Config.AfterConnect` for the real pool.
  **Trap:** `LoadTypes` needs the *unquoted* catalog names (`PaymentProviderCapability`, `_PaymentProviderCapability`). Quoted names silently load nothing, without an error.
  With registration: `PASS TestEnumArraysRoundTrip`, `PASS TestPartialUniqueIndexIsTheConflictArbiter` (the `ON CONFLICT … WHERE "deletedAt" IS NULL` reached the FK check `23503`, so the partial index was inferred as arbiter), `PASS TestJSONBRoundTrip`. B was left with 0 rows.
- The spike queries (`db/queries/parity_spike.sql`) and the test are **not product code**. Delete them with the first Go module.

## 5. Step 4 — Express on B ❌ stopped at check 1 (`schema.prisma` diff)

`prisma db pull` against B (`localhost:55432`, no `--force`):
```
✔ Introspected 79 models and wrote them into prisma\schema.prisma in 712ms
*** WARNING ***  … check constraints …  - Model: "AdminUserScope", constraint: "AdminUserScope_shape_check"
```
Diff: `3251 lines changed (+978 / −2273)`, or +407 / −1702 ignoring whitespace. Full diff: `02-artifacts/schema.prisma.pull.diff`. Semantic diff: `02-artifacts/schema.prisma.semantic-diff.txt`.

**Kept**, as the Prisma docs promise: 79 models, 56 enums, `@default(uuid())` 66→66, `@updatedAt` 46→46, `@default(now())` 73→73, `@relation("…")` names 22→22, `@@index` 217→217, and no field added or removed.

**Lost or changed:**

| Change | Count | Impact |
|---|---|---|
| **All `//` comments deleted.** Only `///` doc comments survive (40→43; Prisma adds 3). | 1,214 → 0 | Fails the plan's criterion "no lost comments". These comments hold the schema's rationale. **Recon 01 was wrong here:** the docs' "comments are preserved" holds only for `///`. |
| **The schema no longer validates.** `prisma generate` → `P1012: A one-to-one relation must use unique fields on the defining side. Either add an @@unique([bankVerificationProviderAccountId, countryId]) …` | 1 | Blocker. Introspection turned `CountryProviderAccount.bankVerificationForConfigs` from `CountryFinancialConfig[]` into `CountryFinancialConfig?`, because the composite FK `(bankVerificationProviderAccountId, countryId)` contains a column (`countryId`) that is unique on its own. Then it rejected its own output. |
| Relation cardinality changed | 2 more | `ModifierGroup.menuItems`: `MenuItemModifierGroup[]` → `MenuItemModifierGroup?`, because the DB has a unique index on `groupId`; `@@unique([groupId])` becomes `@unique`. `MerchantAccount.application`: optional → required. The first changes the client API (`include`, `_count`, `some` filters). |
| Explicit `onDelete` dropped where it equals Prisma's default (SetNull on optional, Restrict on required) | 11 | None. Same FK behaviour. |
| Enum values reordered to the database's real order | 5 enums | None for Express or the DB. It shows the current `schema.prisma` lists values in a different order from Postgres: `AdminNotificationType`, `AppealStatus`, `MerchantApplicationStatus`, `OutletAdminStatus`, `MerchantNotificationType`. Go must follow the database order. |

**Not the baseline's fault.** I pulled from **A**, the Prisma-built database, into a scratch copy with `--print`; Postgres logged `connection authorized` on `parity-a`. The output equals the pull from B except for two trailing blank lines. Any `db pull` of today's schema produces this.

**What I did after the failure** (diagnosis only):
- One typecheck. It reported 5/5, but that **proves nothing**: `prisma generate` had failed, so it ran against the previous client.
- Restored `schema.prisma` and regenerated the client from it.
- Deleted the empty branch `spike/atlas-parity`.
- Ran one read-only comparison of the **original** `schema.prisma` against B: `prisma migrate diff --from-config-datasource --to-schema prisma/schema.prisma --exit-code` gave `No difference detected.` (exit 0). The existing client describes the Atlas-built database exactly; only the `db pull` workflow fails.

**Not run:** `check-types` against a pulled schema (no valid one exists), seeds on B, vitest on B, the 19 smoke scripts, and step 5.

## 6. Decision needed — how `@repo/db` gets its `schema.prisma`

| Option | How | Trade-off |
|---|---|---|
| **A. Hand-maintained client schema + drift check** (recommended) | `schema.prisma` stays as it is today: comments, relation shapes, `@default(uuid())`. A Go migration that touches an Express table comes with a matching hand edit to `schema.prisma`. A check (`prisma migrate diff --from-config-datasource --to-schema prisma/schema.prisma --exit-code`, with `DATABASE_URL` pointing at an Atlas-built database, read-only, no migrations folder) fails on any disagreement. | Already proven on B (exit 0). Prisma ignores partial indexes and CHECKs in that diff, which is fine because Atlas owns them. Express's types stay stable by construction. Cost: two edits per schema change, kept honest by the check. |
| B. `db pull` + hand repair after every pull | Pull, then restore comments and fix the three relations each time. | Repeats this failure on every pull. Brittle. |
| C. Change the database so introspection is happy | Add `@@unique([bankVerificationProviderAccountId, countryId])`-style indexes, etc. | Bends the database to the ORM. Not recommended. |

**Option A interacts with step 5 (Q3-b):**
- A column has one default in Prisma. If the DB gets `DEFAULT gen_random_uuid()::text`, the drift check will report `@default(uuid())` as drift unless `schema.prisma` switches to `@default(dbgenerated("(gen_random_uuid())::text"))`. Prisma would then let Postgres generate ids, so "the app supplies the id" stops being literally true for Express. Both are uuid v4 `TEXT`, so behaviour is the same.
- `updatedAt` is not a problem: `@default(now()) @updatedAt` is valid Prisma and matches a DB `DEFAULT CURRENT_TIMESTAMP`.
- Decide this together with option A. Under the `db pull` workflow, finding out how a pull treats a DB default next to `@default(uuid())` was exactly step 5's open question.

## 7. Readiness for steps 6–8

| Step | Ready? | Blocker |
|---|---|---|
| 4 (re-run) | After §6 | Under option A, step 4 becomes: drift check on B, `check-types`, seeds, vitest, 19 smoke scripts on B |
| 5 Defaults migration | After §6 | The id-default representation in `schema.prisma` (§6) |
| 6 Slim `@repo/db` | No | As written it relies on `db:pull`; rewrite it for option A (`db:check` instead of `db:pull`) |
| 7 Dev cut-over | No | 4 and 5 green first. The baseline itself is ready: parity is proven. |
| 8 Clean-up | Independent | — |

Docs to correct once you decide: ADR-0006 §3, workspace `CLAUDE.md`, `DailyBread/CLAUDE.md` (Verify), `backend/CLAUDE.md` rule 4, the `packages/database` README, and recon 01 (96 migrations; the comments claim).

Other follow-ups:
- pgx enum registration (§4.1) belongs in the Go foundation's pool setup.
- Atlas `docker://` networking on this machine (§3).
- The `go.mod` module path.
- Branch placement of the `backend/` commits.

## 8. State left behind

- `DailyBread`: branch `chore/schema-ownership` (1 commit: docs). Working tree clean. Client regenerated from the unchanged `schema.prisma`. No `prisma/migrations` changes, and no migrate command against the dev database.
- `backend`: `main` has 3 commits: the skeleton, the baseline, and this report with `02-artifacts/`.
- Tools: `~/bin/atlas.exe` (v1.4.0) and `~/bin/sqlc.exe` (v1.31.1).
- Throwaway containers: `parity-a`, `parity-b`, `parity-dev`. A has `log_connections = on` from the diagnosis.

  Remove them with `docker rm -f parity-a parity-b parity-dev`. That doesn't touch `dailybread-db-1` or its volume.
