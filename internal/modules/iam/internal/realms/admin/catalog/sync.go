package catalog

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DB is what the sync needs: a pool it can open its transaction on.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Options choose between a dry run and an applied one.
type Options struct {
	// Apply commits. Without it the sync runs in a transaction that is
	// rolled back, so the report is exactly what an apply would do.
	Apply bool
	// ConfirmRemovals lets an apply deactivate keys or delete pool rows.
	ConfirmRemovals bool
}

// Report is what one sync did (or, dry, would do), step by step.
type Report struct {
	PermissionsInserted    []string // keys
	PermissionsUpdated     []string // keys whose module, description or isActive changed
	PermissionsDeactivated []string // keys in the database, not in code
	RolesInserted          []string
	RolesUpdated           []string
	RolesNotInCode         []string // reported, never changed
	PoolInserted           []string // "role key"
	PoolDeleted            []string // "role key"
	SuperAdminGrants       int      // grants added to super admins
	SystemUserInserted     bool
	Applied                bool
}

// Changes counts every change the report holds (roles not in code are
// reported, not changed).
func (r Report) Changes() int {
	n := len(r.PermissionsInserted) + len(r.PermissionsUpdated) + len(r.PermissionsDeactivated) +
		len(r.RolesInserted) + len(r.RolesUpdated) + len(r.PoolInserted) + len(r.PoolDeleted) + r.SuperAdminGrants
	if r.SystemUserInserted {
		n++
	}
	return n
}

// Removals reports whether the sync deactivates a key or deletes a pool row.
func (r Report) Removals() bool { return len(r.PermissionsDeactivated)+len(r.PoolDeleted) > 0 }

// ErrRemovalsNeedConfirm refuses an apply that removes without ConfirmRemovals.
var ErrRemovalsNeedConfirm = errors.New("the sync would deactivate keys or delete pool rows: review them and re-run with -confirm-removals")

// lockKey is the job key shared with every other writer of the catalog.
const lockKey = "job:admin-catalog-sync"

// Sync makes the database's catalog equal the code's, in one transaction
// under the job's advisory lock (8F plan §4):
//  1. permissions upserted by key (module, description, isActive=true); a
//     key not in code is deactivated, never deleted (grants cascade from it);
//  2. roles upserted by name; a role not in code is reported, not changed;
//  3. pools: missing (role, key) rows inserted, rows not in code deleted, for
//     the roles in code;
//  4. every super_admin gets each pool key it does not hold, self-granted
//     (sync-super-admin-permissions.seed.ts);
//  5. the system user is inserted if absent, never updated (system-user.seed.ts).
func Sync(ctx context.Context, db DB, o Options) (Report, error) {
	var rep Report
	tx, err := db.Begin(ctx)
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockKey); err != nil {
		return rep, err
	}
	for _, step := range []func(context.Context, pgx.Tx, *Report) error{
		syncPermissions, syncRoles, syncPools, syncSuperAdmins, syncSystemUser,
	} {
		if err := step(ctx, tx, &rep); err != nil {
			return rep, err
		}
	}
	if !o.Apply {
		return rep, nil
	}
	if rep.Removals() && !o.ConfirmRemovals {
		return rep, ErrRemovalsNeedConfirm
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	rep.Applied = true
	return rep, nil
}

func syncPermissions(ctx context.Context, tx pgx.Tx, rep *Report) error {
	for _, p := range Permissions {
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO "AdminPermission" ("key", "module", "description", "isActive") VALUES ($1, $2, $3, true)
			ON CONFLICT ("key") DO UPDATE SET "module" = EXCLUDED."module", "description" = EXCLUDED."description", "isActive" = true
			WHERE "AdminPermission"."module" IS DISTINCT FROM EXCLUDED."module"
			   OR "AdminPermission"."description" IS DISTINCT FROM EXCLUDED."description"
			   OR NOT "AdminPermission"."isActive"
			RETURNING (xmax = 0)`, p.Key, p.Module, p.Description).Scan(&inserted)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // unchanged
		case err != nil:
			return fmt.Errorf("permission %s: %w", p.Key, err)
		case inserted:
			rep.PermissionsInserted = append(rep.PermissionsInserted, p.Key)
		default:
			rep.PermissionsUpdated = append(rep.PermissionsUpdated, p.Key)
		}
	}
	rows, err := tx.Query(ctx, `UPDATE "AdminPermission" SET "isActive" = false
		WHERE "isActive" AND "key" <> ALL($1) RETURNING "key"`, Keys())
	if err != nil {
		return err
	}
	rep.PermissionsDeactivated, err = pgx.CollectRows(rows, pgx.RowTo[string])
	sort.Strings(rep.PermissionsDeactivated)
	return err
}

func syncRoles(ctx context.Context, tx pgx.Tx, rep *Report) error {
	names := make([]string, len(Roles))
	for i, r := range Roles {
		names[i] = r.Name
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO "AdminRole" ("name", "displayName", "description") VALUES ($1, $2, $3)
			ON CONFLICT ("name") DO UPDATE SET "displayName" = EXCLUDED."displayName", "description" = EXCLUDED."description"
			WHERE "AdminRole"."displayName" IS DISTINCT FROM EXCLUDED."displayName"
			   OR "AdminRole"."description" IS DISTINCT FROM EXCLUDED."description"
			RETURNING (xmax = 0)`, r.Name, r.DisplayName, r.Description).Scan(&inserted)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("role %s: %w", r.Name, err)
		case inserted:
			rep.RolesInserted = append(rep.RolesInserted, r.Name)
		default:
			rep.RolesUpdated = append(rep.RolesUpdated, r.Name)
		}
	}
	rows, err := tx.Query(ctx, `SELECT "name" FROM "AdminRole" WHERE "name" <> ALL($1) ORDER BY "name"`, names)
	if err != nil {
		return err
	}
	rep.RolesNotInCode, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return err
}

