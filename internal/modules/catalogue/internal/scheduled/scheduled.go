// Package scheduled is changes a merchant sets for later (menu architecture
// §8.4): a menu's publication or retirement, an item's price, an outlet's. One
// waits per value. When its time comes it is made by the same code as the change
// made by hand, checked again as things then are: it is made whole, or it is
// not made and the merchant is told why.
package scheduled

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/items"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/menus"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/offerings"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The kinds of change.
const (
	publish       = "MENU_PUBLISH"
	retire        = "MENU_RETIRE"
	itemPrice     = "ITEM_PRICE"
	offeringPrice = "OFFERING_PRICE"
)

// farthest is no business rule: it stops a slip in the year.
const farthest = 366 * 24 * time.Hour

// Statuses are what a change can be in.
var Statuses = []string{"PENDING", "APPLIED", noEffect, "CANCELLED", "FAILED"}

// noEffect: when its time came, it was so already.
const noEffect = "NO_EFFECT"

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errNotFound = refuse(http.StatusNotFound, "SCHEDULED_CHANGE_NOT_FOUND", "That scheduled change doesn't exist")
	errWaiting  = refuse(http.StatusConflict, "CHANGE_ALREADY_SCHEDULED", "A change to this is already scheduled. Cancel it before you schedule another.")
	errEnded    = refuse(http.StatusConflict, "SCHEDULED_CHANGE_ENDED", "This change has already happened or was cancelled. Reload to see it.")
	errShape    = refuse(http.StatusBadRequest, "INVALID_FIELD", "Say what changes: a menu to publish or retire, an item's price, or an item's price at one outlet.")
	errZone     = refuse(http.StatusBadRequest, "TIMEZONE_REQUIRED", "Your outlets are in different time zones. Choose which outlet's clock this time is on.")
	errNoZone   = refuse(http.StatusConflict, "OUTLET_TIME_UNKNOWN", "Your outlets' local time isn't set up yet, so nothing can be scheduled. Contact support.")
	errFar      = refuse(http.StatusBadRequest, "INVALID_TIME", "That is more than a year away. Please check the date.")
	errNoChange = refuse(http.StatusConflict, "NOTHING_TO_CHANGE", "It is like that already, so there is nothing to schedule.")
	errInactive = refuse(http.StatusConflict, "MERCHANT_NOT_ACTIVE", "Your account wasn't active at that time.")
)

// Handlers serve the merchant's routes and run what is due.
type Handlers struct{ *core.Env }

// ─── Reading ─────────────────────────────────────────────────────────────────

// View is a scheduled change with what it is about.
type View struct {
	core.PendingView
	Status  string      `json:"status"`
	Menu    *core.Ref   `json:"menu"`
	Item    *core.Ref   `json:"item"`
	Outlet  *core.Ref   `json:"outlet"`
	EndedAt *httpx.Time `json:"endedAt"`
	// Failure is why it did not happen.
	Failure   *core.Problem `json:"failure"`
	CreatedAt httpx.Time    `json:"createdAt"`
}

// ViewOf renders one.
func ViewOf(r sqlc.ScheduledChangesRow) View {
	x := r.CatalogueScheduledChange
	v := View{PendingView: core.PendingOf(x), Status: string(x.Status), EndedAt: core.Time(x.EndedAt), CreatedAt: httpx.Time(x.CreatedAt.Time)}
	if x.MenuId.Valid {
		v.Menu = &core.Ref{ID: x.MenuId.String, Name: r.MenuName}
	}
	if x.MenuItemId.Valid {
		v.Item = &core.Ref{ID: x.MenuItemId.String, Name: r.ItemName}
	}
	if x.OutletId.Valid {
		v.Outlet = &core.Ref{ID: x.OutletId.String, Name: r.OutletName}
	}
	if x.FailureCode.Valid {
		v.Failure = &core.Problem{Code: x.FailureCode.String, Message: x.FailureMessage.String}
	}
	return v
}

// Status reads ?status.
func Status(r *http.Request) (string, error) {
	v := core.Query(r, "status")
	if v != "" && !slices.Contains(Statuses, v) {
		return "", httpx.Validation(httpx.FieldError{Field: "status", Message: "must be one of " + strings.Join(Statuses, ", ")})
	}
	return v, nil
}

