package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Outlets are the reads Geography needs from Merchant Management's merchants
// and outlets (geography slice 9): a merchant's registration country, and
// outlet points. Merchant Management owns both; Geography only evaluates them.
type Outlets struct{ q *sqlc.Queries }

// NewOutlets reads through db.
func NewOutlets(db DB) *Outlets { return &Outlets{q: sqlc.New(db)} }

// OutletLocation is one outlet that is not deleted, with its point and the
// names an administrator recognises it by.
type OutletLocation struct {
	ID, Name, MerchantID, MerchantName, CountryID, CityID string
	Latitude, Longitude                                   float64
}

// MerchantCountry is the merchant's registration country
// (MerchantAccount.countryId); database.ErrNotFound when there is no account.
func (o *Outlets) MerchantCountry(ctx context.Context, merchantID string) (string, error) {
	id, err := o.q.MerchantCountry(ctx, merchantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", database.ErrNotFound
	}
	return id, err
}

// Locations lists the outlets of merchants registered in the countries.
func (o *Outlets) Locations(ctx context.Context, countryIDs []string) ([]OutletLocation, error) {
	out := []OutletLocation{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := o.q.OutletLocations(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, OutletLocation{ID: r.ID, Name: r.Name, MerchantID: r.MerchantId, MerchantName: r.MerchantName,
			CountryID: r.CountryId, CityID: r.CityId, Latitude: r.Latitude, Longitude: r.Longitude})
	}
	return out, nil
}
