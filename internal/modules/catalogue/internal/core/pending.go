package core

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// PendingView is a scheduled change that has not happened yet, shown wherever
// the value it will change is edited.
type PendingView struct {
	ID    string           `json:"id"`
	Kind  string           `json:"kind"`
	Price *rules.PriceRule `json:"price"`
	// EffectiveAt is the instant; LocalTime is it on the clock it was set by.
	EffectiveAt httpx.Time `json:"effectiveAt"`
	Timezone    string     `json:"timezone"`
	LocalTime   string     `json:"localTime"`
}

// PendingOf renders a scheduled change.
func PendingOf(x sqlc.CatalogueScheduledChange) PendingView {
	v := PendingView{ID: x.ID, Kind: string(x.Kind), EffectiveAt: httpx.Time(x.EffectiveAt.Time), Timezone: x.Timezone}
	if loc, err := schedule.Location(x.Timezone); err == nil {
		v.LocalTime = x.EffectiveAt.Time.In(loc).Format(schedule.LocalLayout)
	}
	var p rules.PriceRule
	if len(x.Price) > 0 && json.Unmarshal(x.Price, &p) == nil {
		v.Price = &p
	}
	return v
}

// Seen refuses to change a value by hand while a scheduled change of it waits
// that the person has not been shown: the schedule still runs, and would undo
// what they just did. acknowledged are the ids they were shown.
func (c *Change) Seen(waiting []sqlc.CatalogueScheduledChange, acknowledged []string) error {
	for _, x := range waiting {
		if x.ID == c.Scheduled || slices.Contains(acknowledged, x.ID) {
			continue
		}
		return httpx.NewError(http.StatusConflict, "PENDING_CHANGE",
			"A change to this is already scheduled for "+strings.Replace(PendingOf(x).LocalTime, "T", " ", 1)+" ("+x.Timezone+"). Reload to see it: it will still happen after what you save now, unless you cancel it.")
	}
	return nil
}

// ─── An outlet's clock ───────────────────────────────────────────────────────

var (
	errNoClock = httpx.NewError(http.StatusConflict, "OUTLET_TIME_UNKNOWN", "That outlet's local time isn't set up yet, so nothing can be timed there. Contact support.")
	errLocal   = httpx.NewError(http.StatusBadRequest, "INVALID_TIME", "That date and time don't exist on the outlet's clock. Pick another.")
	errPast    = httpx.NewError(http.StatusBadRequest, "TIME_PASSED", "That time has already passed. Pick a later one.")
)

// Ahead reads a local date and time on a clock; it must be to come.
func Ahead(local, zone string, now time.Time) (time.Time, error) {
	loc, err := schedule.Location(zone)
	if err != nil {
		return time.Time{}, errNoClock
	}
	at, ok := schedule.LocalTime(local, loc)
	switch {
	case !ok:
		return at, errLocal
	case !at.After(now):
		return at, errPast
	}
	return at, nil
}

// Until reads when something sold out at an outlet is back; nil when nobody said.
func (e *Env) Until(ctx context.Context, db store.DB, merchantID, outletID string, local *string, now time.Time) (*time.Time, error) {
	if local == nil {
		return nil, nil
	}
	clocks, err := e.Merchants.Clocks(ctx, db, merchantID, now)
	if err != nil {
		return nil, err
	}
	at, err := Ahead(*local, clocks[outletID], now)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// Timed are outlets with the clock of each.
func (e *Env) Timed(ctx context.Context, merchantID string, outlets []Outlet) ([]Outlet, error) {
	clocks, err := e.Merchants.Clocks(ctx, e.Store.DB(), merchantID, e.Now())
	if err != nil {
		return nil, err
	}
	out := slices.Clone(outlets)
	for i, o := range out {
		if z, ok := clocks[o.ID]; ok {
			out[i].Timezone = &z
		}
	}
	return out, nil
}

// OwnOutlet is one of the merchant's outlets that the member covers.
func (e *Env) OwnOutlet(ctx context.Context, db store.DB, m Member, id string) (Outlet, error) {
	all, err := e.Merchants.Outlets(ctx, db, m.MerchantID)
	if err != nil {
		return Outlet{}, err
	}
	i := slices.IndexFunc(all, func(o Outlet) bool { return o.ID == id })
	if i < 0 || !m.Covers(id) {
		return Outlet{}, ErrOutletNotFound
	}
	return all[i], nil
}
