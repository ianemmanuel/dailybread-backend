// Package closure closes a customer's account and erases what it says of them
// (docs/customer/customer.md). It is the only way an account is closed: the Customer
// App, the ERP, a Clerk user that was deleted and an email that has to be released all
// come through Closer.close. Closing is final.
package closure

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/standing"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// ActionClosed is the audit action, whoever closed it. ClosureRecord reads it.
const ActionClosed = "customer_account.closed"

// Who had it closed, beside IAM's two causes (iam.CustomerClosedAtClerk and
// iam.CustomerClosedEmailReleased).
const (
	ByCustomer iam.CustomerClosureCause = "CUSTOMER"
	BySupport  iam.CustomerClosureCause = "SUPPORT"
)

var errAcknowledge = httpx.NewError(http.StatusBadRequest, "ACKNOWLEDGEMENT_REQUIRED", "Confirm that you understand this is final.")

// SignIns is what IAM keeps of a customer: the events Clerk sent, and their sign-in.
type SignIns interface {
	ForgetCustomerEvents(ctx context.Context, tx pgx.Tx, externalAuthID string) error
	// RemoveCustomerSignIn has the Clerk user deleted once tx commits.
	RemoveCustomerSignIn(ctx context.Context, tx pgx.Tx, accountID, externalAuthID string) (id string, err error)
	// DeliverSignInRemoval does it now. A failure is retried by itself.
	DeliverSignInRemoval(ctx context.Context, id string)
}

var errNoSignIns = errors.New("customer: nobody answers for sign-ins: an account cannot be closed without it")

// Closer closes accounts, and serves the Customer App's closure.
type Closer struct {
	Store   *store.Store
	SignIns SignIns
	// SupportEmail is who a suspended customer is told to ask.
	SupportEmail string
}

// order is one account to close: why, and who decided.
type order struct {
	account             string
	cause               iam.CustomerClosureCause
	adminID, customerID string
	reason              string // an admin's
	// may looks at the account once it is held; nil lets any that is open through.
	may func(sqlc.ConsumerStatus) error
}

// close is the operation, in t. The account's lock comes first, so it waits for
// whatever else is being done to the account and whatever comes later finds it closed.
// It takes no email lock and waits for nobody else after its own: a caller that holds
// emails took them before. false: it was closed already, and nothing was written.
func (c *Closer) close(ctx context.Context, t store.Tx, o order) (closed bool, removal string, err error) {
	if c.SignIns == nil {
		return false, "", errNoSignIns
	}
	a, err := t.LockAccount(ctx, o.account)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", standing.ErrNotFound
	}
	if err != nil {
		return false, "", err
	}
	if o.may != nil {
		if err = o.may(a.Status); err != nil {
			return false, "", err
		}
	}
	if a.Status == sqlc.ConsumerStatusDELETED {
		return false, "", nil
	}
	// Markets first: one points at its default address.
	for _, erase := range []func(context.Context, string) error{t.EraseMarkets, t.EraseAddresses, t.Erase} {
		if err = erase(ctx, a.ID); err != nil {
			return false, "", err
		}
	}
	if err = c.SignIns.ForgetCustomerEvents(ctx, t.DB, a.ExternalAuthId); err != nil {
		return false, "", err
	}
	about := map[string]any{"cause": o.cause}
	if o.reason != "" {
		about["reason"] = o.reason
	}
	if err = t.Record(ctx, store.Audit{Action: ActionClosed, About: a.ID, AdminID: o.adminID, CustomerID: o.customerID,
		Changes: standing.Change(a.Status, sqlc.ConsumerStatusDELETED), Metadata: about}); err != nil {
		return false, "", err
	}
	// IAM closes an account because its Clerk user is gone.
	if o.cause == ByCustomer || o.cause == BySupport {
		if removal, err = c.SignIns.RemoveCustomerSignIn(ctx, t.DB, a.ID, a.ExternalAuthId); err != nil {
			return false, "", err
		}
	}
	return true, removal, nil
}

// run closes the account in its own transaction, then has the sign-in removed.
func (c *Closer) run(ctx context.Context, o order) error {
	var removal string
	err := c.Store.Write(ctx, func(t store.Tx) error {
		var err error
		_, removal, err = c.close(ctx, t, o)
		return err
	})
	if err == nil && removal != "" {
		c.SignIns.DeliverSignInRemoval(ctx, removal)
	}
	return err
}

// CloseCustomer implements iam.CustomerClosure.
func (c *Closer) CloseCustomer(ctx context.Context, tx pgx.Tx, accountID string, cause iam.CustomerClosureCause) (bool, error) {
	closed, _, err := c.close(ctx, store.Tx{Queries: sqlc.New(tx), DB: tx}, order{account: accountID, cause: cause})
	return closed, err
}

// ForSupport closes an account, suspended or not, for an admin. The caller has checked
// who may. standing.ErrDeleted when it was closed already.
func (c *Closer) ForSupport(ctx context.Context, adminID, accountID, reason string) error {
	return c.run(ctx, order{account: accountID, cause: BySupport, adminID: adminID, reason: reason, may: func(s sqlc.ConsumerStatus) error {
		if s == sqlc.ConsumerStatusDELETED {
			return standing.ErrDeleted
		}
		return nil
	}})
}

// Close: POST /api/customer/v1/me/close {acknowledged: true}: the customer closes their
// own account, having proved just now that it is them. A suspended one cannot: that is
// for support, or a suspension would end by leaving and coming back.
func (c *Closer) Close(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	me, _ := iam.ActorFrom(ctx)
	var in struct {
		Acknowledged bool `json:"acknowledged"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if !in.Acknowledged {
		return errAcknowledge
	}
	if err := iam.RequireRecentSignIn(me); err != nil {
		return err
	}
	// Suspended or closed since the request was let in.
	err := c.run(ctx, order{account: me.ID, cause: ByCustomer, customerID: me.ID, may: func(s sqlc.ConsumerStatus) error {
		return iam.CustomerRefusal(string(s), c.SupportEmail)
	}})
	if errors.Is(err, standing.ErrNotFound) {
		return iam.CustomerRefusal("", c.SupportEmail)
	}
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Your account is closed", map[string]any{"closed": true})
}
