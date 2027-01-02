// Package standing is whether a customer may use DailyBread: suspension by an
// admin, its lifting, and the new accounts it holds back (docs/customer/customer.md).
// Clerk is never told: a suspended customer can still sign in, and IAM refuses
// every request they then make.
package standing

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
)

// Audit actions. The first two are the names Express wrote.
const (
	ActionSuspended  = "customer_account.suspended"
	ActionReinstated = "customer_account.reinstated"
	// ActionHeldBack: a new account started suspended.
	ActionHeldBack = "customer_account.suspended_on_return"
	// ActionLifted: a deleted account no longer holds new ones back.
	ActionLifted = "customer_account.restriction_lifted"
)

// reasonReturned is why an account suspended itself, for admins only.
const reasonReturned = "Registered with the verified email of a suspended account."

const (
	active    = sqlc.ConsumerStatusACTIVE
	suspended = sqlc.ConsumerStatusSUSPENDED
	deleted   = sqlc.ConsumerStatusDELETED
)

// The refusals of a change, for the API to put into words.
var (
	ErrNotFound         = errors.New("customer: no such account")
	ErrAlreadySuspended = errors.New("customer: already suspended")
	ErrNotSuspended     = errors.New("customer: not suspended")
	ErrDeleted          = errors.New("customer: deleted")
	ErrChanged          = errors.New("customer: changed meanwhile")
)

// ─── A new account (iam.CustomerAdmission) ───────────────────────────────────

// Admission answers IAM about the accounts it writes, in IAM's transaction.
type Admission struct{}

// HoldCustomerEmails implements iam.CustomerAdmission.
func (Admission) HoldCustomerEmails(ctx context.Context, tx pgx.Tx, verified []string) error {
	return hold(ctx, sqlc.New(tx), verified)
}

// AdmitCustomer implements iam.CustomerAdmission. It is asked again whenever Clerk
// tells of the customer, so an email verified later counts from then on. Asking
// twice changes nothing.
func (Admission) AdmitCustomer(ctx context.Context, tx pgx.Tx, accountID string, verified []string) error {
	if len(verified) == 0 {
		return nil
	}
	t := store.Tx{Queries: sqlc.New(tx)}
	a, err := t.LockAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if a.Status == suspended {
		_, err = t.SuspendedEmailVerified(ctx, sqlc.SuspendedEmailVerifiedParams{ID: a.ID, Verified: verified})
		return err
	}
	if a.Status != active {
		return nil
	}
	from, err := t.SuspendedWithEmail(ctx, sqlc.SuspendedWithEmailParams{Verified: verified, ID: a.ID, CreatedAt: a.CreatedAt})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Its own email is recorded where that is verified: the one it matched on still
	// stands on the account it came back from.
	email := from.Email
	if own := normal(a.Email.String); slices.Contains(verified, own) {
		email = own
	}
	if err = t.Suspend(ctx, sqlc.SuspendParams{ID: a.ID, Reason: store.Text(reasonReturned), Email: store.Text(email), EmailVerified: true,
		RecreatedFromID: store.Text(from.ID)}); err != nil {
		return err
	}
	return t.Record(ctx, store.Audit{Action: ActionHeldBack, About: a.ID, Changes: Change(active, suspended),
		Metadata: map[string]any{"reason": reasonReturned, "recreatedFromId": from.ID}})
}

func normal(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func hold(ctx context.Context, q *sqlc.Queries, emails []string) error {
	sorted := slices.Clone(emails)
	slices.Sort(sorted)
	for _, e := range slices.Compact(sorted) {
		if err := q.HoldEmail(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// Change is a status change as the audit log keeps it.
func Change(from, to sqlc.ConsumerStatus) map[string]any {
	return map[string]any{"before": map[string]any{"status": from}, "after": map[string]any{"status": to}}
}

// ─── An admin's decision ─────────────────────────────────────────────────────

// Suspend stops a customer, and records the email that new accounts are compared
// with. The caller has checked who may.
func Suspend(ctx context.Context, s *store.Store, adminID, accountID, reason string) error {
	seen, err := s.Q.AccountEmail(ctx, accountID)
	if err != nil {
		return missing(err)
	}
	if !seen.Valid {
		return ErrDeleted
	}
	return s.Write(ctx, func(t store.Tx) error {
		if err := hold(ctx, t.Queries, []string{normal(seen.String)}); err != nil {
			return err
		}
		a, err := t.LockAccount(ctx, accountID)
		switch {
		case err != nil:
			return missing(err)
		case a.Status == suspended:
			return ErrAlreadySuspended
		case a.Status == deleted:
			return ErrDeleted
		case a.Email != seen:
			return ErrChanged
		}
		if err = t.Suspend(ctx, sqlc.SuspendParams{ID: a.ID, Reason: store.Text(reason), Email: store.Text(normal(a.Email.String)), EmailVerified: a.EmailVerified}); err != nil {
			return err
		}
		return t.Record(ctx, store.Audit{Action: ActionSuspended, About: a.ID, AdminID: adminID, Changes: Change(active, suspended),
			Metadata: map[string]any{"reason": reason}})
	})
}

// Reinstate lets a customer back in, and lifts what their suspension held back:
// the email recorded on this account, on those it came back from, and on any other
// that holds the same one. An account that was itself held back stays suspended
// until somebody looks at it. A deleted account stays deleted; only the email goes.
func Reinstate(ctx context.Context, s *store.Store, adminID, accountID string) error {
	seen, err := s.Q.Restrictions(ctx, accountID)
	if err != nil {
		return err
	}
	emails := make([]string, len(seen))
	for i, r := range seen {
		emails[i] = r.Email
	}
	return s.Write(ctx, func(t store.Tx) error {
		if err := hold(ctx, t.Queries, emails); err != nil {
			return err
		}
		a, err := t.LockAccount(ctx, accountID)
		switch {
		case err != nil:
			return missing(err)
		case a.Status == active, a.Status == deleted && !a.SuspendedEmail.Valid:
			return ErrNotSuspended
		}
		held, err := t.Restrictions(ctx, a.ID)
		if err != nil {
			return err
		}
		cleared := make([]string, len(held))
		for i, r := range held {
			if cleared[i] = r.ID; !slices.Contains(emails, r.Email) {
				return ErrChanged
			}
		}
		if err = t.ClearRestrictions(ctx, cleared); err != nil {
			return err
		}
		about := store.Audit{Action: ActionLifted, About: a.ID, AdminID: adminID, Metadata: map[string]any{"restrictionsCleared": cleared}}
		if a.Status == suspended {
			about.Action, about.Changes = ActionReinstated, Change(suspended, active)
			if err = t.Reactivate(ctx, a.ID); err != nil {
				return err
			}
		}
		return t.Record(ctx, about)
	})
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
