# ADR-0004 (Go backend): PostGIS adoption

- **Status:** Proposed (2026-12-08).
- **Amends:** product ADR-0006 §1 ("no Atlas Pro features … extensions") and this repository's `CLAUDE.md` schema rule 9. The amendment is narrow: one extension, created outside Atlas.
- **Evidence:** `docs/geography/01-postgis-spike.md`. **Needed by:** Go ADR-0003.
- Not to be confused with product ADR-0004 (shared-database rules).

## 1. Context

Marketplace areas, zones and restrictions need containment, overlap and validity checks with an index (spec §13). Today boundaries are `jsonb`, tested by ray-casting in application code, and overlap checks race (G-11). Atlas free does not manage extensions.

## 2. Decision

PostGIS, installed into schema **`extensions`**, created **outside Atlas**, with Atlas staying on the free plan. `db/schema/` may use the extension's types and functions, always schema-qualified. It still contains no `CREATE EXTENSION`, trigger, function, view, sequence or domain.

No Go geometry library. Geometry enters as GeoJSON through `ST_GeomFromGeoJSON`, leaves through `ST_AsGeoJSON`, and every spatial predicate is SQL.

## 3. Image

One Dockerfile, `deploy/postgres/Dockerfile`, used by local development and both CI pipelines.

- `FROM` an official Debian `postgres:17.x` tag, pinned by tag **and digest**. Not `postgis/postgis`: its 17-3.5 image is Debian 11 on PG 17.5 and installs extensions into `public`.
- `apt-get install -y --no-install-recommends postgresql-17 postgresql-17-postgis-3`, both pinned, **together**: installing only PostGIS on 17.6 failed (`undefined symbol: heap_datum_check`). The spike's working result was PG 17.12 + PostGIS 3.7.0. Slice 1 uses the newest base tag that matches the server package so apt need not upgrade the server; that exact combination is not yet tested.
- `deploy/postgres/init/01-postgis.sql`, copied to `/docker-entrypoint-initdb.d/`:
  `CREATE SCHEMA IF NOT EXISTS extensions; CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions;`

PGDG removes superseded package versions from its main repository. A build that fails for that reason is fixed by moving both pins in one reviewed change.

## 4. CI: build in the job, do not publish

Chosen: each CI job runs `docker build` from the checked-out Dockerfile and `docker run`s `db` and `atlas-dev`, replacing the `services:` containers (service containers cannot be built).

| | Build in the job (chosen) | Publish to a registry |
|---|---|---|
| Source of truth | the Dockerfile at the commit under test | an image that can lag the Dockerfile |
| Setup | none | publish workflow, package visibility, a pull token for DailyBread's CI |
| Publishes anything | no | yes, an artifact under the account |
| Cost | about a minute per run (estimate, not measured) | faster pulls |

DailyBread's CI already checks out this repository to build its database, so it builds from the same file. Revisit publishing if the build time hurts or PGDG pin removal breaks runs often.

## 5. Where the extension exists

| Database | How it gets PostGIS |
|---|---|
| Fresh `db`, `atlas-dev`, CI | the init script |
| Existing `pgdata` volume | one manual step: dump, then run the two statements. Rehearse on a copy first; ask before touching the real volume |
| Any database created later in a running server (harness copies, e.g. `cmd/dualrun`) | a clone from a database keeps it; a database built from empty must run the two statements before `atlas migrate apply`. Slice 1 checks each harness |
| Production | the host must offer PostGIS; creation is a provisioning step before the first migration |

Non-superuser roles need `USAGE` on schema `extensions` (not yet tested).

`atlas.hcl` and `sqlc.yaml` need no change. Database URLs keep `?search_path=public`: a database-wide Atlas URL would see schema `extensions` and try to manage it.

## 6. Column, constraint and index conventions

The GeoJSON `jsonb` column is the one writable copy; the geometry is generated from it (D2).

```sql
"boundaries" jsonb,
"geom" extensions.geometry(MultiPolygon, 4326) GENERATED ALWAYS AS (
  extensions.ST_Multi(extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON("boundaries"), 4326))
) STORED,
CONSTRAINT "<Table>_geom_valid_check" CHECK (extensions.ST_IsValid("geom")),
CONSTRAINT "<Table>_boundaries_type_check" CHECK (("boundaries" ->> 'type') IN ('Polygon', 'MultiPolygon'))
-- index "<Table>_geom_idx" USING gist ("geom")
```

- The spike proved the generated column, `ST_IsValid` check and GiST index with free Atlas. The `ST_Multi` wrapper inside the expression and a later **change** to a generated expression are untested; slice 1 or 5 verifies them.
- **Every** geometry column has the validity CHECK. SRID 4326 only. Coordinates are (longitude, latitude).
- Points stay as `latitude`/`longitude` doubles where they already are; build them in the query with `ST_SetSRID(ST_MakePoint(lng, lat), 4326)`.
- Write `extensions.ST_*` and cast parameters (`@lng::float8`, `@boundaries::text`) so sqlc infers types. Raw geometry columns are never selected; select `ST_AsGeoJSON`.
- Containment is `ST_Covers` (includes the edge), never `ST_Contains`.
- Distance or area in metres uses a `::geography` cast. No geography queries were tested.

**Errors.** Malformed GeoJSON raises `XX000`/`22023` and invalid geometry raises `23514`; `httpx` maps neither. The geography store checks the GeoJSON shape with `encoding/json` first and maps these to 400 `INVALID_GEOMETRY`, with the reason from `ST_IsValidReason`.

**Prisma** (hand-maintained, read-only for these tables): `Unsupported("geometry(MultiPolygon, 4326)")?`, `@default(dbgenerated(…))` matching the generated expression, and `@@index([geom], type: Gist)`. `db:check` does not compare geometry type or SRID, so the Go tests are the guard.

## 7. Testing rule

sqlc does not type-check `ST_*` calls, so **every spatial query has a database test** that runs it. The shared fixtures cover: inside, outside, exactly on an edge, a shared edge between two shapes, swapped lng/lat, a MultiPolygon, a hole, a self-intersecting ring (refused), overlapping and merely touching shapes, and a point where the GiST index is used (`EXPLAIN`, once per table). Tests roll back, as today.

## 8. Documents to change in slice 1

`compose.yaml` (both database services), `.github/workflows/ci.yml` here and in DailyBread, `CLAUDE.md` rule 9 and *Local databases*, product ADR-0006 §1, the workspace `CLAUDE.md` database line. Merge order: images and CI first, the first migration that uses PostGIS after.

## 9. Consequences

- Our own image to maintain and re-pin.
- Production hosting is limited to providers with PostGIS.
- A database that lacks the extension fails at the first migration using it, loudly.
- H3 indexing (spec §13) is not adopted.
