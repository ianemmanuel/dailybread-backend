// Package availability is when an outlet trades (architecture §7; merchant
// PLAN 4.6–4.8): its weekly schedule, the merchant's override of it, and the
// one calculation of both. It is not the lifecycle: nothing here suspends,
// activates or decommissions, and nothing here opens an outlet that may not
// operate.
package availability

import (
	"fmt"
	"slices"
	"time"
)

// Window is one stretch of trading: it opens on Day at Open and closes at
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

// endless is longer than any stretch that closes: a week repeats, so one open
// this long is open always.
const endless = 8 * 24 * time.Hour

// spans lays the week out from the day before t, as merged stretches in order:
// windows that touch or overlap are one, so 18:00–02:00 before 02:00–10:00
// closes at 10:00.
func (w Week) spans(t time.Time, loc *time.Location) []Span {
	local := t.In(loc)
	var all []Span
	for d := -2; d <= horizon; d++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+d, 12, 0, 0, 0, time.UTC)
		for _, x := range w {
			if x.Day != day.Weekday() {
				continue
			}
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
	for i := range out {
		if out[i].Close.Sub(out[i].Open) > endless {
			out[i].Close = time.Time{}
		}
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

// At is the stretch open at t; false when the week is closed then. An instant
// of closing is closed.
func (w Week) At(t time.Time, loc *time.Location) (Span, bool) {
	for _, s := range w.spans(t, loc) {
		if !s.Open.After(t) && (s.Close.IsZero() || s.Close.After(t)) {
			return s, true
		}
	}
	return Span{}, false
}

// NextOpen is the first opening after t; false when it never opens again (a
// week that never opens, or never closes).
func (w Week) NextOpen(t time.Time, loc *time.Location) (time.Time, bool) {
	for _, s := range w.spans(t, loc) {
		if s.Open.After(t) {
			return s.Open, true
		}
	}
	return time.Time{}, false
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

// Days are the stored days, Monday first.
var Days = []string{"MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"}

func weekday(day string) (time.Weekday, bool) {
	i := slices.Index(Days, day)
	return time.Weekday((i + 1) % 7), i >= 0
}

// Day is one day of a schedule as it is stored and shown: a closed one keeps
// the times 00:00.
type Day struct {
	DayOfWeek string `json:"dayOfWeek"`
	OpenTime  string `json:"openTime"`
	CloseTime string `json:"closeTime"`
	IsClosed  bool   `json:"isClosed"`
}

// WeekOf is the week the days describe. A day that is absent, closed or not
// readable is closed.
func WeekOf(days []Day) Week {
	var out Week
	for _, d := range days {
		wd, ok := weekday(d.DayOfWeek)
		open, okOpen := minutes(d.OpenTime)
		shut, okClose := minutes(d.CloseTime)
		if ok && okOpen && okClose && !d.IsClosed && open != shut {
			out = append(out, Window{Day: wd, Open: open, Close: shut})
		}
	}
	return out
}

// minutes reads "HH:mm", 24-hour.
func minutes(s string) (int, bool) {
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

// Location is a named zone, or an error naming it: an outlet is never judged by
// a clock nobody chose.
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
func IsTime(s string) bool { _, ok := minutes(s); return ok }
