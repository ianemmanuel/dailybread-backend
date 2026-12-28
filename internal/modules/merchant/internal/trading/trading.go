// Package trading answers whether an outlet may operate and whether it takes
// orders now (architecture §7; merchant PLAN 4.8, 4.9). It is the only place
// that decides either: the Portal, the ERP and the customer's app show what it
// says. The two are separate answers:
//
//	operational       its merchant, lifecycle, review, clearance and location allow it, and it has something to sell
//	accepting orders  operational, and open (package availability)
package trading

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/availability"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Why an outlet may not operate. Geography's own codes stand beside these.
const (
	MerchantNotActive   = "MERCHANT_NOT_ACTIVE"
	ProfileMissing      = "PROFILE_MISSING"
	ProfileUnderReview  = "PROFILE_UNDER_REVIEW"
	PendingActivation   = "OUTLET_PENDING_ACTIVATION"
	Suspended           = "OUTLET_SUSPENDED"
	ComplianceSuspended = "OUTLET_SUSPENDED_COMPLIANCE"
	Decommissioned      = "OUTLET_DECOMMISSIONED"
	ReviewRejected      = "REVIEW_REJECTED"
	UnderReview         = "OUTLET_UNDER_REVIEW"
	PendingDocuments    = "PENDING_DOCUMENTS"
	NothingToSell       = "NOTHING_TO_SELL"
)

// Outlet is one outlet's trading at an instant, with the facts it follows from.
type Outlet struct {
	ID, MerchantID, Name              string
	Latitude, Longitude               float64
	CountryID, CityID, MerchantTypeID string
	FormatID                          string // "" when it has none
	Status, ReviewStatus              string
	MerchantStatus                    string
	// ProfileReview is the merchant profile's review; "" without a profile.
	ProfileReview string
	// Cleared is the stored clearance, which Compliance keeps settled.
	Cleared                                bool
	PlatformSuspended, ComplianceSuspended bool

	Place ports.Place
	// Timezone is the outlet's clock: its marketplace area's, else its country's.
	Timezone string
	Listings int
	Schedule availability.Schedule
	// Override is the open record, which may have lapsed (State says).
	Override *availability.Override

	// Reasons say why it may not operate, most basic first; none when it may.
	Reasons []string
	availability.State
}

// Operational reports whether the outlet may trade at all.
func (o Outlet) Operational() bool { return len(o.Reasons) == 0 }

// visible: content customers may see (Express: CUSTOMER_VISIBLE_REVIEW_STATUSES).
func visible(review string) bool { return review == "AUTO_APPROVED" || review == "MANUALLY_APPROVED" }

// standing is what the merchant and the outlet themselves stop it for: all but
// its location and its catalogue. Pure.
func (o Outlet) standing() []string {
	out := []string{}
	if o.MerchantStatus != "ACTIVE" {
		out = append(out, MerchantNotActive)
	}
	switch {
	case o.ProfileReview == "":
		out = append(out, ProfileMissing)
	case !visible(o.ProfileReview):
		out = append(out, ProfileUnderReview)
	}
	switch o.Status {
	case "ACTIVE":
	case "PENDING_ACTIVATION":
		out = append(out, PendingActivation)
	case "SUSPENDED":
		if o.ComplianceSuspended {
			out = append(out, ComplianceSuspended)
		}
		if o.PlatformSuspended || !o.ComplianceSuspended {
			out = append(out, Suspended)
		}
	default:
		out = append(out, Decommissioned)
	}
	switch {
	case o.ReviewStatus == "MANUALLY_REJECTED":
		out = append(out, ReviewRejected)
	case !visible(o.ReviewStatus):
		out = append(out, UnderReview)
	}
	if !o.Cleared {
		out = append(out, PendingDocuments)
	}
	return out
}

// judge is the operational decision. Pure.
func (o Outlet) judge() []string {
	out := o.standing()
	if !o.Place.Ordering.Allowed {
		out = append(out, o.Place.Ordering.Reasons...)
		if len(o.Place.Ordering.Reasons) == 0 { // never silently allowed
			out = append(out, "ARRANGEMENT_NOT_AVAILABLE")
		}
	}
	if o.Listings == 0 {
		out = append(out, NothingToSell)
	}
	return out
}

// MealPlans is whether an outlet may offer meal plans, and why not.
type MealPlans struct {
	Eligible bool
	Blockers []string
}

// NotCleared: it may not even trade on demand, for a reason of its own.
const NotCleared = "NOT_CLEARED_TO_SERVE"

