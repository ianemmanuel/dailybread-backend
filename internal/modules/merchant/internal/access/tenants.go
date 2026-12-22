package access

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// Tenants implements iam.TenantResolver over MerchantMember (ADR-0002 §2.6:
// memberships change the Merchant module, not IAM).
type Tenants struct {
	Store *store.Store
}

// MerchantsFor answers the person's ACTIVE memberships. The applicant's own is
// created by the approval of their application, in its transaction.
func (t *Tenants) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	rows, err := t.Store.Q.ActiveMembershipsOf(ctx, store.Text(merchantUserID))
	if err != nil {
		return nil, err
	}
	out := make([]iam.MerchantAccess, 0, len(rows))
	var restricted []string
	for _, r := range rows {
		a := iam.MerchantAccess{MerchantID: r.MerchantId, Role: Role(r.Role),
			Outlets: iam.OutletScope{All: r.OutletScope == sqlc.OutletScopeTypeALL}}
		if !a.Outlets.All {
			restricted = append(restricted, r.ID)
			a.Outlets.IDs = []string{}
		}
		out = append(out, a)
	}
	if len(restricted) == 0 {
		return out, nil
	}
	links, err := t.Store.Q.MemberOutletIDs(ctx, restricted)
	if err != nil {
		return nil, err
	}
	byMember := map[string][]string{}
	for _, l := range links {
		byMember[l.MemberId] = append(byMember[l.MemberId], l.OutletId)
	}
	for i, r := range rows {
		if r.OutletScope != sqlc.OutletScopeTypeALL {
			out[i].Outlets.IDs = append(out[i].Outlets.IDs, byMember[r.ID]...)
		}
	}
	return out, nil
}

var _ iam.TenantResolver = (*Tenants)(nil)
