package admin

import (
	"fmt"
	"slices"
)

// Tier is a scope's level.
type Tier string

const (
	TierGlobal  Tier = "GLOBAL"
	TierCountry Tier = "COUNTRY"
	TierCity    Tier = "CITY"
)

// Scope is an admin's single geographic scope (ADR-0002 §2.4): GLOBAL, one
// country, or one city whose country is the city's own. Every Go module
// filters admin data through it; nothing outside IAM reads its ids to build
// its own rule, so a CITY admin is never treated as country-wide (recon S-2).
type Scope struct {
	tier       Tier
	countryIDs []string
	cityIDs    []string
}

// NoScope is what an invalid assignment resolves to: nothing at all. Its tier
// is CITY, as the Express backend's NO_SCOPE, so a gate on "COUNTRY or wider"
// also refuses it.
var NoScope = Scope{tier: TierCity}

// GlobalScope reaches everything.
var GlobalScope = Scope{tier: TierGlobal}

// CountryScope is one country.
func CountryScope(countryID string) Scope {
	return Scope{tier: TierCountry, countryIDs: []string{countryID}}
}

// CityScope is one city; countryID must be the city's own country.
func CityScope(cityID, countryID string) Scope {
	return Scope{tier: TierCity, countryIDs: []string{countryID}, cityIDs: []string{cityID}}
}

// Tier returns the scope's tier.
func (s Scope) Tier() Tier { return s.tier }

// IsGlobal reports whether the scope is GLOBAL.
func (s Scope) IsGlobal() bool { return s.tier == TierGlobal }

// CountryIDs returns the scope's country: a COUNTRY scope's, or a CITY
// scope's city's. Empty for GLOBAL and NoScope. For the session payload; to
// decide access use Covers or Filter.
func (s Scope) CountryIDs() []string { return slices.Clone(s.countryIDs) }

// CityIDs returns a CITY scope's city.
func (s Scope) CityIDs() []string { return slices.Clone(s.cityIDs) }

// Covers reports whether a record in countryID (and cityID, when the record
// has one) is inside the scope. A CITY scope covers only records of its city:
// a record with no city ("" — a merchant account, a country setting) is
// outside it. That is deliberate; country-wide data is a COUNTRY admin's.
func (s Scope) Covers(countryID, cityID string) bool {
	switch s.tier {
	case TierGlobal:
		return true
	case TierCountry:
		return countryID != "" && slices.Contains(s.countryIDs, countryID)
	case TierCity:
		return cityID != "" && slices.Contains(s.cityIDs, cityID)
	}
	return false
}

// Filter returns a SQL boolean expression restricting rows to the scope, and
// its argument, numbered $arg. countryCol and cityCol are trusted column
// expressions (never user input); pass cityCol "" for a table with no city, so
// a CITY scope matches nothing there (the same rule as Covers).
//
//	cond, args := scope.Filter(`o."countryId"`, `o."cityId"`, 2)
//	sql := `SELECT … WHERE o.id = $1 AND ` + cond
func (s Scope) Filter(countryCol, cityCol string, arg int) (string, []any) {
	switch {
	case s.tier == TierGlobal:
		return "TRUE", nil
	case s.tier == TierCountry && len(s.countryIDs) > 0:
		return fmt.Sprintf("%s = ANY($%d::text[])", countryCol, arg), []any{s.countryIDs}
	case s.tier == TierCity && len(s.cityIDs) > 0 && cityCol != "":
		return fmt.Sprintf("%s = ANY($%d::text[])", cityCol, arg), []any{s.cityIDs}
	}
	return "FALSE", nil
}

// ScopeArgs are a scope as plain query parameters, for static (sqlc) queries:
//
//	AND (sqlc.arg(scope_global)::boolean
//	     OR "countryId" = ANY(sqlc.arg(scope_country_ids)::text[])   -- empty unless COUNTRY
//	     OR "cityId"    = ANY(sqlc.arg(scope_city_ids)::text[]))     -- empty unless CITY
//
// CountryIDs is empty for a CITY scope, so the country branch never widens a
// city admin; a table with no city simply omits the third line.
type ScopeArgs struct {
	Global     bool
	CountryIDs []string
	CityIDs    []string
}

