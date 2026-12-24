// Package customer is the Customer module (accounts' profile data, addresses,
// markets). It is a skeleton holding the customer session's reads (Go ADR-0002
// §3.1) and the outlets a customer may be offered, for the browsing pages that
// are still the Express backend's (merchant PLAN 4.9). Read-only: Express writes
// its tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is under internal/.
package customer

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/outlets"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the module needs from Geography (see session.Geography).
type Geography = session.Geography

// Module is the Customer module as the app sees it.
type Module struct {
	sessions *session.Contributor
	outlets  *outlets.Handlers
}

// What Merchant Management answers about outlets (package outlets).
type (
	Merchants     = outlets.Merchants
	OutletQuery   = outlets.Query
	Outlet        = outlets.Outlet
	OutletMarket  = outlets.Market
	OutletProfile = outlets.Profile
	OutletDay     = outlets.Day
)

// UseMerchants sets the source of the outlets (Merchant Management).
func (m *Module) UseMerchants(s Merchants) { m.outlets.Merchants = s }

// New returns the module over db (a pool, or a transaction in tests).
func New(db session.DB, geo Geography) *Module {
	return &Module{sessions: session.New(db, geo), outlets: &outlets.Handlers{}}
}

// Name implements app.Module.
func (*Module) Name() string { return "customer" }

// RegisterRoutes implements app.Module.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	// Never routed by the gateway; the Express backend's customer pages ask it
	// until they move.
	r.Internal.Handle("POST /internal/v1/customer/outlets/trading", auth.Required, m.outlets.Trading)
}

// CustomerSession implements iam.CustomerSessions.
func (m *Module) CustomerSession(ctx context.Context, customerID string) (any, error) {
	return m.sessions.CustomerSession(ctx, customerID)
}

var _ iam.CustomerSessions = (*Module)(nil)