func syncPools(ctx context.Context, tx pgx.Tx, rep *Report) error {
	var roles, keys []string
	pools := Pools()
	for _, r := range Roles {
		for _, k := range pools[r.Name] {
			roles, keys = append(roles, r.Name), append(keys, k)
		}
	}
	collect := func(sql string) ([]string, error) {
		rows, err := tx.Query(ctx, sql, roles, keys)
		if err != nil {
			return nil, err
		}
		out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var r, k string
			err := row.Scan(&r, &k)
			return r + " " + k, err
		})
		sort.Strings(out)
		return out, err
	}
	var err error
	if rep.PoolInserted, err = collect(`WITH code AS (SELECT * FROM unnest($1::text[], $2::text[]) AS c(role, key)),
		ins AS (INSERT INTO "AdminRolePermission" ("roleId", "permissionId")
			SELECT r."id", p."id" FROM code JOIN "AdminRole" r ON r."name" = code.role JOIN "AdminPermission" p ON p."key" = code.key
			ON CONFLICT DO NOTHING RETURNING "roleId", "permissionId")
		SELECT r."name", p."key" FROM ins JOIN "AdminRole" r ON r."id" = ins."roleId" JOIN "AdminPermission" p ON p."id" = ins."permissionId"`); err != nil {
		return err
	}
	rep.PoolDeleted, err = collect(`WITH code AS (SELECT * FROM unnest($1::text[], $2::text[]) AS c(role, key))
		DELETE FROM "AdminRolePermission" rp USING "AdminRole" r, "AdminPermission" p
		WHERE rp."roleId" = r."id" AND rp."permissionId" = p."id"
		  AND r."name" IN (SELECT role FROM code)
		  AND NOT EXISTS (SELECT 1 FROM code WHERE code.role = r."name" AND code.key = p."key")
		RETURNING r."name", p."key"`)
	return err
}

func syncSuperAdmins(ctx context.Context, tx pgx.Tx, rep *Report) error {
	tag, err := tx.Exec(ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
		SELECT u."id", rp."permissionId", u."id"
		FROM "AdminUser" u JOIN "AdminRole" r ON r."id" = u."roleId" AND r."name" = $1
		JOIN "AdminRolePermission" rp ON rp."roleId" = r."id"
		WHERE NOT EXISTS (SELECT 1 FROM "AdminUserPermission" g WHERE g."adminUserId" = u."id" AND g."permissionId" = rp."permissionId")`, SuperAdmin)
	if err != nil {
		return err
	}
	rep.SuperAdminGrants = int(tag.RowsAffected())
	return nil
}

func syncSystemUser(ctx context.Context, tx pgx.Tx, rep *Report) error {
	u := SystemUser
	tag, err := tx.Exec(ctx, `INSERT INTO "AdminUser" ("id", "email", "firstName", "lastName", "status", "isActive", "updatedAt")
		VALUES ($1, $2, $3, $4, 'deactivated', false, CURRENT_TIMESTAMP) ON CONFLICT ("id") DO NOTHING`,
		u.ID, u.Email, u.FirstName, u.LastName)
	if err != nil {
		return err
	}
	rep.SystemUserInserted = tag.RowsAffected() == 1
	return nil
}

// String is the report as the command prints it.
func (r Report) String() string {
	var b strings.Builder
	line := func(label string, items []string) {
		fmt.Fprintf(&b, "  %-34s %d\n", label, len(items))
		for _, it := range items {
			fmt.Fprintf(&b, "      %s\n", it)
		}
	}
	b.WriteString("1. permissions\n")
	line("inserted", r.PermissionsInserted)
	line("updated (module/description/active)", r.PermissionsUpdated)
	line("DEACTIVATED (not in code)", r.PermissionsDeactivated)
	b.WriteString("2. roles\n")
	line("inserted", r.RolesInserted)
	line("updated", r.RolesUpdated)
	line("not in code (left unchanged)", r.RolesNotInCode)
	b.WriteString("3. role pools\n")
	line("inserted", r.PoolInserted)
	line("DELETED (not in code)", r.PoolDeleted)
	fmt.Fprintf(&b, "4. super-admin grants added           %d\n", r.SuperAdminGrants)
	fmt.Fprintf(&b, "5. system user inserted               %v\n", r.SystemUserInserted)
	fmt.Fprintf(&b, "total changes                         %d\n", r.Changes())
	return b.String()
}
