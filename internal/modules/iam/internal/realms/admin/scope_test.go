package admin

import (
	"reflect"
	"slices"
	"testing"
)

// Ported from the Express backend's single-scope.test.ts and effective.test.ts
// (scope part), plus the Go-only Covers/Filter/Args.

var (
	global  = ScopeRow{ScopeType: "GLOBAL"}
	kenya   = ScopeRow{ScopeType: "COUNTRY", CountryID: "ke"}
	nairobi = ScopeRow{ScopeType: "MARKET", CountryID: "ke", MarketplaceAreaID: "nbo", AreaCountryID: "ke", AreaAuthorized: true}
)

func TestDeriveScopeEachTier(t *testing.T) {
	for _, c := range []struct {
		row  ScopeRow
		want Scope
	}{
		{global, GlobalScope},
		{kenya, CountryScope("ke")},
		{nairobi, MarketScope("nbo", "ke")},
	} {
		got, ok := deriveScope([]ScopeRow{c.row})
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v ok=%v", c.row.ScopeType, got, ok)
		}
	}
}

func TestMarketScopeCountryIsTheAreas(t *testing.T) {
	got, ok := deriveScope([]ScopeRow{nairobi})
	if !ok || got.MarketCountryID() != "ke" {
		t.Fatalf("got %+v", got)
	}
	// A MARKET scope is never a country scope: no country id leaks out.
	if len(got.CountryIDs()) != 0 || got.IsCountryWide() {
		t.Fatalf("a market scope exposes a country: %+v", got)
	}
	row := nairobi
	row.CountryID = "ug" // stored column disagrees with the area (the FK forbids it): fail closed
	if got, ok := deriveScope([]ScopeRow{row}); ok || !reflect.DeepEqual(got, NoScope) {
		t.Fatalf("mismatched country: got %+v ok=%v", got, ok)
	}
}

func TestDeriveScopeFailsClosed(t *testing.T) {
	for name, rows := range map[string][]ScopeRow{
		"none":                         nil,
		"country + market is no union": {kenya, nairobi},
		"global beside another":        {global, kenya},
		"global naming a country":      {{ScopeType: "GLOBAL", CountryID: "ke"}},
		"country naming a market":      {{ScopeType: "COUNTRY", CountryID: "ke", MarketplaceAreaID: "nbo"}},
		"country with no country":      {{ScopeType: "COUNTRY"}},
		"market with no area loaded":   {{ScopeType: "MARKET", CountryID: "ke", MarketplaceAreaID: "nbo"}},
		"market with no area":          {{ScopeType: "MARKET", CountryID: "ke", AreaCountryID: "ke"}},
		"retired tier CITY":            {{ScopeType: "CITY", CountryID: "ke"}},
		"unknown type":                 {{ScopeType: "PLANET"}},
	} {
		got, ok := deriveScope(rows)
		if ok || !reflect.DeepEqual(got, NoScope) {
			t.Errorf("%s: got %+v ok=%v, want NoScope", name, got, ok)
		}
	}
}

