package identity

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Golden values printed by Node 22 (V8) on the development machine
// (TZ Africa/Nairobi, UTC+3), 2026-12-05. The Express handlers apply these
// rules to request bodies; the Go writes must give the same answers.

func TestJSDateParseMatchesV8(t *testing.T) {
	nairobi := time.FixedZone("EAT", 3*3600)
	old := time.Local
	time.Local = nairobi // a date-time without an offset is local time
	defer func() { time.Local = old }()

	cases := map[string]string{ // input → toISOString(), "" = Invalid Date
		"2026-12-05T10:00:00.000Z":    "2026-12-05T10:00:00.000Z",
		"2026-12-05T10:00:00Z":        "2026-12-05T10:00:00.000Z",
		"2026-12-05T10:00Z":           "2026-12-05T10:00:00.000Z",
		"2026-12-05T10:00":            "2026-12-05T07:00:00.000Z",
		"2026-12-05":                  "2026-12-05T00:00:00.000Z",
		"2026-12":                     "2026-12-01T00:00:00.000Z",
		"2026":                        "2026-01-01T00:00:00.000Z",
		"2026-02-30":                  "2026-03-02T00:00:00.000Z",
		"2026-02-30T00:00:00Z":        "2026-03-02T00:00:00.000Z",
		"2026-12-05T24:00:00Z":        "2026-12-06T00:00:00.000Z",
		"2026-12-05T10:00:00.123456Z": "2026-12-05T10:00:00.123Z",
		"2026-12-05T10:00:00.1Z":      "2026-12-05T10:00:00.100Z",
		"2026-12-05T10:00:00+03:00":   "2026-12-05T07:00:00.000Z",
		"+002026-12-05T10:00:00Z":     "2026-12-05T10:00:00.000Z",
		"2026-12-05 10:00:00":         "2026-12-05T07:00:00.000Z",
		"2026-12-05t10:00:00z":        "2026-12-05T10:00:00.000Z",
		"2026-13-01":                  "",
		"2026-12-32":                  "",
		"abc":                         "",
		"":                            "",
		"2026-12-05T10:00:00.Z":       "",
		"2026-12-05T25:00:00Z":        "",
		"2026-12-05T10:60:00Z":        "",
		"2026-12-05T10:00:60Z":        "",
		"2026-00-05":                  "",
		"2026-12-00":                  "",
		"-000000-01-01T00:00:00Z":     "",
	}
	for in, want := range cases {
		got, ok := jsDateParse(in)
		s := ""
		if ok {
			s = got.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		if s != want {
			t.Errorf("Date.parse(%q) = %q, want %q", in, s, want)
		}
	}
}

func TestJSNewDateOfJSONValues(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{0.0, "1970-01-01T00:00:00.000Z"}, {1.0, "1970-01-01T00:00:00.001Z"}, {-1.0, "1969-12-31T23:59:59.999Z"},
		{1.5, "1970-01-01T00:00:00.001Z"}, {8.64e15 + 1, ""}, {true, "1970-01-01T00:00:00.001Z"},
		{false, "1970-01-01T00:00:00.000Z"}, {nil, "1970-01-01T00:00:00.000Z"}, {[]any{}, ""},
		{[]any{"2026-01-01"}, "2026-01-01T00:00:00.000Z"}, {map[string]any{}, ""},
	}
	for _, c := range cases {
		got, ok := jsNewDate(c.in)
		s := ""
		if ok {
			s = got.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		if s != c.want {
			t.Errorf("new Date(%#v) = %q, want %q", c.in, s, c.want)
		}
	}
}

func TestJSStringRules(t *testing.T) {
	if got := jsTrim("\u00a0\ufeff x \u2028"); got != "x" {
		t.Errorf("trim: %q", got)
	}
	if got := jsTrim("\u0085x"); got != "\u0085x" { // NEL is not JS whitespace
		t.Errorf("trim kept NEL? %q", got)
	}
	for in, want := range map[string]string{"ΑΣ": "ας", "ΑΣ Α": "ας α", "Σ": "σ", "ΑΣΑ": "ασα", "İ": "i\u0307", "Hire@Example.TEST": "hire@example.test"} {
		if got := jsLower(in); got != want {
			t.Errorf("toLowerCase(%q) = %q, want %q", in, got, want)
		}
	}
	if jsLength("😀") != 2 || jsLength("é") != 1 {
		t.Error("length counts UTF-16 units")
	}
}

func TestTruthy(t *testing.T) {
	for _, v := range []any{true, 1.0, -1.0, "0", " ", map[string]any{}, []any{}} {
		if !truthy(v, true) {
			t.Errorf("%#v should be truthy", v)
		}
	}
	for _, v := range []any{false, 0.0, "", nil} {
		if truthy(v, true) {
			t.Errorf("%#v should be falsy", v)
		}
	}
	if truthy("x", false) {
		t.Error("undefined is falsy")
	}
}

func TestReadBodyAsExpressJSON(t *testing.T) {
	req := func(ct, body string) jsBody {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		r.Header.Set("Content-Length", fmt.Sprint(len(body))) // as a client sends it, 0 included
		b, err := readBody(r)
		if err != nil {
			t.Fatalf("%q %q: %v", ct, body, err)
		}
		return b
	}
	if b := req("", `{"a":1}`); b.present {
		t.Error("no Content-Type: req.body is undefined")
	}
	if b := req("text/plain", `{"a":1}`); b.present {
		t.Error("another type: undefined")
	}
	if b := req("application/json", ""); !b.present || len(b.fields) != 0 {
		t.Error("empty JSON body: {}")
	}
	if b := req("application/json; charset=utf-8", `{"a":null}`); !b.present {
		t.Error("JSON object: present")
	} else if v, ok := b.get("a"); !ok || v != nil {
		t.Error("null is present")
	}
	if b := req("application/json", `[1]`); !b.present || b.fields != nil {
		t.Error("array: present, no fields")
	}
	if err := req("application/json", `{"roleId":1,"x":2}`).refuseFields("x", "y", "roleId"); err == nil || !strings.Contains(err.Error(), "x, roleId") {
		t.Errorf("refuseFields: %v", err)
	}
}
