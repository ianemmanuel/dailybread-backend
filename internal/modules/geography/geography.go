// Package geography is Country → City → Zone. In 8D it is a skeleton holding
// what the customer session needs (Go ADR-0002 §3.1): the operating cities
// with their geometry, and the pure point/zone rules of @repo/geo. Read-only:
// Express writes these tables.
package geography

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// City is an operating city with what point resolution needs.
type City struct {
	ID, Name, Slug, CountryID, Timezone, Status string
	Centroid                                    *Point // map fly-to only, never a location
	Boundary                                    *Boundary
	BoundingBox                                 *BoundingBox
	Zones                                       []Zone // ACTIVE zones, in the order loaded
}

// Zone is an ACTIVE zone: Name is operational vocabulary, PublicName the only
// name a customer sees.
type Zone struct {
	ID, Name, PublicName, Level, OperationalStatus, Status string

	boundary    *Boundary
	boundaryErr error
}

// cacheTTL is Express's CACHE_TTL_MS: geometry is admin-curated and changes on
// the order of weeks, and reading every boundary per request would be the
// heaviest thing the customer API does. Not invalidated by writes, by design
// (correct on every instance without coordination).
const cacheTTL = 60 * time.Second

// Module is Geography as the app sees it.
type Module struct {
	q   *sqlc.Queries
	now func() time.Time

	mu     sync.Mutex
	at     time.Time
	cities []City
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db sqlc.DBTX) *Module { return &Module{q: sqlc.New(db), now: time.Now} }

// Name implements app.Module.
func (*Module) Name() string { return "geography" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// OperatingCities is getOperatingCities: every ACTIVE city of a country open
// to customers, with its ACTIVE zones. Cached for cacheTTL. The slice is
// shared: callers must not modify it.
func (m *Module) OperatingCities(ctx context.Context) ([]City, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cities != nil && m.now().Sub(m.at) < cacheTTL {
		return m.cities, nil
	}
	rows, err := m.q.OperatingCityRows(ctx)
	if err != nil {
		return nil, err
	}
	cities := make([]City, 0, len(rows))
	ids := make([]string, 0, len(rows))
	index := map[string]int{}
	for _, r := range rows {
		c := NewCity(r.ID, r.Name, r.Slug, r.CountryId, r.Status, r.Boundary, r.BoundingBox)
		c.Timezone = r.Timezone
		if r.Latitude.Valid && r.Longitude.Valid {
			c.Centroid = &Point{Latitude: r.Latitude.Float64, Longitude: r.Longitude.Float64}
		}
		index[r.ID] = len(cities)
		cities = append(cities, c)
		ids = append(ids, r.ID)
	}
	if len(ids) > 0 {
		zones, err := m.q.ActiveZoneRows(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, z := range zones {
			zone := NewZone(z.ID, z.Name, z.PublicName, z.Level, z.OperationalStatus, z.Status, z.Boundaries)
			i := index[z.CityId]
			cities[i].Zones = append(cities[i].Zones, zone)
		}
	}
	m.cities, m.at = cities, m.now()
	return cities, nil
}

// zoneBoundary reads Zone.boundaries the way isPointInServiceArea treats it,
// without normalisation: "Polygon" is a Polygon and anything else is read as a
// MultiPolygon. What Express cannot read (it throws) is an error here.
func zoneBoundary(raw []byte) (*Boundary, error) {
	var head struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, err
	}
	if head.Type != "Polygon" {
		head.Type = "MultiPolygon"
	}
	return boundaryOf(head.Type, head.Coordinates)
}

// NewCity builds a City from its stored columns: boundary and boundingBox are
// the raw JSON, normalised as Express normalises them (anything that is not a
// Polygon/MultiPolygon, or a box without four numbers, reads as unset).
func NewCity(id, name, slug, countryID, status string, boundary, boundingBox []byte) City {
	return City{ID: id, Name: name, Slug: slug, CountryID: countryID, Status: status,
		Boundary: parseBoundary(boundary), BoundingBox: parseBox(boundingBox)}
}

// NewZone builds a Zone from its stored columns (boundaries is the raw JSON).
func NewZone(id, name, publicName, level, operationalStatus, status string, boundaries []byte) Zone {
	z := Zone{ID: id, Name: name, PublicName: publicName, Level: level, OperationalStatus: operationalStatus, Status: status}
	z.boundary, z.boundaryErr = zoneBoundary(boundaries)
	return z
}

// FindCityForPoint is findCityForPoint: the first city (in loaded order) whose
// bounding box and boundary hold the point. A city with no boundary never
// matches: without geometry there is no claim it could make.
func FindCityForPoint(cities []City, p Point) *City {
	for i := range cities {
		c := &cities[i]
		if c.Boundary == nil {
			continue
		}
		if b := c.BoundingBox; b != nil &&
			(p.Latitude < b.South || p.Latitude > b.North || p.Longitude < b.West || p.Longitude > b.East) {
			continue
		}
		if c.Boundary.Contains(p) {
			return c
		}
	}
	return nil
}
