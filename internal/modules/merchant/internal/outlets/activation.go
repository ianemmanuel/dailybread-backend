package outlets

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/subjects"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Activation, PENDING_ACTIVATION → ACTIVE (merchant PLAN 4.5; architecture §6).
// An outlet that needs nobody activates by itself; one that needs a person's
// judgement (a policy asking for it, a flagged outlet, an open suspension, an
// unconfirmed payout account) waits for an admin. Neither passes a blocker, and
// both judge live facts while holding the merchant and then the outlet.

// Activate is an admin's: POST /api/admin/v1/merchants/outlets/{outletId}/activate.
// Refused with 409 OUTLET_NOT_READY and the blockers while any remains. What it
// was decided in spite of is on its audit record.
func (h *Lifecycle) Activate(w http.ResponseWriter, r *http.Request) error {
	a, now := adminOf(r), h.now()
	ctx, id := r.Context(), r.PathValue("outletId")
	var out State
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.ShareOutletMerchant(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		o, err := lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if o.Status != "PENDING_ACTIVATION" {
			return errAlreadyActive
		}
		s, err := h.Readiness.Assess(ctx, tx.Tx, o.ID, now)
		if err != nil {
			return trading.Refusal(ctx, err)
		}
		if blockers := s.Codes(readiness.Blocker); len(blockers) > 0 {
			fe := make([]httpx.FieldError, len(blockers))
			for i, c := range blockers {
				fe[i] = httpx.FieldError{Field: "readiness", Message: c}
			}
			return &httpx.Error{Status: http.StatusConflict, Code: "OUTLET_NOT_READY", Message: "The outlet is not ready to activate", Fields: fe}
		}
		if err := store.Stale(tx.Q.ActivateOutlet(ctx, sqlc.ActivateOutletParams{ID: o.ID, Now: store.TS(now), AdminID: store.Text(a.id)})); err != nil {
			return err
		}
		out, err = h.finish(ctx, tx, a, o, "activated", nil, map[string]any{"automatic": false, "decided": s.Codes(readiness.Review)}, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet activated", out)
}

// Reassess activates one outlet if nothing at all is in the way, as the system.
// It decides from the database, whatever caused it to be asked: an event is a
// reason to look, never permission. Asking again changes nothing.
func (h *Lifecycle) Reassess(ctx context.Context, tx *store.Tx, id string, now time.Time) (bool, error) {
	if err := subjects.LockOutlet(ctx, tx.Tx, id); errors.Is(err, subjects.ErrOutletNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	s, err := h.Readiness.Assess(ctx, tx.Tx, id, now)
	if errors.Is(err, readiness.ErrNoOutlet) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.Outlet.Status != "PENDING_ACTIVATION" || !s.Automatic() {
		return false, nil
	}
	if err := store.Stale(tx.Q.ActivateOutlet(ctx, sqlc.ActivateOutletParams{ID: id, Now: store.TS(now)})); err != nil {
		return false, err
	}
	if err := tx.Audit(ctx, store.System, "outlet.activated", "Outlet", id, change("PENDING_ACTIVATION", "ACTIVE"), map[string]any{"automatic": true}, now); err != nil {
		return false, err
	}
	return true, tx.Enqueue(ctx, events.TopicOutletChanged, id, events.OutletChanged{OutletID: id, MerchantID: s.Outlet.MerchantID, Action: "activated"})
}

// OnOutlet is the handler of the outlet topics: something about it changed, so
// a waiting outlet is looked at now instead of within the minute.
func (h *Lifecycle) OnOutlet(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
	var p events.OutletChanged // or AvailabilityChanged, which has no action
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return err
	}
	if err := h.shown(ctx, tx, p.MerchantID, p.Action); err != nil {
		return err
	}
	return h.look(ctx, tx, []string{p.OutletID})
}

// OnMerchant is the handler of the merchant topic, for its waiting outlets.
func (h *Lifecycle) OnMerchant(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
	var p events.MerchantChanged
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return err
	}
	if err := h.shown(ctx, tx, p.MerchantID, p.Action); err != nil {
		return err
	}
	ids, err := sqlc.New(tx).PendingOutletsOfMerchant(ctx, p.MerchantID)
	if err != nil {
		return err
	}
	return h.look(ctx, tx, ids)
}

// visible are the actions, on a merchant or an outlet, that change whether
// customers may be shown it. Its own edits are not told: the customer app reads
// again within a minute.
var visible = []string{"suspended", "reinstated", "suspension_expired", "banned", "unpublished", "profile_moderated", "moderated", "decommissioned", "activated"}

func (h *Lifecycle) shown(ctx context.Context, tx pgx.Tx, merchantID, action string) error {
	if h.Storefront == nil || !slices.Contains(visible, action) {
		return nil
	}
	return h.Storefront.PurgeStorefront(ctx, tx, merchantID)
}

// look reassesses inside the delivery's transaction. A fact nobody can answer
// now is no failed delivery: the reconciler asks again.
func (h *Lifecycle) look(ctx context.Context, tx pgx.Tx, ids []string) error {
	for _, id := range ids {
		status, err := sqlc.New(tx).OutletStatusOf(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "PENDING_ACTIVATION") {
			continue // most deliveries: nothing to lock
		}
		if err != nil {
			return err
		}
		// A savepoint, so that a question that failed leaves the delivery usable.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = h.Reassess(ctx, store.Join(sp), id, h.now()); err != nil {
			slog.WarnContext(ctx, "outlet not reassessed; the reconciler will", slog.String("outletId", id), slog.Any("err", err))
			if err := sp.Rollback(ctx); err != nil {
				return err
			}
			continue
		}
		if err := sp.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

// ActivationJob is the reconciler's advisory lock key.
const ActivationJob = "job:merchant-activation"

const pendingPage = 100

// Reconcile reassesses every waiting outlet: the guarantee that a ready one
// activates, whatever event was lost or belongs to a module that sends none (a
// document approved, a payout account verified, a dish listed, a zone opened, a
// policy loosened). Each outlet is its own transaction, so one that fails is
// logged and holds up no other; the job lock in each lets one process at a time
// through. It returns how many it activated.
func (h *Lifecycle) Reconcile(ctx context.Context, log *slog.Logger) (int, error) {
	n, after := 0, ""
	var failed error
	for {
		ids, err := h.Store.Q.PendingOutletPage(ctx, sqlc.PendingOutletPageParams{AfterID: after, PageSize: pendingPage})
		if err != nil {
			return n, err
		}
		for _, id := range ids {
			after = id
			busy, activated := false, false
			err := h.Store.Write(ctx, func(tx *store.Tx) error {
				ok, err := tx.Q.TryJobLock(ctx, ActivationJob)
				if err != nil || !ok {
					busy = !ok
					return err
				}
				activated, err = h.Reassess(ctx, tx, id, h.now())
				return err
			})
			switch {
			case ctx.Err() != nil:
				return n, ctx.Err()
			case err != nil:
				failed = err
				log.Error("outlet activation failed", slog.String("outletId", id), slog.Any("err", err))
			case busy:
				return n, nil // another process is at it
			case activated:
				n++
			}
		}
		if len(ids) < pendingPage {
			return n, failed
		}
	}
}

// RunActivation reconciles now and then every interval, until ctx ends.
func (h *Lifecycle) RunActivation(ctx context.Context, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := h.Reconcile(ctx, log); err != nil && ctx.Err() == nil {
			log.Error("outlet activation reconciler failed", slog.Any("err", err))
		} else if n > 0 {
			log.Info("outlets activated", slog.Int("count", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
