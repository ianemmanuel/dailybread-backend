package auth

import (
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/ratelimit"
)

// InternalSecretHeader carries INTERNAL_API_SECRET on an internal request.
const InternalSecretHeader = "X-Internal-Secret"

// internalCaller is the Principal of a verified internal request. There is
// one internal caller (the Express backend); it has no account to resolve.
const internalCaller = "express-backend"

// SharedSecret authenticates the Internal audience (Go ADR-0003 §6): the
// request carries exactly one X-Internal-Secret header whose value equals
// Secret, compared in constant time (ratelimit.SecretMatches). An empty
// Secret verifies nothing, so every internal Required route answers 401.
// Bearer tokens are ignored: no Clerk realm's token reaches an internal route.
type SharedSecret struct{ Secret string }

// Authenticate implements Authenticator.
func (s SharedSecret) Authenticate(r *http.Request) (Principal, error) {
	v := r.Header.Values(InternalSecretHeader)
	if len(v) == 0 {
		return Principal{}, ErrNoCredentials
	}
	if !s.Verified(r) {
		return Principal{}, ErrInvalidCredentials
	}
	return Principal{Audience: Internal, ExternalAuthID: internalCaller}, nil
}

// Verified reports whether r carries the secret (exactly one header, equal
// value). The rate limiter exempts only such requests: the header alone
// exempts nothing.
func (s SharedSecret) Verified(r *http.Request) bool {
	v := r.Header.Values(InternalSecretHeader)
	return len(v) == 1 && ratelimit.SecretMatches(v[0], s.Secret)
}
