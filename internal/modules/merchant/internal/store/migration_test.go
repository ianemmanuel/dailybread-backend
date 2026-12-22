package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
)

// TestFoundationMigrationBackfill applies every migration before
// merchant_foundation to a throwaway database, seeds Express-era merchant
// data (an owner, a suspended merchant with legal numbers, outlets in every
// adminStatus), applies merchant_foundation, and checks the mapping
// (PLAN 1.1, I-6).
func TestFoundationMigrationBackfill(t *testing.T) {
	files := testdb.Migrations(t)
	split := -1
	for i, f := range files {
		if strings.HasSuffix(filepath.Base(f), "_merchant_foundation.sql") {
			split = i
		}
	}
	if split < 0 {
		t.Fatal("merchant_foundation migration not found")
	}
	u := testdb.Empty(t)
	testdb.Apply(t, u, files[:split])
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	one := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := conn.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return v
	}
	country := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('Mig','QM','KES','+999','mig') RETURNING "id"`)
	city := one(`INSERT INTO "City" ("name","countryId","status") VALUES ('Mig City',$1,'ACTIVE') RETURNING "id"`, country)
	mtype := one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('Mig Type','mig-type') RETURNING "id"`)
	owner := one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_mig','mig@example.test') RETURNING "id"`)
	app := one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, mtype, owner)
	merchant := one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId","status","suspensionReason","suspendedAt","suspensionUntil",
		"companyRegNumber","taxRegistrationNumber")
		VALUES ($1,$2,$3,'Mig Ltd','mig-biz@example.test','+999','M','M','Somewhere',$4,'SUSPENDED','late filings',
		'2026-12-01 10:00:00','2026-12-31 10:00:00','REG-1','TAX-1') RETURNING "id"`, mtype, app, country, owner)
	outlet := func(name, status string, extra string) string {
		return one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","adminStatus"`+extra+`)
			VALUES ($1,$2,$3,'1 Road',-1.28,36.82,$4`+strings.Repeat(",$5", min(1, len(extra)))+`) RETURNING "id"`,
			append([]any{merchant, city, name, status}, func() []any {
				if extra != "" {
					return []any{"policy breach"}
				}
				return nil
			}()...)...)
	}
	active := outlet("Active", "ACTIVE", "")
	suspended := outlet("Suspended", "SUSPENDED", `,"adminSuspensionReason"`)
	banned := outlet("Banned", "BANNED", `,"adminBanReason"`)
	compliance := outlet("Compliance", "SUSPENDED_COMPLIANCE", "")

	testdb.Apply(t, u, files[split:split+1])

	check := func(name, sql string, want string, args ...any) {
		t.Helper()
		if got := one(sql, args...); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	check("owner is MERCHANT_ADMIN", `SELECT "role"::text||'/'||"status"::text||'/'||"outletScope"::text FROM "MerchantMember"
		WHERE "merchantId" = $1 AND "merchantUserId" = $2`, "MERCHANT_ADMIN/ACTIVE/ALL", merchant, owner)
	check("legal entity linked", `SELECT le."registrationNumber"||'/'||le."taxRegistrationNumber"||'/'||le."jurisdictionCountryId"
		FROM "MerchantAccount" a JOIN "LegalEntity" le ON le."id" = a."legalEntityId" WHERE a."id" = $1`,
		"REG-1/TAX-1/"+country, merchant)
	check("merchant suspension record", `SELECT "source"::text||'/'||"reason"||'/'||("endsAt" IS NOT NULL)::text
		FROM "MerchantSuspension" WHERE "merchantId" = $1 AND "liftedAt" IS NULL`, "PLATFORM/late filings/true", merchant)
	check("merchant stays SUSPENDED", `SELECT "status"::text FROM "MerchantAccount" WHERE "id" = $1`, "SUSPENDED", merchant)
	for _, c := range []struct{ id, status, admin string }{
		{active, "ACTIVE", "ACTIVE"},
		{suspended, "SUSPENDED", "ACTIVE"},
		{banned, "DECOMMISSIONED", "ACTIVE"},
		{compliance, "ACTIVE", "SUSPENDED_COMPLIANCE"},
	} {
		check("outlet "+c.status, `SELECT "status"::text||'/'||"adminStatus"::text FROM "Outlet" WHERE "id" = $1`, c.status+"/"+c.admin, c.id)
	}
	check("platform outlet suspension", `SELECT "source"::text||'/'||"reason" FROM "OutletSuspension" WHERE "outletId" = $1`, "PLATFORM/policy breach", suspended)
	check("decommission keeps the reason", `SELECT "decommissionReason" FROM "Outlet" WHERE "id" = $1`, "policy breach", banned)
	check("no outlet is left PENDING_ACTIVATION", `SELECT count(*)::text FROM "Outlet" WHERE "status" = 'PENDING_ACTIVATION'`, "0")
}
