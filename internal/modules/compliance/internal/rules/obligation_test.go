package rules

import (
	"testing"
	"time"
)

// since is when the document type has been asked for in a city, by vs.
func since(t *testing.T, now time.Time, vs ...Version) Requirement {
	t.Helper()
	rs := Resolve(vs, Facts{CityID: "city"}, now)
	if len(rs) != 1 {
		t.Fatalf("%d requirements, want 1", len(rs))
	}
	return rs[0]
}

// TestSinceWhenItApplies: the clock of a requirement starts when it began to
// apply without a break, not when its first record was written.
func TestSinceWhenItApplies(t *testing.T) {
	now := day("2026-06-01")
	cases := []struct {
		name string
		vs   []Version
		want string
	}{
		{"one rule", []Version{v("a", nil)}, "2026-01-01"},
		{"an edit restarts nothing", []Version{
			v("a", func(x *Version) { x.To = p(day("2026-03-01")) }),
			v("b", func(x *Version) { x.RuleID, x.Version, x.From = "ra", 2, day("2026-03-01") })}, "2026-01-01"},
		{"ended and brought back", []Version{
			v("a", func(x *Version) { x.To = p(day("2026-02-01")) }),
			v("b", func(x *Version) { x.From = day("2026-05-01") })}, "2026-05-01"},
		{"optional until May", []Version{
			v("a", func(x *Version) { x.Required, x.To = false, p(day("2026-05-01")) }),
			v("b", func(x *Version) { x.RuleID, x.Version, x.From = "ra", 2, day("2026-05-01") })}, "2026-05-01"},
		{"handed over from the country's rule to the city's", []Version{
			v("a", func(x *Version) { x.To = p(day("2026-04-01")) }),
			v("b", func(x *Version) { x.CityID, x.From = "city", day("2026-04-01") })}, "2026-01-01"},
		{"the city had relaxed the country's", []Version{
			v("a", nil),
			v("b", func(x *Version) {
				x.CityID, x.Required, x.From, x.To = "city", false, day("2026-02-01"), p(day("2026-05-01"))
			})}, "2026-05-01"},
		{"the type was put back to use", []Version{v("a", func(x *Version) { x.TypeActiveSince = p(day("2026-05-20")) })}, "2026-05-20"},
		{"a version that never came into force", []Version{
			v("a", nil), v("b", func(x *Version) { x.From, x.To = day("2026-04-01"), p(day("2026-04-01")) })}, "2026-01-01"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if r := since(t, now, c.vs...); !r.IntroducedAt.Equal(day(c.want)) {
				t.Fatalf("since %s, want %s", r.IntroducedAt, c.want)
			}
		})
	}
}

func TestSinceWhenAnExpiryIsRequired(t *testing.T) {
	now := day("2026-06-01")
	dated := func(x *Version) { x.RequiresExpiry = true }
	if r := since(t, now, v("a", nil)); !r.ExpirySince.IsZero() {
		t.Fatalf("not required, since %s", r.ExpirySince)
	}
	r := since(t, now, v("a", func(x *Version) { x.To = p(day("2026-05-01")) }),
		v("b", func(x *Version) { dated(x); x.RuleID, x.Version, x.From = "ra", 2, day("2026-05-01") }))
	if !r.ExpirySince.Equal(day("2026-05-01")) || !r.IntroducedAt.Equal(day("2026-01-01")) {
		t.Fatalf("document since %s, its expiry since %s", r.IntroducedAt, r.ExpirySince)
	}
	// Taken over from Express, which never acted on it.
	r = since(t, now, v("a", func(x *Version) { dated(x); x.RecordedAt = day("2026-04-10") }))
	if !r.ExpirySince.Equal(day("2026-04-10")) || !r.IntroducedAt.Equal(day("2026-01-01")) {
		t.Fatalf("legacy: document since %s, its expiry since %s", r.IntroducedAt, r.ExpirySince)
	}
}

// TestTheLawHasNoGrace: whatever a stored rule says.
func TestTheLawHasNoGrace(t *testing.T) {
	r := since(t, day("2026-06-01"), v("a", func(x *Version) { x.LegallyMandatory, x.GraceDays = true, 90 }))
	if r.GraceDays != 0 {
		t.Fatalf("resolved with %d days of grace", r.GraceDays)
	}
	i := Judge(Input{Requirement: req(func(r *Requirement) { r.LegallyMandatory, r.GraceDays, r.IntroducedAt = true, 90, day("2026-06-01") }),
		SubjectSince: day("2026-01-01"), Zone: nairobi}, at("2026-06-01 12:00"))
	if !i.Enforced || i.InGrace {
		t.Fatalf("judged with grace: %+v", i)
	}
}

