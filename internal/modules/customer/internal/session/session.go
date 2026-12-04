// Package session is the Customer module's session payload: the profile, the
// address book with each address's serviceability, and the markets
// (getCustomerSession). IAM calls it through the customer Module.
package session

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Cities is what the module needs from Geography.
type Cities interface {
	OperatingCities(ctx context.Context) ([]geography.City, error)
}

// Contributor answers iam.CustomerSessions.
type Contributor struct {
	q      *sqlc.Queries
	cities Cities
}

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// New reads through db and asks cities for the operating cities.
func New(db DB, cities Cities) *Contributor {
	return &Contributor{q: sqlc.New(db), cities: cities}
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
	Customer         account   `json:"customer"`
	Addresses        []address `json:"addresses"`
	Markets          []market  `json:"markets"`
	DefaultCitySlug  *string   `json:"defaultCitySlug"`
	DefaultAddressID *string   `json:"defaultAddressId"`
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
		DefaultCitySlug: book.defaultCitySlug, DefaultAddressID: book.defaultAddressID,
	}, nil
}

var _ iam.CustomerSessions = (*Contributor)(nil)
