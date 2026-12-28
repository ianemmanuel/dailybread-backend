package controls

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/availability"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

var (
	errMode      = httpx.Validation(httpx.FieldError{Field: "mode", Message: "must be AUTO, FORCE_OPEN or FORCE_CLOSED"})
	errAutoUntil = httpx.Validation(httpx.FieldError{Field: "until", Message: "AUTO has no end: leave it out"})
	errNoReason  = httpx.Validation(httpx.FieldError{Field: "reason", Message: "say why the outlet is closed"})
	errReason    = httpx.Validation(httpx.FieldError{Field: "reason", Message: "keep it to 200 characters"})
	errOnlyShut  = httpx.Validation(httpx.FieldError{Field: "reason", Message: "only closing an outlet takes a reason"})
	errPast      = httpx.Validation(httpx.FieldError{Field: "until", Message: "must be in the future"})
	errNotActive = httpx.NewError(http.StatusConflict, "OUTLET_NOT_ACTIVE", "This outlet is not active, so it can't be opened or closed by hand.")
	errNoPeriods = httpx.NewError(http.StatusUnprocessableEntity, "OVERRIDE_PERIOD_NOT_AVAILABLE", "Choosing how long isn't available yet. Leave the end out and it lasts until your schedule next opens or closes.")
	errTooLong   = httpx.NewError(http.StatusUnprocessableEntity, "OVERRIDE_TOO_LONG", "That is longer than an outlet can be opened or closed by hand.")
	errNoEnd     = httpx.NewError(http.StatusUnprocessableEntity, "OVERRIDE_NEEDS_SCHEDULE", "This outlet's hours never open or close, so there is nothing for this to last until. Set its opening hours first.")
)

// maxReason bounds why an outlet was closed by hand.
const maxReason = 200

// Availability is what the outlet's open/closed control shows.
type Availability struct {
	trading.View
	// LongestOverrideMinutes bounds a period of the merchant's choosing; null
	// when it cannot choose one.
	LongestOverrideMinutes *int `json:"longestOverrideMinutes"`
}

// AvailabilityOf renders an outlet's control.
func (h *Handlers) AvailabilityOf(o trading.Outlet) Availability {
	v := Availability{View: trading.ViewOf(o)}
	if h.Longest > 0 {
		n := int(h.Longest / time.Minute)
		v.LongestOverrideMinutes = &n
	}
	return v
}

// GetAvailability: GET /api/merchant/v1/outlets/{id}/availability
func (h *Handlers) GetAvailability(w http.ResponseWriter, r *http.Request) error {
	o, err := h.read(r.Context(), h.Store.DB(), access.From(r).MerchantID, r.PathValue("id"), h.now())
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Availability fetched", h.AvailabilityOf(o))
}

// PutAvailability: PUT /api/merchant/v1/outlets/{id}/availability. AUTO follows
// the schedule again. FORCE_OPEN lasts until the next scheduled close and
// FORCE_CLOSED until the next scheduled opening, unless the merchant names an
// end the platform allows. It never changes whether the outlet may operate: one
// that may not stays closed to customers whatever is chosen here. Closing it needs
// a reason (architecture §8.3), which its people and DailyBread see and customers do not.
func (h *Handlers) PutAvailability(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Mode   availability.Mode `json:"mode"`
		Until  *time.Time        `json:"until"`
		Reason string            `json:"reason"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, c, id, now := r.Context(), access.From(r), r.PathValue("id"), h.now().Truncate(time.Millisecond)
	switch b.Mode {
	case availability.Auto:
		if b.Until != nil {
			return errAutoUntil
		}
	case availability.ForceOpen, availability.ForceClosed:
		switch {
		case b.Until == nil:
		case !b.Until.Truncate(time.Millisecond).After(now):
			return errPast
		case h.Longest == 0:
			return errNoPeriods
		case b.Until.After(now.Add(h.Longest)):
			return errTooLong
		}
	default:
		return errMode
	}
	b.Reason = strings.TrimSpace(b.Reason)
	switch {
	case b.Mode != availability.ForceClosed && b.Reason != "":
		return errOnlyShut
	case b.Mode == availability.ForceClosed && b.Reason == "":
		return errNoReason
	case utf8.RuneCountInString(b.Reason) > maxReason:
		return errReason
	}
	var out trading.Outlet
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.ShareMerchant(ctx, c.MerchantID); err != nil {
			return err
		}
		row, err := lock(ctx, tx, c.MerchantID, id)
		if err != nil {
			return err
		}
		if b.Mode != availability.Auto && row.Status != "ACTIVE" {
			return errNotActive
		}
		before, err := h.read(ctx, tx.Tx, c.MerchantID, id, now)
		if err != nil {
			return err
		}
		ended, err := tx.Q.EndOverride(ctx, sqlc.EndOverrideParams{OutletID: id, Now: store.TS(now), MerchantUserID: store.Text(c.MerchantUserID)})
		if err != nil {
			return err
		}
		resumed, err := tx.Q.ClearLegacyPause(ctx, sqlc.ClearLegacyPauseParams{ID: id, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if b.Mode == availability.Auto {
			if before.Mode == availability.Auto && resumed == 0 {
				out = before // it already followed its schedule (a lapsed override may have been put away)
				return nil
			}
		} else {
			ends, boundary := time.Time{}, false
			if b.Until != nil {
				ends = *b.Until
			} else {
				loc, err := schedule.Location(before.Timezone)
				if err != nil {
					return err
				}
				if ends, boundary = availability.Boundary(b.Mode, before.Schedule.Week(), loc, now); !boundary {
					return errNoEnd
				}
				if h.Longest > 0 && ends.After(now.Add(h.Longest)) {
					ends, boundary = now.Add(h.Longest), false
				}
			}
			if err := tx.Q.InsertOverride(ctx, sqlc.InsertOverrideParams{OutletID: id, MerchantID: c.MerchantID, Mode: sqlc.OutletOverrideMode(b.Mode),
				Now: store.TS(now), EndsAt: store.TS(ends), UntilBoundary: boundary, Reason: store.Text(b.Reason), MerchantUserID: store.Text(c.MerchantUserID)}); err != nil {
				return err
			}
		}
		if out, err = h.read(ctx, tx.Tx, c.MerchantID, id, now); err != nil {
			return err
		}
		setting := func(o trading.Outlet) map[string]any {
			s := map[string]any{"mode": o.Mode, "until": trading.Instant(o.ModeUntil), "open": o.Open}
			if o.ModeReason != "" {
				s["reason"] = o.ModeReason
			}
			return s
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.availability_changed", "Outlet", id,
			map[string]any{"before": setting(before), "after": setting(out)},
			map[string]any{"merchantId": c.MerchantID, "endedOverrides": ended, "endedLegacyPause": resumed > 0}, now); err != nil {
			return err
		}
		return announce(ctx, tx, out, "override")
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Availability updated", h.AvailabilityOf(out))
}