func TestVerificationTheLawAsksForSurvives(t *testing.T) {
	for _, c := range []struct{ law, city, want string }{
		{"EXTERNAL", "MANUAL", "HYBRID"}, {"MANUAL", "EXTERNAL", "HYBRID"}, {"HYBRID", "MANUAL", "HYBRID"}, {"EXTERNAL", "EXTERNAL", "EXTERNAL"}, {"EXTERNAL", "HYBRID", "HYBRID"},
	} {
		law := v("l", func(x *Version) { x.LegallyMandatory, x.VerificationMethod = true, c.law })
		city := v("c", func(x *Version) { x.CityID, x.VerificationMethod = "city", c.city })
		if r := since(t, day("2026-06-01"), law, city); r.VerificationMethod != c.want {
			t.Errorf("the law %s, the city %s: %s, want %s", c.law, c.city, r.VerificationMethod, c.want)
		}
	}
	// A rule the law does not ask for is refined freely.
	if r := since(t, day("2026-06-01"), v("n", func(x *Version) { x.VerificationMethod = "EXTERNAL" }), v("c", func(x *Version) { x.CityID = "city" })); r.VerificationMethod != "MANUAL" {
		t.Error(r.VerificationMethod)
	}
}

func TestLegalLoss(t *testing.T) {
	now := day("2026-06-01")
	law := func(f func(*Version)) Version {
		return v("l", func(x *Version) {
			x.LegallyMandatory, x.RequiresExpiry, x.Severity, x.Action, x.VerificationMethod = true, true, "MEDIUM", RestrictOrders, "MANUAL"
			if f != nil {
				f(x)
			}
		})
	}
	from := day("2026-07-01")
	next := func(f func(*Version)) []Version {
		return []Version{law(func(x *Version) { x.To = &from }), law(func(x *Version) {
			x.From = from
			f(x)
		})}
	}
	for _, c := range []struct {
		name  string
		after []Version
		lost  bool
	}{
		{"ended", []Version{law(func(x *Version) { x.To = &from })}, true},
		{"optional", next(func(x *Version) { x.Required, x.LegallyMandatory = false, false }), true},
		{"no longer the law's", next(func(x *Version) { x.LegallyMandatory = false }), true},
		{"without its expiry", next(func(x *Version) { x.RequiresExpiry = false }), true},
		{"a weaker action", next(func(x *Version) { x.Action = Warn }), true},
		{"a lower severity", next(func(x *Version) { x.Severity = "LOW" }), true},
		{"verified otherwise", next(func(x *Version) { x.VerificationMethod = "EXTERNAL" }), true},
		{"the same", next(func(*Version) {}), false},
		{"stricter", next(func(x *Version) { x.Action, x.Severity, x.VerificationMethod = SuspendOutlet, "CRITICAL", "HYBRID" }), false},
	} {
		if when, lost := LegalLoss([]Version{law(nil)}, c.after, now); lost != c.lost || lost && !when.Equal(from) {
			t.Errorf("%s: lost %v at %s", c.name, lost, when)
		}
	}
	// Loosening what the law does not ask for is an ordinary edit.
	if _, lost := LegalLoss([]Version{v("a", nil)}, nil, now); lost {
		t.Error("a rule the law does not ask for")
	}
	// One that is only to come cannot be put off without saying so.
	if when, lost := LegalLoss([]Version{law(func(x *Version) { x.From = from })}, []Version{law(func(x *Version) { x.From = day("2026-08-01") })}, now); !lost || !when.Equal(from) {
		t.Errorf("postponed: %v %s", lost, when)
	}
}

// TestGraceRunsFromWhenItFirstApplied: the merchant was approved on 10 June.
func TestGraceRunsFromWhenItFirstApplied(t *testing.T) {
	approved := at("2026-06-10 09:00")
	for _, c := range []struct {
		name       string
		introduced string
		asked, law bool
		enforcedAt string
	}{
		{"introduced between submission and approval: from the approval", "2026-06-05", false, false, "2026-06-17 09:00"},
		{"in force for years, but the application was never judged by it", "2025-01-01", false, false, "2026-06-17 09:00"},
		{"the application was judged by it: no news, no grace", "2025-01-01", true, false, "2026-06-10 09:00"},
		{"introduced after the approval: from its introduction", "2026-07-01", false, false, "2026-07-08 03:00"},
		{"asked for at approval, ended, and brought back: a new clock", "2026-07-01", true, false, "2026-07-08 03:00"},
		{"the law, between submission and approval", "2026-06-05", false, true, "2026-06-10 09:00"},
		{"the law, after the approval", "2026-07-01", false, true, "2026-07-01 03:00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := Input{Requirement: req(func(r *Requirement) { r.IntroducedAt, r.LegallyMandatory = day(c.introduced), c.law }), SubjectSince: approved, Asked: c.asked, Zone: nairobi}
			end := at(c.enforcedAt)
			if i := Judge(in, end); !i.Enforced || i.InGrace {
				t.Fatalf("not enforced at its end: %+v", i)
			}
			if i := Judge(in, end.Add(-time.Minute)); i.Enforced || !i.InGrace || i.Issue != IssueMissing || i.NextChange == nil || !i.NextChange.Equal(end) {
				t.Fatalf("a minute before: %+v", i)
			}
		})
	}
}

