package store

// Database test against the dev database; skipped without DATABASE_URL. All
// fixtures live in one transaction that is always rolled back.

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

func TestMerchantsFor(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	one := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := tx.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return v
	}

	country := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ Tenant','ZZTN','KES','+99992','zz-tenant-country') RETURNING "id"`)
	mtype := one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Tenant Type','zz-tenant-type') RETURNING "id"`)
	owner := one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_tenant','zz-tenant@example.test') RETURNING "id"`)
	onboarding := one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_tenant2','zz-tenant2@example.test') RETURNING "id"`)
	app := one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId") VALUES ($1,$2,$3) RETURNING "id"`, country, mtype, owner)
	account := one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'ZZ Tenant Ltd','zz-tenant-biz@example.test','+999','Z','Z','Somewhere',$4) RETURNING "id"`,
		mtype, app, country, owner)

	m := NewTenants(tx)
	got, err := m.MerchantsFor(ctx, owner)
	want := []iam.MerchantAccess{{MerchantID: account, Role: iam.RoleOwner, Outlets: iam.OutletScope{All: true}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("owner: %+v %v", got, err)
	}
	if got, err := m.MerchantsFor(ctx, onboarding); err != nil || len(got) != 0 {
		t.Fatalf("no account yet: %+v %v", got, err)
	}
	if _, err := tx.Exec(ctx, `UPDATE "MerchantAccount" SET "deletedAt" = now(), "updatedAt" = now() WHERE "id" = $1`, account); err != nil {
		t.Fatal(err)
	}
	if got, err := m.MerchantsFor(ctx, owner); err != nil || len(got) != 0 {
		t.Fatalf("a deleted account confers nothing: %+v %v", got, err)
	}
}
