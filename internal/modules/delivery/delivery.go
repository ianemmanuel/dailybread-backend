// Package delivery is Delivery & Fulfilment. So far it answers one question: can
// this outlet's food be brought to this point, and in about how long? Whoever
// shows or sells something to a customer asks it here: nobody else reads a radius.
//
//	reach        how far the outlet chose to deliver (this module)
//	permission   which arrangements may be used between the two points (Geography)
//
// Couriers, dispatch, slots, zones of an outlet's own and prices are not here; what
// comes is added to Outlet and Reach, and callers keep asking the same question.
//
// It owns no table: the radius is a column of the outlet, which Merchant
// Management keeps, and which it is given.
//
// This root package is the module's contract only (Go ADR-0001 rule 1).
package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery/internal/reach"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
)

type (
	// DB is a caller's connection.
	DB = geography.DB
	// Point is a position.
	Point = reach.Point
	// Box is a rectangle of coordinates.
	Box = reach.Box
)

// Geography is what the module asks Geography.
type Geography interface {
	DeliveryPolicyIn(ctx context.Context, db geography.DB, destination geography.EvalPoint, outlets []geography.OutletQuery, at time.Time) ([]geography.DeliveryResult, error)
}

// Outlet is where food comes from.
type Outlet struct {
	ID       string
	Point    Point
	RadiusKm *float64 // nil: it chose none
}

// Reach is the answer for one outlet.
type Reach struct {
	Meters float64
	// Delivers: within its radius, and by somebody.
	Delivers bool
	// ByPlatform: DailyBread's couriers may bring it. When it delivers and this is
	// false, only the merchant may.
	ByPlatform bool
}

// Module is Delivery as the app sees it. It has no routes.
type Module struct{ geo Geography }

// New returns the module.
func New(geo Geography) *Module { return &Module{geo: geo} }

// Reach says for each outlet, in order, whether it delivers to a point. Read on db.
func (m *Module) Reach(ctx context.Context, db DB, to Point, outlets []Outlet, at time.Time) ([]Reach, error) {
	out, ask, of := make([]Reach, len(outlets)), []geography.OutletQuery{}, []int{}
	for i, o := range outlets {
		out[i].Meters = reach.Distance(to, o.Point)
		if out[i].Meters <= reach.Radius(o.RadiusKm) {
			ask, of = append(ask, geography.OutletQuery{Ref: o.ID, Point: geography.EvalPoint(o.Point)}), append(of, i)
		}
	}
	const batch = 500
	for from := 0; from < len(ask); from += batch {
		some := ask[from:min(from+batch, len(ask))]
		said, err := m.geo.DeliveryPolicyIn(ctx, db, geography.EvalPoint(to), some, at)
		if err != nil {
			return nil, err
		}
		if len(said) != len(some) {
			return nil, fmt.Errorf("delivery policy: %d results for %d outlets", len(said), len(some))
		}
		for n, s := range said {
			x := &out[of[from+n]]
			x.ByPlatform = s.PlatformDelivery.Allowed
			x.Delivers = x.ByPlatform || s.MerchantDelivery.Allowed
		}
	}
	return out, nil
}

// Around contains every outlet that could deliver to a point: where to look.
func Around(p Point) Box { return reach.Around(p) }

// Estimate is how many minutes a delivery should take, as a range; prep is the
// slowest dish's minutes, 0 when unknown.
func Estimate(meters float64, prep int) (from, to int) { return reach.Estimate(meters, prep) }
