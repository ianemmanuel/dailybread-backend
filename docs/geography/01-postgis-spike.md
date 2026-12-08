# Geography — Spike: PostGIS with free Atlas, sqlc, Prisma (throwaway)

- **Date:** 2026-12-08
- **Question:** can the free toolchain manage PostGIS geometry columns?
- **Answer:** **yes**, with three rules: the extension is created **outside Atlas** in a schema named `extensions`; every PostGIS type and function is written **schema-qualified**; the extension is never described in `db/schema/`.
- **Background:** recon section C.2 in `00-recon.md` (at the time of writing that file is on branch `docs/recon-06-geography`, not `main`).
- **Isolation:** branch `spike/postgis` from `main` (`fa36827`), nothing committed on it. Throwaway containers on spare ports, tmpfs data. The `db` and `atlas-dev` containers, their volumes, `db/schema/` and `db/migrations/` were not touched. Prisma ran from a scratch copy whose config was hardcoded to the throwaway database. Containers and built images were removed afterwards.
- **Versions:** Atlas v1.4.0 (free), sqlc v1.31.1, Go 1.27.1, pgx v5.13.0, Prisma 7.2.0, `postgis/postgis:17-3.5` (PostgreSQL **17.5**, PostGIS 3.5.2).

## Verdicts

| Test | Verdict | In one line |
|---|---|---|
| 1. Atlas diff / apply / re-diff | **WORKS WITH WORKAROUND** | Qualified `extensions.geometry(...)` is flawless; plain `geometry(...)` fails in every variant tried |
| 2. sqlc generate and compile | **WORKS WITH WORKAROUND** | Needs qualified functions and `::` casts on parameters, otherwise parameters are `interface{}` |
| 3. Runtime against the target | **WORKS** (qualified queries) | Insert, read back, inside = true, outside = false, GiST index used |
| 4. Prisma `db:check` | **WORKS WITH WORKAROUND** | No drift from the extension; a generated column needs `@default(dbgenerated(...))`; **blind to the geometry type and SRID** |
| 5. Adoption change list | done | below |

## Setup

```bash
git worktree add <scratch>/spike-wt -b spike/postgis main
docker run -d --name spike-postgis-target -e POSTGRES_PASSWORD=spike -p 127.0.0.1:5440:5432 --tmpfs /var/lib/postgresql/data postgis/postgis:17-3.5
docker run -d --name spike-postgis-dev    -e POSTGRES_PASSWORD=spike -p 127.0.0.1:5441:5432 --tmpfs /var/lib/postgresql/data postgis/postgis:17-3.5
# In both:
psql -U postgres -c "CREATE DATABASE spike TEMPLATE template0"
psql -U postgres -d spike -c "CREATE SCHEMA extensions" -c "CREATE EXTENSION postgis SCHEMA extensions"
```

On Git Bash, `MSYS_NO_PATHCONV=1` is needed for the `--tmpfs` path.

**The stock image is not clean.** Its init script (`/docker-entrypoint-initdb.d/10_postgis.sh`) installs `postgis`, `postgis_topology`, `fuzzystrmatch` and `postgis_tiger_geocoder` into `POSTGRES_DB`: PostGIS in `public`, plus schemas `topology`, `tiger`, `tiger_data`, and `search_path` becomes `"$user", public, topology, tiger`. That is why the test databases were created from `template0`.

**`search_path` behaviour** (clean database, default `"$user", public`):

```
select 'POINT(1 1)'::geometry     -> ERROR:  type "geometry" does not exist
select st_makepoint(1,1)          -> ERROR:  function st_makepoint(integer, integer) does not exist
select extensions.ST_Contains(extensions.ST_MakeEnvelope(0,0,2,2,4326),
       extensions.ST_SetSRID(extensions.ST_MakePoint(1,1),4326))   -> t
set search_path=public,extensions; select st_astext('POINT(1 1)'::geometry) -> POINT(1 1)
```

`public` held 0 relations after the extension was created; `spatial_ref_sys` is in `extensions`.

## Test 1 — Atlas: WORKS WITH WORKAROUND

`TARGET` and `DEV` are `postgres://postgres:spike@localhost:{5440,5441}/spike?search_path=public&sslmode=disable`. The schema and migrations were copies.

**Baseline** (copies unchanged, PostGIS dev DB):

```
atlas migrate apply --dir file://spike/migrations --url "$TARGET" --revisions-schema atlas_schema_revisions
  -> 4 migrations, 512 sql statements
atlas migrate diff baseline_check --dir file://spike/migrations --to file://spike/schema --dev-url "$DEV"
  -> The migration directory is synced with the desired state, no changes to be made
```

**Variant A, qualified.** Appended to the schema copy:

