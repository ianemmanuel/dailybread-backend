// Package suspensions keeps the suspension records whose source is COMPLIANCE
// (merchant PLAN Part 3). Compliance decides, and asks for them in its own
// transaction; the records, and the statuses derived from them, are Merchant
// Management's. A COMPLIANCE record and a PLATFORM one never touch each other.
package suspensions

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

const source = sqlc.SuspensionSourceCOMPLIANCE

// Apply opens the COMPLIANCE suspension of a merchant or an outlet, in the
// caller's transaction. It answers whether anything changed: one already open
// stays as it is. A banned merchant or a decommissioned outlet has nothing to
// suspend.
func Apply(ctx context.Context, tx store.PgTx, kind, id, reason string, by store.Actor, now time.Time) (bool, error) {
	t := store.Join(tx)
	if kind == review.KindOutlet {
		return suspendOutlet(ctx, t, id, reason, by, now)
	}
	acc, err := t.Q.AccountForAdminUpdate(ctx, id)
	if err != nil || acc.Status == "BANNED" {
		return false, err
	}
	open, err := t.Q.OpenMerchantSuspensions(ctx, id)
	if err != nil {
		return false, err
	}
	for _, s := range open {
		if s.Source == string(source) {
			return false, nil
		}
	}
	sid, err := t.Q.InsertMerchantSuspension(ctx, sqlc.InsertMerchantSuspensionParams{MerchantID: id, Source: source, Reason: reason, Now: store.TS(now), AdminID: store.Text(by.AdminID)})
	if err != nil {
		return false, err
	}
	return true, merchantChanged(ctx, t, acc, "suspended", by, map[string]any{"reason": reason, "suspensionId": sid, "source": string(source)}, now)
}

// Lift lifts the open COMPLIANCE suspension, and only that one: the subject
// stays suspended while the platform's stands.
func Lift(ctx context.Context, tx store.PgTx, kind, id, reason string, by store.Actor, now time.Time) (bool, error) {
	t := store.Join(tx)
	if kind == review.KindOutlet {
		return liftOutlet(ctx, t, id, reason, by, now)
	}
	acc, err := t.Q.AccountForAdminUpdate(ctx, id)
	if err != nil {
		return false, err
	}
	open, err := t.Q.OpenMerchantSuspensions(ctx, id)
	if err != nil {
		return false, err
	}
	for _, s := range open {
		if s.Source != string(source) {
			continue
		}
		if _, err := t.Q.LiftMerchantSuspension(ctx, sqlc.LiftMerchantSuspensionParams{ID: s.ID, Now: store.TS(now), AdminID: store.Text(by.AdminID), LiftReason: store.Text(reason)}); err != nil {
			return false, err
		}
		return true, merchantChanged(ctx, t, acc, "reinstated", by, map[string]any{"reason": reason, "suspensionId": s.ID, "source": string(source),
			"platformSuspensionOpen": len(open) > 1}, now)
	}
	return false, nil
}

func merchantChanged(ctx context.Context, t *store.Tx, acc sqlc.AccountForAdminUpdateRow, action string, by store.Actor, meta map[string]any, now time.Time) error {
	if _, err := t.Q.RecomputeMerchantStatus(ctx, sqlc.RecomputeMerchantStatusParams{ID: acc.ID, Now: store.TS(now)}); err != nil {
		return err
	}
	status, err := t.Q.MerchantStatusOf(ctx, acc.ID)
	if err != nil {
		return err
	}
	if err := t.Audit(ctx, by, "merchant_account."+action, "MerchantAccount", acc.ID, map[string]any{"before": map[string]any{"status": acc.Status}, "after": map[string]any{"status": status}}, meta, now); err != nil {
		return err
	}
	return t.Enqueue(ctx, events.TopicMerchantChanged, acc.ID, events.MerchantChanged{MerchantID: acc.ID, CountryID: acc.CountryId, Action: action})
}

func suspendOutlet(ctx context.Context, t *store.Tx, id, reason string, by store.Actor, now time.Time) (bool, error) {
	o, err := t.Q.OutletForAdminUpdate(ctx, id)
	if err != nil || o.Status == "DECOMMISSIONED" {
		return false, err
	}
	open, err := t.Q.OpenOutletSuspensions(ctx, id)
	if err != nil {
		return false, err
	}
	for _, s := range open {
		if s.Source == string(source) {
			return false, nil
		}
	}
	sid, err := t.Q.InsertOutletSuspension(ctx, sqlc.InsertOutletSuspensionParams{OutletID: id, MerchantID: o.MerchantId, Source: source, Reason: reason, Now: store.TS(now), AdminID: store.Text(by.AdminID)})
	if err != nil {
		return false, err
	}
	return true, outletChanged(ctx, t, o, "suspended", by, map[string]any{"reason": reason, "suspensionId": sid, "source": string(source)}, now)
}

func liftOutlet(ctx context.Context, t *store.Tx, id, reason string, by store.Actor, now time.Time) (bool, error) {
	o, err := t.Q.OutletForAdminUpdate(ctx, id)
	if err != nil {
		return false, err
	}
	open, err := t.Q.OpenOutletSuspensions(ctx, id)
	if err != nil {
		return false, err
	}
	for _, s := range open {
		if s.Source != string(source) {
			continue
		}
		if _, err := t.Q.LiftOutletSuspension(ctx, sqlc.LiftOutletSuspensionParams{ID: s.ID, Now: store.TS(now), AdminID: store.Text(by.AdminID), LiftReason: store.Text(reason)}); err != nil {
			return false, err
		}
		return true, outletChanged(ctx, t, o, "reinstated", by, map[string]any{"reason": reason, "suspensionId": s.ID, "source": string(source), "platformSuspensionOpen": len(open) > 1}, now)
	}
	return false, nil
}

func outletChanged(ctx context.Context, t *store.Tx, o sqlc.OutletForAdminUpdateRow, action string, by store.Actor, meta map[string]any, now time.Time) error {
	if _, err := t.Q.RecomputeOutletStatus(ctx, sqlc.RecomputeOutletStatusParams{ID: o.ID, Now: store.TS(now)}); err != nil {
		return err
	}
	st, err := t.Q.OutletForAdminUpdate(ctx, o.ID)
	if err != nil {
		return err
	}
	if err := t.Audit(ctx, by, "outlet."+action, "Outlet", o.ID, map[string]any{"before": map[string]any{"status": o.Status}, "after": map[string]any{"status": st.Status}}, meta, now); err != nil {
		return err
	}
	return t.Enqueue(ctx, events.TopicOutletChanged, o.ID, events.OutletChanged{OutletID: o.ID, MerchantID: o.MerchantId, Action: action})
}
