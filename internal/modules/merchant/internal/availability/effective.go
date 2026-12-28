package availability

import (
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Mode is the merchant's setting (architecture §7).
type Mode string

// The modes: follow the schedule, trade outside it, or do not trade.
const (
	Auto        Mode = "AUTO"
	ForceOpen   Mode = "FORCE_OPEN"
	ForceClosed Mode = "FORCE_CLOSED"
)

// Why an outlet is not trading now.
const (
	// NoSchedule: AUTO with no schedule is closed (merchant PLAN I-8).
	NoSchedule   = "NO_SCHEDULE"
	OutsideHours = "OUTSIDE_HOURS"
	MerchantShut = "FORCED_CLOSED"
	// Paused is a closure made before overrides existed: an outlet its merchant
	// deactivated, or closed until a day. Nothing sets one any more; choosing
	// any mode ends it.
	Paused = "PAUSED"
)

// Override is the merchant's, for a period that always ends.
type Override struct {
	Mode     Mode
	StartsAt time.Time
	EndsAt   time.Time
	// UntilBoundary: it ends at the schedule's next boundary and not at a time
	// the merchant chose.
	UntilBoundary bool
	// Reason is why the merchant closed it by hand; "" on an opening.
	Reason string
}

func (o *Override) at(t time.Time) bool {
	return o != nil && !o.StartsAt.After(t) && o.EndsAt.After(t)
}

// Inputs is everything availability depends on.
type Inputs struct {
	// Operational: the outlet may trade at all. Its lifecycle, suspensions,
	// clearance and zone decide it (package trading); no schedule and no
	// override can.
	Operational bool
	Week        schedule.Week
	Location    *time.Location
	Override    *Override
	// PausedSince and PausedUntil are the closures of before overrides.
	PausedSince, PausedUntil *time.Time
}

// State is an outlet's availability at an instant.
type State struct {
	// Mode is what is in force; a lapsed override is AUTO again.
	Mode Mode
	// ModeUntil is when it lapses; nil for AUTO.
	ModeUntil *time.Time
	// ModeReason is why it was closed by hand; "" otherwise.
	ModeReason string
	// Open: it trades now, if it may operate.
	Open bool
	// AcceptingOrders is the whole answer: it may operate, and it is open.
	AcceptingOrders bool
	// ClosedBecause says why it is not open; "" when it is.
	ClosedBecause string
	// OpensAt is when a closed outlet opens by itself, ClosesAt when an open
	// one closes; nil when neither happens.
	OpensAt, ClosesAt *time.Time
}

// Effective is the one calculation of trading availability. Pure: every caller
// gives the instant it asks about.
func Effective(in Inputs, t time.Time) State {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	s := State{Mode: Auto}
	forced := in.Override
	if !forced.at(t) {
		forced = nil
	} else {
		s.Mode, s.ModeUntil, s.ModeReason = forced.Mode, &forced.EndsAt, forced.Reason
	}
	switch {
	case forced != nil && forced.Mode == ForceClosed:
		s.ClosedBecause, s.OpensAt = MerchantShut, opening(in.Week, loc, forced.EndsAt)
	case in.PausedSince != nil && !in.PausedSince.After(t):
		s.ClosedBecause = Paused
	case in.PausedUntil != nil && in.PausedUntil.After(t):
		s.ClosedBecause, s.OpensAt = Paused, opening(in.Week, loc, *in.PausedUntil)
	case forced != nil: // FORCE_OPEN
		s.Open, s.ClosesAt = true, closing(in.Week, loc, forced.EndsAt)
	default:
		if span, ok := in.Week.At(t, loc); ok {
			s.Open = true
			if !span.Close.IsZero() {
				s.ClosesAt = &span.Close
			}
			break
		}
		s.ClosedBecause, s.OpensAt = NoSchedule, nil
		if in.Week.HasOpenDay() {
			s.ClosedBecause, s.OpensAt = OutsideHours, opening(in.Week, loc, t)
		}
	}
	s.AcceptingOrders = in.Operational && s.Open
	return s
}

// opening is when the schedule trades again from t on: t itself when it is open then.
func opening(w schedule.Week, loc *time.Location, t time.Time) *time.Time {
	if _, open := w.At(t, loc); open {
		return &t
	}
	if next, ok := w.NextOpen(t, loc); ok {
		return &next
	}
	return nil
}

// closing is when trading stops if an override lets go at t: at t, or when the
// stretch the schedule is then in ends (nil: never).
func closing(w schedule.Week, loc *time.Location, t time.Time) *time.Time {
	span, open := w.At(t, loc)
	switch {
	case !open:
		return &t
	case span.Close.IsZero():
		return nil
	}
	return &span.Close
}

// Boundary is where an override of a mode ends by itself: forced open at the
// next scheduled close, forced closed at the next scheduled opening. False when
// the schedule has none.
func Boundary(m Mode, w schedule.Week, loc *time.Location, t time.Time) (time.Time, bool) {
	if m == ForceOpen {
		return w.NextClose(t, loc)
	}
	return w.NextOpen(t, loc)
}
