// Package admintest puts a resolved admin actor in a context, for handler tests
// of other modules (kept apart from iamtest, which IAM's own core tests import).
package admintest

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// WithAdmin returns ctx carrying a resolved admin actor with the given id and
// scope (valid), as the admin Resolver leaves it: for handler tests of other
// modules that run behind iam.Permission without a token. Permissions are
// not set; the policy is not under test there.
func WithAdmin(ctx context.Context, adminID string, scope admin.Scope) context.Context {
	return core.WithActor(ctx, &core.Actor{
		Realm: auth.Admin, ID: adminID,
		Authority: &admin.Authority{Scope: scope, ScopeValid: true},
	})
}

// WithAdminPermissions is WithAdmin with an exact permission set, for
// handlers that read the admin's permissions to shape a response.
func WithAdminPermissions(ctx context.Context, adminID string, scope admin.Scope, keys ...admin.PermissionKey) context.Context {
	return core.WithActor(ctx, &core.Actor{
		Realm: auth.Admin, ID: adminID,
		Authority: &admin.Authority{Scope: scope, ScopeValid: true, Permissions: admin.PermissionSetOf(keys...)},
	})
}

// PermissionSet is a set holding exactly keys.
func PermissionSet(keys ...admin.PermissionKey) admin.PermissionSet {
	return admin.PermissionSetOf(keys...)
}
