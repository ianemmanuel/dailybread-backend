package domain

import (
	"reflect"
	"testing"
)

// Ported from the Express backend's single-scope.test.ts and effective.test.ts
// (scope part), plus the Go-only Covers/Filter/Args.

var (
	global  = ScopeRow{ScopeType: "GLOBAL"}
	kenya   = ScopeRow{ScopeType: "COUNTRY", CountryID: "ke"}
	nairobi = ScopeRow{ScopeType: "CITY", CountryID: "ke", CityID: "nbo", CityCountryID: "ke", CityStatus: "ACTIVE"}
)

func TestDeriveScopeEachTier(t *testing.T) {
	for _, c := range []struct {
		row  ScopeRow
		want Scope
	}{
		{global, GlobalScope},
		{kenya, CountryScope("ke")},
		{nairobi, CityScope("nbo", "ke")},
	} {
		got, ok := deriveScope([]ScopeRow{c.row})
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v ok=%v", c.row.ScopeType, got, ok)
		}
	}
}

func TestCityScopeCountryIsTheCitys(t *testing.T) {
	row := nairobi
	row.CountryID = "ug" // stored column disagrees: the city's own country wins
	got, ok := deriveScope([]ScopeRow{row})
	if !ok || !reflect.DeepEqual(got.CountryIDs(), []string{"ke"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestDeriveScopeFailsClosed(t *testing.T) {
	for name, rows := range map[string][]ScopeRow{
		"none":                       nil,
		"country + city is no union": {kenya, nairobi},
		"global beside another":      {global, kenya},
		"global naming a country":    {{ScopeType: "GLOBAL", CountryID: "ke"}},
		"country naming a city":      {{ScopeType: "COUNTRY", CountryID: "ke", CityID: "nbo"}},
		"country with no country":    {{ScopeType: "COUNTRY"}},
		"city with no city country":  {{ScopeType: "CITY", CityID: "nbo"}},
		"unknown type":               {{ScopeType: "PLANET"}},
	} {
		got, ok := deriveScope(rows)
		if ok || !reflect.DeepEqual(got, NoScope) {
			t.Errorf("%s: got %+v ok=%v, want NoScope", name, got, ok)
		}
	}
}

func TestResolveScopeReasons(t *testing.T) {
	inactive := nairobi
	inactive.CityStatus = "INACTIVE"
	unloaded := nairobi
	unloaded.CityStatus = ""
	for _, c := range []struct {
		name    string
		role    string
		hasRole bool
		rows    []ScopeRow
		want    ScopeInvalidReason
	}{
		{"valid", "merchant_ops", true, []ScopeRow{kenya}, ""},
		{"malformed", "merchant_ops", true, nil, ScopeMalformed},
		{"no role", "", false, []ScopeRow{kenya}, ScopeNoRole},
		{"super_admin is GLOBAL only", "super_admin", true, []ScopeRow{kenya}, ScopeNotAllowedForRole},
		{"identity_admin is never CITY", "identity_admin", true, []ScopeRow{nairobi}, ScopeNotAllowedForRole},
		{"an unknown role is refused", "intern", true, []ScopeRow{global}, ScopeNotAllowedForRole},
		{"inactive city", "merchant_ops", true, []ScopeRow{inactive}, ScopeCityInactive},
		{"city status not loaded fails closed", "merchant_ops", true, []ScopeRow{unloaded}, ScopeCityInactive},
	} {
		scope, reason := ResolveScope(c.role, c.hasRole, c.rows)
		if reason != c.want {
			t.Errorf("%s: reason %q, want %q", c.name, reason, c.want)
		}
		if reason != "" && !reflect.DeepEqual(scope, NoScope) {
			t.Errorf("%s: an invalid scope must be NoScope, got %+v", c.name, scope)
		}
	}
}

func TestCovers(t *testing.T) {
	city := CityScope("nbo", "ke")
	for _, c := range []struct {
		name            string
		scope           Scope
		country, cityID string
		want            bool
	}{
		{"global anywhere", GlobalScope, "ug", "kla", true},
		{"country in", CountryScope("ke"), "ke", "", true},
		{"country, any city in it", CountryScope("ke"), "ke", "msa", true},
		{"country out", CountryScope("ke"), "ug", "", false},
		{"city in", city, "ke", "nbo", true},
		{"city: another city of its country", city, "ke", "msa", false},
		{"city: a record with no city is country-wide, so out", city, "ke", "", false},
		{"no scope reaches nothing", NoScope, "ke", "nbo", false},
	} {
		if got := c.scope.Covers(c.country, c.cityID); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestFilter(t *testing.T) {
	for _, c := range []struct {
		name     string
		scope    Scope
		cityCol  string
		wantSQL  string
		wantArgs []any
	}{
		{"global", GlobalScope, `o."cityId"`, "TRUE", nil},
		{"country", CountryScope("ke"), `o."cityId"`, `o."countryId" = ANY($2::text[])`, []any{[]string{"ke"}}},
		{"city", CityScope("nbo", "ke"), `o."cityId"`, `o."cityId" = ANY($2::text[])`, []any{[]string{"nbo"}}},
		{"city on a table with no city", CityScope("nbo", "ke"), "", "FALSE", nil},
		{"no scope", NoScope, `o."cityId"`, "FALSE", nil},
	} {
		sql, args := c.scope.Filter(`o."countryId"`, c.cityCol, 2)
		if sql != c.wantSQL || !reflect.DeepEqual(args, c.wantArgs) {
			t.Errorf("%s: %q %v", c.name, sql, args)
		}
	}
}

func TestArgsNeverWidenACityAdmin(t *testing.T) {
	a := CityScope("nbo", "ke").Args()
	if a.Global || len(a.CountryIDs) != 0 || !reflect.DeepEqual(a.CityIDs, []string{"nbo"}) {
		t.Fatalf("city args %+v", a)
	}
	if a := NoScope.Args(); a.Global || len(a.CountryIDs)+len(a.CityIDs) != 0 {
		t.Fatalf("no-scope args %+v", a)
	}
	if a := CountryScope("ke").Args(); !reflect.DeepEqual(a.CountryIDs, []string{"ke"}) || len(a.CityIDs) != 0 {
		t.Fatalf("country args %+v", a)
	}
}

func TestScopeAccessorsReturnCopies(t *testing.T) {
	s := CountryScope("ke")
	s.CountryIDs()[0] = "ug"
	if !s.Covers("ke", "") {
		t.Fatal("a caller changed the scope through its accessor")
	}
}
