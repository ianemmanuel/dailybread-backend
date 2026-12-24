// Package tradetest is what this module's tests of trading share: a merchant
// whose outlets lack nothing, and the other modules' answers, to be changed one
// at a time. Tests only.
package tradetest

import (
	"context"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

// Timezone is the seeded outlets' clock: three hours ahead of UTC, no DST.
const Timezone = "Africa/Nairobi"

// Facts are the other modules' answers, the same for every outlet. An Err is
// that module failing.
type Facts struct {
	Place         ports.Place
	Country       ports.Country
	Verdict       ports.Clearance
	Money         ports.Prerequisites
	Listings      int
	CuisineIDs    []string
	OtherCities   bool // every city is another country's
	GeographyErr  error
	ComplianceErr error
	FinanceErr    error
	CatalogueErr  error
}

// Good answers let an outlet trade and activate by itself.
func Good() *Facts {
	yes := ports.Capability{Allowed: true}
	return &Facts{
		Place: ports.Place{Area: &ports.Named{ID: "area", PublicName: "Area"}, AreaSlug: "area", Zone: &ports.Named{ID: "zone", PublicName: "Zone"},
			Timezone: Timezone, Ordering: yes, MealPlans: yes, PlatformDelivery: true, MerchantDelivery: true, Pickup: true},
		Country: ports.Country{Timezone: Timezone, InspectionPolicy: "NONE"}, Verdict: ports.Clearance{Cleared: true},
		Money: ports.Prerequisites{Met: true, AccountState: "VERIFIED"}, Listings: 1,
	}
}

// PlacesAt implements ports.Geography.
func (f *Facts) PlacesAt(_ context.Context, _ store.DB, points []ports.Point, _ time.Time) ([]ports.Place, error) {
	out := make([]ports.Place, len(points))
	for i := range out {
		out[i] = f.Place
	}
	return out, f.GeographyErr
}

// CountryRules implements ports.Geography.
func (f *Facts) CountryRules(context.Context, store.DB, string) (ports.Country, error) {
	return f.Country, f.GeographyErr
}

// CityInCountry implements ports.Geography.
func (f *Facts) CityInCountry(context.Context, store.DB, string, string) (bool, error) {
	return !f.OtherCities, f.GeographyErr
}

// Clearance implements ports.Compliance.
func (f *Facts) Clearance(context.Context, store.DB, string, time.Time) (ports.Clearance, error) {
	return f.Verdict, f.ComplianceErr
}

// Prerequisites implements ports.Finance.
func (f *Facts) Prerequisites(_ context.Context, _ store.DB, ids []string) (map[string]ports.Prerequisites, error) {
	out := map[string]ports.Prerequisites{}
	for _, id := range ids {
		out[id] = f.Money
	}
	return out, f.FinanceErr
}

// SellableListings implements ports.Catalogue.
func (f *Facts) SellableListings(_ context.Context, _ store.DB, ids []string) (map[string]int, error) {
	out := map[string]int{}
	for _, id := range ids {
		if f.Listings > 0 {
			out[id] = f.Listings
		}
	}
	return out, f.CatalogueErr
}

// Cuisines implements ports.Catalogue.
func (f *Facts) Cuisines(_ context.Context, _ store.DB, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, id := range ids {
		out[id] = f.CuisineIDs
	}
	return out, f.CatalogueErr
}

// Trading is the module's service over the answers.
func (f *Facts) Trading() *trading.Service { return &trading.Service{Geography: f, Catalogue: f} }

// Assessor is the module's assessor over the answers.
func (f *Facts) Assessor() *readiness.Assessor {
	return &readiness.Assessor{Trading: f.Trading(), Compliance: f, Finance: f}
}

// Seed is a merchant with a public profile, in a country of its own.
type Seed struct {
	T                                                 *testing.T
	DB                                                store.DB
	Admin, Country, City, Type, User, Merchant, Email string
}

// New seeds one; tag makes its unique values differ from another's.
func New(t *testing.T, db store.DB, tag string) *Seed {
	t.Helper()
	s := &Seed{T: t, DB: db, Email: "zz-trade-" + tag + "@example.test"}
	s.Admin = s.One(`INSERT INTO "AdminUser" ("email","firstName","lastName") VALUES ($1,'Z','Z') RETURNING "id"`, "admin-"+s.Email)
	s.Country = s.One(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ '||$1,'ZZ'||upper($1),'KES','+999'||$1,'zz-trade-'||$1) RETURNING "id"`, tag)
	s.City = s.One(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ City '||$2,$1,'ACTIVE') RETURNING "id"`, s.Country, tag)
	s.Type = s.One(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Type '||$1,'zz-trade-'||$1) RETURNING "id"`, tag)
	s.User = s.One(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_trade_'||$2,$1) RETURNING "id"`, s.Email, tag)
	app := s.One(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, s.Country, s.Type, s.User)
	s.Merchant = s.One(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
		VALUES ($1,$2,$3,'ZZ Trade '||$6,$4,'+99970','Z','Z','Somewhere',$5) RETURNING "id"`, s.Type, app, s.Country, s.Email, s.User, tag)
	s.One(`INSERT INTO "MerchantProfile" ("merchantAccountId","displayName") VALUES ($1,'ZZ Brand '||$2) RETURNING "id"`, s.Merchant, tag)
	return s
}

// One runs a statement that returns one text.
func (s *Seed) One(sql string, args ...any) string {
	s.T.Helper()
	var v string
	if err := s.DB.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		s.T.Fatalf("%v\n%s", err, sql)
	}
	return v
}

// Exec runs a statement.
func (s *Seed) Exec(sql string, args ...any) {
	s.T.Helper()
	if _, err := s.DB.Exec(context.Background(), sql, args...); err != nil {
		s.T.Fatalf("%v\n%s", err, sql)
	}
}

// Outlet adds a cleared outlet open every day from 08:00 to 20:00.
func (s *Seed) Outlet(name, status string) string {
	s.T.Helper()
	id := s.One(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status","clearanceStatus")
		VALUES ($1,$2,$3,'1 Road',-1.28,36.82,$4,'CLEARED') RETURNING "id"`, s.Merchant, s.City, name, status)
	s.Exec(`INSERT INTO "OutletOperatingHours" ("outletId","dayOfWeek","openTime","closeTime") SELECT $1, unnest(enum_range(NULL::"DayOfWeek")), '08:00', '20:00'`, id)
	return id
}
