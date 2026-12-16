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
)

// Geography is what the module needs from Geography, through its contract:
//
//   - PointPolicy, the geographic context of each saved pin (geography slice
//     10). Customer Management composes it into each address's
//     `serviceability`; the rules stay Geography's.
//   - ListedMarkets, the markets customers browse (listed MarketplaceAreas).
//     The customer's chosen markets (ConsumerMarket, Customer Management's
//     table) are keyed by the area id; a row for an area that is no longer
//     listed is not offered, and an address joins the market its pin is
//     placed in only while that market is listed.
type Geography interface {
	PointPolicy(ctx context.Context, ps []geography.EvalPoint, at time.Time) ([]geography.PointResult, error)
	ListedMarkets(ctx context.Context) ([]geography.ListedMarket, error)
}

// Contributor answers iam.CustomerSessions.
type Contributor struct {
	q   *sqlc.Queries
	geo Geography
	now func() time.Time
}

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// New reads through db and asks Geography for what lies at each pin.
func New(db DB, geo Geography) *Contributor {
	return &Contributor{q: sqlc.New(db), geo: geo, now: time.Now}
}

// account is @repo/types' CustomerAccount (loadCustomerContext's toDomain).
type account struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	FullName  *string `json:"fullName"`
	Phone     *string `json:"phone"`
	CountryID *string `json:"countryId"`
	Status    string  `json:"status"`
}

// session is CustomerSessionData (getCustomerSession).
type session struct {
	Customer          account   `json:"customer"`
	Addresses         []address `json:"addresses"`
	Markets           []market  `json:"markets"`
	DefaultMarketSlug *string   `json:"defaultMarketSlug"`
	DefaultAddressID  *string   `json:"defaultAddressId"`
}

// CustomerSession implements iam.CustomerSessions.
func (m *Contributor) CustomerSession(ctx context.Context, customerID string) (any, error) {
	p, err := m.q.CustomerProfile(ctx, customerID)
	if err != nil {
		return nil, err
	}
	book, err := m.addressBook(ctx, customerID)
	if err != nil {
		return nil, err
	}
	return session{
		Customer: account{
			ID: p.ID, Email: p.Email, FullName: text(p.FullName), Phone: text(p.Phone),
			CountryID: text(p.CountryId), Status: p.Status,
		},
		Addresses: book.addresses, Markets: book.markets,
		DefaultMarketSlug: book.defaultMarketSlug, DefaultAddressID: book.defaultAddressID,
	}, nil
}

var _ iam.CustomerSessions = (*Contributor)(nil)
