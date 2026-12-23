package rules

import (
	"testing"
	"time"
)

func TestTightens(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	in := func(d int) time.Time { return now.AddDate(0, 0, d) }
	v := func(rule string, set func(*Version)) Version {
		x := Version{ID: rule, RuleID: rule, Version: 1, DocumentTypeID: "t", Required: true, Severity: "MEDIUM", Action: SuspendOutlet, VerificationMethod: "MANUAL", GraceDays: 10, From: in(-100)}
		if set != nil {
			set(&x)
		}
		return x
	}
	until := func(x Version, d int) Version { to := in(d); x.To = &to; return x }
	from := func(x Version, d int) Version { x.From, x.Version = in(d), 2; return x }
	base := v("a", nil)
	with := func(set func(*Version)) Version { return v("a", set) }
	warn := with(func(x *Version) { x.Action = Warn })
	short := with(func(x *Version) { x.GraceDays = 0 })
	law := with(func(x *Version) { x.LegallyMandatory, x.GraceDays = true, 0 })
	optional := with(func(x *Version) { x.Required = false })
	city := v("c", func(x *Version) { x.CityID, x.Required = "nairobi", false })

	never := -1
	for _, c := range []struct {
		name            string
		before, after   []Version
		ordinary, byLaw int
	}{
		{"nothing changes", []Version{base}, []Version{base}, never, never},
		{"warn to suspend, now", []Version{warn}, []Version{until(warn, 0), from(base, 0)}, 0, never},
		{"warn to suspend, later", []Version{warn}, []Version{until(warn, 20), from(base, 20)}, 20, never},
		{"suspend to warn", []Version{base}, []Version{until(base, 0), from(warn, 0)}, never, never},
		{"less grace", []Version{base}, []Version{until(base, 3), from(short, 3)}, 3, never},
		{"optional to required", []Version{optional}, []Version{until(optional, 3), from(base, 3)}, 3, never},
		{"ended", []Version{base}, []Version{until(base, 0)}, never, never},
		{"a new rule", nil, []Version{from(base, 5)}, 5, never},
		{"put back to use", nil, []Version{base}, 0, never},
		{"made law", []Version{base}, []Version{until(base, 2), from(law, 2)}, never, 2},
		// What was announced for day 20 stays announced; day 5 is news.
		{"scheduled, reworded", []Version{until(warn, 20), from(base, 20)}, []Version{until(warn, 20), from(base, 20)}, never, never},
		{"scheduled, brought forward", []Version{until(warn, 20), from(base, 20)}, []Version{until(warn, 5), from(base, 5)}, 5, never},
		{"scheduled, put off", []Version{until(warn, 20), from(base, 20)}, []Version{until(warn, 30), from(base, 30)}, never, never},
		// An end taken back before it comes: nobody was ever without it.
		{"ending called off", []Version{until(law, 1)}, []Version{until(law, 1), from(v("b", func(x *Version) { x.LegallyMandatory, x.GraceDays = true, 0 }), 1)}, never, never},
		{"back after a gap", []Version{until(base, 1)}, []Version{until(base, 1), from(v("b", nil), 3)}, 3, never},
		// A narrower rule shields its city, today's rule and tomorrow's.
		{"shielded", []Version{warn, city}, []Version{until(warn, 0), from(base, 0), city}, 0, never},
		{"the shield ends", []Version{base, city}, []Version{base, until(city, 0)}, 0, never},
		{"the shield ends before a scheduled change", []Version{until(warn, 9), from(base, 9), city}, []Version{until(warn, 9), from(base, 9), until(city, 2)}, 9, never},
		{"a shield is added", []Version{base}, []Version{base, city}, never, never},
	} {
		got := Tightens(c.before, c.after, now)
		for what, x := range map[string]struct {
			at   *time.Time
			want int
		}{"ordinary": {got.Ordinary, c.ordinary}, "by law": {got.ByLaw, c.byLaw}} {
			if (x.at != nil) != (x.want != never) || x.at != nil && !x.at.Equal(in(x.want)) {
				t.Errorf("%s: %s %v, want day %d", c.name, what, x.at, x.want)
			}
		}
	}
}
