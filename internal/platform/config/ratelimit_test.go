package config

import (
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

func TestRateLimitDefaultsAreExpress(t *testing.T) {
	get := func(_, def string) string { return def }
	rl, errs := loadRateLimit(get)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	want := ratelimit.Budget{ratelimit.Direct: 300, ratelimit.Client: 300, ratelimit.Identity: 600, ratelimit.Server: 3000}
	for k, v := range want {
		if rl.General[k] != v {
			t.Errorf("general %s: %d, want %d", k, rl.General[k], v)
		}
	}
	if !rl.Enabled || rl.Window != 15*time.Minute || rl.Expensive != 60 || rl.ClerkActions != 30 || rl.Webhooks != 600 || rl.WebhookWindow != time.Minute {
		t.Errorf("defaults: %+v", rl)
	}
}

func TestRateLimitRefusesBadValues(t *testing.T) {
	env := map[string]string{"RATE_LIMIT_WINDOW": "soon", "RATE_LIMIT_CLERK_ACTIONS": "0", "RATE_LIMIT_ENABLED": "maybe",
		"TRUST_PROXY": "true", "INTERNAL_PROXY_SECRET": "short"}
	get := func(k, def string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return def
	}
	_, errs := loadRateLimit(get)
	var all []string
	for _, e := range errs {
		all = append(all, e.Error())
	}
	joined := strings.Join(all, "\n")
	for _, k := range []string{"RATE_LIMIT_WINDOW", "RATE_LIMIT_CLERK_ACTIONS", "RATE_LIMIT_ENABLED", "TRUST_PROXY", "INTERNAL_PROXY_SECRET"} {
		if !strings.Contains(joined, k) {
			t.Errorf("%s not reported:\n%s", k, joined)
		}
	}
}
