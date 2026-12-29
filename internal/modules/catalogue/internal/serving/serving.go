// Package serving is when a menu is served: its schedule, one an outlet has of
// its own, and what a customer is told of it at an instant (menu architecture
// §8, §11.3). It decides what is in service; what is listable never looks at a
// clock (store/queries/sellable.sql).
package serving

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Hours is one stretch of a day, "HH:mm" on the outlet's clock. One that ends at
// or before it starts ends the next day; 00:00 to 00:00 is the whole day.
type Hours struct {
	Open  string `json:"openTime"`
	Close string `json:"closeTime"`
}

// Window is Hours on a day of the week.
type Window struct {
	Day string `json:"dayOfWeek"`
	Hours
}

// Date is a date that differs from its week: other hours, or none.
type Date struct {
	Date  string  `json:"date"` // "2026-12-25"
	Hours []Hours `json:"hours"`
}

// Schedule is when a menu is served: always, or in weekly windows; and dates
// that differ from either.
type Schedule struct {
	AlwaysOn bool     `json:"alwaysOn"`
	Windows  []Window `json:"windows"`
	Dates    []Date   `json:"dates"`
}

func badSchedule(msg string) error {
	return httpx.NewError(http.StatusBadRequest, "INVALID_SCHEDULE", msg)
}

func (h Hours) check(when string) error {
	switch {
	case !schedule.IsTime(h.Open) || !schedule.IsTime(h.Close):
		return badSchedule(when + " needs a start and an end time in HH:mm format.")
	case h.Open == h.Close && h.Open != "00:00":
		return badSchedule(when + " starts and ends at the same time. For the whole day use 00:00 to 00:00.")
	}
	return nil
}

func byHours(a, b Hours) int {
	if a.Open != b.Open {
		if a.Open < b.Open {
			return -1
		}
		return 1
	}
	switch {
	case a.Close < b.Close:
		return -1
	case a.Close > b.Close:
		return 1
	}
	return 0
}

// Clean checks a schedule and puts it in order.
func (s Schedule) Clean() (Schedule, error) {
	out := Schedule{AlwaysOn: s.AlwaysOn, Windows: []Window{}, Dates: []Date{}}
	if s.AlwaysOn && len(s.Windows) > 0 {
		return s, badSchedule("A menu is either always served, or served in weekly windows.")
	}
	if len(s.Windows) > rules.MaxMenuWindows || len(s.Dates) > rules.MaxMenuDates {
		return s, badSchedule("A schedule can have up to " + strconv.Itoa(rules.MaxMenuWindows) + " weekly windows and " + strconv.Itoa(rules.MaxMenuDates) + " special dates.")
	}
	for _, w := range s.Windows {
		if !slices.Contains(schedule.Days, w.Day) {
			return s, badSchedule("One of those days is not a day of the week.")
		}
		if err := w.check("Each weekly window"); err != nil {
			return s, err
		}
		if slices.Contains(out.Windows, w) {
			return s, badSchedule("The same weekly window appears twice.")
		}
		out.Windows = append(out.Windows, w)
	}
	slices.SortFunc(out.Windows, func(a, b Window) int {
		if d := slices.Index(schedule.Days, a.Day) - slices.Index(schedule.Days, b.Day); d != 0 {
			return d
		}
		return byHours(a.Hours, b.Hours)
	})
	for _, d := range s.Dates {
		if _, err := time.Parse(time.DateOnly, d.Date); err != nil {
			return s, badSchedule("One of those special dates doesn't exist.")
		}
		if slices.ContainsFunc(out.Dates, func(x Date) bool { return x.Date == d.Date }) {
			return s, badSchedule("A special date appears twice. Give all its hours in one entry.")
		}
		if len(d.Hours) > rules.MaxMenuWindows {
			return s, badSchedule("A special date can have up to " + strconv.Itoa(rules.MaxMenuWindows) + " windows.")
		}
		hours := []Hours{}
		for _, h := range d.Hours {
			if err := h.check(d.Date); err != nil {
				return s, err
			}
			if slices.Contains(hours, h) {
				return s, badSchedule("The same hours appear twice on " + d.Date + ".")
			}
			hours = append(hours, h)
		}
		slices.SortFunc(hours, byHours)
		out.Dates = append(out.Dates, Date{d.Date, hours})
	}
	slices.SortFunc(out.Dates, func(a, b Date) int {
		if a.Date < b.Date {
			return -1
		}
		return 1
	})
	return out, nil
}

// Served reports whether the schedule ever serves anything, from a date on.
func (s Schedule) Served(from string) bool {
	return s.AlwaysOn || len(s.Windows) > 0 || slices.ContainsFunc(s.Dates, func(d Date) bool { return len(d.Hours) > 0 && d.Date >= from })
}

// Calendar is the schedule as platform/schedule reads it; its times were checked.
func (s Schedule) Calendar() schedule.Calendar {
	c := schedule.Calendar{Dates: map[string][]schedule.Window{}}
	if s.AlwaysOn {
		c.Week = schedule.Always()
	}
	window := func(h Hours) schedule.Window {
		from, _ := schedule.Minutes(h.Open)
		to, _ := schedule.Minutes(h.Close)
		return schedule.Window{Open: from, Close: to}
	}
	for _, w := range s.Windows {
		x := window(w.Hours)
		x.Day, _ = schedule.Weekday(w.Day)
		c.Week = append(c.Week, x)
	}
	for _, d := range s.Dates {
		c.Dates[d.Date] = []schedule.Window{}
		for _, h := range d.Hours {
			c.Dates[d.Date] = append(c.Dates[d.Date], window(h))
		}
	}
	return c
}

// Serving is what a menu's schedule says at one outlet now.
type Serving struct {
	// Now: it is served, by its schedule alone. Until is when that ends, null when
	// it does not; NextAt is when it is next served, null when never.
	Now    bool        `json:"now"`
	Until  *httpx.Time `json:"until"`
	NextAt *httpx.Time `json:"nextAt"`
}

// Always is what is served at any time.
var Always = Serving{Now: true}

func stamp(t time.Time) *httpx.Time { v := httpx.Time(t); return &v }

// At is what the schedule says at an instant, on a clock.
func (s Schedule) At(at time.Time, loc *time.Location) Serving {
	return Clock{At: at, Loc: loc}.read(s)
}

// Either is what is served when one of the two is: now if either is, as long as
// the longer; else at the sooner.
func (s Serving) Either(o Serving) Serving {
	switch {
	case s.Now != o.Now:
		if s.Now {
			return s
		}
		return o
	case s.Now:
		if s.Until == nil || o.Until == nil {
			return Always
		}
		if time.Time(*o.Until).After(time.Time(*s.Until)) {
			return o
		}
		return s
	case s.NextAt == nil:
		return o
	case o.NextAt != nil && time.Time(*o.NextAt).Before(time.Time(*s.NextAt)):
		return o
	}
	return s
}
