// Package store is the reasons' database access, and the sole writer of
// "AdminActionReason" (docs/table-ownership.md). A change and its AuditLog row
// commit together.
package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

type (
	// DB is a caller's connection.
	DB = sqlc.DBTX
	// TxDB is a pool, or a transaction in tests.
	TxDB interface {
		DB
		Begin(ctx context.Context) (pgx.Tx, error)
	}
)

// Store reads and writes the library.
type Store struct {
	DB TxDB
	Q  *sqlc.Queries
}

// New returns the store over db.
func New(db TxDB) *Store { return &Store{db, sqlc.New(db)} }

// Tx is one write.
type Tx struct{ *sqlc.Queries }

// Write runs fn in one transaction.
func (s *Store) Write(ctx context.Context, fn func(Tx) error) error {
	return database.WithTx(ctx, s.DB, func(tx pgx.Tx) error { return fn(Tx{sqlc.New(tx)}) })
}

// Audit records what an admin did to a reason, in the write's transaction.
func (t Tx) Audit(ctx context.Context, adminID, action, id string, changes any, at time.Time) error {
	b, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	return t.InsertAudit(ctx, sqlc.InsertAuditParams{AdminUserID: Text(adminID), Action: action, EntityID: Text(id), Changes: b, CreatedAt: TS(at)})
}

// Text is a nullable text: "" is NULL.
func Text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

// TS is a timestamp at the precision the columns keep.
func TS(t time.Time) pgtype.Timestamp {
	return pgtype.Timestamp{Time: t.UTC().Truncate(time.Millisecond), Valid: true}
}
