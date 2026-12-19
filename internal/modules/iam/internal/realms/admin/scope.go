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
	TierMarket  Tier = "MARKET"
	// TierNone is an invalid assignment's tier (NoScope). It is never stored
	// and no rule lists it, so a gate on "COUNTRY or wider" — and every gate
	// written as an allowlist of tiers — refuses it.
	TierNone Tier = "NONE"
)

// Scope is an admin's single geographic scope (ADR-0002 §2.4, amended in
// geography slice 13): GLOBAL, one country, or one market (a MarketplaceArea)
// whose country is the area's own. Every Go module filters admin data through
// it; nothing outside IAM reads its ids to build its own rule.
//
// A MARKET scope is NOT a country scope: CountryIDs and Args carry no country
// for it, so a rule written for COUNTRY never reaches a market admin. Its
// country is MarketCountryID, for the few rules that need the country a
// market belongs to (escalation, labels), never as access.
type Scope struct {
	tier          Tier
	countryIDs    []string
	areaIDs       []string
	marketCountry string
}

// NoScope is what an invalid assignment resolves to: nothing at all.
var NoScope = Scope{tier: TierNone}

// GlobalScope reaches everything.
var GlobalScope = Scope{tier: TierGlobal}

// CountryScope is one country.
func CountryScope(countryID string) Scope {
	return Scope{tier: TierCountry, countryIDs: []string{countryID}}
}

// MarketScope is one marketplace area; countryID must be the area's own.
func MarketScope(areaID, countryID string) Scope {
	return Scope{tier: TierMarket, areaIDs: []string{areaID}, marketCountry: countryID}
}

// Tier returns the scope's tier.
func (s Scope) Tier() Tier { return s.tier }

// IsGlobal reports whether the scope is GLOBAL.
func (s Scope) IsGlobal() bool { return s.tier == TierGlobal }

// IsCountryWide reports whether the scope reaches whole countries: GLOBAL or
// COUNTRY. Country-level records (merchant accounts, catalogs, counts) need
// it; a MARKET scope never has it.
func (s Scope) IsCountryWide() bool { return s.tier == TierGlobal || s.tier == TierCountry }

// CountryIDs returns a COUNTRY scope's country; empty for every other tier,
// a MARKET scope included. To decide access use Covers or Filter.
func (s Scope) CountryIDs() []string { return slices.Clone(s.countryIDs) }

// MarketplaceAreaIDs returns a MARKET scope's area.
func (s Scope) MarketplaceAreaIDs() []string { return slices.Clone(s.areaIDs) }

// MarketCountryID is a MARKET scope's area's country; "" for every other tier.
// It labels and routes; it never grants country-wide access.
func (s Scope) MarketCountryID() string { return s.marketCountry }

// Covers reports whether a record in countryID (and marketplace area areaID,
// when the record has one) is inside the scope. A MARKET scope covers only
// records of its area: a record with no area ("" — a merchant account, a
// country setting) is outside it. That is deliberate; country-wide data is a
// COUNTRY admin's (decision 4 of slice 13).
func (s Scope) Covers(countryID, areaID string) bool {
	switch s.tier {
	case TierGlobal:
		return true
	case TierCountry:
		return countryID != "" && slices.Contains(s.countryIDs, countryID)
	case TierMarket:
		return areaID != "" && slices.Contains(s.areaIDs, areaID)
	}
	return false
}

// Filter returns a SQL boolean expression restricting rows to the scope, and
// its argument, numbered $arg. countryCol and areaCol are trusted column
// expressions (never user input); pass areaCol "" for a table with no area, so
// a MARKET scope matches nothing there (the same rule as Covers).
//
//	cond, args := scope.Filter(`z."countryId"`, `z."marketplaceAreaId"`, 2)
//	sql := `SELECT … WHERE z.id = $1 AND ` + cond
func (s Scope) Filter(countryCol, areaCol string, arg int) (string, []any) {
	switch {
	case s.tier == TierGlobal:
		return "TRUE", nil
	case s.tier == TierCountry && len(s.countryIDs) > 0:
		return fmt.Sprintf("%s = ANY($%d::text[])", countryCol, arg), []any{s.countryIDs}
	case s.tier == TierMarket && len(s.areaIDs) > 0 && areaCol != "":
		return fmt.Sprintf("%s = ANY($%d::text[])", areaCol, arg), []any{s.areaIDs}
	}
	return "FALSE", nil
}

