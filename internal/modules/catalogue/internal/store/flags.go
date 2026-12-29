package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// Flags answers the admin sidebar's menu dot.
type Flags struct{ q *sqlc.Queries }

// NewFlags reads through db.
func NewFlags(db DB) *Flags { return &Flags{q: sqlc.New(db)} }

// HasFlaggedMeals: an item, a group, an add-on or a label awaits a verdict, of a live
// merchant in one of countryIDs.
func (f *Flags) HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	return f.q.HasFlagged(ctx, countryIDs)
}
