// Package geography is Country → City → Zone (Go ADR-0003). It holds what
// the customer session needs (8D, Go ADR-0002 §3.1): the operating cities
// with their geometry, and the pure point/zone rules of @repo/geo; and, since
// geography slice 3, the country reads (C1, C3, P7). Read-only: Express
// writes these tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/geo (model and rules),
// internal/store (loading, with Express's 60 s cache) and internal/countries
// (the country routes).
package geography

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/countries"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The model, documented in internal/geo.
type (
	City         = geo.City
	Zone         = geo.Zone
	Point        = geo.Point
	Boundary     = geo.Boundary
	BoundingBox  = geo.BoundingBox
	Capabilities = geo.Capabilities
	Flags        = geo.Flags
)

// NewCity builds a city from its stored columns (geometry as GeoJSON).
func NewCity(id, name, slug, countryID, status string, boundary, boundingBox []byte) City {
	return geo.NewCity(id, name, slug, countryID, status, boundary, boundingBox)
}

// NewZone builds a zone from its stored columns.
func NewZone(id, name, publicName, level, operationalStatus, status string, boundaries []byte) Zone {
	return geo.NewZone(id, name, publicName, level, operationalStatus, status, boundaries)
}

// FindCityForPoint is the first city whose boundary holds p, or nil.
func FindCityForPoint(cities []City, p Point) *City { return geo.FindCityForPoint(cities, p) }

// ResolveAtPoint is what city holds at p: boundary, zone and capabilities.
func ResolveAtPoint(p Point, city City) (Capabilities, error) { return geo.ResolveAtPoint(p, city) }

// LocaleCompare is JavaScript's String.prototype.localeCompare (ICU, en-US)
// for ASCII; other characters compare by code point.
func LocaleCompare(a, b string) int { return geo.LocaleCompare(a, b) }

// What the country routes read from the modules that own the data: Merchant
// Management (merchant accounts and types), Compliance (document types) and
// Finance (payment methods and its TEMPORARY readiness copy). Geography
// declares them; internal/app wires the owners.
type (
	Merchants     = countries.Merchants
	DocumentTypes = countries.DocumentTypes
	Finance       = countries.Finance
)

// Deps are the other modules Geography reads through.
type Deps struct {
	Merchants     Merchants
	DocumentTypes DocumentTypes
	Finance       Finance
}

// Module is Geography as the app sees it.
type Module struct {
	cities    *store.Cities
	countries *countries.Handlers
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB, d Deps) *Module {
	return &Module{
		cities: store.NewCities(db),
		countries: &countries.Handlers{Store: store.NewCountries(db),
			Merchants: d.Merchants, DocumentTypes: d.DocumentTypes, Finance: d.Finance},
	}
}

// Name implements app.Module.
func (*Module) Name() string { return "geography" }

// RegisterRoutes implements app.Module: the country reads (slice 3). Every
// write on these paths stays in Express until slice 4; the gateway sends Go
// only these GETs. A trailing slash is the same route, as in Express.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsGeographyRead)
	h := m.countries
	r.Admin.Handle("GET /api/admin/v1/countries", read, h.List)
	r.Admin.Handle("GET /api/admin/v1/countries/{$}", read, h.List)
	r.Admin.Handle("GET /api/admin/v1/countries/{countryRef}", read, h.Get)
	r.Admin.Handle("GET /api/admin/v1/countries/{countryRef}/{$}", read, h.Get)
	// Any signed-in merchant user, as Express's merchantAuthChain (no state gate).
	r.Merchant.Handle("GET /api/meta/v1/countries", auth.Required, h.Onboarding)
	r.Merchant.Handle("GET /api/meta/v1/countries/{$}", auth.Required, h.Onboarding)
}

// OperatingCities is getOperatingCities: every ACTIVE city of a country open
// to customers, with its ACTIVE zones, cached for 60 s as Express caches it.
func (m *Module) OperatingCities(ctx context.Context) ([]City, error) {
	return m.cities.OperatingCities(ctx)
}
