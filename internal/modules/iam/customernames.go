package iam

import (
	"context"
	"errors"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/customer"
)

// CustomerNamesFromClerk are the first and last names Clerk sent for a customer
// over time (the stored webhooks) and has now: where a name kept as one string can
// be told apart without guessing. A user Clerk no longer has, or one it could not
// be asked about, still answers from the webhooks; asked says whether it was.
//
// With confirm it also records that the account's email is verified, for one
// written before that was kept.
func (m *Module) CustomerNamesFromClerk(ctx context.Context, externalAuthID string, confirm bool) (names []ClerkName, asked bool, err error) {
	if names, err = customer.NamesInEvents(ctx, m.db, externalAuthID); err != nil {
		return nil, false, err
	}
	u, err := m.customerClerk.GetUser(ctx, externalAuthID)
	switch {
	case errors.Is(err, clerkapi.ErrNotFound):
		return names, true, nil
	case ctx.Err() != nil:
		return nil, false, ctx.Err()
	case err != nil:
		return names, false, nil //nolint:nilerr // asked=false is the answer: the webhooks still count
	}
	var n ClerkName
	if first, last := u.Names(); first != nil || last != nil {
		if first != nil {
			n.First = *first
		}
		if last != nil {
			n.Last = *last
		}
		names = append(names, n)
	}
	if confirm {
		_, err = m.customers.ConfirmVerified(ctx, m.db, u)
	}
	return names, true, err
}
