package serving

import (
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// When a menu is served, to the minute: the start is in it and the end is not, a
// night runs into the next day, a date replaces its week, and a day on which the
// clocks change is still that day's hours on the wall.
func TestAt(t *testing.T) {
	zone := func(name string) *time.Location {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return loc
	}
	nairobi, berlin := zone("Africa/Nairobi"), zone("Europe/Berlin")
	lunch := Schedule{Windows: []Window{{"MONDAY", Hours{"11:00", "15:00"}}}}
	night := Schedule{Windows: []Window{{"SATURDAY", Hours{"22:00", "02:00"}}}}
	day := Schedule{AlwaysOn: true, Dates: []Date{{"2026-12-25", []Hours{}}, {"2026-12-26", []Hours{{"12:00", "14:00"}}}}}
	sunday := Schedule{Windows: []Window{{"SUNDAY", Hours{"01:00", "04:00"}}}}
	for name, c := range map[string]struct {
		s               Schedule
		at, until, next string // on the clock of loc; "" is null
		loc             *time.Location
		now             bool
	}{
		"before":                    {lunch, "2027-01-04T10:59", "", "2027-01-04T11:00", nairobi, false},
		"at its start":              {lunch, "2027-01-04T11:00", "2027-01-04T15:00", "", nairobi, true},
		"the minute before it ends": {lunch, "2027-01-04T14:59", "2027-01-04T15:00", "", nairobi, true},
		"at its end":                {lunch, "2027-01-04T15:00", "", "2027-01-11T11:00", nairobi, false},
		"past midnight":             {night, "2027-01-03T01:30", "2027-01-03T02:00", "", nairobi, true},
		"a date with no hours":      {day, "2026-12-25T12:00", "", "2026-12-26T12:00", nairobi, false},
		"a date with its own":       {day, "2026-12-26T12:30", "2026-12-26T14:00", "", nairobi, true},
		"the night clocks go on":    {sunday, "2027-03-28T01:30", "2027-03-28T04:00", "", berlin, true},
		"the night they go back":    {sunday, "2027-10-31T00:30", "", "2027-10-31T01:00", berlin, false},
		"never":                     {Schedule{}, "2027-01-04T12:00", "", "", nairobi, false},
	} {
		at, err := time.ParseInLocation("2006-01-02T15:04", c.at, c.loc)
		if err != nil {
			t.Fatal(err)
		}
		on := func(v *httpx.Time) string {
			if v == nil {
				return ""
			}
			return time.Time(*v).In(c.loc).Format("2006-01-02T15:04")
		}
		if got := c.s.At(at, c.loc); got.Now != c.now || on(got.Until) != c.until || on(got.NextAt) != c.next {
			t.Errorf("%s: %v until %q next %q", name, got.Now, on(got.Until), on(got.NextAt))
		}
	}

	// The hours themselves: three on the wall, two when an hour is skipped, and four when one repeats.
	for date, hours := range map[string]float64{"2027-03-21": 3, "2027-03-28": 2, "2027-10-31": 4} {
		at, _ := time.ParseInLocation("2006-01-02T15:04", date+"T01:00", berlin)
		if got := sunday.At(at, berlin); !got.Now || time.Time(*got.Until).Sub(at).Hours() != hours {
			t.Errorf("%s: %+v", date, got)
		}
	}

	// Next is when it can be had: the outlet opens later than the menu starts.
	at, _ := time.ParseInLocation("2006-01-02T15:04", "2027-01-04T09:00", nairobi)
	opens := Schedule{Windows: []Window{{"MONDAY", Hours{"12:00", "20:00"}}}}.Calendar()
	got := Clock{At: at, Loc: nairobi, Open: schedule.Hours(opens)}.Menu(Menu{Schedule: lunch})
	if got.NextAt == nil || time.Time(*got.NextAt).In(nairobi).Hour() != 12 {
		t.Errorf("with the outlet's hours: %+v", got)
	}
}

// An item on several menus is served while any of them is.
func TestServedByAnyMenu(t *testing.T) {
	at := time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC) // a Monday
	menu := func(open, closes string, items ...string) Menu {
		m := Menu{Schedule: Schedule{Windows: []Window{{"MONDAY", Hours{open, closes}}}}, Items: map[string]bool{}}
		for _, i := range items {
			m.Items[i] = true
		}
		return m
	}
	o := Outlet{Governed: true, Menus: []Menu{menu("11:00", "13:00", "stew", "tea"), menu("11:30", "16:00", "stew"), menu("18:00", "20:00", "tea", "cake"), menu("17:00", "21:00", "cake")}}
	served := Clock{At: at, Loc: time.UTC}.Served(o)
	hour := func(v *httpx.Time) int { return time.Time(*v).Hour() }
	if s := served("stew"); !s.Now || hour(s.Until) != 16 {
		t.Errorf("the longer of two: %+v", s)
	}
	if s := served("tea"); !s.Now || hour(s.Until) != 13 {
		t.Errorf("one now, one later: %+v", s)
	}
	if s := served("cake"); s.Now || hour(s.NextAt) != 17 {
		t.Errorf("the sooner of two: %+v", s)
	}
	if s := served("soap"); s.Now || s.NextAt != nil || o.Lists("soap") {
		t.Errorf("on none: %+v", s)
	}
	if s := (Clock{At: at, Loc: time.UTC}).Served(Outlet{})("soap"); s != Always {
		t.Errorf("no menu was ever published: %+v", s)
	}
}
