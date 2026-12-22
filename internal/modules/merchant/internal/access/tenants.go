package access

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Tenants implements iam.TenantResolver over MerchantMember (ADR-0002 §2.6:
// memberships change the Merchant module, not IAM).
type Tenants struct {
	Store *store.Store
	Now   func() time.Time
}

func (t *Tenants) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// MerchantsFor answers the person's ACTIVE memberships. A person with none
// who applied for a merchant the Express backend approved, and which has no
// member yet, becomes its MERCHANT_ADMIN first (PLAN G-1(a): approval stays
// in Express until 2.4; the IAM first-request precedent).
func (t *Tenants) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	access, err := t.memberships(ctx, merchantUserID)
	if err != nil || len(access) > 0 {
		return access, err
	}
	reconciled, err := t.reconcile(ctx, merchantUserID)
	if err != nil {
		// The session must still answer: log, and act for nothing this time.
		logger.FromContext(ctx).Error("membership reconciliation failed", "merchantUserId", merchantUserID, "err", err.Error())
		return access, nil
	}
	if !reconciled {
		return access, nil
	}
	return t.memberships(ctx, merchantUserID)
}

func (t *Tenants) memberships(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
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

// reconcile makes the applicant the MERCHANT_ADMIN of each account the
// Express backend approved for it that has no member at all yet. Audited
// as a system action, with its event. A merchant that has had any member,
// even a removed one, is never reconciled again.
func (t *Tenants) reconcile(ctx context.Context, merchantUserID string) (bool, error) {
	ids, err := t.Store.Q.UnreconciledAccountOf(ctx, store.Text(merchantUserID))
	if err != nil || len(ids) == 0 {
		return false, err
	}
	done := false
	now := t.now()
	err = t.Store.Write(ctx, func(tx *store.Tx) error {
		for _, merchantID := range ids {
			if _, err := tx.Q.LockMerchantForMembers(ctx, merchantID); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				return err
			}
			memberID, err := tx.Q.InsertReconciledAdmin(ctx, sqlc.InsertReconciledAdminParams{
				MerchantID: merchantID, MerchantUserID: store.Text(merchantUserID), Now: store.TS(now)})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // reconciled concurrently, or already a member elsewhere
			}
			if err != nil {
				return err
			}
			if err := tx.Audit(ctx, store.System, "merchant_member.reconciled", "MerchantMember", memberID,
				map[string]any{"after": map[string]any{"role": MerchantAdmin, "status": "ACTIVE", "outletScope": "ALL",
					"merchantUserId": merchantUserID}},
				map[string]any{"merchantId": merchantID, "reason": "applicant of an approved application"}, now); err != nil {
				return err
			}
			if err := tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
				events.MemberChanged{MemberID: memberID, MerchantID: merchantID, Action: "reconciled"}); err != nil {
				return err
			}
			done = true
		}
		return nil
	})
	return done, err
}

var _ iam.TenantResolver = (*Tenants)(nil)
