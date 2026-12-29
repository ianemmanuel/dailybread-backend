// Package storefront is what customers read: the places and dishes of a market or
// around a point, an outlet and an item in full, and what a selection costs. It is
// the only backend that answers any of it (docs/storefront.md).
//
// It composes and owns no table. Each part of an answer is its owner's:
//
//	Merchant Management     which outlets trade, when they open, what they present
//	Catalogue               what they sell, on which menus, and what can be had
//	Delivery & Fulfilment   whether an outlet delivers to a point
//	Geography               markets, points and countries
//	Promotions, Tax         what comes off a price, and the tax of it
//
// Search & Discovery is its package discovery, apart from the pages and the quote.
//
// This root package is the module's contract and wiring only (Go ADR-0001 rule 1).
package storefront

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/discovery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/page"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/preview"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/quote"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Deps are the modules it composes.
type Deps struct {
	Merchants  *merchant.Module
	Catalogue  *catalogue.Module
	Geography  *geography.Module
	Customers  *customer.Module
	Delivery   *delivery.Module
	Promotions *promotions.Module
	Tax        *tax.Module
}

// Media signs the links to merchants' logos and covers.
type Media = market.Media

// Module is the storefront as the app sees it.
type Module struct{ s *market.Sources }

// New returns the module; its answers are read in snapshots begun on db.
func New(db market.Pool, d Deps) *Module {
	return &Module{&market.Sources{Merchants: d.Merchants, Catalogue: d.Catalogue, Geography: d.Geography, Customers: d.Customers,
		Delivery: d.Delivery, Promotions: d.Promotions, Tax: d.Tax, Pool: db}}
}

// UseMedia wires the bucket of the logos and covers; without it there are none.
func (m *Module) UseMedia(p Media) { m.s.Media = p }

// Name implements app.Module.
func (*Module) Name() string { return "storefront" }

// RegisterRoutes implements app.Module. The customer routes are public: a signed-in
// customer is known only to find their own saved address.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	const p = " /api/customer/v1"
	d, g := &discovery.Handlers{Sources: m.s}, &page.Handlers{Sources: m.s}
	r.Customer.Handle("GET"+p+"/discovery/outlets", auth.Public, d.Outlets)
	r.Customer.Handle("GET"+p+"/discovery/meals", auth.Public, d.Meals)
	r.Customer.Handle("GET"+p+"/discovery/cities/{slug}/outlets", auth.Public, d.CityOutlets)
	r.Customer.Handle("GET"+p+"/discovery/cities/{slug}/meals", auth.Public, d.CityMeals)
	r.Customer.Handle("GET"+p+"/outlets/{outletId}", auth.Public, g.Outlet)
	r.Customer.Handle("GET"+p+"/meals/{mealId}", auth.Public, g.Meal)
	r.Customer.Handle("POST"+p+"/selection-quotes", auth.Public, quote.Quoter{Sources: m.s}.Post)
	v := &preview.Handlers{Sources: m.s}
	r.Merchant.Handle("GET /api/merchant/v1/menu-pricing", m.s.Merchants.CatalogueReadPolicy(), v.Get)
	r.Internal.Handle("POST /internal/v1/merchants/selling", auth.Required, v.Selling)
}

// The selection quote contract, for whoever takes orders (package quote says what
// it guarantees, and what is left to them).
type (
	// DB is a caller's connection.
	DB = market.DB
	// Selection is what somebody wants from one outlet, and the key of the quote
	// they agreed to.
	Selection     = quote.Selection
	SelectionLine = quote.Line
	SelectionPart = quote.Part
	// Quote is what it costs and what is wrong with it: enough to keep as the
	// record of what was bought.
	Quote        = quote.Quote
	QuoteProblem = quote.Problem
)

// What became of the price a customer agreed to: an order needs ReviewSame.
const (
	ReviewNone      = quote.ReviewNone
	ReviewSame      = quote.ReviewSame
	ReviewPrice     = quote.ReviewPrice
	ReviewDifferent = quote.ReviewDifferent
)

// Quote quotes a selection as of now, reading everything on db: an order is taken
// on the quote read in its own transaction.
func (m *Module) Quote(ctx context.Context, db DB, s Selection, now time.Time) (Quote, error) {
	return quote.Quoter{Sources: m.s}.Quote(ctx, db, s, now)
}
