// Package core is IAM's realm-agnostic part (Go ADR-0002 §2): the resolved
// caller (Actor), per-realm token authentication and principal resolution
// (Realm), and first-request provisioning's hook. Its subpackages are the rest
// of the core: token (JWT verification), clerkapi (Clerk's Backend API),
// store (the webhook inbox, system audit entries, IAM's one sqlc package),
// provision (the one upsert of a Clerk user) and webhook (Svix verification
// and the inbox handler).
//
// Each realm's specifics live in its own package under internal/realms (admin,
// merchant, customer). The core never imports a realm package and realm
// packages never import each other (TestRealmIsolation); the root package iam
// wires them together.
package core

import (
	"context"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Actor is the resolved caller of a request (ADR-0002 §2.2–2.6): the active
// principal of its realm. It is loaded from Postgres on every request; nothing
// in it comes from token claims but SignedInMinutesAgo.
type Actor struct {
	Realm          auth.Audience
	ID             string // the realm's principal id (AdminUser.id, MerchantUser.id, ConsumerAccount.id)
	ExternalAuthID string // the Clerk user id
	Email          string
	// SignedInMinutesAgo is how long ago the caller last proved who they are to Clerk,
	// from the verified token. nil: not known, which is never recent.
	SignedInMinutesAgo *int64

	// Authority is the realm's own state of the principal, set by its
	// resolver and read with that realm package's Of (admin: its role, scope
	// and permissions; merchant: its ban and the merchants it may act for).
	// nil for a realm with none (customer).
	Authority any
}

type actorKey struct{}

// WithActor returns ctx carrying a.
func WithActor(ctx context.Context, a *Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the request's resolved caller, if any.
func ActorFrom(ctx context.Context) (*Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(*Actor)
	return a, ok
}

// ErrMFARequired is new in Go (ADR-0002 §2.5): REQUIRE_MFA is on and the
// token has no verified second factor.
var ErrMFARequired = httpx.NewError(http.StatusUnauthorized, "MFA_REQUIRED", "Multi-factor authentication is required.")
