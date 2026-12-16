package policy

import (
	"context"
	"errors"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
)

// Point is a WGS 84 position.
type Point struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Placement is where a point falls: the authorized, non-retired area that
// holds it (the lowest id on a shared edge) and that area's non-retired zone
// holding it. Empty strings when none; the JSON form uses nulls.
type Placement struct {
	CountryID, MarketplaceAreaID, AreaPublicName, AreaSlug, Timezone string
	OperationalZoneID, ZonePublicName, ZoneState                     string // ZoneState: DRAFT | ACTIVE
}

// PlacementOf reads a point's placement from its facts.
func PlacementOf(f store.Facts) Placement {
	var p Placement
	if f.Area != nil {
		p.CountryID, p.MarketplaceAreaID, p.AreaPublicName, p.AreaSlug, p.Timezone = f.Area.CountryID, f.Area.ID, f.Area.PublicName, f.Area.Slug, f.Area.Timezone
	}
	if f.Zone != nil {
		p.OperationalZoneID, p.ZonePublicName, p.ZoneState = f.Zone.ID, f.Zone.PublicName, "DRAFT"
		if f.Zone.Active {
			p.ZoneState = "ACTIVE"
		}
	}
	return p
}

// PointResult is point policy for one point (decision D3): its placement,
// each capability's state, and whether the ground is geographically open to
// receive orders (nil outside every authorized area). Not an answer about
// any outlet, its availability, or fulfilment.
type PointResult struct {
	Placement              Placement
	Capabilities           map[Capability]CapabilityState
	DestinationEligibility *Decision
}

// RegistrationResult is §5.1 with the point's placement.
type RegistrationResult struct {
	Decision
	Placement Placement
}

// OutletQuery is one outlet in a delivery policy batch: Ref is the caller's
// opaque label, echoed and never read.
type OutletQuery struct {
	Ref   string
	Point Point
}

// DeliveryResult is one outlet's answer, in input order.
type DeliveryResult struct {
	Ref string `json:"ref"`
	Delivery
}

// ErrUnknownCountry: a registration query names no Country row.
var ErrUnknownCountry = errors.New("unknown country")

// Evaluator reads facts and applies the rules: one statement per call.
type Evaluator struct{ Store *store.Policy }

// RegistrationEligibility is §5.1 for one country and point at at.
func (e *Evaluator) RegistrationEligibility(ctx context.Context, countryID string, p Point, at time.Time) (RegistrationResult, error) {
	fs, err := e.Store.Facts(ctx, at, []store.FactsQuery{{Latitude: p.Latitude, Longitude: p.Longitude, CountryID: countryID}})
	if err != nil {
		return RegistrationResult{}, err
	}
	if fs[0].Country == nil {
		return RegistrationResult{}, ErrUnknownCountry
	}
	return RegistrationResult{Decision: RegistrationEligibility(fs[0]), Placement: PlacementOf(fs[0])}, nil
}

// PointPolicy is placement, capabilities and destination eligibility for a
// batch of points, in input order.
func (e *Evaluator) PointPolicy(ctx context.Context, ps []Point, at time.Time) ([]PointResult, error) {
	fs, err := e.Facts(ctx, ps, at)
	if err != nil {
		return nil, err
	}
	out := make([]PointResult, len(fs))
	for i, f := range fs {
		out[i] = PointResult{Placement: PlacementOf(f), Capabilities: States(f), DestinationEligibility: DestinationEligibility(f)}
	}
	return out, nil
}

// Facts reads point-policy facts (each point's evaluation country is its own
// placement area's), in input order.
func (e *Evaluator) Facts(ctx context.Context, ps []Point, at time.Time) ([]store.Facts, error) {
	qs := make([]store.FactsQuery, len(ps))
	for i, p := range ps {
		qs[i] = store.FactsQuery{Latitude: p.Latitude, Longitude: p.Longitude}
	}
	return e.Store.Facts(ctx, at, qs)
}

// DeliveryPolicy judges one destination against a batch of outlets, in input
// order. Each outlet is read with its own placement country, and the
// destination once per outlet with that outlet's country (decision D1).
func (e *Evaluator) DeliveryPolicy(ctx context.Context, destination Point, outlets []OutletQuery, at time.Time) ([]DeliveryResult, error) {
	qs := make([]store.FactsQuery, 0, 2*len(outlets))
	for i, o := range outlets {
		qs = append(qs,
			store.FactsQuery{Latitude: o.Point.Latitude, Longitude: o.Point.Longitude},
			store.FactsQuery{Latitude: destination.Latitude, Longitude: destination.Longitude, CountryFrom: 2*i + 1})
	}
	fs, err := e.Store.Facts(ctx, at, qs)
	if err != nil {
		return nil, err
	}
	out := make([]DeliveryResult, len(outlets))
	for i, o := range outlets {
		out[i] = DeliveryResult{Ref: o.Ref, Delivery: DeliveryPolicy(fs[2*i], fs[2*i+1])}
	}
	return out, nil
}
