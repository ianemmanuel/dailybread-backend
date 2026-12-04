package config

import (
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

const dbURL = "postgres://u:p@localhost:5432/db"

func TestClerkRealmsAreOptionalInDevelopment(t *testing.T) {
	cfg, err := load(lookupFrom(map[string]string{"DATABASE_URL": dbURL}))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range auth.Audiences {
		if cfg.Clerk[a].Enabled() {
			t.Errorf("%s enabled with no configuration", a)
		}
	}
}

func TestClerkRealmIsParsedAndCanonicalised(t *testing.T) {
	cfg, err := load(lookupFrom(map[string]string{
		"DATABASE_URL":                   dbURL,
		"CLERK_ADMIN_ISSUER":             "https://admin.clerk.accounts.dev/",
		"CLERK_ADMIN_JWKS_URL":           "https://admin.clerk.accounts.dev/.well-known/jwks.json",
		"CLERK_ADMIN_AUTHORIZED_PARTIES": "http://localhost:3002/, https://erp.example.com",
		"IAM_ADMIN_REQUIRE_MFA":          "true",
		"CLERK_COURIER_ISSUER":           "https://courier.clerk.accounts.dev",
		"CLERK_COURIER_JWKS_URL":         "https://courier.clerk.accounts.dev/.well-known/jwks.json",
	}))
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Clerk[auth.Admin]
	if a.Issuer != "https://admin.clerk.accounts.dev" || !a.RequireMFA ||
		strings.Join(a.AuthorizedParties, " ") != "http://localhost:3002 https://erp.example.com" {
		t.Fatalf("admin realm: %+v", a)
	}
	if !cfg.Clerk[auth.Courier].Enabled() || cfg.Clerk[auth.Merchant].Enabled() {
		t.Fatal("courier (no azp needed) should be enabled and merchant disabled")
	}
}

func TestClerkRealmProblemsAreReported(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{
		"DATABASE_URL":                      dbURL,
		"CLERK_MERCHANT_ISSUER":             "http://evil.example.com",
		"CLERK_CUSTOMER_ISSUER":             "https://customer.clerk.accounts.dev",
		"CLERK_CUSTOMER_JWKS_URL":           "https://customer.clerk.accounts.dev/.well-known/jwks.json",
		"CLERK_CUSTOMER_AUTHORIZED_PARTIES": "http://localhost:3003/path",
		"CLERK_ADMIN_JWKS_URL":              "https://admin.clerk.accounts.dev/.well-known/jwks.json",
		"IAM_COURIER_REQUIRE_MFA":           "yes please",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"CLERK_MERCHANT_ISSUER", "CLERK_MERCHANT_JWKS_URL", "CLERK_MERCHANT_AUTHORIZED_PARTIES",
		`CLERK_CUSTOMER_AUTHORIZED_PARTIES: "http://localhost:3003/path"`,
		"CLERK_ADMIN_ISSUER: required when", "IAM_COURIER_REQUIRE_MFA",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
}

func TestBrowserRealmsAreRequiredInProduction(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{"DATABASE_URL": dbURL, "APP_ENV": "production"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"CLERK_ADMIN_ISSUER: required in production", "CLERK_MERCHANT_ISSUER", "CLERK_CUSTOMER_ISSUER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "CLERK_COURIER") {
		t.Error("courier is not required yet")
	}
}

func TestWebhookSecretsAreRequiredInProduction(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{"DATABASE_URL": dbURL, "APP_ENV": "production"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"CLERK_MERCHANT_WEBHOOK_SECRET: required in production", "CLERK_CUSTOMER_WEBHOOK_SECRET: required in production",
		"CLERK_MERCHANT_SECRET_KEY: required in production", "CLERK_CUSTOMER_SECRET_KEY: required in production",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "CLERK_ADMIN_WEBHOOK_SECRET") {
		t.Error("the admin webhook stays in Express until 8F")
	}
}

func TestWebhookSecretFormatIsCheckedWithoutEchoingIt(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{
		"DATABASE_URL": dbURL, "CLERK_CUSTOMER_WEBHOOK_SECRET": "not-a-secret-xyz", "CLERK_CUSTOMER_SECRET_KEY": "pk_test_abc",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"CLERK_CUSTOMER_WEBHOOK_SECRET: not a Svix", "CLERK_CUSTOMER_SECRET_KEY: not a Clerk secret key"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "not-a-secret-xyz") || strings.Contains(err.Error(), "pk_test_abc") {
		t.Error("the error echoes a secret")
	}
}
