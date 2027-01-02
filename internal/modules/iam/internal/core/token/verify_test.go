package token

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
)

const origin = "http://localhost:3002"

func setup(t *testing.T, mutate func(*Config)) (*iamtest.Instance, *Verifier) {
	t.Helper()
	inst := iamtest.NewInstance("admin")
	t.Cleanup(inst.Close)
	cfg := Config{Issuer: inst.Issuer, JWKSURL: inst.JWKSURL(), AuthorizedParties: []string{origin}, RequireAZP: true}
	if mutate != nil {
		mutate(&cfg)
	}
	return inst, NewVerifier(cfg)
}

func reason(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.Reason
	}
	if err == nil {
		return "ok"
	}
	return "untyped: " + err.Error()
}

func TestVerify(t *testing.T) {
	inst, v := setup(t, nil)
	other := iamtest.NewInstance("merchant")
	defer other.Close()
	now := time.Now().Unix()

	with := func(change func(map[string]any)) string {
		c := inst.Claims("user_1", origin)
		change(c)
		return inst.Sign(c, nil)
	}
	for _, c := range []struct {
		name, token, want string
	}{
		{"valid", inst.Token("user_1", origin), "ok"},
		{"trailing slash on azp is the same origin", inst.Token("user_1", origin+"/"), "ok"},
		{"another realm's token", other.Token("user_1", origin), "untrusted_issuer"},
		{"another realm's key under this issuer", other.Sign(inst.Claims("user_1", origin), nil), "signing_key"},
		{"this realm's kid, another key", other.Sign(inst.Claims("user_1", origin), map[string]any{"kid": inst.Kid}), "bad_signature"},
		{"alg none", inst.Sign(inst.Claims("user_1", origin), map[string]any{"alg": "none"}), "bad_signature"},
		{"alg HS256", inst.Sign(inst.Claims("user_1", origin), map[string]any{"alg": "HS256"}), "bad_signature"},
		{"expired beyond leeway", with(func(c map[string]any) { c["exp"] = now - 10 }), "expired"},
		{"expired within leeway", with(func(c map[string]any) { c["exp"] = now - 2 }), "ok"},
		{"not yet valid", with(func(c map[string]any) { c["nbf"] = now + 30 }), "not_yet_valid"},
		{"no exp", with(func(c map[string]any) { delete(c, "exp") }), "malformed"},
		{"no sub", with(func(c map[string]any) { delete(c, "sub") }), "malformed"},
		{"wrong azp", inst.Token("user_1", "https://evil.example"), "unauthorized_party"},
		{"missing azp", with(func(c map[string]any) { delete(c, "azp") }), "unauthorized_party"},
		{"issuer with a trailing slash", with(func(c map[string]any) { c["iss"] = inst.Issuer + "/" }), "untrusted_issuer"},
		{"garbage", "not-a-jwt", "malformed"},
		{"tampered payload", func() string {
			parts := strings.Split(inst.Token("user_1", origin), ".")
			parts[1] = strings.TrimSuffix(parts[1], parts[1][len(parts[1])-2:]) + "AA"
			return strings.Join(parts, ".")
		}(), "malformed|bad_signature"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := v.Verify(context.Background(), c.token)
			if got := reason(err); !strings.Contains("|"+c.want+"|", "|"+got+"|") {
				t.Fatalf("got %s, want %s (%v)", got, c.want, err)
			}
		})
	}
}

func TestVerifyReturnsTheClaims(t *testing.T) {
	inst, v := setup(t, nil)
	c, err := v.Verify(context.Background(), inst.Token("user_42", origin))
	if err != nil || c.Subject != "user_42" || c.SessionID != "sess_user_42" || c.AZP != origin {
		t.Fatalf("claims %+v, err %v", c, err)
	}
}

func TestExpiredReportsSecondsPastExp(t *testing.T) {
	inst, v := setup(t, nil)
	c := inst.Claims("u", origin)
	c["exp"] = time.Now().Unix() - 30
	_, err := v.Verify(context.Background(), inst.Sign(c, nil))
	var f *Failure
	if !errors.As(err, &f) || f.Reason != "expired" || f.SecondsPastExp < 29 || f.SecondsPastExp > 32 {
		t.Fatalf("got %+v", err)
	}
}

