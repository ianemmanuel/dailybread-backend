package availability

import (
	"fmt"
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

func every(open, shut string) []Day {
	out := make([]Day, len(Days))
	for i, d := range Days {
		out[i] = Day{DayOfWeek: d, OpenTime: open, CloseTime: shut}
	}
	return out
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.UTC()
}

func show(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// Two outlets with one schedule in different zones: the clock is the outlet's.
func TestTheClockIsTheOutlets(t *testing.T) {
	w := WeekOf([]Day{{DayOfWeek: "MONDAY", OpenTime: "09:00", CloseTime: "17:00"}})
	mondayMorning := at(t, "2026-12-21T06:30:00Z") // 09:30 in Nairobi, 06:30 in London, Sunday 22:30 in Los Angeles
	for zone, want := range map[string]bool{"Africa/Nairobi": true, "Europe/London": false, "America/Los_Angeles": false} {
		if _, open := w.At(mondayMorning, loc(t, zone)); open != want {
			t.Errorf("%s: open %v, want %v", zone, open, want)
		}
	}
}

func TestWeekBoundaries(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi") // UTC+3, no clock changes
	overnight := WeekOf([]Day{{DayOfWeek: "FRIDAY", OpenTime: "18:00", CloseTime: "02:00"}, {DayOfWeek: "SATURDAY", OpenTime: "02:00", CloseTime: "10:00"},
		{DayOfWeek: "SUNDAY", IsClosed: true, OpenTime: "00:00", CloseTime: "00:00"}})
	split := Week{{Day: time.Monday, Open: 8 * 60, Close: 11 * 60}, {Day: time.Monday, Open: 17 * 60, Close: 21 * 60}}
	always := Week{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		always = append(always, Window{Day: d, Open: 0, Close: 0})
	}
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
			now := at(t, c.at)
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
		return WeekOf([]Day{{DayOfWeek: "SATURDAY", OpenTime: open, CloseTime: shut}, {DayOfWeek: "SUNDAY", OpenTime: "01:30", CloseTime: "04:00"}})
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
			s, ok := night(c.open, c.shut).At(at(t, c.at), ny)
			if !ok || show(&s.Open) != c.opens || show(&s.Close) != c.closes {
				t.Errorf("open %v from %s until %s, want %s until %s", ok, show(&s.Open), show(&s.Close), c.opens, c.closes)
			}
		})
	}
	// Alone, a window that closes at 01:15 closes at its second showing.
	s, _ := WeekOf([]Day{{DayOfWeek: "SATURDAY", OpenTime: "20:00", CloseTime: "01:15"}}).At(at(t, "2026-11-01T01:00:00Z"), ny)
	if show(&s.Close) != "2026-11-01T06:15:00Z" {
		t.Errorf("closes %s", show(&s.Close))
	}
	// And one that opens at 01:15 opens at its first.
	next, _ := WeekOf([]Day{{DayOfWeek: "SUNDAY", OpenTime: "01:15", CloseTime: "09:00"}}).NextOpen(at(t, "2026-11-01T01:00:00Z"), ny)
	if show(&next) != "2026-11-01T05:15:00Z" {
		t.Errorf("opens %s", show(&next))
	}
	// The same local hours on both sides of the change.
	w := WeekOf(every("09:00", "17:00"))
	for day, want := range map[string]string{"2026-03-07T12:00:00Z": "2026-03-07T14:00:00Z", "2026-03-08T12:00:00Z": "2026-03-08T13:00:00Z"} {
		if n, _ := w.NextOpen(at(t, day), ny); show(&n) != want {
			t.Errorf("after %s opens %s, want %s", day, show(&n), want)
		}
	}
}

// Every combination of what availability depends on, at one instant inside the
// schedule and one outside it.
func TestEffectiveAvailability(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi")
	week := WeekOf(every("09:00", "17:00")) // 06:00Z–14:00Z
	inside, outside := at(t, "2026-12-21T10:00:00Z"), at(t, "2026-12-21T16:00:00Z")
	ago := func(now time.Time) *time.Time { v := now.Add(-time.Hour); return &v }
	in := func(now time.Time, d time.Duration) *time.Time { v := now.Add(d); return &v }
	for _, operational := range []bool{true, false} {
		for _, scheduled := range []bool{true, false} {
			for _, now := range []time.Time{inside, outside} {
				for _, mode := range []Mode{Auto, ForceOpen, ForceClosed, "LAPSED"} {
					for _, pause := range []string{"", "SINCE", "UNTIL", "ENDED"} {
						x := Inputs{Operational: operational, Location: nairobi}
						if scheduled {
							x.Week = week
						}
						switch mode {
						case ForceOpen, ForceClosed:
							x.Override = &Override{Mode: mode, StartsAt: *ago(now), EndsAt: *in(now, 30*time.Minute)}
						case "LAPSED":
							x.Override = &Override{Mode: ForceOpen, StartsAt: *ago(now), EndsAt: now}
						}
						switch pause {
						case "SINCE":
							x.PausedSince = ago(now)
						case "UNTIL":
							x.PausedUntil = in(now, time.Hour)
						case "ENDED":
							x.PausedUntil = &now
						}
						onSchedule := scheduled && now.Equal(inside)
						paused := pause == "SINCE" || pause == "UNTIL"
						var open bool
						var why string
						switch {
						case mode == ForceClosed:
							why = MerchantShut
						case paused:
							why = Paused
						case mode == ForceOpen || onSchedule:
							open = true
						case scheduled:
							why = OutsideHours
						default:
							why = NoSchedule
						}
						name := fmt.Sprintf("operational=%v scheduled=%v at=%s %s pause=%s", operational, scheduled, now.Format("15:04"), mode, pause)
						got := Effective(x, now)
						if got.Open != open || got.ClosedBecause != why || got.AcceptingOrders != (open && operational) {
							t.Errorf("%s: %+v; want open %v because %q", name, got, open, why)
						}
						wantMode := mode
						if mode == "LAPSED" {
							wantMode = Auto
						}
						if got.Mode != wantMode || (got.ModeUntil != nil) != (wantMode != Auto) {
							t.Errorf("%s: mode %s until %s", name, got.Mode, show(got.ModeUntil))
						}
						if got.Open && got.OpensAt != nil || !got.Open && got.ClosesAt != nil {
							t.Errorf("%s: opens %s, closes %s", name, show(got.OpensAt), show(got.ClosesAt))
						}
					}
				}
			}
		}
	}
}