// ScopeArgs are a scope as plain query parameters, for static (sqlc) queries:
//
//	AND (sqlc.arg(scope_global)::boolean
//	     OR "countryId"         = ANY(sqlc.arg(scope_country_ids)::text[])   -- empty unless COUNTRY
//	     OR "marketplaceAreaId" = ANY(sqlc.arg(scope_area_ids)::text[]))     -- empty unless MARKET
//
// CountryIDs is empty for a MARKET scope, so the country branch never widens a
// market admin; a table with no area simply omits the third line.
type ScopeArgs struct {
	Global             bool
	CountryIDs         []string
	MarketplaceAreaIDs []string
}

// Args returns the scope as ScopeArgs.
func (s Scope) Args() ScopeArgs {
	a := ScopeArgs{Global: s.tier == TierGlobal, CountryIDs: []string{}, MarketplaceAreaIDs: []string{}}
	switch s.tier {
	case TierCountry:
		a.CountryIDs = slices.Clone(s.countryIDs)
	case TierMarket:
		a.MarketplaceAreaIDs = slices.Clone(s.areaIDs)
	}
	return a
}

// ScopeRow is one stored AdminUserScope row, with its area's own country and
// current lifecycle when it names an area ("" / false for SQL NULL).
type ScopeRow struct {
	ID                string // AdminUserScope.id (shown by the admin session)
	ScopeType         string
	CountryID         string
	MarketplaceAreaID string
	AreaCountryID     string // MarketplaceArea.countryId; "" when not loaded
	AreaAuthorized    bool   // MarketplaceArea.authorizedAt IS NOT NULL
	AreaRetired       bool   // MarketplaceArea.retiredAt IS NOT NULL
}

// deriveScope is the single-scope rule: exactly one well-formed row, else
// NoScope. A MARKET row's country is the area's, read from the area; the
// stored column must agree (the composite foreign key guarantees it).
func deriveScope(rows []ScopeRow) (Scope, bool) {
	if len(rows) != 1 {
		return NoScope, false
	}
	r := rows[0]
	switch {
	case r.ScopeType == string(TierGlobal) && r.CountryID == "" && r.MarketplaceAreaID == "":
		return GlobalScope, true
	case r.ScopeType == string(TierCountry) && r.CountryID != "" && r.MarketplaceAreaID == "":
		return CountryScope(r.CountryID), true
	case r.ScopeType == string(TierMarket) && r.MarketplaceAreaID != "" && r.AreaCountryID != "" && r.CountryID == r.AreaCountryID:
		return MarketScope(r.MarketplaceAreaID, r.AreaCountryID), true
	}
	return NoScope, false
}

// DeriveScope is the single-scope rule alone, without the role and area-state
// checks of ResolveScope: how a TARGET's stored scope is read, so a broken
// assignment stays reachable for repair.
func DeriveScope(rows []ScopeRow) (Scope, bool) { return deriveScope(rows) }

// roleScopeRules is which tiers each role may hold (Express scope-rules.ts).
// An unknown role is refused, not waved through.
var roleScopeRules = map[string][]Tier{
	"super_admin":      {TierGlobal},
	"identity_admin":   {TierGlobal, TierCountry},
	"finance":          {TierGlobal, TierCountry, TierMarket},
	"merchant_ops":     {TierGlobal, TierCountry, TierMarket},
	"customer_care":    {TierGlobal, TierCountry, TierMarket},
	"courier_ops":      {TierGlobal, TierCountry, TierMarket},
	"operations_admin": {TierGlobal, TierCountry, TierMarket},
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
	ScopeMarketInactive    ScopeInvalidReason = "SCOPE_MARKET_INACTIVE"
)

// ResolveScope validates an admin's scope (Express resolveAdminScope):
// well-formed, the role present and allowing that tier, and a MARKET scope's
// area authorized and not retired, checked on every request. Never falls back to another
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
	if scope.tier == TierMarket && (!rows[0].AreaAuthorized || rows[0].AreaRetired) {
		return NoScope, ScopeMarketInactive
	}
	return scope, ""
}
