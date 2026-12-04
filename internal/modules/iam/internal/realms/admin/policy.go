package admin

import (
	"net/http"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// Policy tags. The route test in internal/app requires one of them on every
// admin route (the Express route-manifest rule).
const (
	tagPermission = "permission:"
	tagSelfScoped = "self-scoped:"
)

// AnyPermission requires an admin holding at least one of keys (403 FORBIDDEN otherwise).
func AnyPermission(keys ...PermissionKey) auth.Policy {
	if len(keys) == 0 {
		panic("iam: AnyPermission needs at least one key")
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = string(k)
	}
	return auth.Gated(tagPermission+strings.Join(names, "|"), func(r *http.Request) error {
		a, _ := core.ActorFrom(r.Context())
		if au, ok := Of(a); !ok || !au.Permissions.HasAny(keys...) {
			return ErrForbidden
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
		a, _ := core.ActorFrom(r.Context())
		if _, ok := Of(a); !ok {
			return ErrForbidden
		}
		return nil
	})
}

// IsPolicy reports whether p is AnyPermission (or Permission) or SelfScoped:
// what every admin route must carry.
func IsPolicy(p auth.Policy) bool {
	return strings.HasPrefix(p.Tag(), tagPermission) || strings.HasPrefix(p.Tag(), tagSelfScoped)
}
