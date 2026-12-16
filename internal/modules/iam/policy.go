package iam

import (
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// The admin route policies (implemented in internal/realms/admin).

// Permission requires an admin holding key (403 FORBIDDEN otherwise).
func Permission(key PermissionKey) auth.Policy { return admin.AnyPermission(key) }

// AnyPermission requires an admin holding at least one of keys.
func AnyPermission(keys ...PermissionKey) auth.Policy { return admin.AnyPermission(keys...) }

// SelfScoped marks an admin route that acts only on the caller's own data
// (its session, its notifications), so it needs no permission. reason is
// recorded in the route listing; the route test requires one.
func SelfScoped(reason string) auth.Policy { return admin.SelfScoped(reason) }

// IsAdminPolicy reports whether p is Permission, AnyPermission or SelfScoped:
// what every admin route must carry.
func IsAdminPolicy(p auth.Policy) bool { return admin.IsPolicy(p) }

// MerchantNotBanned is the merchant route policy for a principal whose login
// is not banned (403 INVALID_MERCHANT_STATE otherwise, as Express).
func MerchantNotBanned() auth.Policy { return merchant.NotBanned() }
