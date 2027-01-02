// Package session is the Customer module's session payload: the profile, the
// address book with each address's serviceability, and the markets
// (getCustomerSession). IAM calls it through the customer Module.
package session

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the module needs from Geography, through its contract:
//
//   - PointPolicyIn, the geographic context of each saved pin (geography slice
//     10). Customer Management composes it into each address's
//     `serviceability`; the rules stay Geography's.
//   - ListedMarketsIn, the markets customers browse (listed MarketplaceAreas).
//     The customer's chosen markets (ConsumerMarket, Customer Management's
//     table) are keyed by the area id; a row for an area that is no longer
//     listed is not offered, and an address joins the market its pin is
//     placed in only while that market is listed.
//
// Both are read on the connection they are given: a write asks in its transaction.
type Geography interface {
	PointPolicyIn(ctx context.Context, db geography.DB, ps []geography.EvalPoint, at time.Time) ([]geography.PointResult, error)
	ListedMarketsIn(ctx context.Context, db geography.DB) ([]geography.ListedMarket, error)
}

// Contributor answers iam.CustomerSessions.
type Contributor struct {
	db  DB
	geo Geography
}

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// New reads through db and asks Geography for what lies at each pin.
func New(db DB, geo Geography) *Contributor {
	return &Contributor{db, geo}
}

// Account is @repo/types' CustomerAccount: a customer as they see themselves.
type Account struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	// FullName is a name from before there were two, kept as it was given until the
	// customer completes theirs. Nothing writes it.
	FullName *string `json:"fullName"`
	// Phone is how to reach them. Nobody has verified it.
	Phone     *string    `json:"phone"`
	Status    string     `json:"status"`
	UpdatedAt httpx.Time `json:"updatedAt"`
}

// Profile reads the customer's own account. One closed since the request was let in
// answers as a closed one does.
func Profile(ctx context.Context, q *sqlc.Queries, customerID string) (Account, error) {
	p, err := q.CustomerProfile(ctx, customerID)
	if err != nil {
		return Account{}, err
	}
	if p.Status == string(sqlc.ConsumerStatusDELETED) {
		return Account{}, iam.CustomerRefusal(p.Status, "")
	}
	return Account{ID: p.ID, Email: p.Email.String, FirstName: text(p.FirstName), LastName: text(p.LastName), FullName: text(p.FullName),
		Phone: text(p.Phone), Status: p.Status, UpdatedAt: httpx.Time(p.UpdatedAt.Time)}, nil
}

// session is CustomerSessionData (getCustomerSession).
type session struct {
	Customer          Account   `json:"customer"`
	Addresses         []Address `json:"addresses"`
	Markets           []Market  `json:"markets"`
	DefaultMarketSlug *string   `json:"defaultMarketSlug"`
	DefaultAddressID  *string   `json:"defaultAddressId"`
}

// CustomerSession implements iam.CustomerSessions.
func (m *Contributor) CustomerSession(ctx context.Context, customerID string) (any, error) {
	me, err := Profile(ctx, sqlc.New(m.db), customerID)
	if err != nil {
		return nil, err
	}
	kept, err := Read(ctx, m.db, customerID)
	if err != nil {
		return nil, err
	}
	places, err := Locate(ctx, m.db, m.geo, kept.Points())
	if err != nil {
		return nil, err
	}
	book := Compose(kept, places)
	return session{
		Customer:  me,
		Addresses: book.Addresses, Markets: book.Markets,
		DefaultMarketSlug: book.DefaultMarketSlug, DefaultAddressID: book.DefaultAddressID,
	}, nil
}

var _ iam.CustomerSessions = (*Contributor)(nil)