// MealPlansOf judges meal plans: the outlet itself in order, meal plans
// permitted where it sits, and any inspection its country asks for. A closed
// day or an override says nothing about them.
func MealPlansOf(o Outlet, i ports.Inspection) MealPlans {
	b := []string{}
	if len(o.standing()) > 0 {
		b = append(b, NotCleared)
	}
	if !o.Place.MealPlans.Allowed {
		b = append(b, o.Place.MealPlans.Reasons...)
	}
	if i.Blocker != nil {
		b = append(b, *i.Blocker)
	}
	return MealPlans{Eligible: len(b) == 0, Blockers: b}
}

// Unavailable says a fact another module owns could not be read: nothing is
// decided without it.
type Unavailable struct {
	Of  string // geography, compliance, finance, catalogue
	Err error
}

func (u *Unavailable) Error() string { return "merchant: " + u.Of + " cannot answer: " + u.Err.Error() }

// Unwrap is the cause.
func (u *Unavailable) Unwrap() error { return u.Err }

// ErrNotWired: the module was built without the port.
var ErrNotWired = errors.New("not wired")

// Service reads outlets' trading. It writes nothing.
type Service struct {
	Geography ports.Geography
	Catalogue ports.Catalogue
}

// chunk bounds one question to Geography and one statement here.
const chunk = 500

// Outlets answers for outlets by id, in the order asked; one that does not
// exist is absent. Everything is read on db.
func (s *Service) Outlets(ctx context.Context, db store.DB, ids []string, at time.Time) ([]Outlet, error) {
	out := make([]Outlet, 0, len(ids))
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		part, err := s.load(ctx, db, ids[:n], at)
		if err != nil {
			return nil, err
		}
		out, ids = append(out, part...), ids[n:]
	}
	return out, nil
}

// Outlet answers for one; false when there is none.
func (s *Service) Outlet(ctx context.Context, db store.DB, id string, at time.Time) (Outlet, bool, error) {
	os, err := s.Outlets(ctx, db, []string{id}, at)
	if err != nil || len(os) == 0 {
		return Outlet{}, false, err
	}
	return os[0], true, nil
}

func (s *Service) load(ctx context.Context, db store.DB, ids []string, at time.Time) ([]Outlet, error) {
	if s.Geography == nil {
		return nil, &Unavailable{Of: "geography", Err: ErrNotWired}
	}
	if s.Catalogue == nil {
		return nil, &Unavailable{Of: "catalogue", Err: ErrNotWired}
	}
	rows, err := sqlc.New(db).TradingOutlets(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]sqlc.TradingOutletsRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	ordered, points, subjects := make([]sqlc.TradingOutletsRow, 0, len(rows)), []ports.Point{}, []availability.Subject{}
	for _, id := range ids {
		r, ok := byID[id]
		if !ok {
			continue
		}
		delete(byID, id) // an id asked for twice is answered once
		ordered = append(ordered, r)
		points = append(points, ports.Point{Latitude: r.Latitude, Longitude: r.Longitude})
		subjects = append(subjects, availability.Subject{OutletID: r.ID, MerchantID: r.MerchantId, Inherits: r.InheritsOperatingHours})
	}
	if len(ordered) == 0 {
		return nil, nil
	}
	places, err := s.Geography.PlacesAt(ctx, db, points, at)
	if err == nil && len(places) != len(points) {
		err = fmt.Errorf("%d places for %d points", len(places), len(points))
	}
	if err != nil {
		return nil, &Unavailable{Of: "geography", Err: err}
	}
	listings, err := s.Catalogue.SellableListings(ctx, db, ids)
	if err != nil {
		return nil, &Unavailable{Of: "catalogue", Err: err}
	}
	schedules, err := availability.Schedules(ctx, db, subjects)
	if err != nil {
		return nil, err
	}
	clocks := map[string]string{}
	out := make([]Outlet, len(ordered))
	for i, r := range ordered {
		o := Outlet{
			ID: r.ID, MerchantID: r.MerchantId, Name: r.Name, Latitude: r.Latitude, Longitude: r.Longitude, CountryID: r.CountryId, CityID: r.CityId,
			MerchantTypeID: r.MerchantTypeId, FormatID: r.OperatingFormatId.String, Status: r.Status, ReviewStatus: r.ReviewStatus, MerchantStatus: r.MerchantStatus,
			ProfileReview: r.ProfileReview, Cleared: r.ClearanceStatus == "CLEARED", PlatformSuspended: r.PlatformSuspended, ComplianceSuspended: r.ComplianceSuspended,
			Place: places[i], Listings: listings[r.ID], Schedule: schedules[r.ID],
			Override: availability.OverrideOf(r.OverrideMode, r.OverrideStartsAt, r.OverrideEndsAt, r.OverrideUntilBoundary, r.OverrideReason.String),
		}
		if o.Timezone, err = s.clock(ctx, db, places[i], r.CountryId, clocks); err != nil {
			return nil, err
		}
		loc, err := schedule.Location(o.Timezone)
		if err != nil {
			return nil, &Unavailable{Of: "geography", Err: err}
		}
		o.Reasons = o.judge()
		o.State = availability.Effective(availability.Inputs{
			Operational: o.Operational(), Week: o.Schedule.Week(), Location: loc, Override: o.Override,
			PausedSince: availability.Instant(r.MerchantDisabledAt), PausedUntil: availability.Instant(r.TemporarilyClosedUntil),
		}, at)
		out[i] = o
	}
	return out, nil
}

