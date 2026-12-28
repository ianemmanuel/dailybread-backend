// Package controls is the merchant's say in when its outlets trade (merchant
// PLAN 4.6, 4.7): weekly hours, a default week outlets may choose to follow,
// and the override of an outlet's schedule. What they add up to is package
// availability's; whether the outlet may trade at all is package trading's, and
// nothing here changes it.
//
// Lock order: the merchant, then its outlets by id.
package controls

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/availability"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

var (
	errNotFound   = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
	errClosedDown = httpx.NewError(http.StatusForbidden, "OUTLET_DECOMMISSIONED", "This outlet has been decommissioned")
	errNoDefault  = httpx.NewError(http.StatusConflict, "NO_DEFAULT_SCHEDULE", "Set your business hours first, then this outlet can follow them.")
	errOneOf      = httpx.Validation(httpx.FieldError{Field: "hours", Message: "send either hours or inherit: true"})
)

func badHours(message string) error {
	return httpx.NewError(http.StatusBadRequest, "INVALID_OPERATING_HOURS", message)
}

// Handlers serve the merchant's hours and availability routes.
type Handlers struct {
	Store   *store.Store
	Trading *trading.Service
	// Longest is the platform's maximum for an override (merchant PLAN I-8). 0:
	// none has been decided, so an override runs to the schedule's next boundary
	// and a period of the merchant's own choosing is refused.
	Longest time.Duration
	Now     func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// title is a day as a merchant reads it: Monday.
func title(day string) string { return day[:1] + strings.ToLower(day[1:]) }

// clean checks a submitted week and orders it, Monday first. A closing time at
// or before the opening is the next day's (a kitchen closing at 02:00); equal
// times describe a day open for no time at all, which is what closed is for.
func clean(in []availability.Day) ([]availability.Day, error) {
	if len(in) == 0 {
		return nil, badHours("Provide at least one day.")
	}
	if len(in) > len(schedule.Days) {
		return nil, badHours("A week has seven days — send at most one entry per day.")
	}
	seen, out := map[string]bool{}, make([]availability.Day, 0, len(in))
	for _, d := range in {
		if !slices.Contains(schedule.Days, d.DayOfWeek) {
			return nil, badHours(`"` + d.DayOfWeek + `" is not a day of the week.`)
		}
		if seen[d.DayOfWeek] {
			return nil, badHours(title(d.DayOfWeek) + " appears more than once.")
		}
		seen[d.DayOfWeek] = true
		if d.IsClosed { // its times are never used, so a stale one is no error
			d.OpenTime, d.CloseTime = "00:00", "00:00"
			out = append(out, d)
			continue
		}
		for _, t := range []struct{ name, value string }{{"opening", d.OpenTime}, {"closing", d.CloseTime}} {
			if !schedule.IsTime(t.value) {
				return nil, badHours(title(d.DayOfWeek) + " needs a valid " + t.name + " time in HH:mm format.")
			}
		}
		if d.OpenTime == d.CloseTime {
			return nil, badHours(title(d.DayOfWeek) + " opens and closes at the same time. Mark it closed instead.")
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b availability.Day) int {
		return slices.Index(schedule.Days, a.DayOfWeek) - slices.Index(schedule.Days, b.DayOfWeek)
	})
	return out, nil
}

// columns are a week as the insert takes it.
func columns(days []availability.Day) (day, open, shut []string, closed []bool) {
	for _, d := range days {
		day, open, shut, closed = append(day, d.DayOfWeek), append(open, d.OpenTime), append(shut, d.CloseTime), append(closed, d.IsClosed)
	}
	return
}

// Hours is an outlet's schedule on the wire.
type Hours struct {
	Inherits bool `json:"inherits"`
	// Hours is the week in force: the outlet's own, or its merchant's default.
	Hours        []availability.Day `json:"hours"`
	OwnHours     []availability.Day `json:"ownHours"`
	DefaultHours []availability.Day `json:"defaultHours"`
	Timezone     string             `json:"timezone"`
}

// HoursOf renders an outlet's schedule.
func HoursOf(o trading.Outlet) Hours {
	return Hours{Inherits: o.Schedule.Inherits, Hours: o.Schedule.Days(), OwnHours: o.Schedule.Own, DefaultHours: o.Schedule.Default, Timezone: o.Timezone}
}

// read is one of the merchant's outlets; another merchant's is not there.
func (h *Handlers) read(ctx context.Context, db store.DB, merchantID, id string, now time.Time) (trading.Outlet, error) {
	o, ok, err := h.Trading.Outlet(ctx, db, id, now)
	if err != nil {
		return o, trading.Refusal(ctx, err)
	}
	if !ok || o.MerchantID != merchantID {
		return trading.Outlet{}, errNotFound
	}
	return o, nil
}

// lock takes an outlet that is still in business, for a change.
func lock(ctx context.Context, tx *store.Tx, merchantID, id string) (sqlc.OutletForAvailabilityRow, error) {
	o, err := tx.Q.OutletForAvailability(ctx, sqlc.OutletForAvailabilityParams{OutletID: id, MerchantID: merchantID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return o, errNotFound
	case err == nil && o.Status == "DECOMMISSIONED":
		return o, errClosedDown
	}
	return o, err
}

// GetHours: GET /api/merchant/v1/outlets/{id}/operating-hours
func (h *Handlers) GetHours(w http.ResponseWriter, r *http.Request) error {
	o, err := h.read(r.Context(), h.Store.DB(), access.From(r).MerchantID, r.PathValue("id"), h.now())
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Operating hours fetched", HoursOf(o))
}

// PutHours: PUT /api/merchant/v1/outlets/{id}/operating-hours. Either a week of
// the outlet's own, or inherit: true to follow the merchant's default; its own
// is kept meanwhile. The week it had stays as history.
func (h *Handlers) PutHours(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Hours   []availability.Day `json:"hours"`
		Inherit bool               `json:"inherit"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Inherit && b.Hours != nil {
		return errOneOf
	}
	var days []availability.Day
	if !b.Inherit {
		var err error
		if days, err = clean(b.Hours); err != nil {
			return err
		}
	}
	ctx, c, id, now := r.Context(), access.From(r), r.PathValue("id"), h.now()
	var out trading.Outlet
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		// The default week cannot change, or go, while the outlet decides.
		if _, err := tx.Q.LockMerchantSchedule(ctx, c.MerchantID); err != nil {
			return err
		}
		if _, err := lock(ctx, tx, c.MerchantID, id); err != nil {
			return err
		}
		before, err := h.read(ctx, tx.Tx, c.MerchantID, id, now)
		if err != nil {
			return err
		}
		out = before
		was := before.Schedule
		if b.Inherit {
			if len(was.Default) == 0 {
				return errNoDefault
			}
			if was.Inherits {
				return nil
			}
		} else {
			if !was.Inherits && reflect.DeepEqual(was.Own, days) {
				return nil
			}
			if _, err := tx.Q.EndOutletDays(ctx, sqlc.EndOutletDaysParams{OutletID: id, Now: store.TS(now)}); err != nil {
				return err
			}
			p := sqlc.InsertOutletDaysParams{OutletID: id, Now: store.TS(now)}
			p.Days, p.Opens, p.Closes, p.Closed = columns(days)
			if err := tx.Q.InsertOutletDays(ctx, p); err != nil {
				return err
			}
		}
		if _, err := tx.Q.SetOutletInheritsHours(ctx, sqlc.SetOutletInheritsHoursParams{ID: id, Inherits: b.Inherit, Now: store.TS(now)}); err != nil {
			return err
		}
		if out, err = h.rescheduled(ctx, tx, c.MerchantID, id, "hours", now); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet.hours_changed", "Outlet", id,
			map[string]any{"before": map[string]any{"inherits": was.Inherits, "hours": was.Days()}, "after": map[string]any{"inherits": out.Schedule.Inherits, "hours": out.Schedule.Days()}},
			map[string]any{"merchantId": c.MerchantID}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Operating hours updated successfully", HoursOf(out))
}

// rescheduled follows a changed week: an override that runs to the schedule's
// next boundary now runs to the new one, and the change is announced.
func (h *Handlers) rescheduled(ctx context.Context, tx *store.Tx, merchantID, id, cause string, now time.Time) (trading.Outlet, error) {
	o, err := h.read(ctx, tx.Tx, merchantID, id, now)
	if err != nil {
		return o, err
	}
	if o.Mode != availability.Auto && o.Override.UntilBoundary {
		loc, err := schedule.Location(o.Timezone)
		if err != nil {
			return o, err
		}
		// A week without a boundary leaves the end that was already promised.
		if ends, ok := availability.Boundary(o.Mode, o.Schedule.Week(), loc, now); ok {
			if h.Longest > 0 && ends.After(o.Override.StartsAt.Add(h.Longest)) {
				ends = o.Override.StartsAt.Add(h.Longest)
			}
			if ends.After(now) {
				if _, err := tx.Q.MoveOverrideEnd(ctx, sqlc.MoveOverrideEndParams{OutletID: id, EndsAt: store.TS(ends), Now: store.TS(now)}); err != nil {
					return o, err
				}
				if o, err = h.read(ctx, tx.Tx, merchantID, id, now); err != nil {
					return o, err
				}
			}
		}
	}
	return o, announce(ctx, tx, o, cause)
}

func announce(ctx context.Context, tx *store.Tx, o trading.Outlet, cause string) error {
	return tx.Enqueue(ctx, events.TopicAvailabilityChanged, o.ID,
		events.AvailabilityChanged{OutletID: o.ID, MerchantID: o.MerchantID, Cause: cause, Mode: string(o.Mode), ModeUntil: o.ModeUntil})
}

// Default is a merchant's default week on the wire.
type Default struct {
	Hours []availability.Day `json:"hours"`
}

func defaultWeek(ctx context.Context, db store.DB, merchantID string) ([]availability.Day, error) {
	s, err := availability.Schedules(ctx, db, []availability.Subject{{MerchantID: merchantID}})
	return s[""].Default, err
}

// GetDefault: GET /api/merchant/v1/operating-hours
func (h *Handlers) GetDefault(w http.ResponseWriter, r *http.Request) error {
	days, err := defaultWeek(r.Context(), h.Store.DB(), access.From(r).MerchantID)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Business hours fetched", Default{Hours: days})
}

// PutDefault: PUT /api/merchant/v1/operating-hours. It changes every outlet
// that follows it, and no other.
func (h *Handlers) PutDefault(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Hours []availability.Day `json:"hours"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	days, err := clean(b.Hours)
	if err != nil {
		return err
	}
	ctx, c, now := r.Context(), access.From(r), h.now()
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantSchedule(ctx, c.MerchantID); err != nil {
			return err
		}
		before, err := defaultWeek(ctx, tx.Tx, c.MerchantID)
		if err != nil || reflect.DeepEqual(before, days) {
			return err
		}
		if _, err := tx.Q.EndMerchantDays(ctx, sqlc.EndMerchantDaysParams{MerchantID: c.MerchantID, Now: store.TS(now)}); err != nil {
			return err
		}
		p := sqlc.InsertMerchantDaysParams{MerchantID: c.MerchantID, Now: store.TS(now)}
		p.Days, p.Opens, p.Closes, p.Closed = columns(days)
		if err := tx.Q.InsertMerchantDays(ctx, p); err != nil {
			return err
		}
		following, err := tx.Q.InheritingOutlets(ctx, c.MerchantID)
		if err != nil {
			return err
		}
		for _, id := range following {
			if _, err := h.rescheduled(ctx, tx, c.MerchantID, id, "merchant_hours", now); err != nil {
				return err
			}
		}
		return tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_account.hours_changed", "MerchantAccount", c.MerchantID,
			map[string]any{"before": before, "after": days}, map[string]any{"outletIds": following}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Business hours updated", Default{Hours: days})
}
