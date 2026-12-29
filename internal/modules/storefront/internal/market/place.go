package market

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Where is where a customer says they are: one of their own addresses, or a point.
type Where struct {
	AddressID           string   `json:"addressId"`
	Latitude, Longitude *float64 `json:"-"`
}

// WhereOf reads ?addressId=, or ?latitude=&longitude=. A number that is none is
// not there, as it always was.
func WhereOf(q url.Values) Where {
	number := func(key string) *float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(q.Get(key)), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return &v
	}
	return Where{AddressID: strings.TrimSpace(q.Get("addressId")), Latitude: number("latitude"), Longitude: number("longitude")}
}

// Given reports whether it says anything at all.
func (w Where) Given() bool { return w.AddressID != "" || w.Latitude != nil && w.Longitude != nil }

// Spot is a resolved point, and what customers are told of it.
type Spot struct {
	Point          delivery.Point
	Serviceability customer.Serviceability
}

// Locate resolves it. An address is only ever the caller's own: another
// customer's answers as one that does not exist.
func (s *Sources) Locate(ctx context.Context, db DB, w Where, now time.Time) (Spot, error) {
	var at geography.EvalPoint
	switch {
	case w.AddressID != "":
		actor, ok := iam.ActorFrom(ctx)
		if !ok || actor.Realm != auth.Customer {
			return Spot{}, httpx.NewError(http.StatusUnauthorized, "AUTH_REQUIRED", "Sign in to use a saved address.")
		}
		pin, err := s.Customers.AddressPin(ctx, db, actor.ID, w.AddressID)
		if errors.Is(err, customer.ErrNoAddress) {
			return Spot{}, httpx.NewError(http.StatusNotFound, "ADDRESS_NOT_FOUND", "Address not found.")
		}
		if err != nil {
			return Spot{}, err
		}
		at = pin
	case w.Latitude == nil || w.Longitude == nil:
		return Spot{}, httpx.NewError(http.StatusBadRequest, "LOCATION_REQUIRED", "Tell us where you are before we can show what is available.")
	case math.Abs(*w.Latitude) > 90 || math.Abs(*w.Longitude) > 180:
		return Spot{}, httpx.NewError(http.StatusBadRequest, "INVALID_LOCATION", "That is not a valid location.")
	default:
		at = geography.EvalPoint{Latitude: *w.Latitude, Longitude: *w.Longitude}
	}
	said, err := s.Geography.PointPolicyIn(ctx, db, []geography.EvalPoint{at}, now)
	if err != nil {
		return Spot{}, err
	}
	return Spot{Point: delivery.Point(at), Serviceability: customer.Describe(said[0])}, nil
}

// Ahead is how long before it is had an order can be asked about.
const Ahead = 30 * 24 * time.Hour

var errTime = httpx.NewError(http.StatusBadRequest, "INVALID_FULFILMENT_TIME", "Choose a time from now up to 30 days ahead.")

// Had is when an order would be had: now, unless a later time is given.
func Had(at *time.Time, now time.Time) (time.Time, error) {
	if at == nil {
		return now, nil
	}
	t := at.UTC().Truncate(time.Millisecond)
	if t.Before(now) || t.After(now.Add(Ahead)) {
		return now, errTime
	}
	return t, nil
}

// HadQuery reads ?fulfilAt=, an instant with its offset.
func HadQuery(q url.Values, now time.Time) (time.Time, *httpx.Time, error) {
	s := strings.TrimSpace(q.Get("fulfilAt"))
	if s == "" {
		return now, nil, nil
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return now, nil, errTime
	}
	t, err := Had(&at, now)
	v := httpx.Time(t)
	return t, &v, err
}