// TestRequiredExpiryIsNotOptional: a document without the date its requirement
// asks for is no document in force.
func TestRequiredExpiryIsNotOptional(t *testing.T) {
	undated := &Doc{ID: "1", Status: "APPROVED"}
	dated := func(f func(*Requirement)) Requirement {
		return req(func(r *Requirement) {
			r.RequiresExpiry, r.ExpirySince = true, day("2026-06-01")
			if f != nil {
				f(r)
			}
		})
	}
	judge := func(r Requirement, pending *Doc, asked bool, now string) Item {
		return Judge(Input{Requirement: r, Current: undated, Pending: pending, SubjectSince: day("2026-01-01"), AskedExpiry: asked, Zone: nairobi}, at(now))
	}
	if i := judge(dated(nil), nil, false, "2026-06-05 12:00"); i.Standing != ExpiryMissing || i.Issue != IssueMissing || i.Enforced || !i.InGrace {
		t.Fatalf("a legacy document in its grace: %+v", i)
	}
	if i := judge(dated(nil), nil, false, "2026-06-08 12:00"); !i.Enforced {
		t.Fatalf("after its grace: %+v", i)
	}
	if i := judge(dated(func(r *Requirement) { r.Action = Warn }), nil, false, "2026-06-08 12:00"); i.Issue != IssueMissing || i.Gates() {
		t.Fatalf("a warning stops nothing: %+v", i)
	}
	if i := judge(dated(func(r *Requirement) { r.LegallyMandatory = true }), nil, false, "2026-06-01 12:00"); !i.Enforced || i.InGrace {
		t.Fatalf("the law: %+v", i)
	}
	if i := judge(dated(func(r *Requirement) { r.Required = false }), nil, false, "2026-06-08 12:00"); i.Issue != "" || i.Enforced || i.Standing != ExpiryMissing {
		t.Fatalf("optional: %+v", i)
	}
	// Its complete replacement, sent in time, is ours to review.
	if i := judge(dated(nil), &Doc{Status: "PENDING", Expiry: p(day("2027-01-01")), SubmittedAt: at("2026-06-05 12:00")}, false, "2026-06-20 12:00"); i.Enforced || !i.Protected {
		t.Fatalf("a replacement in time: %+v", i)
	}
	if i := judge(dated(nil), &Doc{Status: "PENDING", SubmittedAt: at("2026-06-05 12:00")}, false, "2026-06-20 12:00"); !i.Enforced {
		t.Fatalf("a replacement without the date either: %+v", i)
	}
	// In an application, ready for review and verified both need the date.
	for _, st := range []string{"PENDING", "APPROVED"} {
		if s := StandingFor(dated(nil), &Doc{Status: st}, at("2026-06-05 12:00"), nairobi); s != ExpiryMissing {
			t.Errorf("%s without the date: %s", st, s)
		}
	}
	if s := StandingFor(req(nil), undated, at("2026-06-05 12:00"), nairobi); s != Approved {
		t.Errorf("no date is asked for: %s", s)
	}
}

