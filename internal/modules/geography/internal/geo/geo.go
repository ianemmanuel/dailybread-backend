// Package geo is Geography's model and the pure point/zone rules of
// @repo/geo: cities and zones with their geometry, point resolution, and
// JavaScript's localeCompare for the orders Express produces.
package geo

import (
	"encoding/json"
	"errors"
	"unicode"
)

// A port of @repo/geo's point-in-polygon and zone capabilities
// (packages/geo/src/point-in-polygon.ts, capabilities.ts). Pure; the Express
// tests that pin the TypeScript pin this too (geo_test.go).

// Point is a WGS84 location.
type Point struct{ Latitude, Longitude float64 }

// Boundary is a GeoJSON Polygon or MultiPolygon. Only outer rings are tested,
// as in @repo/geo (holes are ignored).
type Boundary struct {
	multi [][][][2]float64 // a Polygon is a MultiPolygon of one
}

// parseBoundary reads a stored Polygon/MultiPolygon. Anything else, including
// the legacy `{}` an older clearCityBoundary wrote, is nil: normalizeBoundary.
func parseBoundary(raw []byte) *Boundary {
	if len(raw) == 0 {
		return nil
	}
	var head struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return nil
	}
	b, err := boundaryOf(head.Type, head.Coordinates)
	if err != nil || len(b.multi) == 0 {
		return nil
	}
	return b
}

var errNotABoundary = errors.New("geography: not a Polygon or MultiPolygon")

func boundaryOf(typ string, coords json.RawMessage) (*Boundary, error) {
	switch typ {
	case "Polygon":
		var p [][][2]float64
		if err := json.Unmarshal(coords, &p); err != nil {
			return nil, err
		}
		if len(p) == 0 {
			return &Boundary{}, nil
		}
		return &Boundary{multi: [][][][2]float64{p}}, nil
	case "MultiPolygon":
		var m [][][][2]float64
		if err := json.Unmarshal(coords, &m); err != nil {
			return nil, err
		}
		return &Boundary{multi: m}, nil
	}
	return nil, errNotABoundary
}

// Contains is isPointInCityBoundary / isPointInServiceArea: inside the outer
// ring of any polygon.
func (b *Boundary) Contains(p Point) bool {
	for _, poly := range b.multi {
		if len(poly) > 0 && pointInRing(p.Latitude, p.Longitude, poly[0]) {
			return true
		}
	}
	return false
}

