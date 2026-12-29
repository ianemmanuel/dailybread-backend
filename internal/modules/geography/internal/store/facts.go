package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
)

// ErrNoCountry: no such country.
var ErrNoCountry = errors.New("geography: no such country")

// CountryFacts are what other modules' rules depend on.
type CountryFacts struct {
	ID, Name, Slug string
	// Timezone is the country's first one (UTC when it names none): the day a
	// document or an inspection ends. An outlet's own clock is its
	// MarketplaceArea's.
	Timezone string
	// InspectionPolicy says which outlets need an inspection: NONE,
	// MEAL_PLAN_ONLY or ALL.
	InspectionPolicy string
	// Currency is what the country prices in; its Code is "" when Finance has
	// not configured it, and then nothing there can be priced.
	Currency Currency
}

// Currency is a country's money: MinorUnitDigits is the scale of every amount
// (0 for UGX, 2 for KES, 3 for KWD), never assumed.
type Currency struct {
	Code, Symbol    string
	MinorUnitDigits int
}

// CountryFactsOf reads one country.
func CountryFactsOf(ctx context.Context, db DB, id string) (CountryFacts, error) {
	r, err := sqlc.New(db).CountryFacts(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CountryFacts{}, ErrNoCountry
	}
	return CountryFacts{ID: r.ID, Name: r.Name, Slug: r.Slug, Timezone: r.Timezone, InspectionPolicy: r.InspectionPolicy,
		Currency: Currency{Code: r.CurrencyCode.String, Symbol: r.CurrencySymbol, MinorUnitDigits: int(r.CurrencyDigits.Int32)}}, err
}

// CountryIDBySlug resolves a slug.
func CountryIDBySlug(ctx context.Context, db DB, slug string) (string, error) {
	id, err := sqlc.New(db).CountryIDOfSlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoCountry
	}
	return id, err
}

// CountryNames names countries; an unknown one is absent.
func CountryNames(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).CountryNamesByID(ctx, ids)
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// CityNames names cities; an unknown one is absent.
func CityNames(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).CityNamesByID(ctx, ids)
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// CityInCountry reports whether the city is one of the country's.
func CityInCountry(ctx context.Context, db DB, cityID, countryID string) (bool, error) {
	return sqlc.New(db).CityIsInCountry(ctx, sqlc.CityIsInCountryParams{CityID: cityID, CountryID: countryID})
}

// CustomerCountries are the ids of the countries open to customers.
func CustomerCountries(ctx context.Context, db DB) ([]string, error) {
	return sqlc.New(db).CustomerCountries(ctx)
}
