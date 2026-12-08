package ratelimit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A fake proxy secret built at run time (no secret-shaped literal, CLAUDE.md).
var secret = strings.Repeat("0123456789abcdef", 2) + "-secret"

func req(remote string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/customer/v1/x", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

// TestResolveIsExpressRule ports rateLimitKey.test.ts's cases.
func TestResolveIsExpressRule(t *testing.T) {
	rv := Resolver{InternalSecret: secret, Identify: func(r *http.Request) (Caller, bool) {
		if r.Header.Get("Authorization") == "Bearer good" {
			return Caller{App: "merchant", UserID: "user_1"}, true
		}
		return Caller{}, false
	}}
	cases := []struct {
		name string
		r    *http.Request
		want Key
	}{
		{"verified user", req("10.0.0.1:1", map[string]string{"Authorization": "Bearer good"}), Key{"user:merchant:user_1", Identity}},
		{"verified user wins over the secret", req("10.0.0.1:1", map[string]string{"Authorization": "Bearer good", InternalKeyHeader: secret, ClientIPHeader: "198.51.100.7"}), Key{"user:merchant:user_1", Identity}},
		{"bad token: by address", req("10.0.0.1:1", map[string]string{"Authorization": "Bearer bad"}), Key{"ip:10.0.0.1", Direct}},
		{"our server names the visitor", req("10.0.0.1:1", map[string]string{InternalKeyHeader: secret, ClientIPHeader: "198.51.100.7"}), Key{"client:198.51.100.7", Client}},
		{"our server, no visitor: cache fill", req("10.0.0.1:1", map[string]string{InternalKeyHeader: secret}), Key{"server:10.0.0.1", Server}},
		{"our server, malformed visitor", req("10.0.0.1:1", map[string]string{InternalKeyHeader: secret, ClientIPHeader: "not-an-ip"}), Key{"server:10.0.0.1", Server}},
		{"a visitor header without the secret is ignored", req("10.0.0.1:1", map[string]string{ClientIPHeader: "198.51.100.7"}), Key{"ip:10.0.0.1", Direct}},
		{"a wrong secret is ignored", req("10.0.0.1:1", map[string]string{InternalKeyHeader: "nope", ClientIPHeader: "198.51.100.7"}), Key{"ip:10.0.0.1", Direct}},
		{"IPv6 folds to /56", req("[2001:db8:1:2ff:aaaa::1]:1", nil), Key{"ip:2001:db8:1:200::/56", Direct}},
	}
	for _, c := range cases {
		if got := rv.Resolve(c.r); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// No secret configured: never client/server.
	if got := (Resolver{}).Resolve(req("10.0.0.1:1", map[string]string{InternalKeyHeader: "", ClientIPHeader: "198.51.100.7"})); got.Kind != Direct {
		t.Errorf("no secret: %+v", got)
	}
}

func TestMiddlewareLimitsAndAnswersLikeExpress(t *testing.T) {
	clock := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	general := &Limiter{Name: "general", Window: time.Minute, Budget: Budget{Direct: 3, Identity: 4, Client: 3, Server: 6}, Message: "slow", now: func() time.Time { return clock }}
	special := &Limiter{Name: "special", Window: time.Minute, Budget: Uniform(2), Message: "special slow", now: func() time.Time { return clock },
		AppliesTo: func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/export") }}
	h := Middleware(Resolver{}, func(r *http.Request) bool { return r.URL.Path == "/health" }, general, special)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	statuses := func(n int, path, remote string) []int {
		var out []int
		for range n {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.RemoteAddr = remote
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			out = append(out, w.Code)
		}
		return out
	}
	if got := statuses(4, "/a", "203.0.113.1:5"); !equal(got, []int{200, 200, 200, 429}) {
		t.Fatalf("direct budget 3: %v", got)
	}
	// Another address has its own budget; health is never limited.
	if got := statuses(1, "/a", "203.0.113.2:5"); got[0] != 200 {
		t.Fatalf("another address: %v", got)
	}
	if got := statuses(10, "/health", "203.0.113.1:5"); got[9] != 200 {
		t.Fatalf("health limited: %v", got)
	}
	// The special tier is charged on top: 2 exports.
	if got := statuses(3, "/x/export", "203.0.113.3:5"); !equal(got, []int{200, 200, 429}) {
		t.Fatalf("special tier: %v", got)
	}
	// The 429: Express's body and headers.
	r := httptest.NewRequest(http.MethodGet, "/a", nil)
	r.RemoteAddr = "203.0.113.1:5"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 429 || len(body) != 2 || body["status"] != "error" || body["message"] != "slow" {
		t.Fatalf("429 body: %d %s", w.Code, w.Body)
	}
	for k, v := range map[string]string{"RateLimit-Limit": "3", "RateLimit-Remaining": "0", "RateLimit-Reset": "60", "RateLimit-Policy": "3;w=60", "Retry-After": "60"} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
	// The window ends: the budget is back.
	clock = clock.Add(time.Minute)
	if got := statuses(1, "/a", "203.0.113.1:5"); got[0] != 200 {
		t.Fatalf("after the window: %v", got)
	}
}

func TestTrustProxy(t *testing.T) {
	for _, bad := range []string{"true", "4", "nonsense", "10.0.0.0/99"} {
		if _, err := ParseTrustProxy(bad); err == nil {
			t.Errorf("TRUST_PROXY=%q accepted", bad)
		}
	}
	xff := func(tp TrustProxy, remote, header string) string {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if header != "" {
			r.Header.Set("X-Forwarded-For", header)
		}
		return tp.ClientIP(r)
	}
	off, _ := ParseTrustProxy("")
	if got := xff(off, "172.17.0.1:1", "198.51.100.9"); got != "172.17.0.1" {
		t.Errorf("off trusts X-Forwarded-For: %s", got)
	}
	one, _ := ParseTrustProxy("1")
	if got := xff(one, "172.17.0.1:1", "6.6.6.6, 198.51.100.9"); got != "198.51.100.9" {
		t.Errorf("1 hop: %s", got)
	}
	local, _ := ParseTrustProxy("loopback, uniquelocal")
	if got := xff(local, "172.17.0.1:1", "6.6.6.6, 198.51.100.9"); got != "198.51.100.9" {
		t.Errorf("uniquelocal proxy: %s", got)
	}
	if got := xff(local, "203.0.113.5:1", "198.51.100.9"); got != "203.0.113.5" {
		t.Errorf("an untrusted peer's header was believed: %s", got)
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
