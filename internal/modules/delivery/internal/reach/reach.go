// Package reach is whether an outlet's food can be brought to a point, and how
// long that should take. Pure. The rule is the Express backend's, unchanged
// (lib/delivery/{radius,distance}.ts, customer.discovery.ts): an outlet reaches as
// far as the radius it chose, and Geography permits an arrangement there.
package reach

import "math"

// The radius an outlet delivers within, in kilometres: the platform's where it
// chose none, and never outside the bounds, whatever is stored.
const (
	DefaultKm = 10.0
	MinKm     = 0.5
	MaxKm     = 30.0
)

// Point is a position.
type Point struct{ Latitude, Longitude float64 }

// Box is a rectangle of coordinates.
type Box struct{ MinLatitude, MaxLatitude, MinLongitude, MaxLongitude float64 }

// earth is the IUGG mean radius, metres.
const earth = 6_371_008.8

// Distance is the great circle between two points, in metres.
func Distance(a, b Point) float64 {
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	lat, lng := math.Sin(rad(b.Latitude-a.Latitude)/2), math.Sin(rad(b.Longitude-a.Longitude)/2)
	h := lat*lat + math.Cos(rad(a.Latitude))*math.Cos(rad(b.Latitude))*lng*lng
	return 2 * earth * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Radius is how far an outlet delivers, in metres.
func Radius(km *float64) float64 {
	chosen := DefaultKm
	if km != nil && *km > 0 && !math.IsInf(*km, 0) { // NaN compares false
		chosen = *km
	}
	return math.Min(math.Max(chosen, MinKm), MaxKm) * 1000
}

// Around contains every point an outlet could deliver to p from. It is larger
// than that where it has to be, never smaller: Distance decides.
func Around(p Point) Box {
	const perDegree = 111_320.0
	lat := MaxKm * 1000 / perDegree
	worst := math.Min(89.9, math.Abs(p.Latitude)+lat)
	lng := MaxKm * 1000 / (perDegree * math.Max(0.01, math.Cos(worst*math.Pi/180)))
	return Box{MinLatitude: math.Max(-90, p.Latitude-lat), MaxLatitude: math.Min(90, p.Latitude+lat),
		MinLongitude: math.Max(-180, p.Longitude-lng), MaxLongitude: math.Min(180, p.Longitude+lng)}
}

// How long a delivery is reckoned to take: road distance from the straight line,
// at a rider's speed in town, with a courier to find and food to collect.
const (
	roadFactor    = 1.35
	speedKmh      = 20.0
	pickupMinutes = 6.0
	spreadMinutes = 5.0
	fallbackPrep  = 20
)

// Estimate is a range of minutes. prep is the slowest dish's; 0 when none is known.
func Estimate(meters float64, prep int) (from, to int) {
	if prep <= 0 {
		prep = fallbackPrep
	}
	mid := float64(prep) + math.Max(0, meters)/1000*roadFactor/speedKmh*60 + pickupMinutes
	round := func(v float64) int { return int(math.Floor(v + 0.5)) }
	return max(5, round(mid-spreadMinutes)), max(10, round(mid+spreadMinutes))
}
