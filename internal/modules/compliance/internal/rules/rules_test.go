package rules

import (
	"testing"
	"time"
)

var nairobi = func() *time.Location {
	l, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		panic(err)
	}
	return l
}()

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, nairobi)
	if err != nil {
		panic(err)
	}
	return t
}

func p[T any](v T) *T { return &v }

func v(id string, f func(*Version)) Version {
	x := Version{ID: id, RuleID: "r" + id, Version: 1, DocumentTypeID: "d", Name: "Permit", Required: true, VerificationMethod: "MANUAL",
		Severity: "MEDIUM", Action: Warn, WarningDays: 30, GraceDays: 14, From: day("2026-01-01"), RecordedAt: day("2026-01-01")}
	if f != nil {
		f(&x)
	}
	return x
}

func TestResolvePrecedence(t *testing.T) {
	now := day("2026-06-01")
	here := Facts{CityID: "city", MerchantTypeID: "type", OperatingFormatID: "format"}
	national := v("n", func(x *Version) { x.Severity, x.Action = "LOW", Warn })
	city := v("c", func(x *Version) { x.CityID, x.Severity, x.Action = "city", "CRITICAL", SuspendOutlet })
	both := v("tf", func(x *Version) { x.MerchantTypeID, x.OperatingFormatID, x.Severity = "type", "format", "MEDIUM" })

	one := func(f Facts, vs ...Version) Requirement {
		t.Helper()
		rs := Resolve(vs, f, now)
		if len(rs) != 1 {
			t.Fatalf("%d requirements, want 1", len(rs))
		}
		return rs[0]
	}
	if r := one(here, national, both, city); r.Rules[0].ID != "c" || r.Action != SuspendOutlet || len(r.Rules) != 1 {
		t.Fatalf("a city rule outranks a business type and format together: %+v", r)
	}
	if r := one(Facts{CityID: "elsewhere", MerchantTypeID: "type", OperatingFormatID: "format"}, national, both, city); r.Rules[0].ID != "tf" {
		t.Fatalf("elsewhere: %+v", r)
	}
	if r := one(Facts{}, national, both, city); r.Rules[0].ID != "n" {
		t.Fatalf("nothing known: %+v", r)
	}
	// The order rules are read in never matters.
	if a, b := one(here, national, city), one(here, city, national); a.Rules[0] != b.Rules[0] {
		t.Fatal("the answer depends on the order")
	}
	// Not yet, or no longer, in force.
	future := v("f", func(x *Version) { x.CityID, x.From = "city", day("2026-07-01") })
	past := v("p", func(x *Version) { x.CityID, x.To = "city", p(now) })
	if r := one(here, national, future, past); r.Rules[0].ID != "n" {
		t.Fatalf("a rule out of its period decided: %+v", r)
	}
}

func TestANarrowerRuleNeverWeakensTheLaw(t *testing.T) {
	law := v("law", func(x *Version) {
		x.LegallyMandatory, x.Severity, x.Action, x.GraceDays, x.RequiresExpiry, x.WarningDays = true, "CRITICAL", SuspendOutlet, 0, true, 45
	})
	city := v("c", func(x *Version) {
		x.CityID, x.Required, x.Severity, x.GraceDays, x.WarningDays = "city", false, "LOW", 90, 10
	})
	r := Resolve([]Version{city, law}, Facts{CityID: "city"}, day("2026-06-01"))[0]
	if !r.Required || !r.LegallyMandatory || r.Severity != "CRITICAL" || r.Action != SuspendOutlet || r.GraceDays != 0 || !r.RequiresExpiry || r.WarningDays != 45 {
		t.Fatalf("the city rule weakened a legal requirement: %+v", r)
	}
	if r.Overridable() || len(r.Rules) != 2 {
		t.Fatalf("overridable or untraced: %+v", r)
	}
	// An optional narrower rule may relax one the law does not ask for.
	plain := v("n", nil)
	if r := Resolve([]Version{city, plain}, Facts{CityID: "city"}, day("2026-06-01"))[0]; r.Required {
		t.Fatal("a city may make a non-legal requirement optional")
	}
}

