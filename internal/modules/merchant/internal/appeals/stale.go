package appeals

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

// The sweep of unclaimed appeals, moved from the Express backend's
// merchant-ops-notifications job with its two thresholds unchanged.
const (
	// StaleJob is its advisory-lock key.
	StaleJob         = "job:merchant-appeal-stale"
	staleNotifyAfter = 24 * time.Hour
	staleEscalate    = 5 * 24 * time.Hour
	staleReason      = "Auto-escalated — no action taken within 5 days"
	// systemAdminID is the seeded system admin (IAM's catalog).
	systemAdminID = "00000000-0000-0000-0000-000000000001"
)

// SweepStale alerts once about each appeal unclaimed for a day, and moves
// those unclaimed for five to the escalation pool, in countries that are live.
func SweepStale(ctx context.Context, st *store.Store, now time.Time) (notified, escalations int, err error) {
	err = st.Write(ctx, func(tx *store.Tx) error {
		ok, err := tx.Q.TryJobLock(ctx, StaleJob)
		if err != nil || !ok {
			return err
		}
		rows, err := tx.Q.StaleAppeals(ctx, sqlc.StaleAppealsParams{Before: store.TS(now.Add(-staleNotifyAfter)), EscalateBefore: store.TS(now.Add(-staleEscalate))})
		if err != nil {
			return err
		}
		for _, x := range rows {
			if !x.StaleNotifiedAt.Valid {
				if err := tx.Q.MarkAppealStale(ctx, sqlc.MarkAppealStaleParams{ID: x.ID, Now: store.TS(now)}); err != nil {
					return err
				}
				if err := tx.Enqueue(ctx, events.TopicAppealNotice, x.ID, events.AppealNotice{AppealID: x.ID, Event: "stale_unclaimed",
					CountryID: x.CountryId, SubjectName: x.SubjectName}); err != nil {
					return err
				}
				notified++
			}
			if x.CreatedAt.Time.Before(now.Add(-staleEscalate)) {
				p, err := tx.Q.AppealForUpdate(ctx, x.ID)
				if err != nil {
					return err
				}
				if err := escalate(ctx, tx, p, store.System, systemAdminID, staleReason, x.CountryId, x.SubjectName, now); err != nil {
					return err
				}
				escalations++
			}
		}
		return nil
	})
	return notified, escalations, err
}

// RunStale runs SweepStale every interval until ctx ends.
func RunStale(ctx context.Context, st *store.Store, now func() time.Time, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, e, err := SweepStale(ctx, st, now()); err != nil && ctx.Err() == nil {
			log.Error("stale appeal sweep failed", slog.Any("err", err))
		} else if n+e > 0 {
			log.Info("stale appeals swept", slog.Int("notified", n), slog.Int("escalated", e))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
