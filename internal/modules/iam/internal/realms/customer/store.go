package customer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store/sqlc"
)

// ConsumerAccount in Postgres (queries/customer.sql): the principal read, and
// the writes to IAM's columns only (ADR-0004 §2 exception).

type pgDirectory struct{ q *sqlc.Queries }

// NewDirectory is the Postgres Directory. Every read is a fresh query.
func NewDirectory(db store.DB) Directory { return pgDirectory{q: sqlc.New(db)} }

func (d pgDirectory) Customer(ctx context.Context, extID string) (*Record, error) {
	c, err := d.q.CustomerByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Record{
		ID: c.ID, Email: c.Email, Status: string(c.Status),
		Deleted: c.DeletedAt.Valid, SuspensionReason: c.SuspensionReason.String,
	}, nil
}

// Principals is the customer realm's provision.Principals.
type Principals struct{}

var _ provision.Principals = Principals{}

// State implements provision.Principals.
func (Principals) State(ctx context.Context, db store.TxDB, extID string) (*provision.State, error) {
	r, err := sqlc.New(db).ConsumerAccountState(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provision.State{ID: r.ID, Deleted: r.Status == sqlc.ConsumerStatusDELETED, ClerkUpdatedAt: store.TimePtr(r.ClerkUpdatedAt)}, nil
}

// Insert implements provision.Principals. Name and phone come from Clerk
// only here, at creation; afterwards the Customer module owns them (§3.2c).
func (Principals) Insert(ctx context.Context, db store.TxDB, u *clerkapi.User) (inserted bool, err error) {
	err = store.Savepoint(ctx, db, func(q *sqlc.Queries) error {
		_, e := q.InsertConsumerAccount(ctx, sqlc.InsertConsumerAccountParams{
			ExternalAuthId: u.ID, Email: u.PrimaryEmail(),
			FullName: store.Text(u.FullName()), Phone: store.Text(u.PrimaryPhone()),
			ClerkUpdatedAt: store.Timestamp(u.Updated()),
		})
		return e
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// UpdateFromClerk implements provision.Principals: the email only; Clerk bans
// are not mirrored into status (§3.2c).
func (Principals) UpdateFromClerk(ctx context.Context, db store.TxDB, extID, email string, at time.Time) (applied bool, err error) {
	var n int64
	err = store.Savepoint(ctx, db, func(q *sqlc.Queries) error {
		var e error
		n, e = q.UpdateConsumerAccountFromClerk(ctx, sqlc.UpdateConsumerAccountFromClerkParams{
			ExternalAuthId: extID, Email: email, ClerkUpdatedAt: store.Timestamp(at),
		})
		return e
	})
	return n > 0, err
}

// Delete implements provision.Principals: status DELETED + deletedAt, only
// from a live status.
func (Principals) Delete(ctx context.Context, db store.TxDB, extID string) (deleted bool, err error) {
	n, err := sqlc.New(db).DeleteConsumerAccount(ctx, extID)
	return n > 0, err
}

// LiveByEmail implements provision.Principals.
func (Principals) LiveByEmail(ctx context.Context, db store.TxDB, email string) (*provision.Holder, error) {
	r, err := sqlc.New(db).LiveConsumerAccountByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provision.Holder{ID: r.ID, ExternalAuthID: r.ExternalAuthId}, nil
}

// OrphanAudit implements provision.Principals.
func (Principals) OrphanAudit() (entityType, action string) {
	return "ConsumerAccount", "consumer_account.orphan_released"
}
