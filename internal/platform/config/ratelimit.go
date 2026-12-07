package config

import (
	"fmt"
	"strconv"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

// RateLimit is the rate-limiting policy's environment (recon 05 PR C). The
// defaults are the Express backend's limits (config/rateLimit.ts), plus two
// tiers Express did not have: the admin actions that call Clerk, and the
// webhooks by address.
type RateLimit struct {
	Enabled bool          // RATE_LIMIT_ENABLED (default true)
	Window  time.Duration // RATE_LIMIT_WINDOW (default 15m): general, expensive, Clerk actions
	// General is every API request, by kind of caller:
	// RATE_LIMIT_GENERAL_{DIRECT,CLIENT,IDENTITY,SERVER} (300, 300, 600, 3000).
	General ratelimit.Budget
	// Expensive (RATE_LIMIT_EXPENSIVE, 60) is charged on top of General on
	// presigned uploads, CSV exports and image-publishing writes.
	Expensive int
	// ClerkActions (RATE_LIMIT_CLERK_ACTIONS, 30) is charged on top of
	// General on the admin writes that call Clerk (invite and resend,
	// suspend, reinstate, deactivate).
	ClerkActions int
	// Webhooks (RATE_LIMIT_WEBHOOKS, 600 per RATE_LIMIT_WEBHOOK_WINDOW, 1m)
	// is per connection address on /webhooks/*, before verification.
	Webhooks      int
	WebhookWindow time.Duration
	// TrustProxy is TRUST_PROXY (as Express's): off, a hop count (1-3), or
	// the proxies' addresses / subnets / loopback, linklocal, uniquelocal.
	TrustProxy ratelimit.TrustProxy
	// InternalSecret is INTERNAL_PROXY_SECRET, shared with the Next apps
	// (x-db-internal-key); at least 32 characters when set.
	InternalSecret string
}

func loadRateLimit(get func(key, def string) string) (RateLimit, []error) {
	var errs []error
	positive := func(key string, def int) int {
		raw := get(key, strconv.Itoa(def))
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive integer", key, raw))
		}
		return n
	}
	duration := func(key, def string) time.Duration {
		raw := get(key, def)
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a positive duration such as %s", key, raw, def))
		}
		return d
	}
	rl := RateLimit{
		Window: duration("RATE_LIMIT_WINDOW", "15m"),
		General: ratelimit.Budget{
			ratelimit.Direct:   positive("RATE_LIMIT_GENERAL_DIRECT", 300),
			ratelimit.Client:   positive("RATE_LIMIT_GENERAL_CLIENT", 300),
			ratelimit.Identity: positive("RATE_LIMIT_GENERAL_IDENTITY", 600),
			ratelimit.Server:   positive("RATE_LIMIT_GENERAL_SERVER", 3000),
		},
		Expensive:      positive("RATE_LIMIT_EXPENSIVE", 60),
		ClerkActions:   positive("RATE_LIMIT_CLERK_ACTIONS", 30),
		Webhooks:       positive("RATE_LIMIT_WEBHOOKS", 600),
		WebhookWindow:  duration("RATE_LIMIT_WEBHOOK_WINDOW", "1m"),
		InternalSecret: get("INTERNAL_PROXY_SECRET", ""),
	}
	enabled, err := strconv.ParseBool(get("RATE_LIMIT_ENABLED", "true"))
	if err != nil {
		errs = append(errs, fmt.Errorf("RATE_LIMIT_ENABLED: %q is not true or false", get("RATE_LIMIT_ENABLED", "true")))
	}
	rl.Enabled = enabled
	if s := rl.InternalSecret; s != "" && len(s) < 32 {
		errs = append(errs, fmt.Errorf("INTERNAL_PROXY_SECRET: at least 32 characters (as the Express backend's)"))
	}
	tp, err := ratelimit.ParseTrustProxy(get("TRUST_PROXY", ""))
	if err != nil {
		errs = append(errs, fmt.Errorf("TRUST_PROXY: %w", err))
	}
	rl.TrustProxy = tp
	return rl, errs
}
