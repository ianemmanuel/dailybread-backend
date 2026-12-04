// Package realm is IAM's authentication: one Clerk instance per realm.
package realm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/token"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Realm is one Clerk instance's Authenticator and Resolver: layers 2 (the
// token) and 3 (the active principal) of ADR-0002 §2.3. Layer 1 is the
// group's prefix, layer 4 the route policy, layer 5 the module's scoped SQL.
type Realm struct {
	audience auth.Audience
	verifier *token.Verifier
	dir      domain.Directory
	tenants  domain.TenantResolver
	prov     domain.Provisioner // merchant and customer realms; nil = no first-request provisioning
}

// New builds the realm of audience: its token verifier, where its principals
// are read, and (merchant realm) which merchants a principal may act for.
func New(audience auth.Audience, v *token.Verifier, dir domain.Directory, tenants domain.TenantResolver) *Realm {
	return &Realm{audience: audience, verifier: v, dir: dir, tenants: tenants}
}

// WithProvisioner turns on first-request provisioning (ADR-0002 §2.8): a
// verified token whose Clerk user has no principal gets one, its profile read
// from the Clerk Backend API. Merchant and customer realms only; an admin is
// linked, never created.
func (rl *Realm) WithProvisioner(p domain.Provisioner) *Realm {
	if rl.audience == auth.Merchant || rl.audience == auth.Customer {
		rl.prov = p
	}
	return rl
}

// provision runs first-request provisioning; true when a principal now exists.
// A failure is logged and the caller answers as if there were none.
func (rl *Realm) provision(ctx context.Context, extID string) bool {
	if rl.prov == nil {
		return false
	}
	ok, err := rl.prov.Provision(ctx, rl.audience, extID)
	if err != nil {
		logger.FromContext(ctx).Error("First-request provisioning failed",
			slog.String("realm", string(rl.audience)), slog.String("err", err.Error()))
		return false
	}
	return ok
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
			return auth.Principal{}, domain.ErrMFARequired
		}
		return auth.Principal{}, fmt.Errorf("%w: %w", auth.ErrInvalidCredentials, err)
	}
	return auth.Principal{Audience: rl.audience, ExternalAuthID: claims.Subject}, nil
}

// Resolve loads the realm's principal and its authority, refusing an account
// that may not act with the Express backend's code for it.
func (rl *Realm) Resolve(ctx context.Context, p auth.Principal) (context.Context, error) {
	var (
		a   *domain.Actor
		err error
	)
	switch rl.audience {
	case auth.Admin:
		a, err = rl.resolveAdmin(ctx, p.ExternalAuthID)
	case auth.Merchant:
		a, err = rl.resolveMerchant(ctx, p.ExternalAuthID)
	case auth.Customer:
		a, err = rl.resolveCustomer(ctx, p.ExternalAuthID)
	default:
		return ctx, fmt.Errorf("iam: realm %q has no principal store", rl.audience)
	}
	if err != nil {
		return ctx, err
	}
	a.Realm, a.ExternalAuthID = rl.audience, p.ExternalAuthID
	return domain.WithActor(ctx, a), nil
}

func (rl *Realm) resolveAdmin(ctx context.Context, extID string) (*domain.Actor, error) {
	rec, err := rl.dir.Admin(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, domain.ErrAdminNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("adminUserId", rec.ID))
	switch rec.Status {
	case domain.AdminStatusActive:
	case "suspended":
		log.Warn("Blocked request — account suspended")
		return nil, domain.ErrAdminSuspended
	case "deactivated":
		log.Warn("Blocked request — account deactivated")
		return nil, domain.ErrAdminDeactivated
	default: // pending, invited, anything unknown
		log.Warn("Blocked request — account not activated", slog.String("status", rec.Status))
		return nil, domain.ErrAdminNotActivated
	}
	// lastSeenAt is NOT written: Express still owns AdminUser writes (ADR-0002 §3.5).

	scope, invalid := domain.ResolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
	if invalid != "" {
		log.Warn("Admin has no valid scope — failing closed",
			slog.Int("rows", len(rec.Scopes)), slog.String("invalidReason", string(invalid)))
	}
	return &domain.Actor{
		ID: rec.ID, Email: rec.Email,
		Admin: &domain.AdminAuthority{
			Role:               rec.RoleName,
			Scope:              scope,
			ScopeValid:         invalid == "",
			ScopeInvalidReason: invalid,
			Permissions:        domain.EffectivePermissions(*rec),
			Profile:            rec.Profile,
			Rows:               rec.Scopes,
		},
	}, nil
}

func (rl *Realm) resolveMerchant(ctx context.Context, extID string) (*domain.Actor, error) {
	rec, err := rl.dir.MerchantUser(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil && rl.provision(ctx, extID) {
		if rec, err = rl.dir.MerchantUser(ctx, extID); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		return nil, domain.ErrMerchantNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("merchantUserId", rec.ID))
	if rec.IsDeleted {
		log.Warn("Blocked request — merchant user deleted")
		return nil, domain.ErrMerchantDeleted
	}
	if !rec.IsActive {
		log.Warn("Blocked request — merchant user inactive")
		return nil, domain.ErrMerchantInactive
	}
	id := &domain.MerchantIdentity{Banned: rec.IsBanned, BanReason: rec.BanReason, BannedAt: rec.BannedAt}
	// A banned principal still resolves (its session shows the ban) but acts
	// for no merchant; the Merchant module's state gate refuses the rest.
	if rec.IsBanned {
		log.Warn("Blocked request — merchant banned")
	} else {
		access, err := rl.tenants.MerchantsFor(ctx, rec.ID)
		if err != nil {
			return nil, err
		}
		id.Access = access
	}
	return &domain.Actor{ID: rec.ID, Email: rec.Email, Merchant: id}, nil
}

func (rl *Realm) resolveCustomer(ctx context.Context, extID string) (*domain.Actor, error) {
	rec, err := rl.dir.Customer(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil && rl.provision(ctx, extID) {
		if rec, err = rl.dir.Customer(ctx, extID); err != nil {
			return nil, err
		}
	}
	if rec == nil {
		logger.FromContext(ctx).Warn("No consumer account for a verified customer token", slog.String("externalAuthId", extID))
		return nil, domain.ErrCustomerPending
	}
	if rec.Status == "DELETED" || rec.Deleted {
		return nil, domain.ErrCustomerDeleted
	}
	if rec.Status == "SUSPENDED" {
		logger.FromContext(ctx).Warn("Blocked request — customer suspended", slog.String("consumerId", rec.ID))
		return nil, domain.ErrCustomerSuspended(rec.SuspensionReason)
	}
	return &domain.Actor{ID: rec.ID, Email: rec.Email}, nil
}