// List: GET /api/merchant/v1/catalogue/scheduled-changes
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, m := r.Context(), h.Merchants.Member(r)
	status, err := Status(r)
	if err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p := sqlc.ScheduledChangesParams{MerchantID: m.MerchantID, Status: status, PageSize: int32(size), PageOffset: int32((page - 1) * size)} //nolint:gosec // bounded by Paging
	if !m.AllOutlets {
		p.Outlets = append([]string{}, m.Outlets...)
	}
	rows, err := h.Store.Q.ScheduledChanges(ctx, p)
	if err != nil {
		return err
	}
	out, total := []View{}, int64(0)
	for _, x := range rows {
		out, total = append(out, ViewOf(x)), x.Total
	}
	return httpx.OK(w, core.Paged("scheduledChanges", out, total, page, size))
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	rows, err := h.Store.Q.ScheduledChanges(r.Context(), sqlc.ScheduledChangesParams{ID: id, MerchantID: h.Merchants.Member(r).MerchantID, PageSize: 1})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return errNotFound
	}
	return httpx.Success(w, status, "", ViewOf(rows[0]))
}

// ─── Scheduling ──────────────────────────────────────────────────────────────

type body struct {
	Kind     string           `json:"kind"`
	MenuID   string           `json:"menuId"`
	ItemID   string           `json:"itemId"`
	OutletID string           `json:"outletId"`
	Price    *rules.PriceRule `json:"price"` // an item's own is EXACT
	// At is a date and time on a clock: the outlet's, for a change at one outlet;
	// else Timezone's, one of the merchant's outlets' own.
	At       string `json:"at"`
	Timezone string `json:"timezone"`
}

func (b *body) clean() error {
	menu, item, outlet, price := b.MenuID != "", b.ItemID != "", b.OutletID != "", b.Price != nil
	ok := false
	switch b.Kind {
	case publish, retire:
		ok = menu && !item && !outlet && !price
	case itemPrice:
		ok = !menu && item && !outlet && price && b.Price.Mode == rules.Exact
	case offeringPrice:
		ok = !menu && item && outlet && price
	}
	if !ok {
		return errShape
	}
	if price {
		p, err := b.Price.Clean()
		if err != nil {
			return err
		}
		b.Price = &p
	}
	return nil
}

// when is the one instant of the change, and the zone it was named in.
func (h *Handlers) when(ctx context.Context, m core.Member, b *body, now time.Time) (time.Time, string, error) {
	clocks, err := h.Merchants.Clocks(ctx, h.Store.DB(), m.MerchantID, now)
	if err != nil {
		return time.Time{}, "", err
	}
	zone := clocks[b.OutletID]
	if b.OutletID == "" {
		zones := []string{}
		for _, z := range clocks {
			zones = append(zones, z)
		}
		zones = rules.Unique(zones)
		switch {
		case len(zones) == 0:
			return time.Time{}, "", errNoZone
		case b.Timezone == "" && len(zones) == 1:
			zone = zones[0]
		case !slices.Contains(zones, b.Timezone):
			return time.Time{}, "", errZone
		default:
			zone = b.Timezone
		}
	}
	at, err := core.Ahead(b.At, zone, now)
	if err == nil && at.Sub(now) > farthest {
		err = errFar
	}
	return at, zone, err
}

