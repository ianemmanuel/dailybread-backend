package availability

import (
	"fmt"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

func loc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := schedule.Location(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func every(open, shut string) []Day {
	out := make([]Day, len(schedule.Days))
	for i, d := range schedule.Days {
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
