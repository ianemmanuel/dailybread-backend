// Package tax is how a country taxes what is sold there. In Go it is only the
// evaluation, which prices, quotes and the merchant's own previews share: what an
// amount contains, or what is added to it. Setting rates and categories is still
// the Express backend's tax module, the only writer of the tables
// (docs/table-ownership.md). What is owed and remitted is Finance's.
//
// This root package is the module's contract only (Go ADR-0001 rule 1).
package tax

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax/internal/rates"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax/internal/store"
)

type (
	// DB is a caller's connection.
	DB = store.DB
	// Profile is how a country taxes what is sold.
	Profile = store.Profile
	// Rate is what a category is taxed at.
	Rate = store.Rate
	// Breakdown is an amount with its tax: net and tax add up to gross exactly.
	Breakdown = rates.Breakdown
)

// Module is Tax as the app sees it. It has no routes.
type Module struct{}

// New returns the module.
func New() *Module { return &Module{} }

// Profile reads how a country taxes. Read on db.
func (*Module) Profile(ctx context.Context, db DB, countryID string) (Profile, error) {
	return store.Of(ctx, db, countryID)
}

// Compute reads a listed amount: included says that it contains the tax already.
func Compute(amountMinor, rateBps int, included bool) Breakdown {
	return rates.Compute(amountMinor, rateBps, included)
}

// RateLabel writes a rate: "7.5%".
func RateLabel(rateBps int) string { return rates.Label(rateBps) }
