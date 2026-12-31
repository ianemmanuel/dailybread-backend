// Package store is IAM's realm-agnostic Postgres access: the Clerk webhook
// inbox, system AuditLog entries and the helpers every realm's writes share.
// IAM's sqlc package (one per module, Go ADR-0001 rule 8) is store/sqlc,
// generated from store/queries, where each realm's statements are its own
// file; only that realm's package calls them.
package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// DB is what IAM reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// PgTx is another module's own transaction, as it hands it over for a read
// that must not take a second connection.
type PgTx = pgx.Tx

// TxDB is a pool or a transaction: anything that can also open a (nested)
// transaction. Statements that may fail on a constraint run in their own
// savepoint, so a caller's transaction survives the failure.
type TxDB interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ErrEmailTaken: another live principal of the realm holds the email
// (the partial index <Table>_email_active_key).
var ErrEmailTaken = errors.New("email belongs to another live principal")

// Savepoint runs fn in its own (nested) transaction, mapping a violation of a
// <Table>_email_active_key index to ErrEmailTaken.
func Savepoint(ctx context.Context, db TxDB, fn func(q *sqlc.Queries) error) error {
	return SavepointTx(ctx, db, func(tx pgx.Tx) error { return fn(sqlc.New(tx)) })
}

// SavepointTx is Savepoint for a change that another module takes part in.
func SavepointTx(ctx context.Context, db TxDB, fn func(tx pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, db, fn)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && strings.HasSuffix(pg.ConstraintName, "_email_active_key") {
		return ErrEmailTaken
	}
	return err
}

// InsertSystemAudit appends a system AuditLog entry (no admin acted; the
// seeded system user, see inbox.sql).
func InsertSystemAudit(ctx context.Context, db TxDB, action, entityType, entityID string, changes, metadata []byte) error {
	return sqlc.New(db).InsertSystemAuditLog(ctx, sqlc.InsertSystemAuditLogParams{
		Action: action, EntityType: entityType, EntityId: pgtype.Text{String: entityID, Valid: true},
		Changes: changes, Metadata: metadata,
	})
}

// ─── Inbox ───────────────────────────────────────────────────────────────────

// InboxEvent is one verified delivery.
type InboxEvent struct {
	SvixID      string
	Realm       auth.Audience
	Type        string
	ClerkUserID string // "" when the payload has none
	EventAt     *time.Time
	Payload     []byte // JSON
}

// Inbox statuses.
const (
	InboxReceived  = "received"
	InboxProcessed = "processed"
	InboxFailed    = "failed"
)

// InsertEvent records a delivery once; fresh is false for a redelivery.
func InsertEvent(ctx context.Context, db TxDB, e InboxEvent) (fresh bool, err error) {
	p := sqlc.InsertWebhookEventParams{SvixId: e.SvixID, Realm: string(e.Realm), Type: e.Type, Payload: e.Payload}
	if e.ClerkUserID != "" {
		p.ClerkUserId = pgtype.Text{String: e.ClerkUserID, Valid: true}
	}
	if e.EventAt != nil {
		p.EventAt = Timestamp(*e.EventAt)
	}
	n, err := sqlc.New(db).InsertWebhookEvent(ctx, p)
	return n > 0, err
}

// LockEvent locks the delivery's row for the caller's transaction and returns its status.
func LockEvent(ctx context.Context, db TxDB, svixID string) (status string, err error) {
	r, err := sqlc.New(db).LockWebhookEvent(ctx, svixID)
	return string(r.Status), err
}

// MarkProcessed records a successful processing.
func MarkProcessed(ctx context.Context, db TxDB, svixID string) error {
	return sqlc.New(db).MarkWebhookProcessed(ctx, svixID)
}

// MarkAttemptFailed records a failed attempt: permanent → failed (never
// retried), otherwise the row stays received for Svix's retry.
func MarkAttemptFailed(ctx context.Context, db TxDB, svixID string, permanent bool, msg string) error {
	st := sqlc.ClerkWebhookStatusReceived
	if permanent {
		st = sqlc.ClerkWebhookStatusFailed
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	return sqlc.New(db).MarkWebhookAttemptFailed(ctx, sqlc.MarkWebhookAttemptFailedParams{
		SvixId: svixID, Status: st, LastError: pgtype.Text{String: msg, Valid: true},
	})
}

// HealthRow is one realm's inbox summary.
type HealthRow struct {
	Realm                                          string
	LastReceived, LastProcessed, OldestUnprocessed *time.Time
	FailuresSince                                  int
}

// Health summarises the inbox per realm; failures are counted from since.
func Health(ctx context.Context, db TxDB, since time.Time) ([]HealthRow, error) {
	rows, err := sqlc.New(db).WebhookHealth(ctx, Timestamp(since))
	if err != nil {
		return nil, err
	}
	out := make([]HealthRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, HealthRow{
			Realm: r.Realm, FailuresSince: int(r.Failures),
			LastReceived: TimePtr(r.LastReceived), LastProcessed: TimePtr(r.LastProcessed),
			OldestUnprocessed: TimePtr(r.OldestUnprocessed),
		})
	}
	return out, nil
}

// ─── Conversions ─────────────────────────────────────────────────────────────

// Timestamp is t as a TIMESTAMP(3) parameter, in UTC.
func Timestamp(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t.UTC(), Valid: true} }

// Text is s as a nullable TEXT parameter.
func Text(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

// TextPtr is a nullable TEXT column as *string.
func TextPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// TimePtr is a nullable TIMESTAMP column as *time.Time.
func TimePtr(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
