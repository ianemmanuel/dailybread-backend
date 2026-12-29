// Package schedule is when something recurring happens on a local clock: a week
// of windows, or a week with dates that differ, read as instants across midnight
// and clock changes. Pure. Merchant Management reads an outlet's trading hours
// with it, and Catalogue a menu's.
package schedule

import (
	"fmt"
	"slices"
	"time"
)

// Window is one stretch: it opens on Day at Open and closes at
// Close, minutes past local midnight. Close at or before Open is the next day's.
type Window struct {
	Day         time.Weekday
	Open, Close int
}

// Week is a weekly schedule: any number of windows, in any order. A week with
// none never opens; a day that is closed simply has no window.
type Week []Window

// HasOpenDay reports whether the week ever opens: a complete schedule does
// (merchant PLAN I-8).
func (w Week) HasOpenDay() bool { return len(w) > 0 }

// Span is a stretch of trading as instants. Close is zero when it never closes.
type Span struct{ Open, Close time.Time }

// horizon is how many days a week is laid out over: a week from any instant is
// covered however its windows overlap.
const horizon = 16

// farthest is the last day a calendar's dates are looked for on.
const farthest = 400

// endless is longer than any stretch that closes: a week repeats, so one open
// this long is open always.
const endless = 8 * 24 * time.Hour

// spans lays the week out from the day before t, as merged stretches in order:
// windows that touch or overlap are one, so 18:00–02:00 before 02:00–10:00
// closes at 10:00.
func (w Week) spans(t time.Time, loc *time.Location) []Span {
	out := lay(w.on, horizon, t, loc)
	for i := range out {
		if out[i].Close.Sub(out[i].Open) > endless {
			out[i].Close = time.Time{}
		}
	}
	return out
}

func (w Week) on(day time.Time) []Window {
	var out []Window
	for _, x := range w {
		if x.Day == day.Weekday() {
			out = append(out, x)
		}
	}
	return out
}

