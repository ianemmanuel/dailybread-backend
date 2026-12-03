// Package auth defines who a caller is (Principal), how a request is
// identified (Authenticator, one per audience) and whether a route needs an
// identity at all (Policy). It never decides authority: permissions, scopes and
// account state are loaded from the database by IAM (Go ADR-0001 rule 3).
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Audience is a client population with its own Clerk instance.
type Audience string

const (
	Admin    Audience = "admin"
	Merchant Audience = "merchant"
	Customer Audience = "customer"
	Courier  Audience = "courier"
)

// Audiences lists every audience, in mount order.
var Audiences = []Audience{Admin, Merchant, Customer, Courier}

// Principal is a verified caller: which Clerk instance vouched for it, and the
// Clerk user id ("externalAuthId" in the schema).
type Principal struct {
	Audience       Audience
	ExternalAuthID string
}

// ErrNoCredentials means the request carries no usable credentials: no
// Authorization header, or one that is not "Bearer <token>". A Required route
// answers 401 MISSING_TOKEN, as Express does.
var ErrNoCredentials = errors.New("auth: no credentials")

// ErrInvalidCredentials means a bearer token is present but does not verify.
// A Required route answers 401 INVALID_TOKEN.
var ErrInvalidCredentials = errors.New("auth: invalid credentials")

// BearerToken returns the token of an "Authorization: Bearer <token>" header,
// exactly as the Express backend's extractBearerToken reads it (case-sensitive
// "Bearer ", non-empty token).
func BearerToken(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	return token, true
}

// Authenticator identifies the caller of a request. It never writes a response
// and never refuses: an error leaves the caller anonymous, and the route's
// Policy decides what an anonymous caller may do.
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, error)
}

// DenyAll is the default Authenticator: nothing ever verifies, so every
// Required route answers 401 and Public routes still work. IAM replaces it.
type DenyAll struct{}

// Authenticate always fails.
func (DenyAll) Authenticate(r *http.Request) (Principal, error) {
	if _, ok := BearerToken(r); !ok {
		return Principal{}, ErrNoCredentials
	}
	return Principal{}, ErrInvalidCredentials
}

// Policy says whether a route needs an identity. Its zero value is "unset":
// httpx treats an unset policy as Required (secure by default), and the route
// test in internal/app fails on it, so every public route is a visible choice.
type Policy uint8

const (
	policyUnset Policy = iota
	// Required: an anonymous caller gets 401 (MISSING_TOKEN or INVALID_TOKEN).
	Required
	// Public: anyone may call; a Principal is attached when the caller has one.
	Public
)

// IsSet reports whether the policy was chosen explicitly.
func (p Policy) IsSet() bool { return p != policyUnset }

// AllowsAnonymous reports whether a caller without a Principal may proceed.
// Unset and Required both refuse.
func (p Policy) AllowsAnonymous() bool { return p == Public }

func (p Policy) String() string {
	switch p {
	case Required:
		return "required"
	case Public:
		return "public"
	default:
		return "UNSET"
	}
}

type ctxKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns the request's verified caller, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}
