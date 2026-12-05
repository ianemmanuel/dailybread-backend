package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// ClerkRealm is one realm's Clerk instance (Go ADR-0002 §2.1). The variable
// names are the Express backend's, so one set of values serves both:
//
//	CLERK_<REALM>_ISSUER              exact issuer; a trailing "/" is stripped
//	CLERK_<REALM>_JWKS_URL            the instance's JWKS
//	CLERK_<REALM>_AUTHORIZED_PARTIES  comma-separated origins allowed as azp (Go only)
//	CLERK_<REALM>_SECRET_KEY          Backend API key (first-request provisioning, 8E)
//	CLERK_<REALM>_WEBHOOK_SECRET      Svix signing secret (8E)
//	IAM_<REALM>_REQUIRE_MFA           refuse tokens without a verified second factor (default false)
//
// A realm without an issuer is disabled: its routes answer 401.
type ClerkRealm struct {
	Issuer            string
	JWKSURL           string
	AuthorizedParties []string
	SecretKey         string
	WebhookSecret     string
	RequireMFA        bool
}

// Enabled reports whether the realm is configured.
func (r ClerkRealm) Enabled() bool { return r.Issuer != "" }

// webhookRealms receive Clerk webhooks in the Go backend (slice 8E) and
// provision principals from Clerk's Backend API: production refuses to start
// without their signing secret and secret key (ADR-0002 §2.10).
var webhookRealms = map[auth.Audience]bool{auth.Merchant: true, auth.Customer: true}

// browserRealms must name their authorized parties: their tokens are minted
// in a browser and always carry azp (ADR-0002 §2.3).
var browserRealms = map[auth.Audience]bool{auth.Admin: true, auth.Merchant: true, auth.Customer: true}

func loadClerk(get func(key, def string) string, env Env) (map[auth.Audience]ClerkRealm, []error) {
	var errs []error
	out := map[auth.Audience]ClerkRealm{}
	for _, a := range auth.Audiences {
		p := "CLERK_" + strings.ToUpper(string(a)) + "_"
		r := ClerkRealm{
			Issuer:        strings.TrimRight(get(p+"ISSUER", ""), "/"),
			JWKSURL:       get(p+"JWKS_URL", ""),
			SecretKey:     get(p+"SECRET_KEY", ""),
			WebhookSecret: get(p+"WEBHOOK_SECRET", ""),
		}
		for _, o := range strings.Split(get(p+"AUTHORIZED_PARTIES", ""), ",") {
			if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
				r.AuthorizedParties = append(r.AuthorizedParties, o)
			}
		}
		mfaKey := "IAM_" + strings.ToUpper(string(a)) + "_REQUIRE_MFA"
		if v := get(mfaKey, "false"); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %q is not true or false", mfaKey, v))
			}
			r.RequireMFA = b
		}

		if r.WebhookSecret != "" && !strings.HasPrefix(r.WebhookSecret, "whsec_") {
			errs = append(errs, fmt.Errorf("%sWEBHOOK_SECRET: not a Svix signing secret (whsec_…)", p)) // never the value
		}
		if r.SecretKey != "" && !strings.HasPrefix(r.SecretKey, "sk_") {
			errs = append(errs, fmt.Errorf("%sSECRET_KEY: not a Clerk secret key (sk_…)", p))
		}
		if env == EnvProduction && a == auth.Admin && r.SecretKey == "" {
			errs = append(errs, fmt.Errorf("%sSECRET_KEY: required in production (admin invitations, suspension, deactivation)", p))
		}
		if env == EnvProduction && webhookRealms[a] {
			if r.WebhookSecret == "" {
				errs = append(errs, fmt.Errorf("%sWEBHOOK_SECRET: required in production (the realm's Clerk webhook)", p))
			}
			if r.SecretKey == "" {
				errs = append(errs, fmt.Errorf("%sSECRET_KEY: required in production (first-request provisioning)", p))
			}
		}

		switch {
		case !r.Enabled():
			if r.JWKSURL != "" || len(r.AuthorizedParties) > 0 {
				errs = append(errs, fmt.Errorf("%sISSUER: required when %sJWKS_URL or %sAUTHORIZED_PARTIES is set", p, p, p))
			}
			if env == EnvProduction && browserRealms[a] {
				errs = append(errs, fmt.Errorf("%sISSUER: required in production", p))
			}
		default:
			if !isHTTPURL(r.Issuer) {
				errs = append(errs, fmt.Errorf("%sISSUER: %q is not an https URL", p, r.Issuer))
			}
			if !isHTTPURL(r.JWKSURL) {
				errs = append(errs, fmt.Errorf("%sJWKS_URL: required, an https URL", p))
			}
			if browserRealms[a] && len(r.AuthorizedParties) == 0 {
				errs = append(errs, fmt.Errorf("%sAUTHORIZED_PARTIES: required (the app's origins, e.g. http://localhost:3002)", p))
			}
			for _, o := range r.AuthorizedParties {
				if !isOrigin(o) {
					errs = append(errs, fmt.Errorf("%sAUTHORIZED_PARTIES: %q is not an origin (scheme://host[:port])", p, o))
				}
			}
		}
		out[a] = r
	}
	return out, errs
}

// isHTTPURL accepts https, and http only for localhost (tests, local tools).
func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && isLocalHost(u.Hostname()))
}

func isOrigin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}

func isLocalHost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }
