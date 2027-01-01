// Package store is the Customer module's database access. A change and its
// AuditLog row commit together. Who writes which column of "ConsumerAccount" is in
// docs/table-ownership.md.
package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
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

// Store reads and writes customers' accounts.
type Store struct {
	DB TxDB
	Q  *sqlc.Queries
}

// New returns the store over db.
func New(db TxDB) *Store { return &Store{db, sqlc.New(db)} }

// Tx is one write.
type Tx struct {
	*sqlc.Queries
	// DB is the transaction itself, for what other modules answer in it.
	DB pgx.Tx
}

// Write runs fn in one transaction.
func (s *Store) Write(ctx context.Context, fn func(Tx) error) error {
	return database.WithTx(ctx, s.DB, func(tx pgx.Tx) error { return fn(Tx{sqlc.New(tx), tx}) })
}

// What an audit row is about. An address's and a market's are not in the account's
// history, which an admin of one market reads: they would tell of the others.
const (
	EntityAccount = "ConsumerAccount"
	EntityAddress = "ConsumerAddress"
	EntityMarket  = "ConsumerMarket"
)

// Audit is one AuditLog row about a customer. At most one of AdminID and
// CustomerID acted; neither is the system.
type Audit struct {
	// About is the id of an Entity, which is the account unless it says otherwise.
	Action, About, Entity string
	AdminID, CustomerID   string
	Changes, Metadata     any
}

// Record writes a in the transaction. Never put an email, a phone number or a
// name in it, nor anything of an address but its market: the log outlives what a customer may ask to have removed.
func (t Tx) Record(ctx context.Context, a Audit) error {
	changes, err := document(a.Changes)
	if err != nil {
		return err
	}
	metadata, err := document(a.Metadata)
	if err != nil {
		return err
	}
	if a.Entity == "" {
		a.Entity = EntityAccount
	}
	return t.InsertAudit(ctx, sqlc.InsertAuditParams{Action: a.Action, EntityType: a.Entity, EntityID: Text(a.About), AdminUserID: Text(a.AdminID),
		ConsumerAccountID: Text(a.CustomerID), Changes: changes, Metadata: metadata})
}

func document(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

// Text is a nullable text: "" is NULL.
func Text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

// Ptr is a nullable text as the apps read it.
func Ptr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// Time is a nullable timestamp as the apps read it.
func Time(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}
