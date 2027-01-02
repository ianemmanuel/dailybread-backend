// Package token verifies one Clerk instance's session tokens (Go ADR-0002
// §2.3 layer 2): RS256 only, a known kid from the instance's JWKS, the exact
// issuer, exp/nbf with leeway, an authorized azp, and optionally a verified
// second factor. Standard library only.
package token

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Leeway absorbs clock drift between Clerk and this server. Clerk session
// tokens live about 60 s, so it stays small.
const Leeway = 5 * time.Second

// Config is one realm's verification settings.
type Config struct {
	Issuer            string // exact match against iss
	JWKSURL           string
	AuthorizedParties []string // allowed azp values
	RequireAZP        bool     // a token without azp is refused (browser realms)
	RequireMFA        bool     // a token without a verified second factor is refused
	HTTPClient        *http.Client
	Now               func() time.Time
}

// Claims is what a verified token says about its caller.
type Claims struct {
	Subject   string // the Clerk user id (externalAuthId)
	SessionID string
	AZP       string
	// FirstFactorAge is how many minutes before the token was issued the caller last
	// proved who they are (Clerk's fva). nil: never in this session, or the token does
	// not say, which must read as never.
	FirstFactorAge *int64
}

// Failure is why a token did not verify. Reason uses the Express backend's
// classification (describeJwtFailure), so log lines read the same in both.
type Failure struct {
	Reason         string // malformed, untrusted_issuer, signing_key, bad_signature, expired, not_yet_valid, unauthorized_party, mfa_required
	SecondsPastExp int64  // for expired
	Err            error
}

func (f *Failure) Error() string {
	if f.Err != nil {
		return "token: " + f.Reason + ": " + f.Err.Error()
	}
	return "token: " + f.Reason
}

func (f *Failure) Unwrap() error { return f.Err }

var (
	errUnknownKey      = errors.New("unknown kid")
	errJWKSUnavailable = errors.New("jwks unavailable")
)

// Verifier checks tokens for one realm.
type Verifier struct {
	cfg  Config
	keys *keySet
}

// NewVerifier returns a verifier; nothing is fetched until the first token.
func NewVerifier(cfg Config) *Verifier {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: fetchTimeout}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Verifier{cfg: cfg, keys: newKeySet(cfg.JWKSURL, cfg.HTTPClient, cfg.Now)}
}

// KeyIDs are the ids of the keys the realm's issuer signs with now.
func (v *Verifier) KeyIDs(ctx context.Context) ([]string, error) {
	keys, err := v.keys.fetch(ctx)
	out := make([]string, 0, len(keys))
	for kid := range keys {
		out = append(out, kid)
	}
	return out, err
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type payload struct {
	Iss string          `json:"iss"`
	Sub string          `json:"sub"`
	Azp string          `json:"azp"`
	Sid string          `json:"sid"`
	Exp *json.Number    `json:"exp"`
	Nbf *json.Number    `json:"nbf"`
	Fva json.RawMessage `json:"fva"`
}

// Verify returns the token's claims, or a *Failure.
func (v *Verifier) Verify(ctx context.Context, raw string) (Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Claims{}, &Failure{Reason: "malformed", Err: errors.New("not three segments")}
	}
	var h header
	if err := decodeSegment(parts[0], &h); err != nil {
		return Claims{}, &Failure{Reason: "malformed", Err: err}
	}
	// Pinned: never "none", never HS256 with the public key as the secret.
	if h.Alg != "RS256" {
		return Claims{}, &Failure{Reason: "bad_signature", Err: fmt.Errorf("algorithm %q", h.Alg)}
	}
	var p payload
	if err := decodeSegment(parts[1], &p); err != nil {
		return Claims{}, &Failure{Reason: "malformed", Err: err}
	}
	if p.Sub == "" || h.Kid == "" {
		return Claims{}, &Failure{Reason: "malformed", Err: errors.New("missing sub or kid")}
	}
	// The issuer picks the key set, so it is checked before any key is fetched:
	// a token from another realm never reaches this realm's JWKS.
	if p.Iss != v.cfg.Issuer {
		return Claims{}, &Failure{Reason: "untrusted_issuer"}
	}

	key, err := v.keys.key(ctx, h.Kid)
	if err != nil {
		return Claims{}, &Failure{Reason: "signing_key", Err: err}
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, &Failure{Reason: "malformed", Err: err}
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return Claims{}, &Failure{Reason: "bad_signature", Err: err}
	}

	now := v.cfg.Now()
	exp, ok := unix(p.Exp)
	if !ok {
		return Claims{}, &Failure{Reason: "malformed", Err: errors.New("missing exp")}
	}
	if now.After(exp.Add(Leeway)) {
		return Claims{}, &Failure{Reason: "expired", SecondsPastExp: int64(now.Sub(exp) / time.Second)}
	}
	if nbf, ok := unix(p.Nbf); ok && now.Add(Leeway).Before(nbf) {
		return Claims{}, &Failure{Reason: "not_yet_valid"}
	}

	switch {
	case p.Azp == "" && v.cfg.RequireAZP:
		return Claims{}, &Failure{Reason: "unauthorized_party", Err: errors.New("missing azp")}
	case p.Azp != "" && !slices.Contains(v.cfg.AuthorizedParties, strings.TrimRight(p.Azp, "/")):
		return Claims{}, &Failure{Reason: "unauthorized_party"}
	}

	if v.cfg.RequireMFA && factorAge(p.Fva, 1) == nil {
		return Claims{}, &Failure{Reason: "mfa_required"}
	}
	return Claims{Subject: p.Sub, SessionID: p.Sid, AZP: p.Azp, FirstFactorAge: factorAge(p.Fva, 0)}, nil
}

// factorAge reads Clerk's fva claim: [minutes since first factor, minutes since
// second factor], -1 for never. nil for never, and for a claim that is absent or
// malformed, which fails closed: an instance that does not emit fva can satisfy
// neither REQUIRE_MFA nor a recent sign-in.
func factorAge(raw json.RawMessage, factor int) *int64 {
	var fva []*int64
	if len(raw) == 0 || json.Unmarshal(raw, &fva) != nil || len(fva) != 2 || fva[0] == nil || fva[1] == nil || *fva[factor] < 0 {
		return nil
	}
	return fva[factor]
}

func decodeSegment(seg string, into any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	return d.Decode(into)
}

func unix(n *json.Number) (time.Time, bool) {
	if n == nil {
		return time.Time{}, false
	}
	f, err := n.Float64()
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(int64(f), 0), true
}
