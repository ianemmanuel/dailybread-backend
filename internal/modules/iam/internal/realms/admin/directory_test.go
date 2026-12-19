package admin

// Database tests against the dev database (built by `atlas migrate apply`,
// seeded by `pnpm db:seed`). They skip when DATABASE_URL is unset; `task test`
// loads it from .env. Every fixture is written inside one transaction that is
// always rolled back, so nothing persists.

import (
	"context"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin/catalog"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

func exec(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func one[T any](t *testing.T, tx pgx.Tx, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := tx.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

// Admins built the way the Express chain builds them (loadAdminUser's
// include, then buildScopeContext and loadPermissions). The role and its
// permission pool are created here, so the test needs only a migrated
// database (CI), not the seed.
func TestPostgresDirectoryAdmins(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()

	countryID := one[string](t, tx, `INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ IAM','ZZIA','KES','+99991','zz-iam-country') RETURNING "id"`)
	// A MARKET scope is a MarketplaceArea: one authorized, one still a draft
	// (no boundary), one retired. Far from any real area.
	square := `{"type":"Polygon","coordinates":[[[-50,-60],[-49.99,-60],[-49.99,-59.99],[-50,-59.99],[-50,-60]]]}`
	activeArea := one[string](t, tx, `INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
		VALUES ($1,'ZZ IAM Active','ZZ IAM Active','zz-iam-active','Africa/Nairobi',$2::jsonb,CURRENT_TIMESTAMP) RETURNING "id"`, countryID, square)
	draftArea := one[string](t, tx, `INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone")
		VALUES ($1,'ZZ IAM Draft','ZZ IAM Draft','zz-iam-draft','Africa/Nairobi') RETURNING "id"`, countryID)
	retiredArea := one[string](t, tx, `INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt","retiredAt")
		VALUES ($1,'ZZ IAM Retired','ZZ IAM Retired','zz-iam-retired','Africa/Nairobi',$2::jsonb,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP) RETURNING "id"`, countryID, square)
	// The role's NAME decides its allowed scopes, so it is merchant_ops: the
	// seeded row if there is one, else created (rolled back either way).
	roleID := one[string](t, tx, `INSERT INTO "AdminRole" ("name","displayName") VALUES ('merchant_ops','Merchant Ops')
		ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`)
	inPool, outOfPool := "zz:iam:in-pool", "zz:iam:out-of-pool"
	poolPerm := one[string](t, tx, `INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz') RETURNING "id"`, inPool)
	exec(t, tx, `INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz')`, outOfPool)
	exec(t, tx, `INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, roleID, poolPerm)

	mkAdmin := func(tag, status, scopeType string, country, area any) string {
		id := one[string](t, tx, `INSERT INTO "AdminUser" ("email","firstName","lastName","status","roleId","externalAuthId")
			VALUES ($1,'ZZ','IAM',$2::"AdminUserStatus",$3,$4) RETURNING "id"`,
			"zz-iam-"+tag+"@example.test", status, roleID, "user_zz_iam_"+tag)
		exec(t, tx, `INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId","marketplaceAreaId")
			VALUES ($1,$2::"AdminScopeType",$3,$4)`, id, scopeType, country, area)
		for _, key := range []string{inPool, outOfPool} {
			exec(t, tx, `INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
				SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = $2`, id, key)
		}
		return id
	}
	mkAdmin("global", "active", "GLOBAL", nil, nil)
	mkAdmin("country", "active", "COUNTRY", countryID, nil)
	mkAdmin("market", "active", "MARKET", countryID, activeArea)
	mkAdmin("draft", "active", "MARKET", countryID, draftArea)
	mkAdmin("retired", "active", "MARKET", countryID, retiredArea)
	mkAdmin("suspended", "suspended", "COUNTRY", countryID, nil)

	dir := NewDirectory(tx)
	for _, c := range []struct {
		tag     string
		scope   Scope
		invalid ScopeInvalidReason
		keys    []PermissionKey
	}{
		{"global", GlobalScope, "", []PermissionKey{PermissionKey(inPool)}},
		{"country", CountryScope(countryID), "", []PermissionKey{PermissionKey(inPool)}},
		{"market", MarketScope(activeArea, countryID), "", []PermissionKey{PermissionKey(inPool)}},
		{"draft", NoScope, ScopeMarketInactive, nil},
		{"retired", NoScope, ScopeMarketInactive, nil},
		{"suspended", CountryScope(countryID), "", nil}, // a valid scope, but not active: no authority
	} {
		t.Run(c.tag, func(t *testing.T) {
			rec, err := dir.Admin(ctx, "user_zz_iam_"+c.tag)
			if err != nil || rec == nil {
				t.Fatalf("load: %v %v", rec, err)
			}
			if !slices.ContainsFunc(rec.RolePool, func(p PermissionRow) bool { return string(p.Key) == inPool }) || len(rec.Grants) != 2 {
				t.Fatalf("pool/grants not loaded: %d pool, %d grants", len(rec.RolePool), len(rec.Grants))
			}
			scope, invalid := ResolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
			if !reflect.DeepEqual(scope, c.scope) || invalid != c.invalid {
				t.Fatalf("scope %+v (%q), want %+v (%q)", scope, invalid, c.scope, c.invalid)
			}
			if got := EffectivePermissions(*rec).Keys(); !reflect.DeepEqual(got, c.keys) {
				t.Fatalf("effective %v, want %v (the out-of-pool grant %s must never count)", got, c.keys, outOfPool)
			}
		})
	}

	if rec, err := dir.Admin(ctx, "user_zz_iam_nobody"); rec != nil || err != nil {
		t.Fatalf("unknown admin: %v %v", rec, err)
	}
}

// TestEveryGoPermissionKeyIsInTheCatalog: every key Go checks is in the Go
// catalog (8F-2e), which `admincatalog sync` writes active.
func TestEveryGoPermissionKeyIsInTheCatalog(t *testing.T) {
	for _, k := range GoPermissionKeys {
		if !catalog.Has(string(k)) {
			t.Errorf("%s is checked by Go but is not in the catalog (realms/admin/catalog/data.go)", k)
		}
	}
}

// TestEveryGoPermissionKeyIsSeeded: and the database in use holds each one
// active (skipped where the catalog was never synced or seeded).
func TestEveryGoPermissionKeyIsSeeded(t *testing.T) {
	tx := testTx(t)
	active, err := ActivePermissionKeys(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) == 0 {
		t.Skip("no permissions in the database: run `task admincatalog -- sync -apply`")
	}
	for _, k := range GoPermissionKeys {
		if !slices.Contains(active, string(k)) {
			t.Errorf("%s is checked by Go but is not an active permission in the database (run the catalog sync)", k)
		}
	}
}
