// Package iamtest is test support for IAM: an in-process Clerk instance (key,
// JWKS endpoint, token minter) and Svix-signed webhook deliveries. Imported only by tests (IAM's and the isolation
// matrix in internal/app), so it never reaches the production binary.
package iamtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/webhook"
)

// Instance is an in-process Clerk instance: an RSA key, a JWKS endpoint and a
// token minter. Issuer is its iss value.
type Instance struct {
	Issuer  string
	Kid     string
	key     *rsa.PrivateKey
	server  *httptest.Server
	fetches atomic.Int64
}

// NewInstance starts a JWKS server for a fresh 2048-bit key. Close it when done.
func NewInstance(name string) *Instance {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	ti := &Instance{Kid: "kid-" + name, key: key}
	ti.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ti.fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": ti.Kid,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	ti.Issuer = "https://" + name + ".clerk.test"
	return ti
}

// JWKSURL is the key set's URL.
func (ti *Instance) JWKSURL() string { return ti.server.URL }

// Fetches counts JWKS requests.
func (ti *Instance) Fetches() int64 { return ti.fetches.Load() }

// Close stops the JWKS server.
func (ti *Instance) Close() { ti.server.Close() }

// Sign returns a token with this issuer's key and kid. claims are used as
// given (set "iss" yourself to forge another issuer); header overrides merge
// into {"alg":"RS256","kid":Kid,"typ":"JWT"}.
func (ti *Instance) Sign(claims map[string]any, header map[string]any) string {
	h := map[string]any{"alg": "RS256", "kid": ti.Kid, "typ": "JWT"}
	for k, v := range header {
		h[k] = v
	}
	hb, _ := json.Marshal(h)
	cb, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, ti.key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// Claims returns a valid session token's claims for sub, authorized for azp,
// expiring in a minute (as Clerk's do). Change or delete keys to break it.
func (ti *Instance) Claims(sub, azp string) map[string]any {
	now := time.Now().Unix()
	return map[string]any{
		"iss": ti.Issuer, "sub": sub, "azp": azp, "sid": "sess_" + sub,
		"iat": now, "nbf": now - 5, "exp": now + 60, "v": 2, "fva": []int{0, -1},
	}
}

// Token is Sign(Claims(sub, azp), nil).
func (ti *Instance) Token(sub, azp string) string { return ti.Sign(ti.Claims(sub, azp), nil) }

// SignWebhook returns the headers Svix sends for body, signed with a realm's
// whsec_ secret: for tests and local tools that deliver Clerk webhooks.
func SignWebhook(secret, svixID string, at time.Time, body []byte) (http.Header, error) {
	return webhook.Sign(secret, svixID, at, body)
}
