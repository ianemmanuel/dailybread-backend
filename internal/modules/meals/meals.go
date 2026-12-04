// Package meals is Meals (dishes and listings, and their moderation). In 8D it
// is a skeleton holding the one read the admin session needs (Go ADR-0002
// §3.1). Read-only: Express writes these tables.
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

var _ iam.MealNavFlags = (*Module)(nil)
