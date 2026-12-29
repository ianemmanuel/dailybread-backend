package app

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

// The rate-limiting policy (recon 05 PR C): the Express backend's two tiers
// (config/rateLimit.ts) on every Go-served API route, plus a stricter tier on
// the admin writes that call Clerk and a per-address tier on the webhooks.
// Health probes are never limited.

// Messages are Express's.
const (
	msgGeneral   = "Too many requests. Slow down."
	msgExpensive = "Too many requests for this operation."
	msgClerk     = "Too many account actions. Wait a few minutes and try again."
	msgWebhooks  = "Too many webhook deliveries from this address."
)

// rateLimiters builds the tiers, in the order they are charged.
func rateLimiters(c config.RateLimit, trust ratelimit.TrustProxy) []*ratelimit.Limiter {
	notWebhook := func(r *http.Request) bool { return !isWebhook(r) }
	return []*ratelimit.Limiter{
		{Name: "general", Window: c.Window, Budget: c.General, Message: msgGeneral, AppliesTo: notWebhook},
		{Name: "expensive", Window: c.Window, Budget: ratelimit.Uniform(c.Expensive), Message: msgExpensive, AppliesTo: isExpensiveRoute},
		{Name: "clerk-actions", Window: c.Window, Budget: ratelimit.Uniform(c.ClerkActions), Message: msgClerk, AppliesTo: isClerkAction},
		{Name: "webhooks", Window: c.WebhookWindow, Budget: ratelimit.Uniform(c.Webhooks), Message: msgWebhooks, AppliesTo: isWebhook,
			// Svix has no identity worth trusting before verification: by address.
			KeyFor: func(r *http.Request) ratelimit.Key {
				return ratelimit.Key{Key: "ip:" + ratelimit.FoldIP(trust.ClientIP(r)), Kind: ratelimit.Direct}
			}},
	}
}

// rateLimiting is the router middleware, or nil when disabled. A request
// that carries the valid internal secret (the Express backend on
// /internal/v1) is not limited: it is one trusted caller serving every
// user's request. The header alone exempts nothing.
func rateLimiting(c config.RateLimit, identify func(r *http.Request) (realm, userID string, ok bool), internal auth.SharedSecret) func(http.Handler) http.Handler {
	if !c.Enabled {
		return nil
	}
	rv := ratelimit.Resolver{InternalSecret: c.InternalSecret, Trust: c.TrustProxy,
		Identify: func(r *http.Request) (ratelimit.Caller, bool) {
			realm, id, ok := identify(r)
			return ratelimit.Caller{App: realm, UserID: id}, ok
		}}
	skip := func(r *http.Request) bool { return isHealthProbe(r) || internal.Verified(r) }
	return ratelimit.Middleware(rv, skip, rateLimiters(c, c.TrustProxy)...)
}

func isHealthProbe(r *http.Request) bool { return r.URL.Path == "/health" || r.URL.Path == "/ready" }

func isWebhook(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/webhooks/") }

var (
	itemWrite      = regexp.MustCompile(`^/api/merchant/v1/catalogue/(items|menus|images/uploads)$`)
	itemUpdate     = regexp.MustCompile(`^/api/merchant/v1/catalogue/(items|menus)/[^/]+$`)
	cuisineImage   = regexp.MustCompile(`^/api/admin/v1/catalogue/cuisines/[^/]+/image$`)
	heroPromotions = regexp.MustCompile(`^/api/admin/v1/marketing/hero-promotions(/[^/]+)?$`)
	clerkAction    = regexp.MustCompile(`^/api/admin/v1/users/[^/]+/(invite|suspend|reinstate|deactivate)$`)
)

// isExpensiveRoute is Express's isExpensiveRoute, so a route moved to Go
// keeps its tier: uploads, exports, and writes that process photographs.
func isExpensiveRoute(r *http.Request) bool {
	p, m := strings.TrimRight(r.URL.Path, "/"), r.Method
	switch {
	case m == http.MethodPost && strings.HasSuffix(p, "/presign"):
		return true
	case m == http.MethodGet && strings.HasSuffix(p, "/export"):
		return true
	case m == http.MethodPost && itemWrite.MatchString(p):
		return true
	case m == http.MethodPut && itemUpdate.MatchString(p) && !strings.HasSuffix(p, "/order"):
		return true
	case m == http.MethodPut && cuisineImage.MatchString(p):
		return true
	case (m == http.MethodPost || m == http.MethodPatch) && heroPromotions.MatchString(p):
		return true
	}
	return false
}

// isClerkAction: the admin writes that call Clerk's Backend API (an
// invitation email, a ban, an unban, a deletion): they spend Clerk's quota
// and send mail, so a runaway client or a stolen session is stopped early.
func isClerkAction(r *http.Request) bool {
	return r.Method == http.MethodPost && clerkAction.MatchString(strings.TrimRight(r.URL.Path, "/"))
}
