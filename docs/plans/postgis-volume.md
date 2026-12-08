# Runbook: PostGIS on an existing `pgdata` volume

The image's init script runs only when a data directory is **created**. A volume made under `postgres:17.6` keeps its data and needs PostGIS created once (ADR-0004 §5). It changes the real dev database: **ask first**.

**Careful:** once `compose.yaml` names the new image, `task up` (`docker compose up -d`) recreates `db` with it on the existing volume. Take the dump of step 1 **before** that. If the container was already recreated, take it then and carry on at step 3.

The change is a minor upgrade (17.6 → 17.12) on the same Debian release: no dump and restore, no reindex.

Rehearsed on 2026-12-08 on a scratch volume loaded from a dump of the dev database: same table and row counts after, no collation version mismatch. The rehearsal restored a dump; it did not copy the volume's files.

## Steps (Git Bash, from `backend/`)

PowerShell's `>` corrupts a binary dump, so use Git Bash.

1. Stop Express and the Go backend, then dump:

   ```bash
   mkdir -p ../db-backups
   docker compose exec -T db sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > ../db-backups/pre-postgis.dump
   ```

2. Recreate `db` on the new image (the volume is kept):

   ```bash
   docker compose up -d --wait db
   ```

3. Create the schema and the extension:

   ```bash
   docker compose exec -T db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1' < deploy/postgres/init/01-postgis.sql
   ```

4. Verify: `task migrate-status` (nothing pending), `task test` (includes `TestPostGISIsInSchemaExtensions`), and `pnpm db:check` in `../DailyBread`.

## Rolling back

Before any migration uses PostGIS: `DROP EXTENSION postgis; DROP SCHEMA extensions;`, then put `postgres:17.6` back in `compose.yaml` and recreate `db`. If the data is damaged, restore the dump of step 1 into a fresh volume. Neither path was rehearsed.

## A database built from empty

A clone (`CREATE DATABASE … TEMPLATE`) and a `pg_dump | psql` copy bring the extension with them, which covers `cmd/dualrun`. A database created empty in a running server does not: run `deploy/postgres/init/01-postgis.sql` in it before `atlas migrate apply`.

## Roles

A non-superuser role needs `USAGE` on schema `extensions` (not tested; local development uses the superuser).
