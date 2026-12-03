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
