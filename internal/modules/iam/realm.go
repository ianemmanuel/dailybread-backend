package iam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/token"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// realm is one Clerk instance's Authenticator and Resolver: layers 2 (the
// token) and 3 (the active principal) of ADR-0002 §2.3. Layer 1 is the
// group's prefix, layer 4 the route policy, layer 5 the module's scoped SQL.
type realm struct {
	audience auth.Audience
	verifier *token.Verifier
	dir      Directory
	tenants  TenantResolver
}

// Authenticate verifies the bearer token against this realm's issuer only, so
// another realm's token fails here (401 INVALID_TOKEN). It never refuses by
// itself; the route policy decides.
func (rl *realm) Authenticate(r *http.Request) (auth.Principal, error) {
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
			return auth.Principal{}, errMFARequired
		}
		return auth.Principal{}, fmt.Errorf("%w: %w", auth.ErrInvalidCredentials, err)
	}
	return auth.Principal{Audience: rl.audience, ExternalAuthID: claims.Subject}, nil
}

// Resolve loads the realm's principal and its authority, refusing an account
// that may not act with the Express backend's code for it.
func (rl *realm) Resolve(ctx context.Context, p auth.Principal) (context.Context, error) {
	var (
		a   *Actor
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
	return withActor(ctx, a), nil
}

func (rl *realm) resolveAdmin(ctx context.Context, extID string) (*Actor, error) {
	rec, err := rl.dir.Admin(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, errAdminNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("adminUserId", rec.ID))
	switch rec.Status {
	case adminStatusActive:
	case "suspended":
		log.Warn("Blocked request — account suspended")
		return nil, errAdminSuspended
	case "deactivated":
		log.Warn("Blocked request — account deactivated")
		return nil, errAdminDeactivated
	default: // pending, invited, anything unknown
		log.Warn("Blocked request — account not activated", slog.String("status", rec.Status))
		return nil, errAdminNotActivated
	}
	// lastSeenAt is NOT written: Express still owns AdminUser writes (ADR-0002 §3.5).

	scope, invalid := resolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
	if invalid != "" {
		log.Warn("Admin has no valid scope — failing closed",
			slog.Int("rows", len(rec.Scopes)), slog.String("invalidReason", string(invalid)))
	}
	return &Actor{
		ID: rec.ID, Email: rec.Email,
		Admin: &AdminAuthority{
			Role:               rec.RoleName,
			Scope:              scope,
			ScopeValid:         invalid == "",
			ScopeInvalidReason: invalid,
			Permissions:        effectivePermissions(*rec),
			Profile:            rec.Profile,
			Rows:               rec.Scopes,
		},
	}, nil
}

func (rl *realm) resolveMerchant(ctx context.Context, extID string) (*Actor, error) {
	rec, err := rl.dir.MerchantUser(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, errMerchantNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("merchantUserId", rec.ID))
	if rec.IsDeleted {
		log.Warn("Blocked request — merchant user deleted")
		return nil, errMerchantDeleted
	}
	if !rec.IsActive {
		log.Warn("Blocked request — merchant user inactive")
		return nil, errMerchantInactive
	}
	id := &MerchantIdentity{Banned: rec.IsBanned, BanReason: rec.BanReason, BannedAt: rec.BannedAt}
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
	return &Actor{ID: rec.ID, Email: rec.Email, Merchant: id}, nil
}

func (rl *realm) resolveCustomer(ctx context.Context, extID string) (*Actor, error) {
	rec, err := rl.dir.Customer(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		logger.FromContext(ctx).Warn("No consumer account for a verified customer token", slog.String("externalAuthId", extID))
		return nil, errCustomerPending
	}
	if rec.Status == "DELETED" || rec.Deleted {
		return nil, errCustomerDeleted
	}
	if rec.Status == "SUSPENDED" {
		logger.FromContext(ctx).Warn("Blocked request — customer suspended", slog.String("consumerId", rec.ID))
		return nil, errCustomerSuspended(rec.SuspensionReason)
	}
	return &Actor{ID: rec.ID, Email: rec.Email}, nil
}