func TestAZPIsOptionalOnlyWhenNotRequired(t *testing.T) {
	inst, v := setup(t, func(c *Config) { c.RequireAZP = false })
	c := inst.Claims("u", origin)
	delete(c, "azp")
	if _, err := v.Verify(context.Background(), inst.Sign(c, nil)); err != nil {
		t.Fatalf("missing azp allowed when not required: %v", err)
	}
	if _, err := v.Verify(context.Background(), inst.Token("u", "https://evil.example")); reason(err) != "unauthorized_party" {
		t.Fatalf("a present azp is always checked: %v", err)
	}
}

func TestRequireMFA(t *testing.T) {
	inst, v := setup(t, func(c *Config) { c.RequireMFA = true })
	for _, c := range []struct {
		name string
		fva  any
		want string
	}{
		{"second factor verified", []int{3, 3}, "ok"},
		{"second factor never verified", []int{3, -1}, "mfa_required"},
		{"no fva claim", nil, "mfa_required"},
		{"malformed fva", "yes", "mfa_required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			claims := inst.Claims("u", origin)
			if c.fva == nil {
				delete(claims, "fva")
			} else {
				claims["fva"] = c.fva
			}
			_, err := v.Verify(context.Background(), inst.Sign(claims, nil))
			if got := reason(err); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

// How long ago the caller proved who they are is read from the token, and anything it
// does not clearly say is never.
func TestFirstFactorAge(t *testing.T) {
	inst, v := setup(t, nil)
	for _, c := range []struct {
		fva  any
		want int64 // -1: not known
	}{
		{[]int{0, -1}, 0}, {[]int{9, 2}, 9}, {[]int{4000, -1}, 4000}, {[]int{-1, 3}, -1}, {nil, -1}, {"yes", -1},
		{[]int{1}, -1}, {[]int{1, 1, 1}, -1}, {[]any{nil, 1}, -1}, {[]any{"0", 1}, -1}, {[]any{0.5, 1}, -1}, {[]any{0, nil}, -1},
	} {
		claims := inst.Claims("u", origin)
		if claims["fva"] = c.fva; c.fva == nil {
			delete(claims, "fva")
		}
		got, err := v.Verify(context.Background(), inst.Sign(claims, nil))
		if err != nil {
			t.Fatalf("%v: %v", c.fva, err)
		}
		if age := got.FirstFactorAge; (age == nil) != (c.want < 0) || age != nil && *age != c.want {
			t.Errorf("fva %v: %v, want %d", c.fva, age, c.want)
		}
	}
}

func TestMFAIsNotCheckedWhenOff(t *testing.T) {
	inst, v := setup(t, nil)
	c := inst.Claims("u", origin)
	c["fva"] = []int{3, -1}
	if _, err := v.Verify(context.Background(), inst.Sign(c, nil)); err != nil {
		t.Fatalf("REQUIRE_MFA off: %v", err)
	}
}

func TestJWKSIsCachedAndUnknownKidsAreRateLimited(t *testing.T) {
	inst, v := setup(t, nil)
	ctx := context.Background()
	for range 5 {
		if _, err := v.Verify(ctx, inst.Token("u", origin)); err != nil {
			t.Fatal(err)
		}
	}
	if n := inst.Fetches(); n != 1 {
		t.Fatalf("%d JWKS fetches for 5 tokens, want 1", n)
	}
	forged := inst.Sign(inst.Claims("u", origin), map[string]any{"kid": "forged"})
	for range 20 {
		if _, err := v.Verify(ctx, forged); reason(err) != "signing_key" {
			t.Fatalf("forged kid: %v", err)
		}
	}
	if n := inst.Fetches(); n > 2 {
		t.Fatalf("%d JWKS fetches after 20 forged kids, want at most 2 (rate limit)", n)
	}
}

func TestKnownKeysSurviveAJWKSOutage(t *testing.T) {
	inst := iamtest.NewInstance("admin")
	clock := time.Now()
	v := NewVerifier(Config{Issuer: inst.Issuer, JWKSURL: inst.JWKSURL(), AuthorizedParties: []string{origin},
		Now: func() time.Time { return clock }})
	tok := func() string {
		c := inst.Claims("u", origin)
		c["exp"], c["nbf"] = clock.Unix()+60, clock.Unix()-5
		return inst.Sign(c, nil)
	}
	if _, err := v.Verify(context.Background(), tok()); err != nil {
		t.Fatal(err)
	}
	inst.Close() // Clerk's JWKS goes away
	clock = clock.Add(11 * time.Minute)
	if _, err := v.Verify(context.Background(), tok()); err != nil {
		t.Fatalf("a cached key must keep working when a refresh fails: %v", err)
	}
}
