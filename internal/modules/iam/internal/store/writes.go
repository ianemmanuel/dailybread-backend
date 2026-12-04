package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// IAM's writes (slice 8E): the webhook inbox and the principal columns IAM
// owns under the column-disjoint exception (queries/webhooks.sql). Only the
// merchant and customer realms are written here; AdminUser waits for 8F.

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

// PrincipalState is what the writers need to know about an existing principal.
type PrincipalState struct {
	ID             string
	Deleted        bool
	ClerkUpdatedAt *time.Time
}

// NewPrincipal is a principal about to be created from a Clerk user.
type NewPrincipal struct {
	ExternalAuthID string
	Email          string
	FullName       *string // customer only
	Phone          *string // customer only
	ClerkUpdatedAt time.Time
}

// LivePrincipal is a non-deleted principal found by email.
type LivePrincipal struct{ ID, ExternalAuthID string }

// State returns the realm's principal for a Clerk user, or nil.
func State(ctx context.Context, db TxDB, realm auth.Audience, extID string) (*PrincipalState, error) {
	q := sqlc.New(db)
	var (
		st  PrincipalState
		at  pgtype.Timestamp
		err error
	)
	switch realm {
	case auth.Merchant:
		var r sqlc.MerchantUserStateRow
		r, err = q.MerchantUserState(ctx, extID)
		st, at = PrincipalState{ID: r.ID, Deleted: r.IsDeleted}, r.ClerkUpdatedAt
	case auth.Customer:
		var r sqlc.ConsumerAccountStateRow
		r, err = q.ConsumerAccountState(ctx, extID)
		st, at = PrincipalState{ID: r.ID, Deleted: r.Status == sqlc.ConsumerStatusDELETED}, r.ClerkUpdatedAt
	default:
		return nil, unsupported(realm)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if at.Valid {
		t := at.Time
		st.ClerkUpdatedAt = &t
	}
	return &st, nil
}

// Insert creates the principal. inserted is false when one already exists
// for the Clerk user (a concurrent provisioning won); ErrEmailTaken when
// another live principal holds the email.
func Insert(ctx context.Context, db TxDB, realm auth.Audience, p NewPrincipal) (id string, inserted bool, err error) {
	err = savepoint(ctx, db, func(q *sqlc.Queries) error {
		var e error
		switch realm {
		case auth.Merchant:
			id, e = q.InsertMerchantUser(ctx, sqlc.InsertMerchantUserParams{
				ExternalAuthId: p.ExternalAuthID, Email: p.Email, ClerkUpdatedAt: ts(p.ClerkUpdatedAt),
			})
		case auth.Customer:
			id, e = q.InsertConsumerAccount(ctx, sqlc.InsertConsumerAccountParams{
				ExternalAuthId: p.ExternalAuthID, Email: p.Email,
				FullName: text(p.FullName), Phone: text(p.Phone), ClerkUpdatedAt: ts(p.ClerkUpdatedAt),
			})
		default:
			return unsupported(realm)
		}
		return e
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// UpdateFromClerk applies a newer Clerk profile (the email) to a live
// principal. applied is false when the principal is deleted or the event is
// not newer than the last one applied (out of order).
func UpdateFromClerk(ctx context.Context, db TxDB, realm auth.Audience, extID, email string, at time.Time) (applied bool, err error) {
	var n int64
	err = savepoint(ctx, db, func(q *sqlc.Queries) error {
		var e error
		switch realm {
		case auth.Merchant:
			n, e = q.UpdateMerchantUserFromClerk(ctx, sqlc.UpdateMerchantUserFromClerkParams{
				ExternalAuthId: extID, Email: email, ClerkUpdatedAt: ts(at),
			})
		case auth.Customer:
			n, e = q.UpdateConsumerAccountFromClerk(ctx, sqlc.UpdateConsumerAccountFromClerkParams{
				ExternalAuthId: extID, Email: email, ClerkUpdatedAt: ts(at),
			})
		default:
			return unsupported(realm)
		}
		return e
	})
	return n > 0, err
}

// Delete marks the principal deleted (merchant: isDeleted; customer: status
// DELETED + deletedAt). deleted is false when there was nothing live to delete.
func Delete(ctx context.Context, db TxDB, realm auth.Audience, extID string) (deleted bool, err error) {
	q := sqlc.New(db)
	var n int64
	switch realm {
	case auth.Merchant:
		n, err = q.DeleteMerchantUser(ctx, extID)
	case auth.Customer:
		n, err = q.DeleteConsumerAccount(ctx, extID)
	default:
		return false, unsupported(realm)
	}
	return n > 0, err
}

// ReleaseOrphan marks a live principal deleted because its Clerk user no
// longer exists, and records why in AuditLog, atomically (one savepoint).
// released is false when the principal was no longer live.
func ReleaseOrphan(ctx context.Context, db TxDB, realm auth.Audience, holder LivePrincipal, newClerkUserID string) (released bool, err error) {
	entity, action := "MerchantUser", "merchant_user.orphan_released"
	if realm == auth.Customer {
		entity, action = "ConsumerAccount", "consumer_account.orphan_released"
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		ok, err := Delete(ctx, tx, realm, holder.ExternalAuthID)
		if err != nil || !ok {
			return err
		}
		released = true
		changes, _ := json.Marshal(map[string]any{"before": map[string]any{"deleted": false}, "after": map[string]any{"deleted": true}})
		meta, _ := json.Marshal(map[string]any{
			"reason":                 "Clerk answered 404 resource_not_found for this principal's Clerk user; its email was needed by a new Clerk user",
			"clerkUserId":            holder.ExternalAuthID,
			"releasedForClerkUserId": newClerkUserID,
			"actor":                  "system:iam-webhook",
		})
		return sqlc.New(tx).InsertSystemAuditLog(ctx, sqlc.InsertSystemAuditLogParams{
			Action: action, EntityType: entity, EntityId: pgtype.Text{String: holder.ID, Valid: true},
			Changes: changes, Metadata: meta,
		})
	})
	return released, err
}

// LiveByEmail returns the realm's live principal holding email, or nil.
func LiveByEmail(ctx context.Context, db TxDB, realm auth.Audience, email string) (*LivePrincipal, error) {
	q := sqlc.New(db)
	var (
		p   LivePrincipal
		err error
	)
	switch realm {
	case auth.Merchant:
		var r sqlc.LiveMerchantUserByEmailRow
		r, err = q.LiveMerchantUserByEmail(ctx, email)
		p = LivePrincipal{r.ID, r.ExternalAuthId}
	case auth.Customer:
		var r sqlc.LiveConsumerAccountByEmailRow
		r, err = q.LiveConsumerAccountByEmail(ctx, email)
		p = LivePrincipal{r.ID, r.ExternalAuthId}
	default:
		return nil, unsupported(realm)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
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
		p.EventAt = ts(*e.EventAt)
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
	rows, err := sqlc.New(db).WebhookHealth(ctx, ts(since))
	if err != nil {
		return nil, err
	}
	out := make([]HealthRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, HealthRow{
			Realm: r.Realm, FailuresSince: int(r.Failures),
			LastReceived: timePtr(r.LastReceived), LastProcessed: timePtr(r.LastProcessed),
			OldestUnprocessed: timePtr(r.OldestUnprocessed),
		})
	}
	return out, nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func savepoint(ctx context.Context, db TxDB, fn func(q *sqlc.Queries) error) error {
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return fn(sqlc.New(tx)) })
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && strings.HasSuffix(pg.ConstraintName, "_email_active_key") {
		return ErrEmailTaken
	}
	return err
}

func unsupported(realm auth.Audience) error {
	return errors.New("iam store: realm " + string(realm) + " has no principal writes")
}

func ts(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t.UTC(), Valid: true} }

func text(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func timePtr(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
