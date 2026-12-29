// Package store reads the tax tables. It writes none of them: tax is still set
// by the Express backend's tax module (docs/table-ownership.md).
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax/internal/store/sqlc"
)

// DB is a caller's connection.
type DB = sqlc.DBTX

// Rate is what a category is taxed at in a country.
type Rate struct {
	CategoryID, Name, Description string
	Bps                           int
	Standard                      bool
	Offered                       bool // the category is still one an item can be put in
}

// Profile is how a country taxes what is sold.
type Profile struct {
	PricesIncludeTax bool
	Name             string // "VAT"; "" while nobody named it
	RemittedBy       string // MERCHANT or PLATFORM
	Rates            []Rate
}

// Of reads a country's profile. One that was never set up has no rates, and
// prices that contain the tax: the tables' own default.
func Of(ctx context.Context, db DB, countryID string) (Profile, error) {
	q, out := sqlc.New(db), Profile{PricesIncludeTax: true, RemittedBy: "MERCHANT", Rates: []Rate{}}
	c, err := q.TaxConfig(ctx, countryID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if err == nil {
		out.PricesIncludeTax, out.Name, out.RemittedBy = c.PricesIncludeTax, c.TaxName, c.TaxRemittedBy
	}
	rows, err := q.TaxRates(ctx, countryID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Rates = append(out.Rates, Rate{r.TaxCategoryId, r.Name, r.Description, int(r.RateBps), r.IsStandard, r.Offered})
	}
	return out, nil
}

// Standard is the country's standard rate; nil while none is set.
func (p Profile) Standard() *int {
	for _, r := range p.Rates {
		if r.Standard {
			return &r.Bps
		}
	}
	return nil
}

// Resolve is what an item is taxed at: its category's rate, else the standard
// one. nil while the country has neither, which is "not known" and never zero.
func (p Profile) Resolve(categoryID string) *int {
	for _, r := range p.Rates {
		if categoryID != "" && r.CategoryID == categoryID {
			return &r.Bps
		}
	}
	return p.Standard()
}

// Label is what the country calls it.
func (p Profile) Label() string {
	if p.Name == "" {
		return "Tax"
	}
	return p.Name
}