func TestExpiryIsTheEndOfTheLocalDay(t *testing.T) {
	doc := Doc{Status: "APPROVED", Expiry: p(day("2026-06-10"))}
	// 23:59 in Nairobi on the stated day is 20:59 UTC: still valid. At midnight
	// there it is over, though it is still the 10th in UTC.
	if s := Standing(&doc, at("2026-06-10 23:59"), nairobi); s != Approved {
		t.Fatal(s)
	}
	if s := Standing(&doc, at("2026-06-11 00:00"), nairobi); s != Expired {
		t.Fatal(s)
	}
	// 02:00 in Nairobi is still the previous day in UTC.
	if d := DaysUntil(day("2026-06-10"), at("2026-06-10 02:00"), nairobi); d != 0 {
		t.Fatal(d)
	}
}

func req(f func(*Requirement)) Requirement {
	r := Requirement{DocumentTypeID: "d", Name: "Permit", Required: true, Severity: "MEDIUM", WarningDays: 30, GraceDays: 7, Action: SuspendOutlet,
		IntroducedAt: day("2025-01-01")}
	if f != nil {
		f(&r)
	}
	return r
}

func TestJudge(t *testing.T) {
	since := day("2026-01-01")
	expired := &Doc{ID: "1", Status: "APPROVED", Expiry: p(day("2026-06-10"))}
	cases := []struct {
		name                         string
		in                           Input
		now                          time.Time
		standing, issue              string
		enforced, grace, prot, waive bool
	}{
		{"verified, far from expiry", Input{Requirement: req(nil), Current: &Doc{Status: "APPROVED", Expiry: p(day("2027-06-10"))}}, at("2026-06-01 12:00"), Approved, "", false, false, false, false},
		{"verified, no expiry", Input{Requirement: req(nil), Current: &Doc{Status: "APPROVED"}}, at("2026-06-01 12:00"), Approved, "", false, false, false, false},
		{"expiring", Input{Requirement: req(nil), Current: expired}, at("2026-06-01 12:00"), Approved, IssueExpiring, false, false, false, false},
		{"a renewal under review changes nothing", Input{Requirement: req(nil), Current: &Doc{Status: "APPROVED", Expiry: p(day("2027-06-10"))}, Pending: &Doc{Status: "PENDING"}}, at("2026-06-01 12:00"), Approved, "", false, false, false, false},
		{"expired, in grace: trading goes on", Input{Requirement: req(nil), Current: expired}, at("2026-06-12 12:00"), Expired, IssueExpired, false, true, false, false},
		{"grace over", Input{Requirement: req(nil), Current: expired}, at("2026-06-18 00:00"), Expired, IssueExpired, true, false, false, false},
		{"the last moment of grace", Input{Requirement: req(nil), Current: expired}, at("2026-06-17 23:59"), Expired, IssueExpired, false, true, false, false},
		{"no grace", Input{Requirement: req(func(r *Requirement) { r.GraceDays = 0 }), Current: expired}, at("2026-06-11 00:00"), Expired, IssueExpired, true, false, false, false},
		{"protected by a replacement submitted in time", Input{Requirement: req(nil), Current: expired, Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-06-10 20:00")}}, at("2026-06-25 12:00"), Expired, IssueExpired, false, false, true, false},
		{"protection ends 30 days after the expiry", Input{Requirement: req(nil), Current: expired, Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-06-10 20:00")}}, at("2026-07-11 00:00"), Expired, IssueExpired, true, false, false, false},
		{"a replacement after the expiry protects nothing", Input{Requirement: req(nil), Current: expired, Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-06-11 09:00")}}, at("2026-06-25 12:00"), Expired, IssueExpired, true, false, false, false},
		{"a replacement sent back protects nothing", Input{Requirement: req(nil), Current: expired, Pending: &Doc{Status: "REJECTED", SubmittedAt: at("2026-06-01 09:00")}}, at("2026-06-25 12:00"), Expired, IssueExpired, true, false, false, false},
		{"the law allows no protection", Input{Requirement: req(func(r *Requirement) { r.LegallyMandatory, r.GraceDays = true, 0 }), Current: expired, Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-06-01 09:00")}}, at("2026-06-11 00:00"), Expired, IssueExpired, true, false, false, false},
		{"invalidated: at once, whatever is pending", Input{Requirement: req(nil), Current: &Doc{Status: "INVALIDATED", Expiry: p(day("2027-06-10")), InvalidatedAt: p(at("2026-06-01 09:00"))}, Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-05-01 09:00")}}, at("2026-06-01 09:00"), Invalidated, IssueInvalidated, true, false, false, false},
		{"never there", Input{Requirement: req(nil)}, at("2026-06-01 12:00"), Missing, IssueMissing, true, false, false, false},
		{"waiting for its first review: not missing, not verified", Input{Requirement: req(nil), Pending: &Doc{Status: "PENDING"}}, at("2026-06-01 12:00"), PendingReview, "", true, false, false, false},
		{"sent back", Input{Requirement: req(nil), Pending: &Doc{Status: "REJECTED"}}, at("2026-06-01 12:00"), Rejected, IssueMissing, true, false, false, false},
		{"a new requirement gives those already here its grace", Input{Requirement: req(func(r *Requirement) { r.IntroducedAt = at("2026-06-01 00:00") })}, at("2026-06-05 12:00"), Missing, IssueMissing, false, true, false, false},
		{"and then applies", Input{Requirement: req(func(r *Requirement) { r.IntroducedAt = at("2026-06-01 00:00") })}, at("2026-06-08 00:00"), Missing, IssueMissing, true, false, false, false},
		{"optional", Input{Requirement: req(func(r *Requirement) { r.Required = false }), Current: expired}, at("2026-08-01 12:00"), Expired, "", false, false, false, false},
		{"waived", Input{Requirement: req(nil), WaivedUntil: p(at("2026-07-01 00:00"))}, at("2026-06-01 12:00"), Missing, IssueMissing, false, false, false, true},
		{"a waiver that ended", Input{Requirement: req(nil), WaivedUntil: p(at("2026-06-01 00:00"))}, at("2026-06-01 12:00"), Missing, IssueMissing, true, false, false, false},
		{"no waiver of the law", Input{Requirement: req(func(r *Requirement) { r.LegallyMandatory = true }), WaivedUntil: p(at("2026-07-01 00:00"))}, at("2026-06-01 12:00"), Missing, IssueMissing, true, false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in.Zone, c.in.SubjectSince = nairobi, since
			i := Judge(c.in, c.now)
			if i.Standing != c.standing || i.Issue != c.issue || i.Enforced != c.enforced || i.InGrace != c.grace || i.Protected != c.prot || i.Waived != c.waive {
				t.Fatalf("%+v", i)
			}
			if i.NextChange != nil && !i.NextChange.After(c.now) {
				t.Fatalf("the next change is not ahead: %v", i.NextChange)
			}
		})
	}
}

// Whatever changes next is announced: judging one instant before NextChange
// gives today's answer.
func TestNextChangeIsNotLate(t *testing.T) {
	in := Input{Requirement: req(nil), Current: &Doc{Status: "APPROVED", Expiry: p(day("2026-09-10"))},
		Pending: &Doc{Status: "PENDING", SubmittedAt: at("2026-09-01 10:00")}, Zone: nairobi, SubjectSince: day("2026-01-01")}
	type key struct {
		standing, issue string
		enforced, grace bool
	}
	k := func(i Item) key { return key{i.Standing, i.Issue, i.Enforced, i.InGrace || i.Protected} }
	now, steps := at("2026-06-01 12:00"), 0
	for {
		i := Judge(in, now)
		if i.NextChange == nil {
			break
		}
		if b := Judge(in, i.NextChange.Add(-time.Second)); k(b) != k(i) {
			t.Fatalf("changed before the announced time %v: %+v then %+v", i.NextChange, k(i), k(b))
		}
		now = *i.NextChange
		if steps++; steps > 20 {
			t.Fatal("never settles")
		}
	}
	if i := Judge(in, now); !i.Enforced || now != at("2026-10-11 00:00") {
		t.Fatalf("settled at %v: %+v", now, i)
	}
}

func TestReminderDue(t *testing.T) {
	exp := p(day("2026-08-30"))
	for _, c := range []struct {
		now  string
		last *int
		want int
		due  bool
	}{
		{"2026-06-30 12:00", nil, 0, false}, // 61 days
		{"2026-07-01 00:00", nil, 60, true},
		{"2026-07-02 00:00", p(60), 0, false},
		{"2026-07-31 08:00", p(60), 30, true},
		{"2026-08-25 08:00", nil, 7, true}, // found late: one reminder
		{"2026-08-25 08:00", p(7), 0, false},
		{"2026-08-29 08:00", p(3), 1, true},
		{"2026-08-30 23:00", p(1), 0, true},
		{"2026-08-30 23:30", p(0), 0, false},
		{"2026-08-31 00:00", p(1), 0, false}, // over: the expiry says it
	} {
		got, due := ReminderDue(Doc{Status: "APPROVED", Expiry: exp, LastReminder: c.last}, at(c.now), nairobi)
		if due != c.due || got != c.want {
			t.Errorf("%s after %v: %d %v, want %d %v", c.now, c.last, got, due, c.want, c.due)
		}
	}
}
