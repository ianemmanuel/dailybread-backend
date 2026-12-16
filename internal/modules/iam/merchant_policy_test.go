package iam_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// MerchantNotBanned is Express's requireMerchantState(...NON_BANNED_STATES):
// the same status, code and message (slice 9's merchant geography routes).
func TestMerchantNotBanned(t *testing.T) {
	gate := iam.MerchantNotBanned().Gate()
	req := func(ctx func(r *http.Request) *http.Request) *http.Request {
		return ctx(httptest.NewRequest("GET", "/api/merchant/v1/geography/cities", nil))
	}
	code := func(err error) (int, string) {
		var he *httpx.Error
		if !errors.As(err, &he) {
			t.Fatalf("not an httpx error: %v", err)
		}
		return he.Status, he.Code
	}
	if err := gate(req(func(r *http.Request) *http.Request {
		return r.WithContext(merchanttest.WithMerchant(r.Context(), "mu", "m"))
	})); err != nil {
		t.Errorf("an active merchant is refused: %v", err)
	}
	if err := gate(req(func(r *http.Request) *http.Request {
		return r.WithContext(merchanttest.WithMerchant(r.Context(), "mu", ""))
	})); err != nil {
		t.Errorf("a merchant user still onboarding is refused by the gate (the route answers 404): %v", err)
	}
	if s, c := code(gate(req(func(r *http.Request) *http.Request {
		return r.WithContext(merchanttest.WithBannedMerchant(r.Context(), "mu"))
	}))); s != 403 || c != "INVALID_MERCHANT_STATE" {
		t.Errorf("banned: %d %s", s, c)
	}
	if s, c := code(gate(req(func(r *http.Request) *http.Request {
		return r.WithContext(admintest.WithAdmin(r.Context(), "a", iam.GlobalScope))
	}))); s != 401 || c != "MISSING_MERCHANT_CONTEXT" {
		t.Errorf("not a merchant: %d %s", s, c)
	}
}
