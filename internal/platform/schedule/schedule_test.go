package schedule

import (
	"testing"
	"time"
)

func loc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := Location(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func instantOf(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.UTC()
}

func show(t *time.Time) string { return t.UTC().Format(time.RFC3339) }

// win is one window as a schedule stores it.
func win(day, open, shut string) Window {
	d, _ := Weekday(day)
	o, _ := Minutes(open)
	c, _ := Minutes(shut)
	return Window{Day: d, Open: o, Close: c}
}

// Two outlets with one schedule in different zones: the clock is the outlet's.
func TestTheClockIsTheOutlets(t *testing.T) {
	w := Week{win("MONDAY", "09:00", "17:00")}
	mondayMorning := instantOf(t, "2026-12-21T06:30:00Z") // 09:30 in Nairobi, 06:30 in London, Sunday 22:30 in Los Angeles
	for zone, want := range map[string]bool{"Africa/Nairobi": true, "Europe/London": false, "America/Los_Angeles": false} {
		if _, open := w.At(mondayMorning, loc(t, zone)); open != want {
			t.Errorf("%s: open %v, want %v", zone, open, want)
		}
	}
}

func TestWeekBoundaries(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi") // UTC+3, no clock changes
	overnight := Week{win("FRIDAY", "18:00", "02:00"), win("SATURDAY", "02:00", "10:00")}
	split := Week{{Day: time.Monday, Open: 8 * 60, Close: 11 * 60}, {Day: time.Monday, Open: 17 * 60, Close: 21 * 60}}
	always := Always()
	for _, c := range []struct {
		name  string
		w     Week
		at    string
		open  bool
		close string
		next  string
	}{
		{"before it opens", overnight, "2026-12-25T14:59:59Z", false, "", "2026-12-25T15:00:00Z"},
		{"the opening instant", overnight, "2026-12-25T15:00:00Z", true, "2026-12-26T07:00:00Z", "2027-01-01T15:00:00Z"},
		{"past midnight, on yesterday's window", overnight, "2026-12-25T22:00:00Z", true, "2026-12-26T07:00:00Z", "2027-01-01T15:00:00Z"},
		{"where two windows touch", overnight, "2026-12-25T23:00:00Z", true, "2026-12-26T07:00:00Z", "2027-01-01T15:00:00Z"},
		{"the closing instant is closed", overnight, "2026-12-26T07:00:00Z", false, "", "2027-01-01T15:00:00Z"},
		{"between a day's two windows", split, "2026-12-21T10:00:00Z", false, "", "2026-12-21T14:00:00Z"},
		{"in the second", split, "2026-12-21T15:00:00Z", true, "2026-12-21T18:00:00Z", "2026-12-28T05:00:00Z"},
		{"a week that never closes", always, "2026-12-21T15:00:00Z", true, "0001-01-01T00:00:00Z", ""},
		{"a week that never opens", nil, "2026-12-21T15:00:00Z", false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := instantOf(t, c.at)
			s, open := c.w.At(now, nairobi)
			if open != c.open || (open && s.Close.UTC().Format(time.RFC3339) != c.close) {
				t.Errorf("open %v until %s, want %v until %s", open, s.Close, c.open, c.close)
			}
			next, ok := c.w.NextOpen(now, nairobi)
			if got := map[bool]string{true: next.UTC().Format(time.RFC3339)}[ok]; got != c.next {
				t.Errorf("next opens %q, want %q", got, c.next)
			}
		})
	}
}

