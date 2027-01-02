package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/token"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Resolver is a realm's principal resolution (layer 3 of ADR-0002 §2.3): the
// active principal of a verified Clerk user and its authority, or the
// Express backend's refusal for an account that may not act. Each realm
// package implements it.
type Resolver interface {
	Resolve(ctx context.Context, externalAuthID string) (*Actor, error)
}

// Realm is one Clerk instance's Authenticator and Resolver: layers 2 (the
// token) and 3 (the active principal) of ADR-0002 §2.3. Layer 1 is the
// group's prefix, layer 4 the route policy, layer 5 the module's scoped SQL.
type Realm struct {
	audience auth.Audience
	verifier *token.Verifier
	resolver Resolver
}

// NewRealm builds the realm of audience: its token verifier and its
// principals' resolver.
func NewRealm(audience auth.Audience, v *token.Verifier, r Resolver) *Realm {
	return &Realm{audience: audience, verifier: v, resolver: r}
}

// Authenticate verifies the bearer token against this realm's issuer only, so
// another realm's token fails here (401 INVALID_TOKEN). It never refuses by
// itself; the route policy decides.
func (rl *Realm) Authenticate(r *http.Request) (auth.Principal, error) {
	raw, ok := auth.BearerToken(r)
	if !ok {
		return auth.Principal{}, auth.ErrNoCredentials
	}
	claims, err := rl.verifier.Verify(r.Context(), raw)
	if err != nil {
		attrs := []any{slog.String("realm", string(rl.audience)), slog.String("path", r.URL.Path)}
		var f *token.Failure
		if errors.As(err, &f) {
			attrs = append(attrs, slog.String("reason", f.Reason))
			if f.Reason == "expired" {
				attrs = append(attrs, slog.Int64("secondsPastExp", f.SecondsPastExp))
			}
			if f.Err != nil {
				attrs = append(attrs, slog.String("detail", f.Err.Error()))
			}
		}
		// The Express backend's line (bug class 19): every 401 says why.
		logger.FromContext(r.Context()).Warn("Token verification failed", attrs...)
		if f != nil && f.Reason == "mfa_required" {
			return auth.Principal{}, ErrMFARequired
		}
		return auth.Principal{}, fmt.Errorf("%w: %w", auth.ErrInvalidCredentials, err)
	}
	return auth.Principal{Audience: rl.audience, ExternalAuthID: claims.Subject, SignedInMinutesAgo: claims.FirstFactorAge}, nil
}

// Resolve loads the realm's principal and its authority through the realm's
// resolver, refusing an account that may not act.
func (rl *Realm) Resolve(ctx context.Context, p auth.Principal) (context.Context, error) {
	a, err := rl.resolver.Resolve(ctx, p.ExternalAuthID)
	if err != nil {
		return ctx, err
	}
	a.Realm, a.ExternalAuthID, a.SignedInMinutesAgo = rl.audience, p.ExternalAuthID, p.SignedInMinutesAgo
	return WithActor(ctx, a), nil
}

// Provisioner creates a principal on first request (Go ADR-0002 §2.8) for a
// verified token whose Clerk user has none. exists reports whether the realm
// has a principal for the user afterwards.
type Provisioner interface {
	Provision(ctx context.Context, realm auth.Audience, clerkUserID string) (exists bool, err error)
}

// FirstRequest is first-request provisioning for one realm (ADR-0002 §2.8):
// a verified token whose Clerk user has no principal gets one, its profile
// read from the Clerk Backend API. A nil *FirstRequest is off (the realm's
// CLERK_<REALM>_SECRET_KEY is unset, or the realm's principals are not
// created by IAM: an admin is linked, never created).
type FirstRequest struct {
	Realm auth.Audience
	Prov  Provisioner
}

// Try provisions extID's principal; true when one now exists. A failure is
// logged and the caller answers as if there were none.
func (f *FirstRequest) Try(ctx context.Context, extID string) bool {
	if f == nil || f.Prov == nil {
		return false
	}
	ok, err := f.Prov.Provision(ctx, f.Realm, extID)
	if err != nil {
		logger.FromContext(ctx).Error("First-request provisioning failed",
			slog.String("realm", string(f.Realm)), slog.String("err", err.Error()))
		return false
	}
	return ok
}

// Identify verifies the request's bearer token for this realm (signature,
// issuer, expiry, azp) without logging and without the database: the rate
// limiter's caller identity (recon 05 PR C, Express's identifyCaller).
func (rl *Realm) Identify(r *http.Request) (string, bool) {
	raw, ok := auth.BearerToken(r)
	if !ok {
		return "", false
	}
	claims, err := rl.verifier.Verify(r.Context(), raw)
	if err != nil {
		return "", false
	}
	return claims.Subject, true
}
