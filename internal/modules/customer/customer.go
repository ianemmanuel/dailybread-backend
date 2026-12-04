// Package customer is the Customer module (accounts' profile data, addresses,
// markets). In 8D it is a skeleton holding the customer session's reads (Go
// ADR-0002 §3.1). Read-only: Express writes these tables.
package customer

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Cities is what the module needs from Geography.
type Cities interface {
	OperatingCities(ctx context.Context) ([]geography.City, error)
}

// Module is the Customer module as the app sees it.
type Module struct {
	q      *sqlc.Queries
	cities Cities
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db sqlc.DBTX, cities Cities) *Module { return &Module{q: sqlc.New(db), cities: cities} }

// Name implements app.Module.
func (*Module) Name() string { return "customer" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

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
func (m *Module) CustomerSession(ctx context.Context, customerID string) (any, error) {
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

var _ iam.CustomerSessions = (*Module)(nil)
