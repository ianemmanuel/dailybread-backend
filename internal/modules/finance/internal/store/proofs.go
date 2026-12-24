package store

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/store/sqlc"
)

// PayoutProofsOfTypes counts the payout proofs of each document type, read on
// db. A type without any is absent.
func PayoutProofsOfTypes(ctx context.Context, db DB, documentTypeIDs []string) (map[string]int, error) {
	rows, err := sqlc.New(db).PayoutProofsOfTypes(ctx, documentTypeIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.DocumentTypeId] = int(r.Proofs)
	}
	return out, nil
}
