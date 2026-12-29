// Package customer is the Customer module (accounts' profile data, addresses,
// markets). So far it holds the customer session's reads (Go ADR-0002
// §3.1) and what the storefront asks about a saved address. Read-only: Express writes
// its tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is under internal/.
package customer

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the module needs from Geography (see session.Geography).
type Geography = session.Geography

// Module is the Customer module as the app sees it.
type Module struct {
	sessions *session.Contributor
}

// What other modules ask about a customer's addresses.
type (
	// DB is a caller's connection.
	DB = session.DB
	// Serviceability is the geographic context of a point as customers are told it.
	Serviceability = session.Serviceability
)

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

// New returns the module over db (a pool, or a transaction in tests).
func New(db session.DB, geo Geography) *Module {
	return &Module{sessions: session.New(db, geo)}
}

// Name implements app.Module.
func (*Module) Name() string { return "customer" }

// RegisterRoutes implements app.Module. None: the Express backend serves
// the account, address and market routes; IAM serves the session.
func (*Module) RegisterRoutes(httpx.Routes) {}

// CustomerSession implements iam.CustomerSessions.
func (m *Module) CustomerSession(ctx context.Context, customerID string) (any, error) {
	return m.sessions.CustomerSession(ctx, customerID)
}

var _ iam.CustomerSessions = (*Module)(nil)
