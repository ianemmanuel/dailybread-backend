package discovery

import (
	"cmp"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
)

// Relevance, in points: lower is better. Coarse and explicit, because there is no
// order history to tune anything finer against (the Express feed's weights).
const (
	closedPenalty = 1000.0 // below every open one, whatever else it has going for it
	perKilometre  = 10.0
	perStar       = 10.0
	fewReviews    = 5 // fewer say nothing about a place
	offerBonus    = 8.0
	featuredBonus = 15.0
)

// ranked is an outlet with what ordering reads.
type ranked struct {
	market.Outlet
	eta   market.Estimate
	offer bool
}

func (r ranked) score() float64 {
	s := r.Reach.Meters / 1000 * perKilometre
	if !r.AcceptingOrders {
		s += closedPenalty
	}
	if r.Page.Reviews >= fewReviews {
		s -= r.Page.Rating * perStar
	}
	if r.offer {
		s -= offerBonus
	}
	if r.Page.Featured {
		s -= featuredBonus
	}
	return s
}

// stars sorts a place nobody has rated after every one that somebody has.
func (r ranked) stars() float64 {
	if r.Page.Reviews < fewReviews {
		return -1
	}
	return r.Page.Rating
}

func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// near orders outlets that deliver to a point. Ties fall to the id: a page never
// changes under somebody.
func near(all []ranked, by string) {
	slices.SortStableFunc(all, func(a, b ranked) int {
		open, id := first(a.AcceptingOrders, b.AcceptingOrders), cmp.Compare(a.ID, b.ID)
		switch by {
		case Distance:
			return cmp.Or(open, cmp.Compare(a.Reach.Meters, b.Reach.Meters), id)
		case DeliveryTime:
			return cmp.Or(open, cmp.Compare(a.eta.MaxMinutes, b.eta.MaxMinutes), id)
		case Rating:
			return cmp.Or(open, cmp.Compare(b.stars(), a.stars()), cmp.Compare(b.Page.Reviews, a.Page.Reviews), id)
		}
		return cmp.Or(cmp.Compare(a.score(), b.score()), id)
	})
}

// about orders the outlets of a market, with no point to measure from.
func about(all []ranked, openFirst bool) {
	slices.SortStableFunc(all, func(a, b ranked) int {
		open := 0
		if openFirst {
			open = first(a.AcceptingOrders, b.AcceptingOrders)
		}
		return cmp.Or(open, first(a.Page.Featured, b.Page.Featured), cmp.Compare(b.Page.Rating, a.Page.Rating), geography.LocaleCompare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}