// Create: POST /api/merchant/v1/catalogue/scheduled-changes. What could not be
// done now is refused now: the merchant is there to put it right.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if err := b.clean(); err != nil {
		return err
	}
	ctx, m, id := r.Context(), h.Merchants.Member(r), ""
	if b.OutletID != "" {
		if _, err := h.OwnOutlet(ctx, h.Store.DB(), m, b.OutletID); err != nil {
			return err
		}
	}
	at, zone, err := h.when(ctx, m, &b, h.Now())
	if err != nil {
		return err
	}
	p := sqlc.InsertScheduledParams{MerchantID: m.MerchantID, Kind: sqlc.CatalogueChangeKind(b.Kind), MenuID: store.Text(b.MenuID), MenuItemID: store.Text(b.ItemID),
		OutletID: store.Text(b.OutletID), EffectiveAt: store.TS(at), Timezone: zone, MerchantUserID: store.Text(m.UserID)}
	if b.Price != nil {
		if p.Price, err = json.Marshal(b.Price); err != nil {
			return err
		}
	}
	err = h.Author(ctx, m, func(c *core.Change) error {
		waiting, err := h.waiting(ctx, c, b)
		if err != nil {
			return err
		}
		if waiting {
			return errWaiting
		}
		x := sqlc.CatalogueScheduledChange{Kind: p.Kind, MenuId: p.MenuID, MenuItemId: p.MenuItemID, OutletId: p.OutletID, Price: p.Price}
		err = c.Try(ctx, func(tx *store.Tx) error {
			trial := *c
			trial.Tx = tx
			if err := h.make(ctx, &trial, x); err != nil {
				return err
			}
			return core.ErrPreview
		})
		if errors.Is(err, core.ErrSame) {
			return errNoChange
		}
		if !errors.Is(err, core.ErrPreview) {
			return err
		}
		p.Now = store.TS(c.Now)
		if id, err = c.Q.InsertScheduled(ctx, p); err != nil {
			return err
		}
		return c.Log(ctx, "scheduled_change.created", "CatalogueScheduledChange", id, map[string]any{"after": map[string]any{"kind": b.Kind, "menuId": optional(b.MenuID),
			"itemId": optional(b.ItemID), "outletId": optional(b.OutletID), "price": b.Price, "effectiveAt": httpx.Time(at), "timezone": zone}}, nil)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// waiting is whether a change to the same value of this merchant's is set already.
func (h *Handlers) waiting(ctx context.Context, c *core.Change, b body) (bool, error) {
	if b.MenuID != "" {
		rows, err := c.Q.PendingOfMenus(ctx, []string{b.MenuID})
		return len(rows) > 0 && rows[0].MerchantId == c.MerchantID, err
	}
	rows, err := c.Q.PendingOfItems(ctx, []string{b.ItemID})
	return slices.ContainsFunc(rows, func(x sqlc.CatalogueScheduledChange) bool {
		return x.MerchantId == c.MerchantID && x.OutletId.String == b.OutletID
	}), err
}

// Cancel: DELETE /api/merchant/v1/catalogue/scheduled-changes/{changeId}. The
// record stays.
func (h *Handlers) Cancel(w http.ResponseWriter, r *http.Request) error {
	ctx, m, id := r.Context(), h.Merchants.Member(r), r.PathValue("changeId")
	err := h.Author(ctx, m, func(c *core.Change) error {
		x, err := c.Q.ScheduledForUpdate(ctx, sqlc.ScheduledForUpdateParams{ID: id, MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if x.Status != "PENDING" {
			return errEnded
		}
		if err := c.Q.EndScheduled(ctx, sqlc.EndScheduledParams{ID: id, Status: "CANCELLED", CancelledBy: store.Text(m.UserID), Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "scheduled_change.cancelled", "CatalogueScheduledChange", id,
			map[string]any{"before": map[string]any{"status": x.Status}, "after": map[string]any{"status": "CANCELLED"}}, nil)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

// make is the change itself, through the code that makes it by hand.
func (h *Handlers) make(ctx context.Context, c *core.Change, x sqlc.CatalogueScheduledChange) error {
	switch x.Kind {
	case publish, retire:
		menu, err := menus.Lock(ctx, c, x.MenuId.String)
		if err != nil {
			return err
		}
		to := rules.Published
		if x.Kind == retire {
			to = rules.Retired
		}
		if string(menu.Status) == to {
			return core.ErrSame
		}
		return (&menus.Handlers{Env: h.Env}).Move(ctx, c, menu, to)
	default:
		item, err := items.Lock(ctx, c, x.MenuItemId.String)
		if err != nil {
			return err
		}
		var price rules.PriceRule
		if err := json.Unmarshal(x.Price, &price); err != nil {
			return err
		}
		if price, err = price.Clean(); err != nil {
			return err
		}
		if x.Kind == itemPrice {
			return items.Price(ctx, c, item, price.List(int(item.BasePriceMinor)))
		}
		return (&offerings.Handlers{Env: h.Env}).Price(ctx, c, item, x.OutletId.String, price)
	}
}
