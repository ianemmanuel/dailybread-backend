// Package config turns the environment into a typed, validated Config.
//
// Load collects every problem before failing, so a broken environment is reported
// in one go (as the Express backend's env.ts does). Go never reads .env itself:
// `task run` loads it (Taskfile `dotenv`), and production sets real variables.
package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// Env is the deployment environment.
type Env string

const (
	EnvDevelopment Env = "development"
	EnvTest        Env = "test"
	EnvProduction  Env = "production"
)

// Config is everything the process reads from its environment.
type Config struct {
	Env             Env                          // APP_ENV: development | test | production (default development)
	Port            int                          // PORT (default 8001; the Express backend owns 8000, the gateway 8080)
	DatabaseURL     string                       // DATABASE_URL (required)
	LogLevel        string                       // LOG_LEVEL: debug | info | warn | error (default info)
	ShutdownTimeout time.Duration                // SHUTDOWN_TIMEOUT (default 15s, the Express backend's value)
	Clerk           map[auth.Audience]ClerkRealm // per-realm Clerk instance (clerk.go)
	// ClerkAPIURL (CLERK_API_URL) overrides Clerk's Backend API base URL.
	// Harness-only: empty (the default) is the real Clerk; cmd/dualrun points
	// it at its recording fake (8F plan §3.2). Refused in production.
	ClerkAPIURL string
	// ClerkAdminInviteRedirectURL (CLERK_ADMIN_INVITE_REDIRECT_URL) is where an
	// admin invitation's link lands (the ERP's accept page), as in the Express
	// backend: optional, except in production; without it, sending an
	// invitation answers 500 INVITE_NOT_CONFIGURED.
	ClerkAdminInviteRedirectURL string
	// AdminLastSeen (IAM_ADMIN_LAST_SEEN, default false) makes Go write
	// AdminUser.lastSeenAt on admin requests. Off while Express writes it
	// (one writer per column); the 8F-2 cutover turns it on as it removes
	// Express's write.
	AdminLastSeen bool
	// LongestOutletOverride (MERCHANT_OVERRIDE_MAX, such as 72h) is the longest
	// a merchant may hold an outlet open or closed by hand (merchant PLAN I-8).
	// Unset, the default, means none has been decided: an override then lasts
	// until the schedule's next opening or closing and no longer period can be
	// chosen.
	LongestOutletOverride time.Duration
	// RateLimit is the rate-limiting policy (ratelimit.go).
	RateLimit RateLimit
	// FinanceProviderSecretNames are the names (never the values) of the set
	// FINANCE_PROVIDER_SECRET__* variables (finance.go). TEMPORARY, for the
	// read-only finance readiness copy (Go ADR-0003 decision 10).
	FinanceProviderSecretNames []string
	// ObjectStore is the private R2 bucket (R2_*), the same variables as the
	// Express backend. Enabled is false when none is set: the routes that
	// need storage then answer 503 STORAGE_NOT_CONFIGURED; a partial set is
	// a configuration error.
	ObjectStore ObjectStore
	// PublicStore is the public media bucket (R2_PUBLIC_*); disabled, the menu's
	// photo uploads answer 503.
	PublicStore PublicStore
	// Storefront is where the customer app is told that what it shows changed
	// (CUSTOMER_APP_URL, STOREFRONT_REVALIDATE_SECRET); unset, it finds out by
	// itself within a minute.
	Storefront Storefront
	// OSMUserAgent (GEO_USER_AGENT) identifies the ERP's boundary preview to
	// OpenStreetMap's Nominatim, whose usage policy requires an identifying
	// User-Agent. Optional; a generic one is used when unset.
	OSMUserAgent string
	// InternalAPISecret (INTERNAL_API_SECRET) authenticates the Express
	// backend on the /internal/v1 routes (Go ADR-0003 §6): at least 32
	// characters, and never INTERNAL_PROXY_SECRET, which the Next.js apps
	// hold. Unset: every internal route refuses (401).
	InternalAPISecret string
	// SMTP is the mail server, with the Express backend's names (SMTP_HOST,
	// SMTP_PORT, SMTP_USER, SMTP_PASS, SMTP_FROM). No SMTP_HOST: email is
	// logged, not sent (merchant PLAN I-3).
	SMTP SMTP
	// MerchantAppURL (MERCHANT_APP_URL) is the merchant app's origin, for
	// links in merchant email (invitations). Optional in development.
	MerchantAppURL string
	// SupportEmail (CUSTOMER_SUPPORT_EMAIL) is who a suspended customer is told to
	// contact. Express reads the same variable. Required in production.
	SupportEmail string
}

// SMTP is the mail server's settings.
type SMTP struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

// IsProduction reports whether the process runs in production.
func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// Load reads the process environment.
func Load() (Config, error) {
	cfg, err := load(os.LookupEnv)
	if err != nil {
		return Config{}, err
	}
	cfg.FinanceProviderSecretNames = providerSecretNames(os.Environ())
	return cfg, nil
}

