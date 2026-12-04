package webhook

import (
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
	"time"
)

var (
	secret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("a-test-signing-key-of-32-bytes!!"))
	now    = time.Date(2026, 12, 4, 23, 7, 34, 0, time.UTC)
	body   = []byte(`{"type":"user.created","data":{"id":"user_1"}}`)
)

func signed(t *testing.T) http.Header {
	t.Helper()
	h, err := Sign(secret, "msg_1", now, body)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestVerifyAcceptsAValidSignature(t *testing.T) {
	if err := Verify(secret, signed(t), body, now); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyAcceptsAnyMatchingSignatureDuringRotation(t *testing.T) {
	h := signed(t)
	h.Set("svix-signature", "v1,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA= v2,whatever "+h.Get("svix-signature"))
	if err := Verify(secret, h, body, now); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyAcceptsStandardWebhooksHeaders(t *testing.T) {
	sv := signed(t)
	h := http.Header{}
	for _, n := range []string{"id", "timestamp", "signature"} {
		h.Set("webhook-"+n, sv.Get("svix-"+n))
	}
	if err := Verify(secret, h, body, now); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	otherSecret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("another-realm-key-of-32-bytes!!!"))
	cases := []struct {
		name   string
		secret string
		mutate func(h http.Header) []byte
		now    time.Time
		want   error
	}{
		{"tampered body", secret, func(http.Header) []byte { return []byte(`{"type":"user.created","data":{"id":"user_2"}}`) }, now, ErrBadSignature},
		{"re-encoded body (same JSON, other bytes)", secret, func(http.Header) []byte { return []byte(`{"type": "user.created","data":{"id":"user_1"}}`) }, now, ErrBadSignature},
		{"another realm's secret", otherSecret, nil, now, ErrBadSignature},
		{"tampered id", secret, func(h http.Header) []byte { h.Set("svix-id", "msg_2"); return nil }, now, ErrBadSignature},
		{"no signature", secret, func(h http.Header) []byte { h.Del("svix-signature"); return nil }, now, ErrMissingHeaders},
		{"no id", secret, func(h http.Header) []byte { h.Del("svix-id"); return nil }, now, ErrMissingHeaders},
		{"only an unknown version", secret, func(h http.Header) []byte {
			h.Set("svix-signature", "v2,"+h.Get("svix-signature")[3:])
			return nil
		}, now, ErrBadSignature},
		{"replayed after the tolerance", secret, nil, now.Add(Tolerance + time.Second), ErrBadTimestamp},
		{"from the future", secret, nil, now.Add(-Tolerance - time.Second), ErrBadTimestamp},
		{"timestamp not a number", secret, func(h http.Header) []byte { h.Set("svix-timestamp", "soon"); return nil }, now, ErrBadTimestamp},
		{"secret not base64", "whsec_***", nil, now, ErrBadSecret},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, b := signed(t), body
			if c.mutate != nil {
				if nb := c.mutate(h); nb != nil {
					b = nb
				}
			}
			if err := Verify(c.secret, h, b, c.now); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}
