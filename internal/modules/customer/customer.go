// Package customer is the Customer module (accounts' profile data, addresses,
// markets). In 8D it is a skeleton holding the customer session's reads (Go
// ADR-0002 §3.1). Read-only: Express writes these tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/session.
package customer

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the module needs from Geography (see session.Geography).
type Geography = session.Geography

// Module is the Customer module as the app sees it.
type Module struct{ sessions *session.Contributor }

// New returns the module over db (a pool, or a transaction in tests).
func New(db session.DB, geo Geography) *Module { return &Module{sessions: session.New(db, geo)} }

// Name implements app.Module.
func (*Module) Name() string { return "customer" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// CustomerSession implements iam.CustomerSessions.
func (m *Module) CustomerSession(ctx context.Context, customerID string) (any, error) {
	return m.sessions.CustomerSession(ctx, customerID)
}

var _ iam.CustomerSessions = (*Module)(nil)