// clock is the zone of an outlet's place: its marketplace area's, else its
// country's. known holds the countries asked about already.
func (s *Service) clock(ctx context.Context, db store.DB, at ports.Place, countryID string, known map[string]string) (string, error) {
	if at.Timezone != "" {
		return at.Timezone, nil
	}
	if _, asked := known[countryID]; !asked {
		c, err := s.Geography.CountryRules(ctx, db, countryID)
		if err != nil {
			return "", &Unavailable{Of: "geography", Err: err}
		}
		known[countryID] = c.Timezone
	}
	return known[countryID], nil
}

// Clocks are the time zones of a merchant's outlets, by outlet id. One whose
// zone nobody has set is absent: nothing is read on a clock nobody chose.
func (s *Service) Clocks(ctx context.Context, db store.DB, merchantID string, at time.Time) (map[string]string, error) {
	if s.Geography == nil {
		return nil, &Unavailable{Of: "geography", Err: ErrNotWired}
	}
	rows, err := sqlc.New(db).OutletPlaces(ctx, merchantID)
	if err != nil || len(rows) == 0 {
		return map[string]string{}, err
	}
	points := make([]ports.Point, len(rows))
	for i, r := range rows {
		points[i] = ports.Point{Latitude: r.Latitude, Longitude: r.Longitude}
	}
	out, known := map[string]string{}, map[string]string{}
	for from := 0; from < len(rows); from += chunk {
		to := min(from+chunk, len(rows))
		places, err := s.Geography.PlacesAt(ctx, db, points[from:to], at)
		if err == nil && len(places) != to-from {
			err = fmt.Errorf("%d places for %d points", len(places), to-from)
		}
		if err != nil {
			return nil, &Unavailable{Of: "geography", Err: err}
		}
		for i, p := range places {
			r := rows[from+i]
			zone, err := s.clock(ctx, db, p, r.CountryId, known)
			if err != nil {
				return nil, err
			}
			if _, err := schedule.Location(zone); err == nil {
				out[r.ID] = zone
			}
		}
	}
	return out, nil
}

// Box is a rectangle of coordinates.
type Box struct{ MinLatitude, MaxLatitude, MinLongitude, MaxLongitude float64 }

// Where narrows Sellable: a market (its country is needed too, to find the
// outlets that may sit in it) or a box.
type Where struct {
	CountryID, MarketID string
	Box                 *Box
}

// Most is how many candidates one question weighs. More are cut off, and the
// caller is told.
const Most = 2000

// Sellable answers with every outlet that may operate there, open or not, in id
// order. truncated: there were more candidates than Most.
func (s *Service) Sellable(ctx context.Context, db store.DB, w Where, at time.Time) (out []Outlet, truncated bool, err error) {
	p := sqlc.SellableCandidatesParams{CountryID: store.Text(w.CountryID), Most: Most + 1}
	if w.Box != nil {
		p.MinLat = pgtype.Float8{Float64: w.Box.MinLatitude, Valid: true}
		p.MaxLat, p.MinLng, p.MaxLng = w.Box.MaxLatitude, w.Box.MinLongitude, w.Box.MaxLongitude
	}
	ids, err := sqlc.New(db).SellableCandidates(ctx, p)
	if err != nil {
		return nil, false, err
	}
	if truncated = len(ids) > Most; truncated {
		ids = ids[:Most]
	}
	all, err := s.Outlets(ctx, db, ids, at)
	if err != nil {
		return nil, false, err
	}
	out = []Outlet{}
	for _, o := range all {
		if o.Operational() && (w.MarketID == "" || o.Place.Area != nil && o.Place.Area.ID == w.MarketID) {
			out = append(out, o)
		}
	}
	return out, truncated, nil
}
