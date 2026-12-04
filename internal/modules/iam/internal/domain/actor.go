// Package domain is IAM's model: the actor, admin scope and permissions, the
// principal records, the session contracts and the refusals. The root package
// iam re-exports the public part; IAM's implementation packages use it
// directly, so none of them imports the root (which wires them).
package domain

import (
	"context"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Actor is the resolved caller of a request (ADR-0002 §2.2–2.6): the active
// principal of its realm and, per realm, its authority. It is loaded from
// Postgres on every request; nothing in it comes from token claims.
type Actor struct {
	Realm          auth.Audience
	ID             string // AdminUser.id, MerchantUser.id or ConsumerAccount.id
	ExternalAuthID string // the Clerk user id
	Email          string

	Admin    *AdminAuthority   // admin realm only
	Merchant *MerchantIdentity // merchant realm only
}

// AdminAuthority is an admin's role, scope and effective permissions.
type AdminAuthority struct {
	Role               string // "" when the account has no role
	Scope              Scope
	ScopeValid         bool
	ScopeInvalidReason ScopeInvalidReason // "" when valid
	Permissions        PermissionSet
	Profile            AdminProfile
	Rows               []ScopeRow // the stored scope rows, as loaded (the session shows them)
}

// MerchantIdentity is the merchant principal's own state, and what it may act for.
type MerchantIdentity struct {
	Banned    bool
	BanReason *string
	BannedAt  *time.Time
	// Access is what TenantResolver returned: the merchants this principal may
	// act for. Empty for a banned principal and before onboarding completes.
	Access []MerchantAccess
}

// MerchantRole is a principal's role in a merchant.
type MerchantRole string

// RoleOwner is today's only role: one login owns one merchant (ADR-0005).
const RoleOwner MerchantRole = "OWNER"

// OutletScope is which of a merchant's outlets a principal may act on.
type OutletScope struct {
	All bool
	IDs []string
}

// Covers reports whether outletID is in the scope.
func (o OutletScope) Covers(outletID string) bool {
	if o.All {
		return true
	}
	for _, id := range o.IDs {
		if id == outletID {
			return true
		}
	}
	return false
}

// MerchantAccess is one merchant a principal may act for, membership-shaped
// although today it is always {owner, all outlets} (ADR-0002 §2.6).
type MerchantAccess struct {
	MerchantID string
	Role       MerchantRole
	Outlets    OutletScope
}

// TenantResolver answers "which merchants may this merchant principal act
// for". IAM declares it, the Merchant module implements it, internal/app wires
// it. No Go code may assume the answer has at most one element.
type TenantResolver interface {
	MerchantsFor(ctx context.Context, merchantUserID string) ([]MerchantAccess, error)
}

type actorKey struct{}

func WithActor(ctx context.Context, a *Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the request's resolved caller, if any.
func ActorFrom(ctx context.Context) (*Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(*Actor)
	return a, ok
}

// ActingMerchant is the merchant a merchant-realm request acts for, chosen by
// the server from the principal's Access, never from a client-supplied id.
// With no merchant the error is 404; with several, the caller must select one,
// which is designed with memberships (today MerchantAccount.userId is unique,
// so several cannot occur).
func ActingMerchant(r *http.Request) (MerchantAccess, error) {
	a, ok := ActorFrom(r.Context())
	if !ok || a.Merchant == nil {
		return MerchantAccess{}, ErrNoMerchant
	}
	switch len(a.Merchant.Access) {
	case 0:
		return MerchantAccess{}, ErrNoMerchant
	case 1:
		return a.Merchant.Access[0], nil
	default:
		return MerchantAccess{}, ErrMerchantSelectionRequired
	}
}

var (
	ErrNoMerchant                = httpx.NewError(http.StatusNotFound, "MERCHANT_NOT_FOUND", "Merchant account not found")
	ErrMerchantSelectionRequired = httpx.NewError(http.StatusBadRequest, "MERCHANT_SELECTION_REQUIRED", "Choose which merchant to act for.")
)