// lay is what opens on each day, from two days before t to the last one, as
// merged stretches in order.
func lay(on func(day time.Time) []Window, last int, t time.Time, loc *time.Location) []Span {
	local := t.In(loc)
	var all []Span
	for d := -2; d <= last; d++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+d, 12, 0, 0, 0, time.UTC)
		for _, x := range on(day) {
			end := x.Close
			if end <= x.Open {
				end += 24 * 60
			}
			s := Span{Open: instant(day, x.Open, loc, false), Close: instant(day, end, loc, true)}
			if s.Close.After(s.Open) { // a window a clock change swallowed whole
				all = append(all, s)
			}
		}
	}
	slices.SortFunc(all, func(a, b Span) int { return a.Open.Compare(b.Open) })
	var out []Span
	for _, s := range all {
		if n := len(out); n > 0 && !s.Open.After(out[n-1].Close) {
			if s.Close.After(out[n-1].Close) {
				out[n-1].Close = s.Close
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// instant is when a local clock shows a day's minute. A time the clock shows
// twice (autumn) is its first showing for an opening and its last for a
// closing, so no trading hour is lost; one it skips (spring) is read with the
// offset from before the change, as clocks that jumped would have shown it.
func instant(day time.Time, minute int, loc *time.Location, closing bool) time.Time {
	wall := time.Date(day.Year(), day.Month(), day.Day(), 0, minute, 0, 0, time.UTC)
	offset := func(at time.Time) time.Duration {
		_, s := at.In(loc).Zone()
		return time.Duration(s) * time.Second
	}
	before, after := offset(wall.Add(-24*time.Hour)), offset(wall.Add(24*time.Hour))
	early, late := wall.Add(-before), wall.Add(-after)
	earlyShows, lateShows := offset(early) == before, offset(late) == after
	if late.Before(early) {
		early, late = late, early
		earlyShows, lateShows = lateShows, earlyShows
	}
	switch {
	case earlyShows && lateShows && closing:
		return late.UTC()
	case earlyShows:
		return early.UTC()
	case lateShows:
		return late.UTC()
	default:
		return wall.Add(-before).UTC()
	}
}

func at(spans []Span, t time.Time) (Span, bool) {
	for _, s := range spans {
		if !s.Open.After(t) && (s.Close.IsZero() || s.Close.After(t)) {
			return s, true
		}
	}
	return Span{}, false
}

func nextOpen(spans []Span, t time.Time) (time.Time, bool) {
	for _, s := range spans {
		if s.Open.After(t) {
			return s.Open, true
		}
	}
	return time.Time{}, false
}

// At is the stretch open at t; false when the week is closed then. An instant
// of closing is closed.
func (w Week) At(t time.Time, loc *time.Location) (Span, bool) { return at(w.spans(t, loc), t) }

// NextOpen is the first opening after t; false when it never opens again (a
// week that never opens, or never closes).
func (w Week) NextOpen(t time.Time, loc *time.Location) (time.Time, bool) {
	return nextOpen(w.spans(t, loc), t)
}

// NextClose is the first closing after t; false when there is none.
func (w Week) NextClose(t time.Time, loc *time.Location) (time.Time, bool) {
	for _, s := range w.spans(t, loc) {
		if s.Close.After(t) {
			return s.Close, true
		}
	}
	return time.Time{}, false
}

// AllDay is a window of a whole day.
var AllDay = Window{Open: 0, Close: 0}

// Always is the week that never closes.
func Always() Week {
	out := Week{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		out = append(out, Window{Day: d})
	}
	return out
}

// Calendar is a week with dates that differ. On such a date its windows, none
// for closed all day, replace those the week opens that day; a window the day
// before opened runs on past midnight as it would have.
type Calendar struct {
	Week  Week
	Dates map[string][]Window // by local date, "2026-12-25"; Window.Day is not read
}

func (c Calendar) spans(t time.Time, loc *time.Location) []Span {
	last, today := horizon, t.In(loc)
	for d := range c.Dates {
		if on, err := time.Parse(time.DateOnly, d); err == nil {
			away := int(on.Sub(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)).Hours() / 24)
			if away <= farthest {
				last = max(last, away+horizon)
			}
		}
	}
	out := lay(func(day time.Time) []Window {
		if x, differs := c.Dates[day.Format(time.DateOnly)]; differs {
			return x
		}
		return c.Week.on(day)
	}, last, t, loc)
	// Past the last date there is only the week: what is still open where the days
	// laid out end, and has been for longer than a stretch that closes, never closes.
	if n := len(out); n > 0 {
		end := t.Add(time.Duration(last-1) * 24 * time.Hour)
		if s := &out[n-1]; s.Close.After(end) && s.Close.Sub(s.Open) > endless {
			s.Close = time.Time{}
		}
	}
	return out
}

// At is as Week.At.
func (c Calendar) At(t time.Time, loc *time.Location) (Span, bool) { return at(c.spans(t, loc), t) }

// NextOpen is as Week.NextOpen.
func (c Calendar) NextOpen(t time.Time, loc *time.Location) (time.Time, bool) {
	return nextOpen(c.spans(t, loc), t)
}

// LocalTime is a clock's date and time, "2006-01-02T15:04", as an instant. A time
// the clock shows twice is its first showing. False for one it cannot read, or
// never shows because it skips it.
func LocalTime(s string, loc *time.Location) (time.Time, bool) {
	wall, err := time.Parse(LocalLayout, s)
	if err != nil {
		return time.Time{}, false
	}
	at := instant(wall, wall.Hour()*60+wall.Minute(), loc, false)
	return at, at.In(loc).Format(LocalLayout) == s
}

// LocalLayout is how a local date and time is written.
const LocalLayout = "2006-01-02T15:04"

// Days are the stored days, Monday first.
var Days = []string{"MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"}

// Weekday reads a stored day.
func Weekday(day string) (time.Weekday, bool) {
	i := slices.Index(Days, day)
	return time.Weekday((i + 1) % 7), i >= 0
}

// Minutes reads "HH:mm", 24-hour.
func Minutes(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	h, m := int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	return h*60 + m, h < 24 && m < 60
}

// Location is a named zone, or an error naming it: nothing is judged by a clock
// nobody chose.
func Location(name string) (*time.Location, error) {
	if name == "" {
		return nil, fmt.Errorf("no timezone")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("timezone %q: %w", name, err)
	}
	return loc, nil
}

// IsTime reports whether s is a 24-hour "HH:mm".
func IsTime(s string) bool { _, ok := Minutes(s); return ok }

// Hours is a week or a calendar: when something is open.
type Hours interface {
	At(t time.Time, loc *time.Location) (Span, bool)
	NextOpen(t time.Time, loc *time.Location) (time.Time, bool)
}

// NextAll is the first time after t that every one of the hours is open, for a t
// that is not; false when none was found.
func NextAll(all []Hours, t time.Time, loc *time.Location) (time.Time, bool) {
	// Each round moves to the latest opening the ones that are closed name; two
	// weeks that ever meet do so within a week of their openings.
	for range 60 {
		next := t
		for _, h := range all {
			if _, on := h.At(t, loc); on {
				continue
			}
			open, ok := h.NextOpen(t, loc)
			if !ok {
				return time.Time{}, false
			}
			if open.After(next) {
				next = open
			}
		}
		if next.Equal(t) {
			return t, true
		}
		t = next
	}
	return time.Time{}, false
}
