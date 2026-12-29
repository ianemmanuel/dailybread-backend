package taxonomy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// Approved is whether a country's allergen list stands approved: an open review.
func Approved(ctx context.Context, db store.DB, countryID string) (bool, error) {
	_, err := sqlc.New(db).OpenAllergenReview(ctx, countryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Hold is Approved under the lock a change of the list takes, so that in a
// transaction the answer holds until the end of it.
func Hold(ctx context.Context, tx store.DB, countryID string) (bool, error) {
	if err := sqlc.New(tx).LockCountryAllergens(ctx, countryID); err != nil {
		return false, err
	}
	return Approved(ctx, tx, countryID)
}