```sql
CREATE TABLE "SpikeArea" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "name" text NOT NULL,
  "boundary" extensions.geometry(MultiPolygon,4326) NOT NULL,
  PRIMARY KEY ("id")
);
CREATE INDEX "SpikeArea_boundary_idx" ON "SpikeArea" USING gist ("boundary");
```

`atlas migrate diff spike_area …` generated exactly that (`USING GIST`), nothing else. Then:

| Check | Result |
|---|---|
| `atlas migrate apply` | ok, 2 statements; `\d` shows `extensions.geometry(MultiPolygon,4326)` and a gist index; `geometry_columns` reports srid 4326, MULTIPOLYGON |
| second `migrate diff` | `no changes to be made` |
| `atlas schema diff --from "$TARGET" --to file://…` | `Schemas are synced` |
| `atlas migrate validate` | ok |
| **CI's exact command** (`atlas migrate diff ci_drift_check --env local`, the **unchanged** `atlas.hcl`, copied tree) | `no changes to be made`; no new file. `migrate status`: OK |
| Drops or alters `spatial_ref_sys`, the `extensions` schema or PostGIS functions? | **No**, in any generated file (`grep` for `spatial_ref_sys`, `CREATE EXTENSION`, `DROP SCHEMA`: none). `spatial_ref_sys` still 8500 rows |
| `atlas migrate lint` | not available on the free plan (Pro since v0.38). We do not use it today |

**Change detection** works: `MultiPolygon`→`Polygon`, a new `extensions.geography(Point,4326)` column and its gist index produced

```sql
ALTER TABLE "SpikeArea" ALTER COLUMN "boundary" TYPE extensions.geometry(Polygon,4326), ADD COLUMN "centre" extensions.geography(Point,4326) NULL;
CREATE INDEX "SpikeArea_centre_idx" ON "SpikeArea" USING GIST ("centre");
```

the next diff was empty, and removing the table produced only `DROP TABLE "SpikeArea";`.

**Variant B, plain `geometry(...)`: FAILS.**

