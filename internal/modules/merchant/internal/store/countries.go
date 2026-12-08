package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// Countries are the reads Geography's country routes need from Merchant
// Management's tables.
type Countries struct{ q *sqlc.Queries }

// NewCountries reads through db.
func NewCountries(db DB) *Countries { return &Countries{q: sqlc.New(db)} }

// TypeLinkCounts are a country's MerchantTypeCountry rows: all, and ACTIVE.
type TypeLinkCounts struct{ Total, Active int }

// AccountCounts counts every MerchantAccount row per country.
func (c *Countries) AccountCounts(ctx context.Context, countryIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := c.q.MerchantAccountCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.CountryId] = int(r.Count)
	}
	return out, nil
}

// TypeLinkCounts counts each country's merchant-type links.
func (c *Countries) TypeLinkCounts(ctx context.Context, countryIDs []string) (map[string]TypeLinkCounts, error) {
	out := map[string]TypeLinkCounts{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := c.q.MerchantTypeLinkCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.CountryId] = TypeLinkCounts{Total: int(r.Total), Active: int(r.Active)}
	}
	return out, nil
}

// OfferingMerchantTypes lists the countries a merchant can apply under: at
// least one ACTIVE link to an ACTIVE, undeleted merchant type.
func (c *Countries) OfferingMerchantTypes(ctx context.Context) ([]string, error) {
	ids, err := c.q.CountriesOfferingMerchantTypes(ctx)
	if ids == nil {
		ids = []string{}
	}
	return ids, err
}

// ActiveAccountCount counts a country's ACTIVE, undeleted merchant accounts.
func (c *Countries) ActiveAccountCount(ctx context.Context, countryID string) (int, error) {
	n, err := c.q.ActiveMerchantAccountCount(ctx, countryID)
	return int(n), err
}
