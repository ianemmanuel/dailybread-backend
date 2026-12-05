// Package admin is IAM's admin realm (Go ADR-0002 §2.4): an ERP user's
// principal (AdminUser) and its authority (one role, explicit grants, one
// scope), the admin route policies and the admin session. Admins are linked
// by Express until 8F, never created here, so the realm has no principal
// writes and no Go webhook yet.
//
// It imports IAM's core only, never another realm (TestRealmIsolation).
package admin

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Authority is an admin's role, scope and effective permissions: the
// Authority of an admin-realm core.Actor.
type Authority struct {
	Role               string // "" when the account has no role
	Scope              Scope
	ScopeValid         bool
	ScopeInvalidReason ScopeInvalidReason // "" when valid
	Permissions        PermissionSet
	Pool               []PermissionKey // the role's current pool (ActivePool): the ceiling delegation checks against
	Profile            Profile
	Rows               []ScopeRow // the stored scope rows, as loaded (the session shows them)
}

// Of returns an admin actor's authority; false for any other realm's actor.
func Of(a *core.Actor) (*Authority, bool) {
	if a == nil {
		return nil, false
	}
	au, ok := a.Authority.(*Authority)
	return au, ok && au != nil
}

// Directory is where the admin realm reads its principals, by Clerk user id.
// A missing admin is (nil, nil).
type Directory interface {
	Admin(ctx context.Context, externalAuthID string) (*Record, error)
}

// Record is an admin with everything its authority is computed from.
type Record struct {
	ID       string
	Email    string
	Status   string // AdminUserStatus: pending | invited | active | suspended | deactivated
	RoleName string
	HasRole  bool
	Profile  Profile
	RolePool []PermissionRow // the role's pool, with each definition's isActive
	Grants   []PermissionRow // direct grants, in grant order
	Scopes   []ScopeRow      // every AdminUserScope row (the rule wants exactly one)
}

// Profile is what the admin session shows besides authority.
type Profile struct {
	FirstName       string
	MiddleName      *string
	LastName        string
	RoleDisplayName string // "" when the account has no role
}

// Refusals, with the Express backend's exact status, code and message (recon
// §A): the ERP branches on the codes.
var (
	ErrNotFound     = httpx.NewError(http.StatusUnauthorized, "ADMIN_USER_NOT_FOUND", "Unauthorized")
	ErrSuspended    = httpx.NewError(http.StatusForbidden, "ACCOUNT_SUSPENDED", "This account has been suspended. Contact your administrator.")
	ErrDeactivated  = httpx.NewError(http.StatusForbidden, "ACCOUNT_DEACTIVATED", "This account has been deactivated. Contact your administrator.")
	ErrNotActivated = httpx.NewError(http.StatusForbidden, "ACCOUNT_NOT_ACTIVATED", "This account has not been activated yet.")
	ErrForbidden    = httpx.NewError(http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action")
)

// Resolver is the admin realm's core.Resolver.
type Resolver struct {
	dir Directory
	// lastSeen, when set, receives the throttled lastSeenAt write
	// (TouchLastSeen) for every resolved active admin.
	lastSeen store.DB
	// touched is called after each lastSeenAt attempt (tests).
	touched func(id string, wrote bool, err error)
}

// NewResolver resolves admins from dir.
func NewResolver(dir Directory) *Resolver { return &Resolver{dir: dir} }

// WithLastSeen makes the resolver record lastSeenAt through db (8F plan §1.6):
// throttled, without updatedAt (ADR-0002 §3.5), best-effort and off the
// request's path. Only once Go is the column's one writer (the 8F-2 cutover).
func (r *Resolver) WithLastSeen(db store.DB) *Resolver {
	c := *r
	c.lastSeen = db
	return &c
}

// touch writes lastSeenAt in the background: the request never waits for it
// and never fails because of it.
func (r *Resolver) touch(ctx context.Context, id string) {
	log := logger.FromContext(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		wrote, err := TouchLastSeen(ctx, r.lastSeen, id, time.Now())
		if err != nil {
			log.Warn("lastSeenAt update failed", slog.String("adminUserId", id), slog.String("err", err.Error()))
		}
		if r.touched != nil {
			r.touched(id, wrote, err)
		}
	}()
}

// Resolve loads the admin and computes its authority, refusing an account
// that is not active with the Express backend's code for it.
func (r *Resolver) Resolve(ctx context.Context, extID string) (*core.Actor, error) {
	rec, err := r.dir.Admin(ctx, extID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotFound
	}
	log := logger.FromContext(ctx).With(slog.String("adminUserId", rec.ID))
	switch rec.Status {
	case StatusActive:
	case "suspended":
		log.Warn("Blocked request — account suspended")
		return nil, ErrSuspended
	case "deactivated":
		log.Warn("Blocked request — account deactivated")
		return nil, ErrDeactivated
	default: // pending, invited, anything unknown
		log.Warn("Blocked request — account not activated", slog.String("status", rec.Status))
		return nil, ErrNotActivated
	}
	// The account may act: record that it was seen (off until the cutover;
	// see WithLastSeen). Express writes it on every request in checkIsActive.
	if r.lastSeen != nil {
		r.touch(ctx, rec.ID)
	}

	scope, invalid := ResolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
	if invalid != "" {
		log.Warn("Admin has no valid scope — failing closed",
			slog.Int("rows", len(rec.Scopes)), slog.String("invalidReason", string(invalid)))
	}
	return &core.Actor{
		ID: rec.ID, Email: rec.Email,
		Authority: &Authority{
			Role:               rec.RoleName,
			Scope:              scope,
			ScopeValid:         invalid == "",
			ScopeInvalidReason: invalid,
			Permissions:        EffectivePermissions(*rec),
			Pool:               ActivePool(rec.RolePool),
			Profile:            rec.Profile,
			Rows:               rec.Scopes,
		},
	}, nil
}
