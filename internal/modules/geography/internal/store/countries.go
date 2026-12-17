package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Countries is Geography's reads of Country and City for the country routes,
// and its writes of Country (slice 4, writes.go).
type Countries struct {
	q  *sqlc.Queries
	tx TxDB // nil when db cannot open a transaction (the writes then fail)
}

// NewCountries reads through db, and writes through it when it can open a
// transaction (a pool, or a transaction in tests).
func NewCountries(db DB) *Countries {
	c := &Countries{q: sqlc.New(db)}
	if t, ok := db.(TxDB); ok {
		c.tx = t
	}
	return c
}

// Scope is iam.ScopeArgs, restated so the store does not import IAM.
type Scope struct {
	Global     bool
	CountryIDs []string
	CityIDs    []string
}

// PageQuery is C1's filters and window. Take may be negative (Prisma then
// reads from the end); Skip is never negative here.
type PageQuery struct {
	Status, Search *string
	Scope          Scope
	Skip, Take     int64
}

type (
	CountryRow       = sqlc.CountryPageRow
	CountryDetailRow = sqlc.CountryByRefRow
	CityRow          = sqlc.CountryCitiesRow
	OnboardingRow    = sqlc.OnboardingCountriesRow
)

func text(p *string) pgtype.Text {
	if p == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *p, Valid: true}
}

// Page is C1's rows, in name order, and the total of the filter.
func (c *Countries) Page(ctx context.Context, q PageQuery) ([]CountryRow, int, error) {
	var rows []CountryRow
	var err error
	if q.Take >= 0 {
		rows, err = c.q.CountryPage(ctx, sqlc.CountryPageParams{
			Status: text(q.Status), Search: text(q.Search), ScopeGlobal: q.Scope.Global,
			ScopeCountryIds: q.Scope.CountryIDs, ScopeCityIds: q.Scope.CityIDs, Skip: q.Skip, Take: q.Take,
		})
	} else {
		var back []sqlc.CountryPageFromEndRow
		back, err = c.q.CountryPageFromEnd(ctx, sqlc.CountryPageFromEndParams{
			Status: text(q.Status), Search: text(q.Search), ScopeGlobal: q.Scope.Global,
			ScopeCountryIds: q.Scope.CountryIDs, ScopeCityIds: q.Scope.CityIDs, Skip: q.Skip, Take: -q.Take,
		})
		for i := len(back) - 1; i >= 0; i-- {
			rows = append(rows, CountryRow(back[i]))
		}
	}
	if err != nil {
		return nil, 0, err
	}
	total, err := c.q.CountryCount(ctx, sqlc.CountryCountParams{
		Status: text(q.Status), Search: text(q.Search), ScopeGlobal: q.Scope.Global,
		ScopeCountryIds: q.Scope.CountryIDs, ScopeCityIds: q.Scope.CityIDs,
	})
	return rows, int(total), err
}

// CityCounts are a country's City rows: all, and ACTIVE.
type CityCounts struct{ Total, Active int }

// CityCounts counts each country's cities; a country with none is absent.
func (c *Countries) CityCounts(ctx context.Context, countryIDs []string) (map[string]CityCounts, error) {
	out := map[string]CityCounts{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := c.q.CityCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.CountryId] = CityCounts{Total: int(r.Total), Active: int(r.Active)}
	}
	return out, nil
}

// AuthorizedAreaCounts counts each country's authorized, non-retired
// marketplace areas (the launch checklist, decision 11); a country with none
// is absent.
func (c *Countries) AuthorizedAreaCounts(ctx context.Context, countryIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := c.q.AuthorizedAreaCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.CountryId] = int(r.Total)
	}
	return out, nil
}

// ByRef is one country by id (byID) or slug, inside the scope;
// database.ErrNotFound for unknown and out of scope alike.
func (c *Countries) ByRef(ctx context.Context, ref string, byID bool, s Scope) (CountryDetailRow, error) {
	row, err := c.q.CountryByRef(ctx, sqlc.CountryByRefParams{
		ByID: byID, Ref: ref, ScopeGlobal: s.Global, ScopeCountryIds: s.CountryIDs, ScopeCityIds: s.CityIDs,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, database.ErrNotFound
	}
	return row, err
}

// Cities is a country's cities in name order; onlyCityIDs narrows them when
// not empty.
func (c *Countries) Cities(ctx context.Context, countryID string, onlyCityIDs []string) ([]CityRow, error) {
	if onlyCityIDs == nil {
		onlyCityIDs = []string{}
	}
	return c.q.CountryCities(ctx, sqlc.CountryCitiesParams{CountryID: countryID, OnlyCityIds: onlyCityIDs})
}

// Onboarding is P7's rows: the ACTIVE countries among countryIDs, by name.
func (c *Countries) Onboarding(ctx context.Context, countryIDs []string) ([]OnboardingRow, error) {
	if len(countryIDs) == 0 {
		return nil, nil
	}
	return c.q.OnboardingCountries(ctx, countryIDs)
}
