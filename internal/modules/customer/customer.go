// Package customer is the Customer module: a customer's profile and whether they
// may use DailyBread, the customer session's reads (Go ADR-0002 §3.1), what the
// storefront asks about a saved address, their addresses and chosen markets, and the
// ERP's customers (docs/customer/customer.md).
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is under internal/.
package customer

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/closure"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/directory"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/names"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/places"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/profile"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/standing"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the module needs from Geography.
type Geography interface {
	session.Geography
	directory.Geography
}

// Module is the Customer module as the app sees it.
type Module struct {
	sessions  *session.Contributor
	store     *store.Store
	profile   profile.Handlers
	places    places.Handlers
	directory directory.Handlers
	closer    *closure.Closer
}

// What other modules ask about a customer's addresses.
type (
	// DB is a caller's connection.
	DB = session.DB
	// Serviceability is the geographic context of a point as customers are told it.
	Serviceability = session.Serviceability
)

// Admins answers the admins' names for an account's history (IAM).
type Admins = directory.Admins

// SignIns is what IAM keeps of a customer and answers about it: needed to close an account.
type SignIns interface {
	closure.SignIns
	directory.SignIns
}

// NamesImported is what ImportNames found and did.
type NamesImported = names.Result

// ErrNoAddress: the customer has no such address, whoever else may.
var ErrNoAddress = session.ErrNoAddress

// AddressPin is where one of the customer's own addresses is; ErrNoAddress for any
// other id. Read on db.
func (*Module) AddressPin(ctx context.Context, db DB, customerID, addressID string) (geography.EvalPoint, error) {
	return session.Pin(ctx, db, customerID, addressID)
}

// Describe tells a customer about a point: Geography's answer, put as every
// customer surface puts it.
func Describe(p geography.PointResult) Serviceability { return session.Describe(p) }

// New returns the module over db (a pool, or a transaction in tests). supportEmail is
// who a suspended customer is told to ask.
func New(db store.TxDB, geo Geography, supportEmail string) *Module {
	s := store.New(db)
	closer := &closure.Closer{Store: s, SupportEmail: supportEmail}
	return &Module{sessions: session.New(db, geo), store: s, profile: profile.Handlers{Store: s}, closer: closer,
		places:    places.Handlers{Store: s, Geography: geo, SupportEmail: supportEmail},
		directory: directory.Handlers{Store: s, Geography: geo, Closer: closer}}
}

// UseAdmins sets who answers the admins' names.
func (m *Module) UseAdmins(a Admins) { m.directory.Admins = a }

// UseSignIns sets who answers for the customers' sign-ins. Until then no account can
// be closed.
func (m *Module) UseSignIns(s SignIns) { m.closer.SignIns, m.directory.SignIns = s, s }

// Closure closes the account of a customer whose Clerk user is gone.
func (m *Module) Closure() iam.CustomerClosure { return m.closer }

// Admission decides whether an account IAM writes may be active.
func (*Module) Admission() iam.CustomerAdmission { return standing.Admission{} }

// ImportNames tells apart the names kept as one string, with what Clerk gave
// (cmd/customernames). Without apply it only counts.
func (m *Module) ImportNames(ctx context.Context, from names.Source, apply bool) (NamesImported, error) {
	return names.Import(ctx, m.store, from, apply)
}

// Name implements app.Module.
func (*Module) Name() string { return "customer" }

// RegisterRoutes implements app.Module. IAM serves the session.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	r.Customer.Handle("GET /api/customer/v1/me", auth.Required, m.profile.Get)
	r.Customer.Handle("PATCH /api/customer/v1/me", auth.Required, m.profile.Update)
	// Then a recent sign-in (closure.Close).
	r.Customer.Handle("POST /api/customer/v1/me/close", auth.Required, m.closer.Close)
	r.Customer.Handle("GET /api/customer/v1/addresses", auth.Required, m.places.List)
	r.Customer.Handle("POST /api/customer/v1/addresses", auth.Required, m.places.Create)
	r.Customer.Handle("PUT /api/customer/v1/addresses/{id}", auth.Required, m.places.Update)
	r.Customer.Handle("DELETE /api/customer/v1/addresses/{id}", auth.Required, m.places.Delete)
	r.Customer.Handle("PATCH /api/customer/v1/addresses/{id}/default", auth.Required, m.places.SetDefault)
	r.Customer.Handle("PUT /api/customer/v1/markets/{slug}", auth.Required, m.places.Choose)
	r.Customer.Handle("DELETE /api/customer/v1/markets/{slug}", auth.Required, m.places.Remove)

	const p = " /api/admin/v1/customers"
	read := iam.Permission(iam.PermCustomersProfilesRead)
	r.Admin.Handle("GET"+p+"/summary", read, m.directory.Summary)
	r.Admin.Handle("GET"+p+"/accounts", read, m.directory.List)
	r.Admin.Handle("GET"+p+"/accounts/{id}", read, m.directory.Get)
	r.Admin.Handle("GET"+p+"/accounts/{id}/history", read, m.directory.History)
	r.Admin.Handle("POST"+p+"/lookup", read, m.directory.Lookup)
	// Then a GLOBAL scope (directory.decide).
	r.Admin.Handle("POST"+p+"/accounts/{id}/suspend", iam.Permission(iam.PermCustomersAccountsSuspend), m.directory.Suspend)
	r.Admin.Handle("POST"+p+"/accounts/{id}/reinstate", iam.Permission(iam.PermCustomersAccountsReinstate), m.directory.Reinstate)
	r.Admin.Handle("POST"+p+"/accounts/{id}/close", iam.Permission(iam.PermCustomersAccountsClose), m.directory.Close)
}

// CustomerSession implements iam.CustomerSessions.
func (m *Module) CustomerSession(ctx context.Context, customerID string) (any, error) {
	return m.sessions.CustomerSession(ctx, customerID)
}

var _ iam.CustomerSessions = (*Module)(nil)
