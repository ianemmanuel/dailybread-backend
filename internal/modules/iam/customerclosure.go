package iam

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// What Customer Management asks of IAM when it closes an account: the events Clerk
// sent and the customer's sign-in are IAM's.

// Why IAM has an account closed.
const (
	CustomerClosedAtClerk       = customer.CauseClerk
	CustomerClosedEmailReleased = customer.CauseEmailReleased
)

// CustomerSignInRemoval is how far the deletion of a closed customer's sign-in got.
type CustomerSignInRemoval = outbox.State

// The states. None: it was never asked for, as when Clerk deleted it first.
const (
	SignInRemovalNone    = outbox.StateNone
	SignInRemovalPending = outbox.StatePending
	SignInRemovalDone    = outbox.StateDelivered
	SignInRemovalFailed  = outbox.StateFailed
)

// RequireRecentSignIn refuses (403 REAUTHENTICATION_REQUIRED) a caller who did not
// prove who they are to Clerk in the last ten minutes: for what cannot be undone.
func RequireRecentSignIn(a *Actor) error { return customer.Recent(a) }

// ForgetCustomerEvents empties what was stored of Clerk's events about a customer, in
// the transaction that closes their account.
func (*Module) ForgetCustomerEvents(ctx context.Context, tx store.PgTx, externalAuthID string) error {
	return customer.ForgetEvents(ctx, tx, externalAuthID)
}

// RemoveCustomerSignIn has the customer's Clerk user deleted once tx commits. The id is
// for DeliverSignInRemoval.
func (*Module) RemoveCustomerSignIn(ctx context.Context, tx store.PgTx, accountID, externalAuthID string) (id string, err error) {
	return customer.EnqueueRemoval(ctx, tx, accountID, externalAuthID)
}

// DeliverSignInRemoval deletes it now, after the commit. A failure is logged and left
// to the outbox, which goes on until it is done: the account is closed either way.
func (m *Module) DeliverSignInRemoval(ctx context.Context, id string) {
	if m.outbox != nil {
		_, _ = m.outbox.Dispatch(context.WithoutCancel(ctx), id)
	}
}

// CustomerSignInRemoval is how far that deletion got for an account.
func (m *Module) CustomerSignInRemoval(ctx context.Context, accountID string) (CustomerSignInRemoval, error) {
	return outbox.StateOf(ctx, m.db, customer.TopicClerkDelete, accountID)
}

// CustomerSignInsToRemove counts the closed accounts whose sign-in is still to go: those
// it is still tried for, and those it was given up on.
func (m *Module) CustomerSignInsToRemove(ctx context.Context) (pending, failed int64, err error) {
	return outbox.Undelivered(ctx, m.db, customer.TopicClerkDelete)
}
