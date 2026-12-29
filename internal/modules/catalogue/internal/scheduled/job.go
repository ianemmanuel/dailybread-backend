package scheduled

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Job is the advisory-lock key of the run: one process at a time.
const Job = "job:catalogue-scheduled-changes"

// Run makes every change that is due, soonest first, each in a transaction of
// its own: one that cannot be made takes no other with it. One that is late,
// because nothing ran, is made as soon as something does.
//
// One that changes nothing, since it is so already, is said to have had no effect.
// A change the catalogue refuses has failed: that is recorded, and the merchant
// told. Anything else (a lost connection) leaves it waiting for the next run.
func (h *Handlers) Run(ctx context.Context) (made, failed int, err error) {
	left := []string{}
	for ctx.Err() == nil {
		id, end := "", ""
		e := h.Store.Write(ctx, func(tx *store.Tx) error {
			ok, err := tx.Q.TryJobLock(ctx, Job)
			if err != nil || !ok {
				return err
			}
			due, err := tx.Q.NextDue(ctx, sqlc.NextDueParams{Now: store.TS(h.Now()), Skip: left})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			id = due.ID
			end, err = h.one(ctx, tx, due)
			return err
		})
		switch {
		case e != nil:
			err = errors.Join(err, e)
			if id == "" {
				return made, failed, err
			}
		case id == "":
			return made, failed, err
		case end == "APPLIED":
			made++
		case end == "FAILED":
			failed++
		}
		left = append(left, id)
	}
	return made, failed, err
}

// one makes a due change under its merchant's lock, and says how it ended; ""
// when somebody ended it first.
func (h *Handlers) one(ctx context.Context, tx *store.Tx, due sqlc.NextDueRow) (string, error) {
	if err := tx.Q.LockMerchant(ctx, due.MerchantId); err != nil {
		return "", err
	}
	x, err := tx.Q.ScheduledForUpdate(ctx, sqlc.ScheduledForUpdateParams{ID: due.ID, MerchantID: due.MerchantId})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && x.Status != "PENDING") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// It is the change of whoever scheduled it.
	c := &core.Change{Tx: tx, MerchantID: due.MerchantId, By: store.MerchantUser(x.CreatedByMerchantUserId.String), Now: h.Now(), Scheduled: x.ID}
	active, err := h.Merchants.Active(ctx, tx.Tx, due.MerchantId)
	if err != nil {
		return "", err
	}
	if !active {
		err = errInactive
	} else {
		err = tx.Try(ctx, func(part *store.Tx) error {
			whole := *c
			whole.Tx = part
			return h.make(ctx, &whole, x)
		})
	}
	var refused *httpx.Error
	switch {
	case errors.Is(err, core.ErrSame):
		if err := tx.Q.EndScheduled(ctx, sqlc.EndScheduledParams{ID: x.ID, Status: noEffect, Now: store.TS(c.Now)}); err != nil {
			return "", err
		}
		return noEffect, c.Log(ctx, "scheduled_change.no_effect", "CatalogueScheduledChange", x.ID,
			map[string]any{"before": map[string]any{"status": x.Status}, "after": map[string]any{"status": noEffect}}, nil)
	case err == nil:
		return "APPLIED", tx.Q.EndScheduled(ctx, sqlc.EndScheduledParams{ID: x.ID, Status: "APPLIED", Now: store.TS(c.Now)})
	case errors.As(err, &refused) && refused.Status < http.StatusInternalServerError:
		return "FAILED", h.fail(ctx, c, x, refused)
	}
	return "", err
}

func (h *Handlers) fail(ctx context.Context, c *core.Change, x sqlc.CatalogueScheduledChange, why *httpx.Error) error {
	message := why.Message
	for _, f := range why.Fields {
		message += " " + f.Message
	}
	if err := c.Q.EndScheduled(ctx, sqlc.EndScheduledParams{ID: x.ID, Status: "FAILED", FailureCode: store.Text(why.Code), FailureMessage: store.Text(message), Now: store.TS(c.Now)}); err != nil {
		return err
	}
	rows, err := c.Q.ScheduledChanges(ctx, sqlc.ScheduledChangesParams{ID: x.ID, PageSize: 1})
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		meta := []byte(`{"scheduledChangeId":"` + x.ID + `"}`)
		if err := c.Q.InsertMerchantNotification(ctx, sqlc.InsertMerchantNotificationParams{MerchantID: c.MerchantID, Type: "CATALOGUE_CHANGE_FAILED",
			Title: "A scheduled change didn't happen", Message: about(rows[0]) + " " + message, Metadata: meta, CreatedAt: store.TS(c.Now)}); err != nil {
			return err
		}
	}
	return c.Log(ctx, "scheduled_change.failed", "CatalogueScheduledChange", x.ID,
		map[string]any{"before": map[string]any{"status": x.Status}, "after": map[string]any{"status": "FAILED", "code": why.Code, "message": message}}, nil)
}

// about says what was to happen, and when, as the merchant scheduled it.
func about(r sqlc.ScheduledChangesRow) string {
	p := core.PendingOf(r.CatalogueScheduledChange)
	at := " set for " + strings.Replace(p.LocalTime, "T", " ", 1) + " (" + p.Timezone + ") was not made."
	switch p.Kind {
	case publish:
		return "Publishing the menu \"" + r.MenuName + "\"" + at
	case retire:
		return "Retiring the menu \"" + r.MenuName + "\"" + at
	case itemPrice:
		return "The new price of \"" + r.ItemName + "\"" + at
	}
	return "The new price of \"" + r.ItemName + "\" at " + r.OutletName + at
}

// Every runs what is due every interval until ctx ends.
func (h *Handlers) Every(ctx context.Context, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		made, failed, err := h.Run(ctx)
		if err != nil && ctx.Err() == nil {
			log.Error("scheduled catalogue changes failed to run", slog.Any("err", err))
		}
		if made+failed > 0 {
			log.Info("scheduled catalogue changes made", slog.Int("made", made), slog.Int("failed", failed))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
