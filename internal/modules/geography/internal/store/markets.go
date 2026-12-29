package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Markets reads the markets customers browse (slice 10, queries/markets.sql).
// Never cached: a market switched off must disappear when it is.
type Markets struct{ q *sqlc.Queries }

// NewMarkets reads through db.
func NewMarkets(db DB) *Markets { return &Markets{q: sqlc.New(db)} }

// MarketCountry is the country a market belongs to.
type MarketCountry struct{ ID, Name, Slug, Code string }

// Market is a listed MarketplaceArea as customers see it: its public name,
// never its operations name.
type Market struct {
	ID, PublicName, Slug, Timezone string
	Country                        MarketCountry
}

// Viewport is where to point a map at a market.
type Viewport struct {
	CenterLatitude, CenterLongitude float64
	North, South, East, West        float64
}

// MarketDetail is one market with its viewport and the public names of the
// zones it operates in.
type MarketDetail struct {
	Market
	Viewport  Viewport
	ZoneNames []string
}

// Listed returns every listed market, by country name then id.
func (m *Markets) Listed(ctx context.Context) ([]Market, error) {
	rows, err := m.q.ListedMarkets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Market, len(rows))
	for i, r := range rows {
		out[i] = Market{ID: r.ID, PublicName: r.PublicName, Slug: r.Slug, Timezone: r.Timezone,
			Country: MarketCountry{ID: r.CountryId, Name: r.CountryName, Slug: r.CountrySlug, Code: r.CountryCode}}
	}
	return out, nil
}

// BySlug returns the listed market with this slug; database.ErrNotFound when
// there is none (unknown, draft, retired, or its country is not open).
func (m *Markets) BySlug(ctx context.Context, slug string) (MarketDetail, error) {
	r, err := m.q.ListedMarketBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return MarketDetail{}, database.ErrNotFound
	}
	if err != nil {
		return MarketDetail{}, err
	}
	names, err := m.q.MarketZoneNames(ctx, r.ID)
	if err != nil {
		return MarketDetail{}, err
	}
	return MarketDetail{
		Market: Market{ID: r.ID, PublicName: r.PublicName, Slug: r.Slug, Timezone: r.Timezone,
			Country: MarketCountry{ID: r.CountryId, Name: r.CountryName, Slug: r.CountrySlug, Code: r.CountryCode}},
		Viewport: Viewport{CenterLatitude: r.CenterLatitude, CenterLongitude: r.CenterLongitude,
			North: r.North, South: r.South, East: r.East, West: r.West},
		ZoneNames: names,
	}, nil
}

// MarketBySlug is BySlug on a caller's connection; false when there is none.
func MarketBySlug(ctx context.Context, db DB, slug string) (Market, bool, error) {
	d, err := NewMarkets(db).BySlug(ctx, slug)
	if errors.Is(err, database.ErrNotFound) {
		return Market{}, false, nil
	}
	return d.Market, err == nil, err
}
