package rules

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// What somebody is told is coming is what will act on them harder than what
// stands then: for their own city, on each day it does, and nothing lighter.
func TestComing(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	v := func(rule, action string, from, to int) Version {
		x := Version{ID: fmt.Sprint(rule, from), RuleID: rule, DocumentTypeID: "t", Required: true, Severity: "MEDIUM", Action: action, VerificationMethod: "MANUAL", From: now.AddDate(0, 0, from)}
		if to != 0 {
			end := now.AddDate(0, 0, to)
			x.To = &end
		}
		return x
	}
	in := func(city string, x Version) Version { x.CityID = city; return x }
	optional := func(x Version) Version { x.Required = false; return x }
	for name, c := range map[string]struct {
		vs   []Version
		want []int
	}{
		"nothing scheduled":           {[]Version{v("a", SuspendOutlet, -9, 0)}, nil},
		"asked for anew":              {[]Version{v("a", SuspendOutlet, 5, 0)}, []int{5}},
		"stricter":                    {[]Version{v("a", Warn, -9, 5), v("a", RestrictOrders, 5, 0)}, []int{5}},
		"stricter twice":              {[]Version{v("a", Warn, -9, 5), v("a", RestrictOrders, 5, 9), v("a", SuspendOutlet, 9, 0)}, []int{5, 9}},
		"lighter":                     {[]Version{v("a", SuspendOutlet, -9, 5), v("a", RestrictOrders, 5, 0)}, nil},
		"only a warning":              {[]Version{v("a", Warn, 5, 0)}, nil},
		"called off before it starts": {[]Version{v("a", SuspendOutlet, 5, 5)}, nil},
		"another city's":              {[]Version{in("mombasa", v("a", SuspendOutlet, 5, 0))}, nil},
		"what shielded them ends":     {[]Version{v("a", SuspendOutlet, -9, 0), in("nairobi", optional(v("b", Warn, -9, 7)))}, []int{7}},
	} {
		var got []int
		for _, x := range Coming(c.vs, Facts{CityID: "nairobi"}, now) {
			got = append(got, int(x.From.Sub(now).Hours()/24))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
