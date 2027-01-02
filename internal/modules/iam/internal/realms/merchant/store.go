package merchant

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store/sqlc"
)

// MerchantUser in Postgres (queries/merchant.sql): the principal read, and
// the writes to IAM's columns only (ADR-0004 §2 exception).

type pgDirectory struct{ q *sqlc.Queries }

// NewDirectory is the Postgres Directory. Every read is a fresh query.
func NewDirectory(db store.DB) Directory { return pgDirectory{q: sqlc.New(db)} }

func (d pgDirectory) MerchantUser(ctx context.Context, extID string) (*Record, error) {
	u, err := d.q.MerchantUserByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Record{
		ID: u.ID, Email: u.Email, IsActive: u.IsActive, IsDeleted: u.IsDeleted,
		IsBanned: u.IsBanned, BanReason: store.TextPtr(u.BanReason), BannedAt: store.TimePtr(u.BannedAt),
	}, nil
}

// Principals is the merchant realm's provision.Principals.
type Principals struct{}

var _ provision.Principals = Principals{}

// State implements provision.Principals.
func (Principals) State(ctx context.Context, db store.TxDB, extID string) (*provision.State, error) {
	r, err := sqlc.New(db).MerchantUserState(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provision.State{ID: r.ID, Deleted: r.IsDeleted, ClerkUpdatedAt: store.TimePtr(r.ClerkUpdatedAt)}, nil
}

// Insert implements provision.Principals: the Clerk id, email and
// clerkUpdatedAt only (the merchant profile is Merchant Management's).
func (Principals) Insert(ctx context.Context, db store.TxDB, u *clerkapi.User) (inserted bool, err error) {
	err = store.Savepoint(ctx, db, func(q *sqlc.Queries) error {
		_, e := q.InsertMerchantUser(ctx, sqlc.InsertMerchantUserParams{
			ExternalAuthId: u.ID, Email: u.PrimaryEmail(), ClerkUpdatedAt: store.Timestamp(u.Updated()),
		})
		return e
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// UpdateFromClerk implements provision.Principals.
func (Principals) UpdateFromClerk(ctx context.Context, db store.TxDB, u *clerkapi.User) (applied bool, err error) {
	var n int64
	err = store.Savepoint(ctx, db, func(q *sqlc.Queries) error {
		var e error
		n, e = q.UpdateMerchantUserFromClerk(ctx, sqlc.UpdateMerchantUserFromClerkParams{
			ExternalAuthId: u.ID, Email: u.PrimaryEmail(), ClerkUpdatedAt: store.Timestamp(u.Updated()),
		})
		return e
	})
	return n > 0, err
}

// Delete implements provision.Principals: isDeleted (isActive is Express's, bans).
func (Principals) Delete(ctx context.Context, db store.TxDB, extID string) (deleted bool, err error) {
	n, err := sqlc.New(db).DeleteMerchantUser(ctx, extID)
	return n > 0, err
}

// LiveByEmail implements provision.Principals.
func (Principals) LiveByEmail(ctx context.Context, db store.TxDB, email string) (*provision.Holder, error) {
	r, err := sqlc.New(db).LiveMerchantUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provision.Holder{ID: r.ID, ExternalAuthID: r.ExternalAuthId}, nil
}

// ReleaseOrphan implements provision.Principals.
func (p Principals) ReleaseOrphan(ctx context.Context, db store.TxDB, holder provision.Holder, _ string, forUser *clerkapi.User) (bool, error) {
	return provision.DeleteOrphan(ctx, db, p, "MerchantUser", "merchant_user.orphan_released", holder, forUser.ID)
}
