// Package meals is Meals (dishes and listings, and their moderation). It is a
// skeleton holding reads: the admin session's flagged-dish dot (Go ADR-0002
// §3.1), and what Merchant Management asks about an outlet: its sellable
// listings (merchant PLAN 4.3) and their cuisines. Read-only: Express writes these tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/store.
package meals

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/meals/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Module is Meals as the app sees it.
type Module struct{ flags *store.Flags }

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB) *Module { return &Module{flags: store.NewFlags(db)} }

// Name implements app.Module.
func (*Module) Name() string { return "meals" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// HasFlaggedMeals implements iam.MealNavFlags.
func (m *Module) HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error) {
	return m.flags.HasFlaggedMeals(ctx, countryIDs)
}

// DB is a caller's connection.
type DB = store.DB

// SellableListings counts the listings a customer could be shown at each
// outlet, by outlet id (merchant PLAN 4.3); one with none is absent. A dish
// sold out for today still counts, and every listing has a price. Read on db.
func (*Module) SellableListings(ctx context.Context, db DB, outletIDs []string) (map[string]int, error) {
	return store.SellableListings(ctx, db, outletIDs)
}

// OutletCuisines are the ids of the cuisines of the dishes each outlet lists,
// by outlet id. Read on db.
func (*Module) OutletCuisines(ctx context.Context, db DB, outletIDs []string) (map[string][]string, error) {
	return store.OutletCuisines(ctx, db, outletIDs)
}

var _ iam.MealNavFlags = (*Module)(nil)
