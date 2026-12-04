// Package geography is Country → City → Zone. In 8D it is a skeleton holding
// what the customer session needs (Go ADR-0002 §3.1): the operating cities
// with their geometry, and the pure point/zone rules of @repo/geo. Read-only:
// Express writes these tables.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/geo (model and rules) and
// internal/store (loading, with Express's 60 s cache).
package geography

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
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

// Module is Geography as the app sees it.
type Module struct{ cities *store.Cities }

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB) *Module { return &Module{cities: store.NewCities(db)} }

// Name implements app.Module.
func (*Module) Name() string { return "geography" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// OperatingCities is getOperatingCities: every ACTIVE city of a country open
// to customers, with its ACTIVE zones, cached for 60 s as Express caches it.
func (m *Module) OperatingCities(ctx context.Context) ([]City, error) {
	return m.cities.OperatingCities(ctx)
}
