// Package promotions is a merchant's offers. In Go it is only their evaluation:
// which offer applies at an outlet now, which one wins, and what it takes off.
// Every price a customer or a merchant is shown asks it, so there is one answer.
// Making, pausing and suspending offers is still the Express backend's, the only
// writer of the tables (docs/table-ownership.md). Who pays for an offer is
// Finance's.
//
// This root package is the module's contract only (Go ADR-0001 rule 1).
package promotions

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions/internal/offers"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions/internal/store"
)

type (
	// DB is a caller's connection.
	DB = store.DB
	// Offer is one, with what it targets and when it holds.
	Offer = offers.Offer
	// Saving is an offer and what it takes off.
	Saving = offers.Saving
	// Money is how a country writes an amount in a label.
	Money = offers.Money
)

// The kinds of offer: a percentage off items, or an amount off the order.
const (
	Percentage     = offers.Percentage
	AmountOffOrder = offers.AmountOffOrder
)

// Module is Promotions as the app sees it. It has no routes.
type Module struct{}

// New returns the module.
func New() *Module { return &Module{} }

// Offers are the offers of merchants in whatever state, by merchant, the earliest
// first. Read on db.
func (*Module) Offers(ctx context.Context, db DB, merchantIDs []string) (map[string][]Offer, error) {
	return store.Of(ctx, db, merchantIDs)
}

// BestOnItem is the offer that takes most off an amount of an item, among those
// that apply; nil when none does. Offers never stack.
func BestOnItem(applying []Offer, itemID string, amountMinor int) *Saving {
	return offers.BestOnItem(applying, itemID, amountMinor)
}

// BestOnOrder is the offer that takes most off a basket.
func BestOnOrder(applying []Offer, subtotalMinor int) *Saving {
	return offers.BestOnOrder(applying, subtotalMinor)
}

// Apportion spreads a basket's offer over its lines, to the last minor unit.
func Apportion(lines []int, discountMinor int) []int { return offers.Apportion(lines, discountMinor) }
