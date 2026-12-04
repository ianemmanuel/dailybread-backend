// Package store loads Geography's operating cities (sqlc queries in
// store/queries) and caches them as Express does.
package store

import (
	"context"
	"sync"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
)

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// cacheTTL is Express's CACHE_TTL_MS: geometry is admin-curated and changes on
// the order of weeks, and reading every boundary per request would be the
// heaviest thing the customer API does. Not invalidated by writes, by design
// (correct on every instance without coordination).
const cacheTTL = 60 * time.Second

// Cities is the operating-cities read with its cache.
type Cities struct {
	q   *sqlc.Queries
	now func() time.Time

	mu     sync.Mutex
	at     time.Time
	cities []geo.City
}

// NewCities reads through db.
func NewCities(db DB) *Cities { return &Cities{q: sqlc.New(db), now: time.Now} }

// OperatingCities is getOperatingCities: every ACTIVE city of a country open
// to customers, with its ACTIVE zones. Cached for cacheTTL. The slice is
// shared: callers must not modify it.
func (m *Cities) OperatingCities(ctx context.Context) ([]geo.City, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cities != nil && m.now().Sub(m.at) < cacheTTL {
		return m.cities, nil
	}
	rows, err := m.q.OperatingCityRows(ctx)
	if err != nil {
		return nil, err
	}
	cities := make([]geo.City, 0, len(rows))
	ids := make([]string, 0, len(rows))
	index := map[string]int{}
	for _, r := range rows {
		c := geo.NewCity(r.ID, r.Name, r.Slug, r.CountryId, r.Status, r.Boundary, r.BoundingBox)
		c.Timezone = r.Timezone
		if r.Latitude.Valid && r.Longitude.Valid {
			c.Centroid = &geo.Point{Latitude: r.Latitude.Float64, Longitude: r.Longitude.Float64}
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
			zone := geo.NewZone(z.ID, z.Name, z.PublicName, z.Level, z.OperationalStatus, z.Status, z.Boundaries)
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
