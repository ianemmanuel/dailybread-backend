package store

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

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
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
	activeCity := one[string](t, tx, `INSERT INTO "City" ("countryId","name","timezone","slug","status")
		VALUES ($1,'ZZ IAM Active','Africa/Nairobi','zz-iam-active','ACTIVE') RETURNING "id"`, countryID)
	closedCity := one[string](t, tx, `INSERT INTO "City" ("countryId","name","timezone","slug","status")
		VALUES ($1,'ZZ IAM Closed','Africa/Nairobi','zz-iam-closed','INACTIVE') RETURNING "id"`, countryID)
	// The role's NAME decides its allowed scopes, so it is merchant_ops: the
	// seeded row if there is one, else created (rolled back either way).
	roleID := one[string](t, tx, `INSERT INTO "AdminRole" ("name","displayName") VALUES ('merchant_ops','Merchant Ops')
		ON CONFLICT ("name") DO UPDATE SET "name" = EXCLUDED."name" RETURNING "id"`)
	inPool, outOfPool := "zz:iam:in-pool", "zz:iam:out-of-pool"
	poolPerm := one[string](t, tx, `INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz') RETURNING "id"`, inPool)
	exec(t, tx, `INSERT INTO "AdminPermission" ("key","module") VALUES ($1,'zz')`, outOfPool)
	exec(t, tx, `INSERT INTO "AdminRolePermission" ("roleId","permissionId") VALUES ($1,$2)`, roleID, poolPerm)

	mkAdmin := func(tag, status, scopeType string, country, city any) string {
		id := one[string](t, tx, `INSERT INTO "AdminUser" ("email","firstName","lastName","status","roleId","externalAuthId")
			VALUES ($1,'ZZ','IAM',$2::"AdminUserStatus",$3,$4) RETURNING "id"`,
			"zz-iam-"+tag+"@example.test", status, roleID, "user_zz_iam_"+tag)
		exec(t, tx, `INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId","cityId")
			VALUES ($1,$2::"AdminScopeType",$3,$4)`, id, scopeType, country, city)
		for _, key := range []string{inPool, outOfPool} {
			exec(t, tx, `INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById")
				SELECT $1, "id", $1 FROM "AdminPermission" WHERE "key" = $2`, id, key)
		}
		return id
	}
	mkAdmin("global", "active", "GLOBAL", nil, nil)
	mkAdmin("country", "active", "COUNTRY", countryID, nil)
	mkAdmin("city", "active", "CITY", countryID, activeCity)
	mkAdmin("closed", "active", "CITY", countryID, closedCity)
	mkAdmin("suspended", "suspended", "COUNTRY", countryID, nil)

	dir := NewDirectory(tx)
	for _, c := range []struct {
		tag     string
		scope   domain.Scope
		invalid domain.ScopeInvalidReason
		keys    []domain.PermissionKey
	}{
		{"global", domain.GlobalScope, "", []domain.PermissionKey{domain.PermissionKey(inPool)}},
		{"country", domain.CountryScope(countryID), "", []domain.PermissionKey{domain.PermissionKey(inPool)}},
		{"city", domain.CityScope(activeCity, countryID), "", []domain.PermissionKey{domain.PermissionKey(inPool)}},
		{"closed", domain.NoScope, domain.ScopeCityInactive, nil},
		{"suspended", domain.CountryScope(countryID), "", nil}, // a valid scope, but not active: no authority
	} {
		t.Run(c.tag, func(t *testing.T) {
			rec, err := dir.Admin(ctx, "user_zz_iam_"+c.tag)
			if err != nil || rec == nil {
				t.Fatalf("load: %v %v", rec, err)
			}
			if !slices.ContainsFunc(rec.RolePool, func(p domain.PermissionRow) bool { return string(p.Key) == inPool }) || len(rec.Grants) != 2 {
				t.Fatalf("pool/grants not loaded: %d pool, %d grants", len(rec.RolePool), len(rec.Grants))
			}
			scope, invalid := domain.ResolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
			if !reflect.DeepEqual(scope, c.scope) || invalid != c.invalid {
				t.Fatalf("scope %+v (%q), want %+v (%q)", scope, invalid, c.scope, c.invalid)
			}
			if got := domain.EffectivePermissions(*rec).Keys(); !reflect.DeepEqual(got, c.keys) {
				t.Fatalf("effective %v, want %v (the out-of-pool grant %s must never count)", got, c.keys, outOfPool)
			}
		})
	}

	if rec, err := dir.Admin(ctx, "user_zz_iam_nobody"); rec != nil || err != nil {
		t.Fatalf("unknown admin: %v %v", rec, err)
	}
}

func TestPostgresDirectoryMerchantAndCustomer(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	exec(t, tx, `INSERT INTO "MerchantUser" ("externalAuthId","email","isBanned","banReason","bannedAt")
		VALUES ('user_zz_iam_m','zz-iam-m@example.test',true,'fraud','2026-12-01 10:00:00')`)
	exec(t, tx, `INSERT INTO "ConsumerAccount" ("externalAuthId","email","status","suspensionReason")
		VALUES ('user_zz_iam_c','zz-iam-c@example.test','SUSPENDED','Chargebacks')`)
	dir := NewDirectory(tx)

	m, err := dir.MerchantUser(ctx, "user_zz_iam_m")
	if err != nil || m == nil || !m.IsActive || !m.IsBanned || m.BanReason == nil || *m.BanReason != "fraud" ||
		m.BannedAt == nil || m.BannedAt.UTC().Format("2006-01-02T15:04") != "2026-12-01T10:00" {
		t.Fatalf("merchant %+v %v", m, err)
	}
	c, err := dir.Customer(ctx, "user_zz_iam_c")
	if err != nil || c == nil || c.Status != "SUSPENDED" || c.SuspensionReason != "Chargebacks" || c.Deleted {
		t.Fatalf("customer %+v %v", c, err)
	}
	if m, err := dir.MerchantUser(ctx, "nobody"); m != nil || err != nil {
		t.Fatalf("unknown merchant: %v %v", m, err)
	}
	if c, err := dir.Customer(ctx, "nobody"); c != nil || err != nil {
		t.Fatalf("unknown customer: %v %v", c, err)
	}
}

// TestEveryGoPermissionKeyIsSeeded pins the keys Go checks to the catalog,
// which is seed data in @repo/db until 8F (ADR-0002 §3.4).
func TestEveryGoPermissionKeyIsSeeded(t *testing.T) {
	tx := testTx(t)
	active, err := ActivePermissionKeys(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) == 0 {
		t.Skip("no permissions seeded: run pnpm db:seed in ../DailyBread")
	}
	for _, k := range domain.GoPermissionKeys {
		if !slices.Contains(active, string(k)) {
			t.Errorf("%s is checked by Go but is not an active permission in the database (add it to permissions.data.ts)", k)
		}
	}
}