// Args returns the scope as ScopeArgs.
func (s Scope) Args() ScopeArgs {
	a := ScopeArgs{Global: s.tier == TierGlobal, CountryIDs: []string{}, CityIDs: []string{}}
	switch s.tier {
	case TierCountry:
		a.CountryIDs = slices.Clone(s.countryIDs)
	case TierCity:
		a.CityIDs = slices.Clone(s.cityIDs)
	}
	return a
}

// ScopeRow is one stored AdminUserScope row, with its city's own country and
// current status when it names a city ("" for SQL NULL).
type ScopeRow struct {
	ID            string // AdminUserScope.id (shown by the admin session)
	ScopeType     string
	CountryID     string
	CityID        string
	CityCountryID string
	CityStatus    string
}

// deriveScope is the single-scope rule (Express single-scope.ts): exactly one
// well-formed row, else NoScope. A CITY row's country is read from the city,
// never from the stored column.
func deriveScope(rows []ScopeRow) (Scope, bool) {
	if len(rows) != 1 {
		return NoScope, false
	}
	r := rows[0]
	switch {
	case r.ScopeType == string(TierGlobal) && r.CountryID == "" && r.CityID == "":
		return GlobalScope, true
	case r.ScopeType == string(TierCountry) && r.CountryID != "" && r.CityID == "":
		return CountryScope(r.CountryID), true
	case r.ScopeType == string(TierCity) && r.CityID != "" && r.CityCountryID != "":
		return CityScope(r.CityID, r.CityCountryID), true
	}
	return NoScope, false
}

// DeriveScope is the single-scope rule alone (Express deriveScopeContext),
// without the role and city-status checks of ResolveScope: how a TARGET's
// stored scope is read, so a broken assignment stays reachable for repair.
func DeriveScope(rows []ScopeRow) (Scope, bool) { return deriveScope(rows) }

// roleScopeRules is which tiers each role may hold (Express scope-rules.ts).
// An unknown role is refused, not waved through.
var roleScopeRules = map[string][]Tier{
	"super_admin":      {TierGlobal},
	"identity_admin":   {TierGlobal, TierCountry},
	"finance":          {TierGlobal, TierCountry, TierCity},
	"merchant_ops":     {TierGlobal, TierCountry, TierCity},
	"customer_care":    {TierGlobal, TierCountry, TierCity},
	"courier_ops":      {TierGlobal, TierCountry, TierCity},
	"operations_admin": {TierGlobal, TierCountry, TierCity},
}

// AllowedTiers returns the tiers a role may hold, in rule order; empty for an
// unknown role (Express getAllowedScopesForRole).
func AllowedTiers(role string) []Tier { return slices.Clone(roleScopeRules[role]) }

// HasScopeRule reports whether a rule exists for role.
func HasScopeRule(role string) bool {
	_, ok := roleScopeRules[role]
	return ok
}

func scopeAllowedForRole(role string, t Tier) bool {
	return slices.Contains(roleScopeRules[role], t)
}

// ScopeInvalidReason says why an assignment confers nothing.
type ScopeInvalidReason string

const (
	ScopeNoRole            ScopeInvalidReason = "NO_ROLE"
	ScopeMalformed         ScopeInvalidReason = "MALFORMED_SCOPE"
	ScopeNotAllowedForRole ScopeInvalidReason = "SCOPE_NOT_ALLOWED_FOR_ROLE"
	ScopeCityInactive      ScopeInvalidReason = "SCOPE_CITY_INACTIVE"
	geoStatusActive                           = "ACTIVE"
)

// ResolveScope validates an admin's scope (Express resolveAdminScope):
// well-formed, the role present and allowing that tier, and a CITY scope's
// city still ACTIVE, checked on every request. Never falls back to another
// scope; an invalid one is NoScope with its reason.
func ResolveScope(role string, hasRole bool, rows []ScopeRow) (Scope, ScopeInvalidReason) {
	scope, ok := deriveScope(rows)
	if !ok {
		return NoScope, ScopeMalformed
	}
	if !hasRole {
		return NoScope, ScopeNoRole
	}
	if !scopeAllowedForRole(role, scope.tier) {
		return NoScope, ScopeNotAllowedForRole
	}
	if scope.tier == TierCity && rows[0].CityStatus != geoStatusActive {
		return NoScope, ScopeCityInactive
	}
	return scope, ""
}
