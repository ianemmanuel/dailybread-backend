package config

import (
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaults(t *testing.T) {
	cfg, err := load(lookupFrom(map[string]string{"DATABASE_URL": "postgres://u:p@localhost:5432/db"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != EnvDevelopment || cfg.Port != 8001 || cfg.LogLevel != "info" || cfg.ShutdownTimeout != 15*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestReportsEveryProblemAtOnce(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{
		"APP_ENV": "staging", "PORT": "eighty", "LOG_LEVEL": "loud", "SHUTDOWN_TIMEOUT": "soon",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, key := range []string{"APP_ENV", "PORT", "DATABASE_URL", "LOG_LEVEL", "SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestNeverEchoesTheDatabaseURL(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{"DATABASE_URL": "mysql://u:s3cret@host/db"}))
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("want an error that hides the URL, got %v", err)
	}
}

// CLERK_API_URL is harness-only (cmd/dualrun): optional, an http(s) URL, and
// never accepted in production, where it would send Clerk calls elsewhere.
func TestClerkAPIURL(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@localhost:5432/db"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if cfg, err := load(lookupFrom(base)); err != nil || cfg.ClerkAPIURL != "" {
		t.Fatalf("unset: want empty, got %q %v", cfg.ClerkAPIURL, err)
	}
	if cfg, err := load(lookupFrom(with(map[string]string{"CLERK_API_URL": "http://127.0.0.1:8021"}))); err != nil || cfg.ClerkAPIURL != "http://127.0.0.1:8021" {
		t.Fatalf("set: got %q %v", cfg.ClerkAPIURL, err)
	}
	if _, err := load(lookupFrom(with(map[string]string{"CLERK_API_URL": "not a url"}))); err == nil || !strings.Contains(err.Error(), "CLERK_API_URL") {
		t.Fatalf("malformed: want a CLERK_API_URL error, got %v", err)
	}
	_, err := load(lookupFrom(with(map[string]string{"APP_ENV": "production", "CLERK_API_URL": "http://127.0.0.1:8021"})))
	if err == nil || !strings.Contains(err.Error(), "CLERK_API_URL: a test-harness setting") {
		t.Fatalf("production: want a refusal, got %v", err)
	}
}

// INTERNAL_API_SECRET (Go ADR-0003 §6): optional, at least 32 characters,
// never the Next.js apps' INTERNAL_PROXY_SECRET. Values are built at run time.
func TestInternalAPISecret(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@localhost:5432/db"}
	load1 := func(extra map[string]string) (Config, error) {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return load(lookupFrom(m))
	}
	long := strings.Repeat("a", 40)
	if cfg, err := load1(nil); err != nil || cfg.InternalAPISecret != "" {
		t.Fatalf("unset: %v, set=%v", err, cfg.InternalAPISecret != "")
	}
	if _, err := load1(map[string]string{"INTERNAL_API_SECRET": long[:31]}); err == nil || !strings.Contains(err.Error(), "INTERNAL_API_SECRET") {
		t.Errorf("31 characters accepted: %v", err)
	}
	if _, err := load1(map[string]string{"INTERNAL_API_SECRET": long, "INTERNAL_PROXY_SECRET": long}); err == nil || !strings.Contains(err.Error(), "must differ") {
		t.Errorf("the proxy secret accepted: %v", err)
	}
	if cfg, err := load1(map[string]string{"INTERNAL_API_SECRET": long}); err != nil || cfg.InternalAPISecret != long {
		t.Errorf("a valid secret refused: %v", err)
	}
}

// MERCHANT_APP_URL builds the invitation links: it defaults to the merchant
// dashboard's dev port and is overridable, without a trailing slash.
func TestMerchantAppURL(t *testing.T) {
	for set, want := range map[string]string{
		"":                                "http://localhost:3000",
		"https://merchants.example.test/": "https://merchants.example.test",
	} {
		env := map[string]string{"DATABASE_URL": "postgres://u:p@localhost:5432/db"}
		if set != "" {
			env["MERCHANT_APP_URL"] = set
		}
		cfg, err := load(lookupFrom(env))
		if err != nil || cfg.MerchantAppURL != want {
			t.Errorf("MERCHANT_APP_URL %q: got %q %v, want %q", set, cfg.MerchantAppURL, err, want)
		}
	}
}

// CUSTOMER_SUPPORT_EMAIL is shown to customers, so it is an address or nothing, and
// production must have one.
func TestSupportEmail(t *testing.T) {
	for set, ok := range map[string]bool{"": true, "help@example.test": true, "help": false, "Help <help@example.test>": false} {
		cfg, err := load(lookupFrom(map[string]string{"DATABASE_URL": "postgres://u:p@localhost:5432/db", "CUSTOMER_SUPPORT_EMAIL": set}))
		if (err == nil) != ok || ok && cfg.SupportEmail != set {
			t.Errorf("CUSTOMER_SUPPORT_EMAIL %q: got %q %v", set, cfg.SupportEmail, err)
		}
	}
	_, err := load(lookupFrom(map[string]string{"APP_ENV": "production"}))
	if err == nil || !strings.Contains(err.Error(), "CUSTOMER_SUPPORT_EMAIL: required in production") {
		t.Errorf("production without a support email: %v", err)
	}
}

// Nobody has set how long an outlet may be held open or closed by hand, so
// unset means exactly that; a value that would allow nothing is a mistake.
func TestLongestOutletOverride(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 0, "72h": 72 * time.Hour, "1m": time.Minute, "30s": -1, "-2h": -1, "7": -1} {
		cfg, err := load(lookupFrom(map[string]string{
			"DATABASE_URL": "postgres://u:p@localhost:5432/db", "MERCHANT_OVERRIDE_MAX": value,
		}))
		if want < 0 {
			if err == nil || !strings.Contains(err.Error(), "MERCHANT_OVERRIDE_MAX") {
				t.Errorf("%q: want an error naming the setting, got %v", value, err)
			}
			continue
		}
		if err != nil || cfg.LongestOutletOverride != want {
			t.Errorf("%q: %v, %v; want %v", value, cfg.LongestOutletOverride, err, want)
		}
	}
}
