package customer

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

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
		Deleted: c.DeletedAt.Valid,
	}, nil
}

// Admission is asked, inside the transaction that creates or refreshes a
// customer, whether the account may be active. Customer Management answers: it
// owns suspension. verified are the addresses Clerk has verified; no other may
// be compared with anybody's.
type Admission interface {
	// HoldCustomerEmails is called before the account is written: it waits for
	// whoever is suspending or reinstating an account with one of them.
	HoldCustomerEmails(ctx context.Context, tx store.PgTx, verified []string) error
	AdmitCustomer(ctx context.Context, tx store.PgTx, accountID string, verified []string) error
}

var errNoAdmission = errors.New("iam: no customer admission is wired: an account cannot be created or refreshed without it")

// ClosureCause is why an account was closed.
type ClosureCause string

// The causes IAM knows of: the customer's Clerk user was deleted, or was found gone
// when somebody else signed up with the email.
const (
	CauseClerk         ClosureCause = "CLERK"
	CauseEmailReleased ClosureCause = "EMAIL_RELEASED"
)

// Closure closes a customer's account and erases what it says of them, inside IAM's
// transaction. Customer Management does it: there is one way an account is closed.
type Closure interface {
	// CloseCustomer answers false when the account was closed already.
	CloseCustomer(ctx context.Context, tx store.PgTx, accountID string, cause ClosureCause) (closed bool, err error)
}

var errNoClosure = errors.New("iam: no customer closure is wired: an account cannot be closed without it")

// Principals is the customer realm's provision.Principals. Without an Admission it
// writes nothing, and without a Closure it deletes nothing: a suspended customer must
// not come back, nor a deleted one's data stay, for want of one.
type Principals struct {
	Admission Admission
	Closure   Closure
}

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

// admitted runs write, which answers with the account it wrote, and the
// admission of that account as one change. false: there was nothing to write.
func (p Principals) admitted(ctx context.Context, db store.TxDB, u *clerkapi.User, write func(q *sqlc.Queries) (string, error)) (bool, error) {
	if p.Admission == nil {
		return false, errNoAdmission
	}
	emails := u.VerifiedEmails()
	err := store.SavepointTx(ctx, db, func(tx pgx.Tx) error {
		if err := p.Admission.HoldCustomerEmails(ctx, tx, emails); err != nil {
			return err
		}
		id, err := write(sqlc.New(tx))
		if err != nil {
			return err
		}
		return p.Admission.AdmitCustomer(ctx, tx, id, emails)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Insert implements provision.Principals. Names and phone come from Clerk
// only here, at creation; afterwards the Customer module owns them (§3.2c).
func (p Principals) Insert(ctx context.Context, db store.TxDB, u *clerkapi.User) (inserted bool, err error) {
	first, last := u.Names()
	return p.admitted(ctx, db, u, func(q *sqlc.Queries) (string, error) {
		return q.InsertConsumerAccount(ctx, sqlc.InsertConsumerAccountParams{
			ExternalAuthId: u.ID, Email: primary(u), EmailVerified: verified(u),
			FirstName: store.Text(first), LastName: store.Text(last), Phone: store.Text(u.PrimaryPhone()),
			ClerkUpdatedAt: store.Timestamp(u.Updated()),
		})
	})
}

// UpdateFromClerk implements provision.Principals: the email and whether it is
// verified; names, phone and Clerk bans are not mirrored (§3.2c).
func (p Principals) UpdateFromClerk(ctx context.Context, db store.TxDB, u *clerkapi.User) (applied bool, err error) {
	return p.admitted(ctx, db, u, func(q *sqlc.Queries) (string, error) {
		return q.UpdateConsumerAccountFromClerk(ctx, sqlc.UpdateConsumerAccountFromClerkParams{
			ExternalAuthId: u.ID, Email: primary(u), EmailVerified: verified(u), ClerkUpdatedAt: store.Timestamp(u.Updated()),
		})
	})
}

// ConfirmVerified records that the address an account already has is verified:
// for one written before that was kept.
func (p Principals) ConfirmVerified(ctx context.Context, db store.TxDB, u *clerkapi.User) (bool, error) {
	if !verified(u) {
		return false, nil
	}
	return p.admitted(ctx, db, u, func(q *sqlc.Queries) (string, error) {
		return q.ConfirmConsumerEmailVerified(ctx, sqlc.ConfirmConsumerEmailVerifiedParams{ExternalAuthId: u.ID, Email: primary(u)})
	})
}

func primary(u *clerkapi.User) pgtype.Text {
	e := u.PrimaryEmail()
	return store.Text(&e)
}

func verified(u *clerkapi.User) bool { return slices.Contains(u.VerifiedEmails(), u.PrimaryEmail()) }

// Name is a first and a last name as Clerk has or had them.
type Name struct{ First, Last string }

// NamesInEvents are the names Clerk sent for a user over time.
func NamesInEvents(ctx context.Context, db store.DB, extID string) ([]Name, error) {
	rows, err := sqlc.New(db).ClerkNamesInEvents(ctx, store.Text(&extID))
	out := make([]Name, len(rows))
	for i, r := range rows {
		out[i] = Name{strings.TrimSpace(r.First), strings.TrimSpace(r.Last)}
	}
	return out, err
}

// Delete implements provision.Principals: the account is closed.
func (p Principals) Delete(ctx context.Context, db store.TxDB, extID string) (deleted bool, err error) {
	st, err := p.State(ctx, db, extID)
	if err != nil || st == nil {
		return false, err
	}
	return p.close(ctx, db, st.ID, CauseClerk, nil)
}

// ReleaseOrphan implements provision.Principals. The email is held first, as by
// everybody who locks an account with it (Admission.HoldCustomerEmails), together with
// those the new account is about to be admitted with.
func (p Principals) ReleaseOrphan(ctx context.Context, db store.TxDB, holder provision.Holder, email string, forUser *clerkapi.User) (bool, error) {
	if p.Admission == nil {
		return false, errNoAdmission
	}
	return p.close(ctx, db, holder.ID, CauseEmailReleased, append(forUser.VerifiedEmails(), email))
}

func (p Principals) close(ctx context.Context, db store.TxDB, accountID string, cause ClosureCause, hold []string) (closed bool, err error) {
	if p.Closure == nil {
		return false, errNoClosure
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if len(hold) > 0 {
			if err := p.Admission.HoldCustomerEmails(ctx, tx, hold); err != nil {
				return err
			}
		}
		var err error
		closed, err = p.Closure.CloseCustomer(ctx, tx, accountID, cause)
		return err
	})
	return closed && err == nil, err
}

// ForgetEvents empties what was stored of Clerk's events about a user.
func ForgetEvents(ctx context.Context, db store.DB, extID string) error {
	return sqlc.New(db).ForgetCustomerEvents(ctx, store.Text(&extID))
}

// LiveByEmail implements provision.Principals.
func (Principals) LiveByEmail(ctx context.Context, db store.TxDB, email string) (*provision.Holder, error) {
	r, err := sqlc.New(db).LiveConsumerAccountByEmail(ctx, store.Text(&email))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &provision.Holder{ID: r.ID, ExternalAuthID: r.ExternalAuthId}, nil
}
