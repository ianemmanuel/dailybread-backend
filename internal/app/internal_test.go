package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

// The internal route group (Go ADR-0003 §6, geography slice 8): only the
// exact shared secret in X-Internal-Secret opens it; no Clerk token, no
// other secret, and nothing at all while INTERNAL_API_SECRET is unset.

// fakeSecret builds a secret-shaped value at run time (CLAUDE.md § Secrets).
func fakeSecret(c byte) string { return strings.Repeat(string(c), 40) }

func internalRouter(t *testing.T, secret, proxySecret string) http.Handler {
	t.Helper()
	mods := newModules(Deps{Config: config.Config{InternalAPISecret: secret,
		RateLimit: config.RateLimit{InternalSecret: proxySecret}}})
	return buildRouter(health.New(nil), mods.authenticators(), append(mods.enabled(), probeModule{})).Handler()
}

func callInternal(h http.Handler, header map[string][]string) (int, string) {
	req := httptest.NewRequest("POST", "/internal/v1"+probeSegment, nil)
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestInternalRoutes(t *testing.T) {
	secret, proxy := fakeSecret('a'), fakeSecret('p')
	h := internalRouter(t, secret, proxy)

	if code, body := callInternal(h, map[string][]string{auth.InternalSecretHeader: {secret}}); code != 200 || !strings.Contains(body, `"internal"`) {
		t.Fatalf("the secret: %d %s", code, body)
	}
	for name, hdr := range map[string]map[string][]string{
		"no header":                {},
		"secret as a bearer token": {"Authorization": {"Bearer " + secret}},
		"the proxy secret":         {auth.InternalSecretHeader: {proxy}, ratelimit.InternalKeyHeader: {proxy}},
		"a wrong secret":           {auth.InternalSecretHeader: {fakeSecret('b')}},
		"a prefix of the secret":   {auth.InternalSecretHeader: {secret[:39]}},
		"the secret twice":         {auth.InternalSecretHeader: {secret, secret}},
		"empty":                    {auth.InternalSecretHeader: {""}},
	} {
		if code, body := callInternal(h, hdr); code != 401 {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}

	// Unset: every internal route refuses, whatever is sent.
	off := internalRouter(t, "", proxy)
	for _, v := range []string{"", secret} {
		if code, _ := callInternal(off, map[string][]string{auth.InternalSecretHeader: {v}}); code != 401 {
			t.Errorf("secret unset, header %q: %d", v, code)
		}
	}

	// The internal secret opens no admin route.
	req := httptest.NewRequest("GET", "/api/admin/v1"+probeSegment, nil)
	req.Header.Set(auth.InternalSecretHeader, secret)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("internal secret on an admin route: %d", rec.Code)
	}
}

// TestInternalRequestsAreNotRateLimited: only a request carrying the valid
// secret skips the limiter. A wrong secret, or the header alone, is charged
// as any anonymous caller.
func TestInternalRequestsAreNotRateLimited(t *testing.T) {
	secret := fakeSecret('a')
	c := config.RateLimit{Enabled: true, Window: time.Minute, WebhookWindow: time.Minute,
		General: ratelimit.Uniform(2), Expensive: 2, ClerkActions: 2, Webhooks: 2}
	h := rateLimiting(c, func(*http.Request) (string, string, bool) { return "", "", false }, auth.SharedSecret{Secret: secret})(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	send := func(header string, remote string) []int {
		var out []int
		for range 4 {
			r := httptest.NewRequest("POST", "/internal/v1/geography/point-policy", nil)
			r.RemoteAddr = remote
			if header != "" {
				r.Header.Set(auth.InternalSecretHeader, header)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			out = append(out, w.Code)
		}
		return out
	}
	if got := send(secret, "10.0.0.1:1"); got[3] != 200 {
		t.Errorf("valid secret limited: %v", got)
	}
	if got := send(fakeSecret('b'), "10.0.0.2:1"); got[2] != 429 {
		t.Errorf("wrong secret not limited: %v", got)
	}
	if got := send("", "10.0.0.3:1"); got[2] != 429 {
		t.Errorf("no secret not limited: %v", got)
	}
}