func TestResolveScopeReasons(t *testing.T) {
	retired := nairobi
	retired.AreaRetired = true
	draft := nairobi
	draft.AreaAuthorized = false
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
		{"identity_admin is never MARKET", "identity_admin", true, []ScopeRow{nairobi}, ScopeNotAllowedForRole},
		{"super_admin is never MARKET", "super_admin", true, []ScopeRow{nairobi}, ScopeNotAllowedForRole},
		{"market", "merchant_ops", true, []ScopeRow{nairobi}, ""},
		{"an unknown role is refused", "intern", true, []ScopeRow{global}, ScopeNotAllowedForRole},
		{"retired area", "merchant_ops", true, []ScopeRow{retired}, ScopeMarketInactive},
		{"draft area (lifecycle not loaded reads as draft) fails closed", "merchant_ops", true, []ScopeRow{draft}, ScopeMarketInactive},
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
	market := MarketScope("nbo", "ke")
	for _, c := range []struct {
		name            string
		scope           Scope
		country, areaID string
		want            bool
	}{
		{"global anywhere", GlobalScope, "ug", "kla", true},
		{"country in", CountryScope("ke"), "ke", "", true},
		{"country, any market in it", CountryScope("ke"), "ke", "msa", true},
		{"country out", CountryScope("ke"), "ug", "", false},
		{"country: a market of another country", CountryScope("ke"), "ug", "kla", false},
		{"market in", market, "ke", "nbo", true},
		{"market: another market of its country", market, "ke", "msa", false},
		{"market: another country's market", market, "ug", "kla", false},
		{"market: a record with no area is country-wide, so out", market, "ke", "", false},
		{"no scope reaches nothing", NoScope, "ke", "nbo", false},
	} {
		if got := c.scope.Covers(c.country, c.areaID); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestFilter(t *testing.T) {
	for _, c := range []struct {
		name     string
		scope    Scope
		areaCol  string
		wantSQL  string
		wantArgs []any
	}{
		{"global", GlobalScope, `z."marketplaceAreaId"`, "TRUE", nil},
		{"country", CountryScope("ke"), `z."marketplaceAreaId"`, `o."countryId" = ANY($2::text[])`, []any{[]string{"ke"}}},
		{"market", MarketScope("nbo", "ke"), `z."marketplaceAreaId"`, `z."marketplaceAreaId" = ANY($2::text[])`, []any{[]string{"nbo"}}},
		{"market on a table with no area", MarketScope("nbo", "ke"), "", "FALSE", nil},
		{"no scope", NoScope, `z."marketplaceAreaId"`, "FALSE", nil},
	} {
		sql, args := c.scope.Filter(`o."countryId"`, c.areaCol, 2)
		if sql != c.wantSQL || !reflect.DeepEqual(args, c.wantArgs) {
			t.Errorf("%s: %q %v", c.name, sql, args)
		}
	}
}

func TestArgsNeverWidenAMarketAdmin(t *testing.T) {
	a := MarketScope("nbo", "ke").Args()
	if a.Global || len(a.CountryIDs) != 0 || !reflect.DeepEqual(a.MarketplaceAreaIDs, []string{"nbo"}) {
		t.Fatalf("market args %+v", a)
	}
	if a := NoScope.Args(); a.Global || len(a.CountryIDs)+len(a.MarketplaceAreaIDs) != 0 {
		t.Fatalf("no-scope args %+v", a)
	}
	if a := CountryScope("ke").Args(); !reflect.DeepEqual(a.CountryIDs, []string{"ke"}) || len(a.MarketplaceAreaIDs) != 0 {
		t.Fatalf("country args %+v", a)
	}
}

// TestOnlyGlobalAndCountryAreCountryWide pins the allowlist every
// country-level rule uses: MARKET and NoScope are never country-wide.
func TestOnlyGlobalAndCountryAreCountryWide(t *testing.T) {
	for _, c := range []struct {
		s    Scope
		want bool
	}{{GlobalScope, true}, {CountryScope("ke"), true}, {MarketScope("nbo", "ke"), false}, {NoScope, false}} {
		if c.s.IsCountryWide() != c.want {
			t.Errorf("%s: IsCountryWide %v", c.s.Tier(), !c.want)
		}
	}
	if NoScope.Tier() == TierMarket || NoScope.Tier() == TierCountry || NoScope.Tier() == TierGlobal {
		t.Fatalf("NoScope must have a tier of its own, got %s", NoScope.Tier())
	}
	for role := range roleScopeRules {
		if slices.Contains(AllowedTiers(role), TierNone) {
			t.Errorf("%s allows the NONE tier", role)
		}
	}
}

func TestScopeAccessorsReturnCopies(t *testing.T) {
	s := CountryScope("ke")
	s.CountryIDs()[0] = "ug"
	if !s.Covers("ke", "") {
		t.Fatal("a caller changed the scope through its accessor")
	}
}
