// Package store is Compliance's reads (sqlc queries in store/queries).
package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// Counts are a country's DocumentTypeConfig rows: all, and ACTIVE.
type Counts struct{ Total, Active int }

// Store reads Compliance's tables.
type Store struct{ q *sqlc.Queries }

// New reads through db.
func New(db DB) *Store { return &Store{q: sqlc.New(db)} }

// DocumentTypeCounts counts each country's document types.
func (s *Store) DocumentTypeCounts(ctx context.Context, countryIDs []string) (map[string]Counts, error) {
	out := map[string]Counts{}
	if len(countryIDs) == 0 {
		return out, nil
	}
	rows, err := s.q.DocumentTypeConfigCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.CountryId] = Counts{Total: int(r.Total), Active: int(r.Active)}
	}
	return out, nil
}

// DocumentTypeCountForCity counts the DocumentTypeConfig rows scoped to one
// city (geography slice 11: the ERP's city snapshot).
func (s *Store) DocumentTypeCountForCity(ctx context.Context, cityID string) (int, error) {
	n, err := s.q.DocumentTypeConfigCountForCity(ctx, pgtype.Text{String: cityID, Valid: true})
	return int(n), err
}