// TestSubmissionInTimeIsProtected: the requirement came on 1 June with 7 days
// of grace, so the deadline is 8 June and protection ends 30 days after it.
func TestSubmissionInTimeIsProtected(t *testing.T) {
	r := func(f func(*Requirement)) Requirement {
		return req(func(x *Requirement) {
			x.IntroducedAt, x.RequiresExpiry, x.ExpirySince = at("2026-06-01 00:00"), true, at("2026-06-01 00:00")
			if f != nil {
				f(x)
			}
		})
	}
	sent := func(when string, f func(*Doc)) *Doc {
		d := &Doc{Status: "PENDING", Expiry: p(day("2027-01-01")), SubmittedAt: at(when)}
		if f != nil {
			f(d)
		}
		return d
	}
	for _, c := range []struct {
		name                     string
		r                        Requirement
		pending                  *Doc
		now                      string
		enforced, protected, due bool
	}{
		{"in grace anyway", r(nil), sent("2026-06-05 12:00", nil), "2026-06-06 12:00", false, false, false},
		{"in time, under review", r(nil), sent("2026-06-07 23:59", nil), "2026-06-20 12:00", false, true, false},
		{"escalated a week before the end", r(nil), sent("2026-06-07 23:59", nil), "2026-07-01 00:00", false, true, true},
		{"its last moment", r(nil), sent("2026-06-07 23:59", nil), "2026-07-07 23:59", false, true, true},
		{"no decision by the fixed end", r(nil), sent("2026-06-07 23:59", nil), "2026-07-08 00:00", true, false, true},
		{"sent at the deadline: late", r(nil), sent("2026-06-08 00:00", nil), "2026-06-20 12:00", true, false, false},
		{"incomplete", r(nil), sent("2026-06-05 12:00", func(d *Doc) { d.Expiry = nil }), "2026-06-20 12:00", true, false, false},
		{"already expired", r(nil), sent("2026-06-05 12:00", func(d *Doc) { d.Expiry = p(day("2026-06-18")) }), "2026-06-20 12:00", true, false, false},
		{"sent back", r(nil), sent("2026-06-05 12:00", func(d *Doc) { d.Status = "REJECTED" }), "2026-06-20 12:00", true, false, false},
		{"the law waits for nobody", r(func(x *Requirement) { x.LegallyMandatory = true }), sent("2026-05-20 12:00", nil), "2026-06-01 00:00", true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			i := Judge(Input{Requirement: c.r, Pending: c.pending, SubjectSince: day("2026-01-01"), Zone: nairobi}, at(c.now))
			if i.Enforced != c.enforced || i.Protected != c.protected || i.ReviewDue != c.due {
				t.Fatalf("%+v", i)
			}
			if i.Standing == Approved {
				t.Fatal("a submission passed for a verified document")
			}
			if i.NextChange != nil && !i.NextChange.After(at(c.now)) {
				t.Fatalf("the next change is not ahead: %v", i.NextChange)
			}
		})
	}
	// Sending it again, before or after the deadline, never moves the end.
	one := Judge(Input{Requirement: r(nil), Pending: sent("2026-06-02 12:00", nil), SubjectSince: day("2026-01-01"), Zone: nairobi}, at("2026-06-05 12:00"))
	two := Judge(Input{Requirement: r(nil), Pending: sent("2026-06-07 12:00", nil), SubjectSince: day("2026-01-01"), Zone: nairobi}, at("2026-06-10 12:00"))
	if !one.ReviewBy.Equal(*two.ReviewBy) || !one.ReviewBy.Equal(at("2026-07-08 00:00")) {
		t.Fatalf("protected until %s, then %s", one.ReviewBy, two.ReviewBy)
	}
	// Approval ends it: the document is verified and nothing hangs over it.
	if i := Judge(Input{Requirement: r(nil), Current: &Doc{Status: "APPROVED", Expiry: p(day("2027-01-01"))}, SubjectSince: day("2026-01-01"), Zone: nairobi}, at("2026-06-20 12:00")); i.Standing != Approved || i.Protected || i.Enforced || i.ConsequenceAt != nil {
		t.Fatalf("approved: %+v", i)
	}
}

// TestRenewalKeepsItsOwnRule: from the expiry, not from the end of the grace.
func TestRenewalKeepsItsOwnRule(t *testing.T) {
	in := Input{Requirement: req(func(r *Requirement) { r.RequiresExpiry = true }), Current: &Doc{Status: "APPROVED", Expiry: p(day("2026-06-10"))},
		SubjectSince: day("2026-01-01"), Zone: nairobi, Pending: &Doc{Status: "PENDING", Expiry: p(day("2027-06-10")), SubmittedAt: at("2026-06-13 12:00")}}
	if i := Judge(in, at("2026-06-20 12:00")); !i.Enforced {
		t.Fatalf("sent in the grace period, after the expiry: %+v", i)
	}
	in.Pending.SubmittedAt = at("2026-06-09 12:00")
	if i := Judge(in, at("2026-07-05 12:00")); i.Enforced || !i.Protected || !i.ReviewDue || !i.ReviewBy.Equal(at("2026-07-11 00:00")) {
		t.Fatalf("sent before it: %+v", i)
	}
	in.Pending.Expiry = nil
	if i := Judge(in, at("2026-07-05 12:00")); !i.Enforced {
		t.Fatalf("an incomplete renewal: %+v", i)
	}
}
