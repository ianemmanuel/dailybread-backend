package clearance

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func tp(t time.Time) *time.Time { return &t }
func bp(b bool) *bool           { return &b }

func crit(id string) Requirement {
	return Requirement{ID: id, Name: id, Required: true, Severity: "CRITICAL"}
}

func TestEvaluate(t *testing.T) {
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	cases := []struct {
		name string
		reqs []Requirement
		docs []Doc
		want string
		item string // status of the first item, when there is one
	}{
		{"nothing required clears", nil, nil, Cleared, ""},
		{"a missing critical document blocks", []Requirement{crit("a")}, nil, PendingDocuments, Missing},
		{"approved and no expiry clears", []Requirement{crit("a")}, []Doc{{"a", "APPROVED", nil}}, Cleared, Approved},
		{"approved and unexpired clears", []Requirement{crit("a")}, []Doc{{"a", "APPROVED", tp(future)}}, Cleared, Approved},
		{"approved but past its expiry blocks", []Requirement{crit("a")}, []Doc{{"a", "APPROVED", tp(past)}}, PendingDocuments, Expired},
		{"expiring exactly now is expired", []Requirement{crit("a")}, []Doc{{"a", "APPROVED", tp(now)}}, PendingDocuments, Expired},
		{"EXPIRED status blocks", []Requirement{crit("a")}, []Doc{{"a", "EXPIRED", nil}}, PendingDocuments, Expired},
		{"pending review blocks", []Requirement{crit("a")}, []Doc{{"a", "PENDING", nil}}, PendingDocuments, PendingReview},
		{"rejected blocks", []Requirement{crit("a")}, []Doc{{"a", "REJECTED", nil}}, PendingDocuments, Rejected},
		{"withdrawn counts as missing", []Requirement{crit("a")}, []Doc{{"a", "WITHDRAWN", nil}}, PendingDocuments, Missing},
		{"low and medium never gate", []Requirement{{ID: "a", Required: true, Severity: "LOW"}, {ID: "b", Required: true, Severity: "MEDIUM"}}, nil, Cleared, ""},
		{"not required does not gate", []Requirement{{ID: "a", Required: false, Severity: "CRITICAL"}}, nil, Cleared, ""},
		{"enforcedFrom in the future does not gate yet", []Requirement{{ID: "a", Required: true, Severity: "CRITICAL", EnforcedFrom: tp(future)}}, nil, Cleared, ""},
		{"enforcedFrom reached gates", []Requirement{{ID: "a", Required: true, Severity: "CRITICAL", EnforcedFrom: tp(past)}}, nil, PendingDocuments, Missing},
		{"the merchant-type link can make an optional type required", []Requirement{{ID: "a", Required: false, Severity: "CRITICAL", LinkRequired: bp(true)}}, nil, PendingDocuments, Missing},
		{"the merchant-type link can make a required type optional", []Requirement{{ID: "a", Required: true, Severity: "CRITICAL", LinkRequired: bp(false)}}, nil, Cleared, ""},
		{"every critical type must be approved", []Requirement{crit("a"), crit("b")}, []Doc{{"a", "APPROVED", nil}}, PendingDocuments, Approved},
		{"another type's approved document does not help", []Requirement{crit("a")}, []Doc{{"b", "APPROVED", nil}}, PendingDocuments, Missing},
	}
	for _, c := range cases {
		v := Evaluate(c.reqs, c.docs, now)
		if v.Status != c.want {
			t.Errorf("%s: %s, want %s", c.name, v.Status, c.want)
		}
		if c.item != "" && v.Documents[0].Status != c.item {
			t.Errorf("%s: item %s, want %s", c.name, v.Documents[0].Status, c.item)
		}
	}
}