| Attempt | Error |
|---|---|
| dev URL `?search_path=public` | `type "geometry" does not exist` |
| dev URL `search_path=public,extensions` | `schema "public,extensions" was not found` |
| `ALTER DATABASE … SET search_path = public, extensions` + `?search_path=public` | `type "geometry" does not exist` (the URL's value wins) |
| libpq `options=-c search_path=…` | `connected database is not clean: found schema "extensions"` |
| database default, URL without `search_path` | the same |

So: **the dev URL stays schema-scoped (`search_path=public`), and types are written qualified.** An Atlas URL without `search_path` is database-scoped and then sees the `extensions` schema (`schema inspect` lists it). Never run Atlas that way here.

**A dev database without PostGIS** fails clearly: `schema "extensions" does not exist`. Every place that runs Atlas needs PostGIS.

### Extra: generated column and validity CHECK — WORKS

Relevant to recon risk 5 (two copies of the geometry while Express writes jsonb):

```sql
CREATE TABLE "SpikeZone" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "boundaries" jsonb NOT NULL,
  "geom" extensions.geometry(Geometry,4326) NULL
    GENERATED ALWAYS AS (extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON("boundaries"), 4326)) STORED,
  PRIMARY KEY ("id"),
  CONSTRAINT "SpikeZone_geom_valid" CHECK (extensions.ST_IsValid("geom"))
);
CREATE INDEX "SpikeZone_geom_idx" ON "SpikeZone" USING gist ("geom");
```

Diff, apply, second diff and live-vs-desired are all clean (Atlas rewrites the function names in lower case). Writing only `boundaries` fills `geom`; updating `boundaries` updates it; a self-intersecting polygon is refused by the CHECK; junk GeoJSON is refused (`invalid GeoJson representation`). jsonb stays the single source and the geometry is derived by the database.

Consequences to design for, if used on `City.boundary` / `Zone.boundaries`:
- A write Express accepts today could then fail (malformed coordinates always; invalid polygons if the CHECK is added). Express validates only type and non-empty (recon 06 D4).
- Adding the column fails if an existing row cannot be converted. Dev has 0 cities and zones.
- Changing the generation expression later was **not tested**.

## Test 2 — sqlc: WORKS WITH WORKAROUND

`schema:` pointed at the migrations (as in the real `sqlc.yaml`), `sql_package: pgx/v5`.

**As first written** (unqualified, no casts): `sqlc generate` exits 0 and checks nothing about PostGIS functions. The result: `StGeomfromgeojson interface{}`, `StMakepoint interface{}`, `StMakepoint_2 interface{}`; `ST_AsGeoJSON(...)::jsonb` → `[]byte`; the raw column → `interface{}`.

**With qualification and casts** (compiles, `go vet` clean):

```sql
-- name: InsertArea :one
INSERT INTO "SpikeArea" ("name", "boundary")
VALUES (@name, extensions.ST_Multi(extensions.ST_GeomFromGeoJSON(@geojson::text)))
RETURNING "id";

-- name: GetArea :one
SELECT "id", "name", extensions.ST_AsGeoJSON("boundary")::jsonb AS "boundary",
       extensions.ST_SRID("boundary")::int AS "srid"
FROM "SpikeArea" WHERE "id" = @id;

-- name: AreasContaining :many
SELECT "id", "name" FROM "SpikeArea"
WHERE extensions.ST_Contains("boundary",
      extensions.ST_SetSRID(extensions.ST_MakePoint(@lng::float8, @lat::float8), 4326));
```

| Value | Go type |
|---|---|
| `@geojson::text` | `string` |
| `@lng::float8`, `@lat::float8` | `float64` |
| `ST_AsGeoJSON(...)::jsonb` | `[]byte` |
| `ST_SRID(...)::int` | `int32` |
| raw geometry column | `interface{}`; an override with `db_type: "extensions.geometry"` maps it (`db_type: "geometry"` does not) |

`ST_Multi` is needed because a drawn `Polygon` going into a `MultiPolygon` column is otherwise refused.

**sqlc is not a safety net here:** it does not know the function signatures, so a wrong name or argument fails only at run time. Every PostGIS query needs a database test.

**No new Go dependency is needed** while geometry stays inside SQL.

## Test 3 — Run against the target: WORKS

A test using the real `database.Open` pool (`search_path=public`), in a rolled-back transaction: `go test ./spike/sq/cast/ -v` → PASS.

```
srid=4326 boundary={"type": "MultiPolygon", "coordinates": [[[[36.7,-1.4],[36.9,-1.4],[36.9,-1.2],[36.7,-1.2],[36.7,-1.4]]]]}
inside: matched=true
outside: matched=false
on edge: matched=false
swapped lat/lng: matched=false
Index Scan using "SpikeArea_boundary_idx" on "SpikeArea"      (enable_seqscan=off)
point into MultiPolygon: Geometry type (MultiPoint) does not match column type (MultiPolygon) (22023)
junk: invalid GeoJson representation (XX000)
self-intersecting: err=<nil>
```

The unqualified queries on the same connection fail: `function st_makepoint(unknown, unknown) does not exist (42883)`.

Notes for design:
- **A self-intersecting polygon is accepted** without a CHECK.
- **A point on an edge is not "contained".** `ST_Covers` includes the edge. The current Go/TS ray casting must be compared before replacing it.
- `ST_MakePoint` takes **(lng, lat)**.
- `GeomFromGeoJSON` errors are `XX000` / `22023`, which `httpx` does not map today; validate input or map them.

## Test 4 — Prisma: WORKS WITH WORKAROUND

Scratch copy of `schema.prisma`; the `db:check` command (`prisma migrate diff --from-config-datasource --to-schema … --exit-code`) against the target.

| Case | Result |
|---|---|
| unchanged schema | `Removed tables: SpikeArea, SpikeZone` (only the spike tables: **no drift from the extension or the `extensions` schema**) |
| `Unsupported("geometry(MultiPolygon,4326)")` + `@@index([boundary], type: Gist)` | no drift for `SpikeArea` |
| generated column as plain `Unsupported(...)?` | drift: default changed (`DROP DEFAULT`). **Never apply that** |
| … with `@default(dbgenerated("extensions.st_setsrid(extensions.st_geomfromgeojson(boundaries), 4326)"))` | `No difference detected`, exit 0 |
| `Unsupported("extensions.geometry(…)")` | also exit 0 |

**Controls:**

| Deliberately wrong declaration | Detected? |
|---|---|
| `geometry(Polygon,4326)`, `geography(Point,4326)` or even `tsvector` for a `geometry(MultiPolygon,4326)` column | **No** |
| `String` instead of `Unsupported` | yes |
| wrong nullability | yes |
| field or index omitted | yes |

So `db:check` proves the column exists, but not its type. Atlas remains the check on that.

**Client:** a model with a **required** `Unsupported` column loses `create` (`SpikeArea`: no create delegate). With a **nullable/generated** one, `create` stays and the field is simply absent from the client (`SpikeZone`). On tables Express writes, add geometry only as nullable or generated. Prisma queries at run time were **not** executed.

No `previewFeatures`, `schemas` list or `prisma.config.ts` change was needed.

## The image: do not swap `db` to `postgis/postgis:17-3.5`

This corrects recon C.1, which said the existing volume would survive a swap to that image.

| Image | OS | glibc | PostgreSQL |
|---|---|---|---|
| ours, `postgres:17.6` | Debian 13 | 2.41 | 17.6 |
| `postgis/postgis:17-3.5` | Debian 11 | 2.31 | **17.5** |

Starting an existing volume under it would downgrade the minor version and change glibc collation, which can silently corrupt text indexes. (Reasoned from the versions; not tried on a copy of the volume.)

**Tried instead: our own image.**

```dockerfile
FROM postgres:17.6
RUN apt-get update && apt-get install -y --no-install-recommends postgresql-17 postgresql-17-postgis-3 && rm -rf /var/lib/apt/lists/*
```

- Same OS and glibc; PostgreSQL moves to **17.12**, PostGIS **3.7.0**; `public` stays empty; the extension installs into `extensions`.
- All spike migrations applied to it and `atlas schema diff` (with the 3.5.2 dev DB) reported synced.
- Installing only `postgresql-17-postgis-3` on 17.6 **fails**: `undefined symbol: heap_datum_check`. The package needs the current minor.
- The apt versions are unpinned. For adoption, pin the base (`postgres:17.x`) and the package versions.
- Sqlc runtime tests and Prisma checks ran on 3.5.2 only; repeat them on the chosen image.
- Other `postgis/postgis` tags were not examined.

**Dump and restore:** `pg_dump | psql` (what `cmd/dualrun` does) into a `template0` database restored the extension in `extensions` and the generated column; exit 0. The full harness was not run.

## Recommended route: **(a)**

PostGIS created outside Atlas in schema `extensions`, free Atlas, qualified names, geometry kept inside SQL (`ST_GeomFromGeoJSON` / `ST_AsGeoJSON`).

| Route (recon C.2) | Verdict |
|---|---|
| (a) extension outside Atlas, free plan | **Recommended.** Everything needed worked, including the CI drift check |
| (b) hand-written migrations | Not needed: Atlas generates the columns and indexes itself |
| (c) Atlas Pro | Not needed for this. It would only buy managing the extension itself |
| (d) stay on jsonb | Still valid if no Stage 2-6 requirement needs spatial queries; nothing in the toolchain forces it |

For tables Express writes, prefer a **generated column** over a second writable copy.

## Adoption change list (nothing here was changed)

**Go repository**

| File | Change |
|---|---|
| new `deploy/postgres/Dockerfile` | pinned `postgres:17.x` + `postgresql-17-postgis-3` |
| new init SQL (mounted in `/docker-entrypoint-initdb.d/`) | `CREATE SCHEMA IF NOT EXISTS extensions; CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions;` |
| `compose.yaml:8` (`db`) and `:31` (`atlas-dev`) | build/use that image, mount the init SQL. `atlas-dev` is tmpfs so the script runs on every start |
| the existing `pgdata` volume | init scripts do **not** run on it: a one-time manual `CREATE SCHEMA` / `CREATE EXTENSION`, after a dump, tried on a copy first |
| `.github/workflows/ci.yml:27,37` | both service containers need PostGIS, plus a step creating schema and extension in **both** before `atlas migrate apply`. Service containers cannot build a Dockerfile: publish the image (e.g. GHCR) or replace the services with `docker build`/`run` steps |
| `atlas.hcl` | **no change** (add a comment: URLs stay `search_path=public`; types are qualified) |
| `sqlc.yaml` | no change unless a raw geometry column is ever selected (then an `extensions.geometry` override) |
| `CLAUDE.md` schema rule 9 and *Local databases* | allow PostGIS types, indexes, checks and generated columns; the extension itself stays outside `db/schema/`; qualified names; `ST_*` queries need a database test |
| `cmd/dualrun` | check it once (its databases come from `pg_dump`) |
| `.env.example` | no change |

**DailyBread repository**

| File | Change |
|---|---|
| `.github/workflows/ci.yml:34` | PostGIS image + create the schema and extension before the Go `atlas migrate apply` step (same publish-or-build question) |
| `docs/architecture/adr/0006-schema-ownership-moves-to-go.md` §1 (line 13) | amend: "extensions" are created outside Atlas; PostGIS is the one allowed |
| `packages/database/prisma/schema.prisma` | per column: `Unsupported(...)`, `@@index(type: Gist)`, and `@default(dbgenerated(...))` for generated columns |
| `packages/database/prisma.config.ts` | no change |

**Workspace:** `CLAUDE.md` "Postgres 17.6" line.

**Outside the repositories:** production hosting must offer PostGIS and allow `CREATE EXTENSION … SCHEMA extensions`; backups must restore onto an image that has it.

**Merge order:** the images and CI steps land first (in both repositories), then the first migration that uses a PostGIS type. Otherwise both CIs fail with `schema "extensions" does not exist`.

## Not tested

- Upgrading a copy of the real `pgdata` volume.
- The CI workflows on GitHub (only the same commands locally).
- Changing a generated column's expression.
- `geography` queries and distance semantics (only the column and index diff).
- Prisma runtime queries on tables with geometry.
- Restricted database roles (everything ran as superuser). A non-superuser app role needs `USAGE` on `extensions`.