// load reads from lookup, so tests need not touch the real environment.
func load(lookup func(string) (string, bool)) (Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	cfg := Config{
		Env:         Env(get("APP_ENV", string(EnvDevelopment))),
		DatabaseURL: get("DATABASE_URL", ""),
		LogLevel:    strings.ToLower(get("LOG_LEVEL", "info")),
	}

	switch cfg.Env {
	case EnvDevelopment, EnvTest, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("APP_ENV: %q is not one of development, test, production", cfg.Env))
	}

	port, err := strconv.Atoi(get("PORT", "8001"))
	if err != nil || port < 1 || port > 65535 {
		errs = append(errs, fmt.Errorf("PORT: %q is not a port number", get("PORT", "8001")))
	}
	cfg.Port = port

	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL: required"))
	} else if u, err := url.Parse(cfg.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// Never echo the value: it holds the password.
		errs = append(errs, errors.New("DATABASE_URL: not a postgres:// URL (percent-encode special characters of the password, e.g. # -> %23)"))
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %q is not one of debug, info, warn, error", cfg.LogLevel))
	}

	timeout, err := time.ParseDuration(get("SHUTDOWN_TIMEOUT", "15s"))
	if err != nil || timeout <= 0 {
		errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT: %q is not a positive duration such as 15s", get("SHUTDOWN_TIMEOUT", "15s")))
	}
	cfg.ShutdownTimeout = timeout

	cfg.ClerkAPIURL = get("CLERK_API_URL", "")
	if cfg.ClerkAPIURL != "" {
		if u, err := url.Parse(cfg.ClerkAPIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("CLERK_API_URL: %q is not an http(s) URL", cfg.ClerkAPIURL))
		} else if cfg.Env == EnvProduction {
			errs = append(errs, errors.New("CLERK_API_URL: a test-harness setting, refused in production"))
		}
	}

	cfg.OSMUserAgent = get("GEO_USER_AGENT", "DailyBread-ERP/1.0 (marketplace area boundary preview)")

	cfg.ClerkAdminInviteRedirectURL = get("CLERK_ADMIN_INVITE_REDIRECT_URL", "")
	if v := cfg.ClerkAdminInviteRedirectURL; v != "" {
		if u, err := url.Parse(v); err != nil || u.Scheme == "" || u.Host == "" {
			errs = append(errs, fmt.Errorf("CLERK_ADMIN_INVITE_REDIRECT_URL: %q is not a URL", v))
		}
	} else if cfg.Env == EnvProduction {
		errs = append(errs, errors.New("CLERK_ADMIN_INVITE_REDIRECT_URL: required in production"))
	}

	if v := get("IAM_ADMIN_LAST_SEEN", "false"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("IAM_ADMIN_LAST_SEEN: %q is not true or false", v))
		}
		cfg.AdminLastSeen = b
	}

	if v := get("MERCHANT_OVERRIDE_MAX", ""); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Minute {
			errs = append(errs, fmt.Errorf("MERCHANT_OVERRIDE_MAX: %q is not a duration of a minute or more, such as 72h", v))
		}
		cfg.LongestOutletOverride = d
	}

	rl, rlErrs := loadRateLimit(get)
	cfg.RateLimit = rl
	errs = append(errs, rlErrs...)

	cfg.InternalAPISecret = get("INTERNAL_API_SECRET", "")
	if s := cfg.InternalAPISecret; s != "" {
		if len(s) < 32 {
			errs = append(errs, errors.New("INTERNAL_API_SECRET: at least 32 characters"))
		} else if s == rl.InternalSecret {
			// The Next.js apps hold INTERNAL_PROXY_SECRET; they must not reach /internal.
			errs = append(errs, errors.New("INTERNAL_API_SECRET: must differ from INTERNAL_PROXY_SECRET"))
		}
	}

	cfg.SMTP = SMTP{Host: get("SMTP_HOST", ""), User: get("SMTP_USER", ""), Pass: get("SMTP_PASS", ""),
		From: get("SMTP_FROM", "DailyBread <no-reply@dailybread.local>")}
	if v := get("SMTP_PORT", "587"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p <= 0 || p > 65535 {
			errs = append(errs, fmt.Errorf("SMTP_PORT: %q is not a port", v))
		}
		cfg.SMTP.Port = p
	}
	store, storeErrs := loadObjectStore(get)
	cfg.ObjectStore = store
	public, publicErrs := loadPublicStore(get)
	cfg.PublicStore = public
	errs = append(errs, publicErrs...)
	cfg.Storefront = Storefront{URL: strings.TrimRight(get("CUSTOMER_APP_URL", ""), "/"), Secret: get("STOREFRONT_REVALIDATE_SECRET", "")}
	errs = append(errs, storeErrs...)

	cfg.MerchantAppURL = strings.TrimRight(get("MERCHANT_APP_URL", "http://localhost:3000"), "/")

	cfg.SupportEmail = strings.TrimSpace(get("CUSTOMER_SUPPORT_EMAIL", ""))
	if a, err := mail.ParseAddress(cfg.SupportEmail); cfg.SupportEmail != "" && (err != nil || a.Address != cfg.SupportEmail) {
		errs = append(errs, errors.New("CUSTOMER_SUPPORT_EMAIL: not an email address"))
	} else if cfg.SupportEmail == "" && cfg.IsProduction() {
		errs = append(errs, errors.New("CUSTOMER_SUPPORT_EMAIL: required in production"))
	}

	clerk, clerkErrs := loadClerk(get, cfg.Env)
	cfg.Clerk = clerk
	errs = append(errs, clerkErrs...)

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid environment configuration:\n%w", errors.Join(errs...))
	}
	return cfg, nil
}
