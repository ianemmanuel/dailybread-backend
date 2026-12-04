package iam

import (
	"net/http"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// Policy tags. The route test in internal/app requires one of them on every
// admin route (the Express route-manifest rule).
const (
	tagPermission = "permission:"
	tagSelfScoped = "self-scoped:"
)

// Permission requires an admin holding key (403 FORBIDDEN otherwise).
func Permission(key domain.PermissionKey) auth.Policy { return AnyPermission(key) }

// AnyPermission requires an admin holding at least one of keys.
func AnyPermission(keys ...PermissionKey) auth.Policy {
	if len(keys) == 0 {
		panic("iam: AnyPermission needs at least one key")
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = string(k)
	}
	return auth.Gated(tagPermission+strings.Join(names, "|"), func(r *http.Request) error {
		a, ok := domain.ActorFrom(r.Context())
		if !ok || a.Admin == nil || !a.Admin.Permissions.HasAny(keys...) {
			return domain.ErrForbidden
		}
		return nil
	})
}

// SelfScoped marks an admin route that acts only on the caller's own data
// (its session, its notifications), so it needs no permission. reason is
// recorded in the route listing; the route test requires one.
func SelfScoped(reason string) auth.Policy {
	if strings.TrimSpace(reason) == "" {
		panic("iam: SelfScoped needs a reason")
	}
	return auth.Gated(tagSelfScoped+reason, func(r *http.Request) error {
		if a, ok := domain.ActorFrom(r.Context()); !ok || a.Admin == nil {
			return domain.ErrForbidden
		}
		return nil
	})
}

// IsAdminPolicy reports whether p is Permission, AnyPermission or SelfScoped:
// what every admin route must carry.
func IsAdminPolicy(p auth.Policy) bool {
	return strings.HasPrefix(p.Tag(), tagPermission) || strings.HasPrefix(p.Tag(), tagSelfScoped)
}
