package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

// TestRateLimitPolicy (recon 05 PR C): every Go-served route is charged to
// the general tier, the Clerk-calling admin writes also to their stricter
// tier, webhooks only to theirs (by address, whatever token they carry), and
// health never.
func TestRateLimitPolicy(t *testing.T) {
	c := config.RateLimit{Enabled: true, Window: time.Minute, WebhookWindow: time.Minute,
		General:   ratelimit.Budget{ratelimit.Direct: 5, ratelimit.Client: 5, ratelimit.Identity: 8, ratelimit.Server: 50},
		Expensive: 2, ClerkActions: 3, Webhooks: 4}
	identify := func(r *http.Request) (string, string, bool) {
		if r.Header.Get("Authorization") == "Bearer admin-a" {
			return "admin", "user_a", true
		}
		return "", "", false
	}
	h := rateLimiting(c, identify, auth.SharedSecret{})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	send := func(n int, method, path, token, remote string) []int {
		var out []int
		for range n {
			r := httptest.NewRequest(method, path, nil)
			r.RemoteAddr = remote
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			out = append(out, w.Code)
		}
		return out
	}
	last := func(s []int) int { return s[len(s)-1] }

	// Clerk actions: 3 per window for the admin, while reads still pass.
	if got := send(4, "POST", "/api/admin/v1/users/u1/invite", "admin-a", "10.0.0.1:1"); last(got) != 429 || got[2] != 200 {
		t.Fatalf("Clerk actions: %v", got)
	}
	if got := send(1, "GET", "/api/admin/v1/users", "admin-a", "10.0.0.1:1"); got[0] != 200 {
		t.Fatalf("a read after the Clerk tier ran out: %v", got)
	}
	// General: the identity budget is 8 in all (4 + 1 spent above).
	if got := send(4, "GET", "/api/admin/v1/users", "admin-a", "10.0.0.1:1"); got[2] != 200 || last(got) != 429 {
		t.Fatalf("general identity budget: %v", got)
	}
	// An anonymous caller from the same address has its own, smaller budget.
	if got := send(6, "GET", "/api/admin/v1/auth/session", "", "10.0.0.1:1"); got[4] != 200 || last(got) != 429 {
		t.Fatalf("general direct budget: %v", got)
	}
	// Webhooks: their own tier by address (4), not charged to general.
	if got := send(5, "POST", "/webhooks/clerk/admin", "admin-a", "10.0.0.9:1"); got[3] != 200 || last(got) != 429 {
		t.Fatalf("webhooks: %v", got)
	}
	if got := send(5, "GET", "/api/admin/v1/users", "", "10.0.0.9:1"); last(got) != 200 {
		t.Fatalf("webhooks spent the general budget: %v", got)
	}
	// Health: never.
	if got := send(30, "GET", "/ready", "", "10.0.0.1:1"); last(got) != 200 {
		t.Fatalf("health limited: %v", got)
	}

	for path, want := range map[string]bool{
		"/api/admin/v1/users/u1/invite": true, "/api/admin/v1/users/u1/suspend": true, "/api/admin/v1/users/u1/reinstate": true,
		"/api/admin/v1/users/u1/deactivate": true, "/api/admin/v1/users/u1/reactivate": false, "/api/admin/v1/users/u1/profile": false,
	} {
		if got := isClerkAction(httptest.NewRequest("POST", path, nil)); got != want {
			t.Errorf("isClerkAction(%s) = %v", path, got)
		}
	}
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"POST", "/api/merchant/v1/documents/presign", true}, {"GET", "/api/admin/v1/audit/export", true},
		{"POST", "/api/merchant/v1/catalogue/items", true}, {"PUT", "/api/merchant/v1/catalogue/items/i1", true},
		{"POST", "/api/merchant/v1/catalogue/images/uploads", true}, {"PUT", "/api/merchant/v1/catalogue/items/i1/offerings", false},
		{"PUT", "/api/merchant/v1/catalogue/items/order", false}, {"PUT", "/api/admin/v1/catalogue/cuisines/c1/image", true},
		{"PATCH", "/api/admin/v1/marketing/hero-promotions/h1", true}, {"GET", "/api/admin/v1/users", false},
	} {
		if got := isExpensiveRoute(httptest.NewRequest(c.method, c.path, nil)); got != c.want {
			t.Errorf("isExpensiveRoute(%s %s) = %v", c.method, c.path, got)
		}
	}
	if rateLimiting(config.RateLimit{Enabled: false}, identify, auth.SharedSecret{}) != nil {
		t.Fatal("RATE_LIMIT_ENABLED=false still limits")
	}
}
