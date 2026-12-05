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
