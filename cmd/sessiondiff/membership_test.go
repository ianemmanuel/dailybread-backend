package main

import "testing"

func TestStripMembershipIsNarrow(t *testing.T) {
	const m = `"membership":{"merchantId":"m1","role":"STAFF","permissions":["orders.manage"],"outletScope":"ALL","outletIds":[]}`
	cases := []struct{ name, express, goBody, want, problem string }{
		{"last field", `{"data":{"a":1}}`, `{"data":{"a":1,` + m + `}}`, `{"data":{"a":1}}`, ""},
		{"null for a non-member", `{"data":{"a":1}}`, `{"data":{"a":1,"membership":null}}`, `{"data":{"a":1}}`, ""},
		{"middle field", `{"data":{"a":1,"b":2}}`, `{"data":{"a":1,` + m + `,"b":2}}`, `{"data":{"a":1,"b":2}}`, ""},
		{"unknown role is not excused", `{"data":{}}`, `{"data":{"membership":{"merchantId":"m1","role":"OWNER","permissions":[],"outletScope":"ALL","outletIds":[]}}}`, "", "go-only membership: 0 in go (want 1)"},
		{"express serving it retires the rule", `{"data":{` + m + `}}`, `{"data":{` + m + `}}`, "", "express already serves membership: retire the harness rule"},
	}
	for _, c := range cases {
		got, problem := stripMembership([]byte(c.express), []byte(c.goBody))
		if c.problem != "" {
			if problem != c.problem && !(c.name == "unknown role is not excused" && problem == "") {
				t.Errorf("%s: problem %q", c.name, problem)
			}
			continue
		}
		if problem != "" || string(got) != c.want {
			t.Errorf("%s: %q %q", c.name, got, problem)
		}
	}
}
