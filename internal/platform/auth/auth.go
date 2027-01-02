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

// Audiences lists every Clerk audience, in mount order.
var Audiences = []Audience{Admin, Merchant, Customer, Courier}

// Internal is the Express backend calling the Go backend's /internal/v1
// routes while both run (Go ADR-0003 §6). It is not a Clerk realm, so it is
// deliberately not in Audiences: IAM never builds a realm for it, and it is
// authenticated only by SharedSecret.
const Internal Audience = "internal"

// Principal is a verified caller: which Clerk instance vouched for it, and the
// Clerk user id ("externalAuthId" in the schema).
type Principal struct {
	Audience       Audience
	ExternalAuthID string
	// SignedInMinutesAgo is how long ago they last proved who they are to Clerk. nil:
	// not known, which is never recent.
	SignedInMinutesAgo *int64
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

// Resolver loads the account behind a verified Principal (IAM): the active
// principal and its authority, from the database. It returns the request
// context carrying them, or an error that becomes the response on a route that
// requires an identity (e.g. 403 ACCOUNT_SUSPENDED). On a Public route a
// failure leaves the caller anonymous instead. An Authenticator that also
// implements Resolver has it called once per request, after Authenticate.
type Resolver interface {
	Resolve(ctx context.Context, p Principal) (context.Context, error)
}

// Gate is a per-route check that runs after the caller is identified and
// resolved (e.g. an admin permission). A non-nil error is the response.
type Gate func(r *http.Request) error

// Policy says whether a route needs an identity, and optionally a Gate. Its
// zero value is "unset": httpx treats an unset policy as Required (secure by
// default), and the route test in internal/app fails on it, so every public
// route is a visible choice.
type Policy struct {
	kind policyKind
	gate Gate
	tag  string
}

type policyKind uint8

const (
	policyUnset policyKind = iota
	policyRequired
	policyPublic
)

var (
	// Required: an anonymous caller gets 401 (MISSING_TOKEN or INVALID_TOKEN).
	Required = Policy{kind: policyRequired}
	// Public: anyone may call; a Principal is attached when the caller has one.
	Public = Policy{kind: policyPublic}
)

// Gated is Required plus gate. tag names the gate for the route listing and
// the route tests (IAM uses "permission:<keys>" and "self-scoped:<reason>").
func Gated(tag string, gate Gate) Policy {
	if tag == "" || gate == nil {
		panic("auth: a gated policy needs a tag and a gate")
	}
	return Policy{kind: policyRequired, gate: gate, tag: tag}
}

// IsSet reports whether the policy was chosen explicitly.
func (p Policy) IsSet() bool { return p.kind != policyUnset }

// AllowsAnonymous reports whether a caller without a Principal may proceed.
// Unset and Required both refuse.
func (p Policy) AllowsAnonymous() bool { return p.kind == policyPublic }

// Gate returns the policy's gate, or nil.
func (p Policy) Gate() Gate { return p.gate }

// Tag names the policy's gate ("" when it has none).
func (p Policy) Tag() string { return p.tag }

func (p Policy) String() string {
	switch {
	case p.kind == policyRequired && p.tag != "":
		return "required " + p.tag
	case p.kind == policyRequired:
		return "required"
	case p.kind == policyPublic:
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