// What the answer says next, and what an override falls back to.
func TestWhatHappensNext(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi")
	week := WeekOf(every("09:00", "17:00"))
	force := func(m Mode, from, to string) *Override {
		return &Override{Mode: m, StartsAt: at(t, from), EndsAt: at(t, to)}
	}
	for _, c := range []struct {
		name          string
		o             *Override
		at            string
		opens, closes string
	}{
		{"open on schedule", nil, "2026-12-21T10:00:00Z", "-", "2026-12-21T14:00:00Z"},
		{"closed until tomorrow", nil, "2026-12-21T14:00:00Z", "2026-12-22T06:00:00Z", "-"},
		{"forced open into the night closes with the override", force(ForceOpen, "2026-12-21T15:00:00Z", "2026-12-21T19:00:00Z"), "2026-12-21T16:00:00Z", "-", "2026-12-21T19:00:00Z"},
		{"forced open into the schedule closes with the schedule", force(ForceOpen, "2026-12-21T04:00:00Z", "2026-12-21T07:00:00Z"), "2026-12-21T05:00:00Z", "-", "2026-12-21T14:00:00Z"},
		{"forced closed for an hour reopens with the schedule", force(ForceClosed, "2026-12-21T10:00:00Z", "2026-12-21T11:00:00Z"), "2026-12-21T10:30:00Z", "2026-12-21T11:00:00Z", "-"},
		{"forced closed past closing opens tomorrow", force(ForceClosed, "2026-12-21T10:00:00Z", "2026-12-21T15:00:00Z"), "2026-12-21T10:30:00Z", "2026-12-22T06:00:00Z", "-"},
		{"an instant before it lapses it is in force", force(ForceClosed, "2026-12-21T10:00:00Z", "2026-12-21T11:00:00Z"), "2026-12-21T10:59:59Z", "2026-12-21T11:00:00Z", "-"},
		{"the instant it lapses the schedule is back", force(ForceClosed, "2026-12-21T10:00:00Z", "2026-12-21T11:00:00Z"), "2026-12-21T11:00:00Z", "-", "2026-12-21T14:00:00Z"},
		{"before it starts it is not in force", force(ForceClosed, "2026-12-21T10:00:00Z", "2026-12-21T11:00:00Z"), "2026-12-21T09:59:00Z", "-", "2026-12-21T14:00:00Z"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Effective(Inputs{Operational: true, Week: week, Location: nairobi, Override: c.o}, at(t, c.at))
			if show(got.OpensAt) != c.opens || show(got.ClosesAt) != c.closes {
				t.Errorf("opens %s, closes %s; want %s, %s", show(got.OpensAt), show(got.ClosesAt), c.opens, c.closes)
			}
		})
	}
}

func TestBoundary(t *testing.T) {
	nairobi := loc(t, "Africa/Nairobi")
	week := WeekOf(every("09:00", "17:00"))
	for _, c := range []struct {
		m        Mode
		at, want string
	}{
		{ForceOpen, "2026-12-21T10:00:00Z", "2026-12-21T14:00:00Z"},   // open: today's close
		{ForceOpen, "2026-12-21T16:00:00Z", "2026-12-22T14:00:00Z"},   // closed: the next close
		{ForceClosed, "2026-12-21T10:00:00Z", "2026-12-22T06:00:00Z"}, // open: tomorrow's opening
		{ForceClosed, "2026-12-21T04:00:00Z", "2026-12-21T06:00:00Z"}, // closed: today's opening
	} {
		got, ok := Boundary(c.m, week, nairobi, at(t, c.at))
		if !ok || show(&got) != c.want {
			t.Errorf("%s at %s: %s %v, want %s", c.m, c.at, show(&got), ok, c.want)
		}
		if _, ok := Boundary(c.m, nil, nairobi, at(t, c.at)); ok {
			t.Errorf("%s has a boundary without a schedule", c.m)
		}
	}
}
