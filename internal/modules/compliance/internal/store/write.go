package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TxDB is a pool or a transaction: what compliance writes run through (a
// nested call becomes a savepoint).
type TxDB interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ErrStale: the row changed after the request read it (a conditional UPDATE
// matched no row).
var ErrStale = errors.New("compliance: changed since it was read")

// Dispatcher delivers an enqueued outbox message right after its commit
// (*outbox.Outbox). A failed delivery stays pending for the worker.
type Dispatcher interface {
	Dispatch(ctx context.Context, id string) (outbox.Outcome, error)
}

// Store is the compliance module's database access: reads through Q, and
// every write through Write.
type Store struct {
	db  TxDB
	Q   *sqlc.Queries
	out Dispatcher // nil: messages wait for the outbox worker
}

// New returns the store over db; out dispatches after commit (nil: none).
func New(db TxDB, out Dispatcher) *Store { return &Store{db: db, Q: sqlc.New(db), out: out} }

// PgTx is a caller's own transaction, as another module hands it over.
type PgTx = pgx.Tx

// Join wraps a caller's own transaction (an approval's), for the changes that
// must commit with it: its messages wait for the outbox worker.
func Join(tx pgx.Tx) *Tx { return &Tx{Tx: tx, Q: sqlc.New(tx)} }

// Tx is one write's transaction: the domain change, its AuditLog row and
// its outbox message commit or roll back together.
type Tx struct {
	Tx pgx.Tx
	Q  *sqlc.Queries
	// sent are the outbox messages enqueued, dispatched after commit.
	sent []string
}

// Write runs fn in one transaction: the domain change, its AuditLog row and
// its outbox messages commit or roll back together. After the commit each
// message is dispatched; a failed delivery stays pending for the worker and
// the write stands.
func (s *Store) Write(ctx context.Context, fn func(tx *Tx) error) error {
	var sent []string
	err := database.WithTx(ctx, s.db, func(tx pgx.Tx) error {
		t := &Tx{Tx: tx, Q: sqlc.New(tx)}
		if err := fn(t); err != nil {
			return err
		}
		sent = t.sent
		return nil
	})
	if err != nil || s.out == nil {
		return err
	}
	for _, id := range sent {
		if _, derr := s.out.Dispatch(context.WithoutCancel(ctx), id); derr != nil {
			logger.FromContext(ctx).Warn("compliance event not delivered yet; the outbox will retry",
				"outboxId", id, "err", derr.Error())
		}
	}
	return nil
}

// Actor is who made a write: an admin, a merchant user, or neither (a
// system action). At most one is set (CHECK "AuditLog_one_actor_check").
type Actor struct {
	AdminID        string
	MerchantUserID string
}

// Admin is an admin actor.
func Admin(id string) Actor { return Actor{AdminID: id} }

// MerchantUser is a merchant-user actor.
func MerchantUser(id string) Actor { return Actor{MerchantUserID: id} }

// System is no actor: a scheduled job, or a rule applied by time alone.
var System = Actor{}

// Audit is the write's AuditLog row. changes and metadata are JSON values;
// nil leaves the column NULL.
func (t *Tx) Audit(ctx context.Context, actor Actor, action, entityType, entityID string, changes, metadata any, at time.Time) error {
	c, err := encode(changes)
	if err != nil {
		return err
	}
	m, err := encode(metadata)
	if err != nil {
		return err
	}
	return t.Q.InsertAudit(ctx, sqlc.InsertAuditParams{
		AdminUserID:    Text(actor.AdminID),
		MerchantUserID: Text(actor.MerchantUserID),
		Action:         action,
		EntityType:     entityType,
		EntityID:       pgtype.Text{String: entityID, Valid: true},
		Changes:        c,
		Metadata:       m,
		CreatedAt:      TS(at),
	})
}

// Enqueue records an outbox message in the write's transaction.
func (t *Tx) Enqueue(ctx context.Context, topic, key string, payload any) error {
	id, err := outbox.Enqueue(ctx, t.Tx, outbox.Message{Topic: topic, Key: key, Payload: payload})
	if err != nil {
		return err
	}
	t.sent = append(t.sent, id)
	return nil
}

func encode(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

// Int is a nullable integer.
func Int(p *int) pgtype.Int4 {
	if p == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*p), Valid: true} //nolint:gosec // small counts
}

// Time reads a nullable timestamp.
func Time(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// Ptr reads a nullable text.
func Ptr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// Text is a nullable text: "" is NULL.
func Text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

// TextPtr is a nullable text from a pointer: nil is NULL.
func TextPtr(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

// TS is a timestamp at t (UTC, as every TIMESTAMP(3) column). It is cut to the
// millisecond here because Postgres would round it, and an instant rounded up
// is later than the "now" it is then compared with.
func TS(t time.Time) pgtype.Timestamp {
	return pgtype.Timestamp{Time: t.UTC().Truncate(time.Millisecond), Valid: true}
}

// TSPtr is a nullable timestamp: nil is NULL.
func TSPtr(t *time.Time) pgtype.Timestamp {
	if t == nil {
		return pgtype.Timestamp{}
	}
	return TS(*t)
}

// Stale turns a conditional write that matched nothing into ErrStale.
func Stale(n int64, err error) error {
	if err == nil && n == 0 {
		return ErrStale
	}
	return err
}

// DB is the store's own handle, for a contract that reads through a caller's connection.
func (s *Store) DB() DB { return s.db }

// DB is what the read-only stores read through: a pool, a connection or a
// transaction.
type DB = sqlc.DBTX
