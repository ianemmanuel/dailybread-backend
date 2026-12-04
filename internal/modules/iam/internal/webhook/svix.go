// Package webhook receives Clerk's webhooks (Go ADR-0002 §2.10): Svix
// verification on the raw body with the realm's own secret, the inbox keyed
// by svix-id, and processing through the provisioner.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Tolerance is how far a delivery's timestamp may be from now (Svix's own
// libraries use 5 minutes): it bounds replays of a captured request.
const Tolerance = 5 * time.Minute

// Verification failures. Their text is logged; the response is always 401.
var (
	ErrMissingHeaders = errors.New("missing svix-id, svix-timestamp or svix-signature")
	ErrBadTimestamp   = errors.New("svix-timestamp is not a Unix time within the tolerance")
	ErrBadSecret      = errors.New("the signing secret is not a whsec_ base64 key")
	ErrBadSignature   = errors.New("no v1 signature matches")
)

// Verify checks a Svix signature: HMAC-SHA256 with the decoded secret over
// "<svix-id>.<svix-timestamp>.<raw body>", base64, against every
// space-separated "v1,<sig>" in svix-signature (several during a key
// rotation). The body must be the exact bytes received.
func Verify(secret string, h http.Header, body []byte, now time.Time) error {
	id, ts, sigs := header(h, "id"), header(h, "timestamp"), header(h, "signature")
	if id == "" || ts == "" || sigs == "" {
		return ErrMissingHeaders
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrBadTimestamp
	}
	if d := now.Sub(time.Unix(sec, 0)); d > Tolerance || d < -Tolerance {
		return ErrBadTimestamp
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return ErrBadSecret
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range strings.Fields(sigs) {
		version, sig, ok := strings.Cut(s, ",")
		if !ok || version != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrBadSignature
}

// Sign produces the headers Svix would send (tests and local tools).
func Sign(secret, id string, at time.Time, body []byte) (http.Header, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return nil, ErrBadSecret
	}
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	h := http.Header{}
	h.Set("svix-id", id)
	h.Set("svix-timestamp", ts)
	h.Set("svix-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return h, nil
}

// header reads svix-<name>, or the Standard Webhooks webhook-<name> Svix
// also sends.
func header(h http.Header, name string) string {
	if v := h.Get("svix-" + name); v != "" {
		return v
	}
	return h.Get("webhook-" + name)
}

// SvixID is the delivery id, for logs.
func SvixID(h http.Header) string { return header(h, "id") }