// pointInRing is the ray-casting test, transcribed: x is longitude, y latitude.
func pointInRing(lat, lng float64, ring [][2]float64) bool {
	inside := false
	for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
		xi, yi := ring[i][0], ring[i][1]
		xj, yj := ring[j][0], ring[j][1]
		if (yi > lat) != (yj > lat) && lng < (xj-xi)*(lat-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// BoundingBox is City.boundingBox, a cached envelope of the boundary.
type BoundingBox struct{ North, South, East, West float64 }

func parseBox(raw []byte) *BoundingBox {
	var box map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &box) != nil {
		return nil
	}
	var v [4]float64
	for i, k := range []string{"north", "south", "east", "west"} {
		n, ok := box[k].(float64)
		if !ok {
			return nil
		}
		v[i] = n
	}
	return &BoundingBox{North: v[0], South: v[1], East: v[2], West: v[3]}
}

// ─── Zone capabilities (capabilities.ts) ──────────────────────────────────────

// Zone levels in rank order (ZONE_LEVEL_ORDER).
var zoneLevelOrder = []string{"REGISTRATION_ONLY", "MARKETPLACE", "PLATFORM_DELIVERY", "FULL_OPERATIONS"}

func zoneLevelRank(level string) int {
	for i, l := range zoneLevelOrder {
		if l == level {
			return i
		}
	}
	return -1
}

// Flags is ZoneCapabilityFlags: what a zone level permits.
type Flags struct {
	CanRegisterOutlet, CanListOnDemand, CanSelfDeliverOnDemand, CanPlatformDeliverOnDemand, CanOfferMealPlans bool
}

// zoneCapabilities is ZONE_CAPABILITIES.
var zoneCapabilities = map[string]Flags{
	"REGISTRATION_ONLY": {CanRegisterOutlet: true},
	"MARKETPLACE":       {CanRegisterOutlet: true, CanListOnDemand: true, CanSelfDeliverOnDemand: true},
	"PLATFORM_DELIVERY": {CanRegisterOutlet: true, CanListOnDemand: true, CanSelfDeliverOnDemand: true, CanPlatformDeliverOnDemand: true},
	"FULL_OPERATIONS":   {CanRegisterOutlet: true, CanListOnDemand: true, CanSelfDeliverOnDemand: true, CanPlatformDeliverOnDemand: true, CanOfferMealPlans: true},
}

// Capabilities is the part of ResolvedZoneCapabilities the Go callers read.
type Capabilities struct {
	BoundaryConfigured bool
	WithinCityBoundary bool
	CityActive         bool
	Zone               *Zone // the matched zone, nil when none
	IsOperational      bool
	Flags
}

// ResolveAtPoint is resolveCapabilities({by: "point"}) for a point in city.
// A zone whose stored boundaries are not a Polygon/MultiPolygon is an error,
// where Express throws a TypeError: both answer 500, never a guess.
func ResolveAtPoint(p Point, city City) (Capabilities, error) {
	c := Capabilities{CityActive: city.Status == "ACTIVE", BoundaryConfigured: city.Boundary != nil}
	c.WithinCityBoundary = city.Boundary != nil && city.Boundary.Contains(p)
	if !c.WithinCityBoundary {
		return c, nil
	}
	zone, err := matchZone(p, city.Zones)
	if err != nil {
		return c, err
	}
	c.Zone = zone
	level := "REGISTRATION_ONLY"
	if zone != nil {
		level = zone.Level
	}
	c.Flags = zoneCapabilities[level]
	c.IsOperational = c.CityActive && (zone == nil || zone.OperationalStatus == "ACTIVE")
	return c, nil
}

// matchZone: the ACTIVE zones holding the point, lowest level first, then by
// name (localeCompare); a stable sort, so exact ties keep the loaded order.
func matchZone(p Point, zones []Zone) (*Zone, error) {
	var best *Zone
	for i := range zones {
		z := &zones[i]
		if z.Status != "ACTIVE" {
			continue
		}
		if z.boundaryErr != nil {
			return nil, z.boundaryErr
		}
		if !z.boundary.Contains(p) {
			continue
		}
		if best == nil || zoneLevelRank(z.Level) < zoneLevelRank(best.Level) ||
			(z.Level == best.Level && LocaleCompare(z.Name, best.Name) < 0) {
			best = z
		}
	}
	return best, nil
}

// ─── localeCompare ───────────────────────────────────────────────────────────

// LocaleCompare approximates JavaScript's String.prototype.localeCompare
// (ICU, root collation) closely enough for the names it orders here, which
// only break ties: whitespace, then punctuation and symbols, then digits, then
// letters with case ignored; equal at that level, lowercase sorts before
// uppercase. Runes outside ASCII compare by code point after every letter, a
// known gap for accented names (a new dependency would be needed to close it).
func LocaleCompare(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if d := primary(ra[i]) - primary(rb[i]); d != 0 {
			return sign(d)
		}
	}
	if d := len(ra) - len(rb); d != 0 {
		return sign(d)
	}
	for i := range ra {
		if d := tertiary(ra[i]) - tertiary(rb[i]); d != 0 {
			return sign(d)
		}
	}
	return 0
}

const punctuationOrder = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

func primary(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return int(r)
	case r < 128 && indexRune(punctuationOrder, r) >= 0:
		return 100 + indexRune(punctuationOrder, r)
	case r >= '0' && r <= '9':
		return 200 + int(r-'0')
	case r >= 'a' && r <= 'z':
		return 300 + int(r-'a')
	case r >= 'A' && r <= 'Z':
		return 300 + int(r-'A')
	}
	return 1000 + int(r)
}

func tertiary(r rune) int {
	if r >= 'A' && r <= 'Z' {
		return 1
	}
	return 0
}

func indexRune(s string, r rune) int {
	for i, c := range s {
		if c == r {
			return i
		}
	}
	return -1
}

func sign(d int) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}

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
