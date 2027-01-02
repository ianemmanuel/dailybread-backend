package iam

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
)

// A secret key of another Clerk instance stops the start; not being able to ask does not.
func TestCheckClerkInstances(t *testing.T) {
	inst := iamtest.NewInstance("customers")
	defer inst.Close()
	key := "sk_test_" + strings.Repeat("z", 8)
	for name, c := range map[string]struct {
		status int
		body   string
		jwks   string // "" the instance's own
		wrong  bool
	}{
		"the same":                 {200, `{"keys":[{"kid":"kid-customers"}]}`, "", false},
		"the same, a key rotating": {200, `{"keys":[{"kid":"kid-next"},{"kid":"kid-customers"}]}`, "", false},
		"another":                  {200, `{"keys":[{"kid":"kid-merchants"}]}`, "", true},
		"no keys":                  {200, `{"keys":[]}`, "", false},
		"not Clerk's answer":       {200, `<html>`, "", false},
		"refused":                  {401, `{"errors":[{"code":"clerk_key_invalid"}]}`, "", false},
		"down":                     {503, ``, "", false},
		"the issuer is down":       {200, `{"keys":[{"kid":"kid-merchants"}]}`, "http://127.0.0.1:1/jwks", false},
	} {
		t.Run(name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/jwks" || r.Header.Get("Authorization") != "Bearer "+key {
					t.Errorf("asked %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer api.Close()
			jwks := inst.JWKSURL()
			if c.jwks != "" {
				jwks = c.jwks
			}
			m := New(map[auth.Audience]config.ClerkRealm{
				auth.Customer: {Issuer: inst.Issuer, JWKSURL: jwks, SecretKey: key},
				auth.Merchant: {Issuer: inst.Issuer, JWKSURL: inst.JWKSURL()}, // no secret key: nothing to compare
			}, Deps{ClerkAPIURL: ClerkBackendURL(api.URL)})
			var said strings.Builder
			err := m.CheckClerkInstances(context.Background(), slog.New(slog.NewTextHandler(&said, nil)))
			if (err != nil) != c.wrong || c.wrong && !strings.Contains(err.Error(), "CLERK_CUSTOMER_SECRET_KEY") {
				t.Fatalf("%v, want wrong %v", err, c.wrong)
			}
			if sure := strings.HasPrefix(name, "the same") || c.wrong; sure == strings.Contains(said.String(), "Could not check") {
				t.Fatalf("said %q", said.String())
			}
			if err != nil && strings.Contains(err.Error()+said.String(), key) {
				t.Fatal("the key is in the message")
			}
		})
	}
}