// A clock change never loses an hour of trading, and never opens an outlet on
// the wrong side of it.
func TestClockChanges(t *testing.T) {
	ny := loc(t, "America/New_York")
	night := func(open, shut string) Week {
		return Week{win("SATURDAY", open, shut), win("SUNDAY", "01:30", "04:00")}
	}
	for _, c := range []struct {
		name, open, shut, at, opens, closes string
	}{
		// 2026-03-08 02:00 EST → 03:00 EDT: 02:30 is not shown; it is 03:30 EDT.
		{"spring, closing at a time that is skipped", "20:00", "02:30", "2026-03-08T02:00:00Z", "2026-03-08T01:00:00Z", "2026-03-08T08:00:00Z"},
		// 2026-11-01 02:00 EDT → 01:00 EST: 01:30 is shown twice.
		{"autumn, closing at a time shown twice", "20:00", "01:15", "2026-11-01T01:00:00Z", "2026-11-01T00:00:00Z", "2026-11-01T09:00:00Z"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, ok := night(c.open, c.shut).At(instantOf(t, c.at), ny)
			if !ok || show(&s.Open) != c.opens || show(&s.Close) != c.closes {
				t.Errorf("open %v from %s until %s, want %s until %s", ok, show(&s.Open), show(&s.Close), c.opens, c.closes)
			}
		})
	}
	// Alone, a window that closes at 01:15 closes at its second showing.
	s, _ := Week{win("SATURDAY", "20:00", "01:15")}.At(instantOf(t, "2026-11-01T01:00:00Z"), ny)
	if show(&s.Close) != "2026-11-01T06:15:00Z" {
		t.Errorf("closes %s", show(&s.Close))
	}
	// And one that opens at 01:15 opens at its first.
	next, _ := Week{win("SUNDAY", "01:15", "09:00")}.NextOpen(instantOf(t, "2026-11-01T01:00:00Z"), ny)
	if show(&next) != "2026-11-01T05:15:00Z" {
		t.Errorf("opens %s", show(&next))
	}
	// The same local hours on both sides of the change.
	w := Week{}
	for _, d := range Days {
		w = append(w, win(d, "09:00", "17:00"))
	}
	for day, want := range map[string]string{"2026-03-07T12:00:00Z": "2026-03-07T14:00:00Z", "2026-03-08T12:00:00Z": "2026-03-08T13:00:00Z"} {
		if n, _ := w.NextOpen(instantOf(t, day), ny); show(&n) != want {
			t.Errorf("after %s opens %s, want %s", day, show(&n), want)
		}
	}
}

// A week with dates that differ.
func TestCalendar(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi")
	breakfast := Week{}
	for _, d := range Days {
		breakfast = append(breakfast, win(d, "07:00", "11:00"))
	}
	late := Week{win("THURSDAY", "18:00", "02:00"), win("FRIDAY", "18:00", "02:00")}
	christmas := map[string][]Window{"2026-12-25": nil}
	for _, c := range []struct {
		name     string
		c        Calendar
		at       string
		served   bool
		until    string
		nextOpen string
	}{
		{"an ordinary day", Calendar{breakfast, christmas}, "2026-12-24T05:00:00Z", true, "2026-12-24T08:00:00Z", "2026-12-26T04:00:00Z"},
		{"not that date", Calendar{breakfast, christmas}, "2026-12-25T05:00:00Z", false, "", "2026-12-26T04:00:00Z"},
		{"other hours that date", Calendar{breakfast, map[string][]Window{"2026-12-25": {{Open: 9 * 60, Close: 12 * 60}, {Open: 15 * 60, Close: 16 * 60}}}}, "2026-12-25T07:00:00Z", true, "2026-12-25T09:00:00Z", "2026-12-25T12:00:00Z"},
		{"the night before runs into it", Calendar{late, christmas}, "2026-12-24T22:00:00Z", true, "2026-12-24T23:00:00Z", "2026-12-31T15:00:00Z"},
		{"and it opens none of its own", Calendar{late, christmas}, "2026-12-25T18:00:00Z", false, "", "2026-12-31T15:00:00Z"},
		{"always, until a date it is not", Calendar{Always(), christmas}, "2026-12-01T00:00:00Z", true, "2026-12-24T21:00:00Z", "2026-12-25T21:00:00Z"},
		{"always, after its last date", Calendar{Always(), christmas}, "2026-12-26T00:00:00Z", true, "0001-01-01T00:00:00Z", ""},
		{"only on a date months away", Calendar{nil, map[string][]Window{"2027-06-01": {AllDay}}}, "2026-12-26T00:00:00Z", false, "", "2027-05-31T21:00:00Z"},
		{"never", Calendar{nil, christmas}, "2026-12-26T00:00:00Z", false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := instantOf(t, c.at)
			s, served := c.c.At(now, nairobi)
			if served != c.served || (served && show(&s.Close) != c.until) {
				t.Errorf("served %v until %s, want %v until %s", served, show(&s.Close), c.served, c.until)
			}
			next, ok := c.c.NextOpen(now, nairobi)
			if got := map[bool]string{true: show(&next)}[ok]; got != c.nextOpen {
				t.Errorf("next %q, want %q", got, c.nextOpen)
			}
		})
	}
}

func TestLocalTime(t *testing.T) {
	ny := loc(t, "America/New_York")
	for in, want := range map[string]string{
		"2026-12-25T17:00": "2026-12-25T22:00:00Z",
		"2026-11-01T01:30": "2026-11-01T05:30:00Z", // shown twice: the first
		"2026-03-08T02:30": "",                     // never shown
		"2026-02-30T10:00": "", "17:00": "", "": "",
	} {
		at, ok := LocalTime(in, ny)
		if got := map[bool]string{true: show(&at)}[ok]; got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}
