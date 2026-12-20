// Package merchant is IAM's merchant realm (Go ADR-0002 §2.6): a merchant
// app user's principal (MerchantUser), the merchants it may act for, its
// session, and the writes the Clerk webhook and first-request provisioning
// make to its IAM-owned columns.
//
// It imports IAM's core only, never another realm (TestRealmIsolation).
package merchant

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// WebhookPath is the merchant Clerk instance's webhook endpoint (ADR-0002 §2.10).
const WebhookPath = "/webhooks/clerk/merchant"

// WebhookAliases are old paths of WebhookPath, served for one release after a
// rename and logged at warn on every hit (§2.10). /webhooks/clerk/vendor
// became /webhooks/clerk/merchant in the Merchant rename (Express ADR-0001);
// Clerk still retried deliveries there on 2026-12-03. Remove after 8E's release.
var WebhookAliases = []string{"/webhooks/clerk/vendor"}

// Identity is the merchant principal's own state, and what it may act for:
// the Authority of a merchant-realm core.Actor.
type Identity struct {
	Banned    bool
	BanReason *string
	BannedAt  *time.Time
	// Access is what TenantResolver returned: the merchants this principal may
	// act for. Empty for a banned principal and before onboarding completes.
	Access []Access
}

// Of returns a merchant actor's identity; false for any other realm's actor.
func Of(a *core.Actor) (*Identity, bool) {
	if a == nil {
		return nil, false
	}
	id, ok := a.Authority.(*Identity)
	return id, ok && id != nil
}

// Role is a principal's role in a merchant.
type Role string

// The three fixed merchant roles (Merchant Management PLAN G.0). The
// Merchant module owns what each may do; IAM only carries the value.
const (
	// RoleMerchantAdmin is the merchant-wide administrator, always over every outlet.
	RoleMerchantAdmin Role = "MERCHANT_ADMIN"
	// RoleOutletManager runs the outlets in its scope.
	RoleOutletManager Role = "OUTLET_MANAGER"
	// RoleStaff handles orders at the outlets in its scope.
	RoleStaff Role = "STAFF"
)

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

// Access is one merchant a principal may act for: one ACTIVE membership
// (ADR-0002 §2.6; Merchant Management PLAN 1.2).
type Access struct {
	MerchantID string
	Role       Role
	Outlets    OutletScope
}

// TenantResolver answers "which merchants may this merchant principal act
// for". IAM declares it, the Merchant module implements it, internal/app wires
// it. No Go code may assume the answer has at most one element.
type TenantResolver interface {
	MerchantsFor(ctx context.Context, merchantUserID string) ([]Access, error)
}

// ActingMerchant is the merchant a merchant-realm request acts for, chosen by
// the server from the principal's Access, never from a client-supplied id.
// With no merchant the error is 404; with several, the caller must select one,
// which cannot occur while a person holds at most one ACTIVE membership
// (the partial unique "MerchantMember_merchantUserId_active_key").
func ActingMerchant(r *http.Request) (Access, error) {
	a, _ := core.ActorFrom(r.Context())
	id, ok := Of(a)
	if !ok {
		return Access{}, ErrNoMerchant
	}
	switch len(id.Access) {
	case 0:
		return Access{}, ErrNoMerchant
	case 1:
		return id.Access[0], nil
	default:
		return Access{}, ErrSelectionRequired
	}
}

// Directory is where the merchant realm reads its principals, by Clerk user
// id. A missing principal is (nil, nil).
type Directory interface {
	MerchantUser(ctx context.Context, externalAuthID string) (*Record, error)
}

// Record is a merchant principal.
type Record struct {
	ID        string
	Email     string
	IsActive  bool
	IsDeleted bool
	IsBanned  bool
	BanReason *string
	BannedAt  *time.Time
}

// Refusals, with the Express backend's exact status, code and message (recon
// §A): the merchant app branches on the codes.
var (
	ErrNotFound          = httpx.NewError(http.StatusUnauthorized, "MERCHANT_USER_NOT_FOUND", "Unauthorized")
	ErrDeleted           = httpx.NewError(http.StatusForbidden, "MERCHANT_DELETED", "This account no longer exists.")
	ErrInactive          = httpx.NewError(http.StatusForbidden, "MERCHANT_INACTIVE", "This account has been deactivated.")
	ErrNoMerchant        = httpx.NewError(http.StatusNotFound, "MERCHANT_NOT_FOUND", "Merchant account not found")
	ErrSelectionRequired = httpx.NewError(http.StatusBadRequest, "MERCHANT_SELECTION_REQUIRED", "Choose which merchant to act for.")
)

// Resolver is the merchant realm's core.Resolver.
type Resolver struct {
	dir          Directory
	tenants      TenantResolver
	firstRequest *core.FirstRequest // nil: no first-request provisioning
}

// NewResolver resolves merchant principals from dir, what they may act for
// from tenants, and provisions a missing one through firstRequest (nil: off).
func NewResolver(dir Directory, tenants TenantResolver, firstRequest *core.FirstRequest) *Resolver {
	return &Resolver{dir: dir, tenants: tenants, firstRequest: firstRequest}
}

// Resolve loads the principal and the merchants it may act for, refusing a
// deleted or inactive one with the Express backend's code.
func (r *Resolver) Resolve(ctx context.Context, extID string) (*core.Actor, error) {
	rec, err := r.dir.MerchantUser(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil && r.firstRequest.Try(ctx, extID) {
		if rec, err = r.dir.MerchantUser(ctx, extID); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		return nil, ErrNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("merchantUserId", rec.ID))
	if rec.IsDeleted {
		log.Warn("Blocked request — merchant user deleted")
		return nil, ErrDeleted
	}
	if !rec.IsActive {
		log.Warn("Blocked request — merchant user inactive")
		return nil, ErrInactive
	}
	id := &Identity{Banned: rec.IsBanned, BanReason: rec.BanReason, BannedAt: rec.BannedAt}
	// A banned principal still resolves (its session shows the ban) but acts
	// for no merchant; the Merchant module's state gate refuses the rest.
	if rec.IsBanned {
		log.Warn("Blocked request — merchant banned")
	} else {
		access, err := r.tenants.MerchantsFor(ctx, rec.ID)
		if err != nil {
			return nil, err
		}
		id.Access = access
	}
	return &core.Actor{ID: rec.ID, Email: rec.Email, Authority: id}, nil
}
