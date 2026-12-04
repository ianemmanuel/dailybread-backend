// Package store is Meals' reads (sqlc queries in store/queries).
package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/meals/internal/store/sqlc"
)

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// Flags answers the admin sidebar's flagged-dish dot.
type Flags struct{ q *sqlc.Queries }

// NewFlags reads through db.
func NewFlags(db DB) *Flags { return &Flags{q: sqlc.New(db)} }

// HasFlaggedMeals: a live dish awaiting a verdict, of a live merchant in one
// of countryIDs (hasFlaggedMealsForCountries).
func (f *Flags) HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	return f.q.HasFlaggedDish(ctx, countryIDs)
}
