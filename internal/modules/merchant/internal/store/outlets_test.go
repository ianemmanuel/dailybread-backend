package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// What Merchant Management gives Geography (slice 9): the merchant's country
// and outlet points (not deleted, by the merchant's country). Database test,
// rolled back; skipped without DATABASE_URL.
func TestMerchantCountryAndOutletLocations(t *testing.T) {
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
		VALUES ('ZZ Outlets','ZZOL','KES','+99993','zz-outlets-country') RETURNING "id"`)
	other := one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug")
		VALUES ('ZZ Outlets 2','ZZO2','KES','+99994','zz-outlets-country-2') RETURNING "id"`)
	city := one(`INSERT INTO "City" ("name","slug","countryId","timezone") VALUES ('ZZ City','zz-outlets-city',$1,'Africa/Nairobi') RETURNING "id"`, country)
	mtype := one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Outlets Type','zz-outlets-type') RETURNING "id"`)
	owner := one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_outlets','zz-outlets@example.test') RETURNING "id"`)
	app := one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId") VALUES ($1,$2,$3) RETURNING "id"`, country, mtype, owner)
	account := one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'ZZ Outlets Ltd','zz-outlets-biz@example.test','+999','Z','Z','Somewhere',$4) RETURNING "id"`,
		mtype, app, country, owner)
	live := one(`INSERT INTO "Outlet" ("merchantId","name","cityId","addressLine1","latitude","longitude")
		VALUES ($1,'ZZ Live',$2,'Road 1',-1.25,36.75) RETURNING "id"`, account, city)
	one(`INSERT INTO "Outlet" ("merchantId","name","cityId","addressLine1","latitude","longitude","deletedAt")
		VALUES ($1,'ZZ Deleted',$2,'Road 2',-1.5,36.5,now()) RETURNING "id"`, account, city)

	o := NewOutlets(tx)
	if got, err := o.MerchantCountry(ctx, account); err != nil || got != country {
		t.Errorf("country: %q %v", got, err)
	}
	if _, err := o.MerchantCountry(ctx, "no-such-merchant"); !errors.Is(err, database.ErrNotFound) {
		t.Errorf("unknown merchant: %v", err)
	}
	got, err := o.Locations(ctx, []string{country})
	want := OutletLocation{ID: live, Name: "ZZ Live", MerchantID: account, MerchantName: "ZZ Outlets Ltd",
		CountryID: country, CityID: city, Latitude: -1.25, Longitude: 36.75}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Errorf("locations: %+v %v", got, err)
	}
	if got, err := o.Locations(ctx, []string{other}); err != nil || len(got) != 0 {
		t.Errorf("another country: %+v %v", got, err)
	}
	// The FK added in slice 9: an outlet's city must exist.
	if _, err := tx.Exec(ctx, `SAVEPOINT fk`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO "Outlet" ("merchantId","name","cityId","addressLine1","latitude","longitude")
		VALUES ($1,'ZZ Orphan','no-such-city','Road 3',0,0)`, account); err == nil {
		t.Error("an outlet with an unknown city was accepted")
	}
	_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT fk`)
}
