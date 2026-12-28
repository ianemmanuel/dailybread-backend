// Package availability is when an outlet trades (architecture §7; merchant
// PLAN 4.6–4.8): its weekly schedule, the merchant's override of it, and the
// one calculation of both. It is not the lifecycle: nothing here suspends,
// activates or decommissions, and nothing here opens an outlet that may not
// operate.
package availability

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Day is one day of a schedule as it is stored and shown: a closed one keeps
// the times 00:00.
type Day struct {
	DayOfWeek string `json:"dayOfWeek"`
	OpenTime  string `json:"openTime"`
	CloseTime string `json:"closeTime"`
	IsClosed  bool   `json:"isClosed"`
}

// WeekOf is the week the days describe. A day that is absent, closed or not
// readable is closed.
func WeekOf(days []Day) schedule.Week {
	var out schedule.Week
	for _, d := range days {
		wd, ok := schedule.Weekday(d.DayOfWeek)
		open, okOpen := schedule.Minutes(d.OpenTime)
		shut, okClose := schedule.Minutes(d.CloseTime)
		if ok && okOpen && okClose && !d.IsClosed && open != shut {
			out = append(out, schedule.Window{Day: wd, Open: open, Close: shut})
		}
	}
	return out
}

// Schedule is an outlet's weekly hours and where they come from. Inheriting is
// a choice the merchant makes for the outlet, never a fallback: an outlet
// without a week of its own does not silently trade the merchant's.
type Schedule struct {
	Inherits bool
	// Own is the outlet's week, kept while it inherits; Default the merchant's.
	Own, Default []Day
}

// Days are the ones the outlet trades by.
func (s Schedule) Days() []Day {
	if s.Inherits {
		return s.Default
	}
	return s.Own
}

// Week is the schedule in force.
func (s Schedule) Week() schedule.Week { return WeekOf(s.Days()) }

// Subject is an outlet whose schedule is asked for.
type Subject struct {
	OutletID, MerchantID string
	Inherits             bool
}

// Schedules reads the schedules of outlets, by id, each week Monday first.
func Schedules(ctx context.Context, db store.DB, of []Subject) (map[string]Schedule, error) {
	outlets, merchants := make([]string, len(of)), []string{}
	for i, s := range of {
		outlets[i] = s.OutletID
		if !slices.Contains(merchants, s.MerchantID) {
			merchants = append(merchants, s.MerchantID)
		}
	}
	q := sqlc.New(db)
	own, err := q.OutletDays(ctx, outlets)
	if err != nil {
		return nil, err
	}
	standing, err := q.MerchantDays(ctx, merchants)
	if err != nil {
		return nil, err
	}
	byOutlet, byMerchant := map[string][]Day{}, map[string][]Day{}
	for _, d := range own {
		byOutlet[d.OutletId] = append(byOutlet[d.OutletId], Day{DayOfWeek: d.DayOfWeek, OpenTime: d.OpenTime, CloseTime: d.CloseTime, IsClosed: d.IsClosed})
	}
	for _, d := range standing {
		byMerchant[d.MerchantId] = append(byMerchant[d.MerchantId], Day{DayOfWeek: d.DayOfWeek, OpenTime: d.OpenTime, CloseTime: d.CloseTime, IsClosed: d.IsClosed})
	}
	out := make(map[string]Schedule, len(of))
	for _, s := range of {
		out[s.OutletID] = Schedule{Inherits: s.Inherits, Own: sorted(byOutlet[s.OutletID]), Default: sorted(byMerchant[s.MerchantID])}
	}
	return out, nil
}

func sorted(days []Day) []Day {
	out := slices.Clone(days)
	slices.SortFunc(out, func(a, b Day) int {
		return slices.Index(schedule.Days, a.DayOfWeek) - slices.Index(schedule.Days, b.DayOfWeek)
	})
	if out == nil {
		out = []Day{}
	}
	return out
}

// OverrideOf is a stored override; nil without one.
func OverrideOf(mode string, starts, ends pgtype.Timestamp, untilBoundary bool, reason string) *Override {
	if mode == "" {
		return nil
	}
	return &Override{Mode: Mode(mode), StartsAt: starts.Time.UTC(), EndsAt: ends.Time.UTC(), UntilBoundary: untilBoundary, Reason: reason}
}

// Instant is a nullable timestamp.
func Instant(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}
