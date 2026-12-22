// Package merchanttest puts a resolved merchant actor in a context, for
// handler tests of other modules (as admintest does for admins).
package merchanttest

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// WithMerchant returns ctx carrying a resolved merchant principal acting for
// merchantID as its MERCHANT_ADMIN over all its outlets ("" = no merchant
// yet), as the merchant Resolver leaves it.
func WithMerchant(ctx context.Context, merchantUserID, merchantID string) context.Context {
	id := &merchant.Identity{}
	if merchantID != "" {
		id.Access = []merchant.Access{{MerchantID: merchantID, Role: merchant.RoleMerchantAdmin, Outlets: merchant.OutletScope{All: true}}}
	}
	return core.WithActor(ctx, &core.Actor{Realm: auth.Merchant, ID: merchantUserID, Authority: id})
}

// WithBannedMerchant is a banned principal: it resolves, and acts for nobody.
func WithBannedMerchant(ctx context.Context, merchantUserID string) context.Context {
	return core.WithActor(ctx, &core.Actor{Realm: auth.Merchant, ID: merchantUserID, Authority: &merchant.Identity{Banned: true}})
}

// WithMember is a principal acting for merchantID with role over outlets
// (nil = every outlet).
func WithMember(ctx context.Context, merchantUserID, merchantID string, role merchant.Role, outlets []string) context.Context {
	scope := merchant.OutletScope{All: outlets == nil, IDs: outlets}
	id := &merchant.Identity{Access: []merchant.Access{{MerchantID: merchantID, Role: role, Outlets: scope}}}
	return core.WithActor(ctx, &core.Actor{Realm: auth.Merchant, ID: merchantUserID, Authority: id})
}
