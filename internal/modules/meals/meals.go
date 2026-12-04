// Package meals is Meals (dishes and listings, and their moderation). In 8D it
// is a skeleton holding the one read the admin session needs (Go ADR-0002
// §3.1). Read-only: Express writes these tables.
package meals

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/meals/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Module is Meals as the app sees it.
type Module struct{ q *sqlc.Queries }

// New returns the module over db (a pool, or a transaction in tests).
func New(db sqlc.DBTX) *Module { return &Module{q: sqlc.New(db)} }

// Name implements app.Module.
func (*Module) Name() string { return "meals" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// HasFlaggedMeals implements iam.MealNavFlags.
func (m *Module) HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	return m.q.HasFlaggedDish(ctx, countryIDs)
}

var _ iam.MealNavFlags = (*Module)(nil)
