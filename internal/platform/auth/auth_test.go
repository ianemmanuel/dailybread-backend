package auth

import (
	"errors"
	"net/http/httptest"
	"testing"
)

func TestBearerTokenReadsTheHeaderLikeExpress(t *testing.T) {
	for header, want := range map[string]string{
		"":                 "",
		"Bearer abc.def":   "abc.def",
		"Bearer ":          "", // empty token counts as missing
		"bearer abc":       "", // Express's check is case-sensitive
		"Basic Zm9vOmJhcg": "",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if header != "" {
			r.Header.Set("Authorization", header)
		}
		got, ok := BearerToken(r)
		if got != want || ok != (want != "") {
			t.Errorf("%q → (%q, %v), want %q", header, got, ok, want)
		}
	}
}

func TestDenyAllNeverVerifies(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if _, err := (DenyAll{}).Authenticate(r); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("no header: %v", err)
	}
	r.Header.Set("Authorization", "Bearer a-real-looking-token")
	if _, err := (DenyAll{}).Authenticate(r); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("bearer token: %v", err)
	}
}

func TestPolicyZeroValueIsUnsetAndRefusesAnonymous(t *testing.T) {
	var zero Policy
	if zero.IsSet() || zero.AllowsAnonymous() {
		t.Fatal("the zero Policy must be unset and must refuse anonymous callers")
	}
	if !Public.AllowsAnonymous() || Required.AllowsAnonymous() || !Public.IsSet() || !Required.IsSet() {
		t.Fatal("Public/Required misbehave")
	}
}
