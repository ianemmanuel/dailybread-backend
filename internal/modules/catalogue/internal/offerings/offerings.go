// Package offerings is where a merchant's items are sold (menu architecture
// §7): offered or not at each outlet, for which price, and sold out for now.
package offerings

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the merchant's offering routes.
type Handlers struct{ *core.Env }

var (
	errChanged  = httpx.NewError(http.StatusConflict, "OFFERING_CHANGED", "Where this item is sold, or its price there, changed since you opened it. Reload and make your change again.")
	errBanned   = httpx.NewError(http.StatusForbidden, "MEAL_BANNED", "This item has been removed by DailyBread and can't be changed.")
	errClosed   = httpx.NewError(http.StatusConflict, "OUTLET_CLOSED", "That outlet is closed for good, so nothing new can be offered there.")
	errTwice    = httpx.NewError(http.StatusBadRequest, "INVALID_FIELD", "Each outlet can be named once.")
	errExpected = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "expected is required for each outlet: whether the item was offered there, and its price.")
	errNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "That item isn't offered here")
)

// State is an item at an outlet as the merchant saw it, or wants it.
type State struct {
	Offered            bool `json:"offered"`
	PriceMinorOverride *int `json:"priceMinorOverride"`
}

func (s State) same(o State) bool {
	if s.Offered != o.Offered {
		return false
	}
	return !s.Offered || (s.PriceMinorOverride == nil) == (o.PriceMinorOverride == nil) && (s.PriceMinorOverride == nil || *s.PriceMinorOverride == *o.PriceMinorOverride)
}

// Change is what a merchant wants at one outlet, and what they saw there. A new
// item needs no Expected.
type Change struct {
	OutletID string `json:"outletId"`
	State
	Expected *State `json:"expected"`
}

// Save: PUT /api/merchant/v1/catalogue/items/{itemId}/offerings. An outlet that
// is not named is left as it is.
func (h *Handlers) Save(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Offerings []Change `json:"offerings"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	for _, x := range b.Offerings {
		if x.Expected == nil {
			return errExpected
		}
	}
	ctx, m, id := r.Context(), h.Merchants.Member(r), r.PathValue("itemId")
	err := h.Author(ctx, m, func(c *core.Change) error {
		item, err := c.Q.ItemForUpdate(ctx, sqlc.ItemForUpdateParams{ID: id, MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return core.ErrItemNotFound
		}
		if err != nil {
			return err
		}
		if item.AdminStatus == rules.Banned {
			return errBanned
		}
		return h.Apply(ctx, c, m, item, b.Offerings)
	})
	if err != nil {
		return err
	}
	outlets, err := h.VisibleOutlets(ctx, m)
	if err != nil {
		return err
	}
	views, err := h.Views(ctx, h.Store.Q, []string{id}, outlets)
	if err != nil {
		return err
	}
	if len(views) == 0 {
		return core.ErrItemNotFound
	}
	return httpx.OK(w, views[0])
}

// Apply makes the changes to an item its caller holds, and checks the price
// floor of an item on the menu.
func (h *Handlers) Apply(ctx context.Context, c *core.Change, m core.Member, item sqlc.MenuItem, changes []Change) error {
	own, err := h.Merchants.Outlets(ctx, c.Tx.Tx, m.MerchantID)
	if err != nil {
		return err
	}
	outlets := map[string]core.Outlet{}
	for _, o := range own {
		if m.Covers(o.ID) {
			outlets[o.ID] = o
		}
	}
	seen := map[string]bool{}
	for _, x := range changes {
		outlet, ok := outlets[x.OutletID]
		if !ok {
			return core.ErrOutletNotFound
		}
		if seen[x.OutletID] {
			return errTwice
		}
		seen[x.OutletID] = true
		if !x.Offered {
			x.PriceMinorOverride = nil
		}
		if x.PriceMinorOverride != nil {
			if _, err := rules.Price(x.PriceMinorOverride); err != nil {
				return err
			}
		}
		if err := h.apply(ctx, c, item, outlet, x); err != nil {
			return err
		}
	}
	if item.Status != rules.Active {
		return nil
	}
	now, err := core.Load(ctx, c.Q, []string{item.ID})
	if err != nil {
		return err
	}
	return now[0].Check()
}

func (h *Handlers) apply(ctx context.Context, c *core.Change, item sqlc.MenuItem, outlet core.Outlet, x Change) error {
	row, err := c.Q.OfferingAtForUpdate(ctx, sqlc.OfferingAtForUpdateParams{ItemID: item.ID, OutletID: outlet.ID})
	exists := !errors.Is(err, pgx.ErrNoRows)
	if err != nil && exists {
		return err
	}
	is := State{Offered: exists && !row.DeletedAt.Valid, PriceMinorOverride: core.Int(row.PriceMinorOverride)}
	if !is.Offered {
		is.PriceMinorOverride = nil
	}
	if x.Expected != nil && !x.Expected.same(is) {
		return errChanged
	}
	if is.same(x.State) {
		return nil
	}
	if x.Offered && !is.Offered && outlet.Status == core.Decommissioned {
		return errClosed
	}
	id, action := row.ID, "meal.price_changed"
	switch {
	case !exists:
		action = "meal.offered"
		id, err = c.Q.InsertOffering(ctx, sqlc.InsertOfferingParams{OutletID: outlet.ID, ItemID: item.ID, MerchantID: item.MerchantId, Price: core.Int4(x.PriceMinorOverride), Now: store.TS(c.Now)})
	default:
		// The same row comes back when an item is offered again: meal plans, and the
		// platform's controls, are on it. A withdrawn one keeps its price out of sight.
		p := sqlc.SetOfferingParams{ID: row.ID, Price: core.Int4(x.PriceMinorOverride), Now: store.TS(c.Now)}
		if !is.Offered {
			action = "meal.offered"
		}
		if !x.Offered {
			action, p.DeletedAt, p.Price = "meal.withdrawn", store.TS(c.Now), row.PriceMinorOverride
		}
		err = c.Q.SetOffering(ctx, p)
	}
	if err != nil {
		return err
	}
	return c.Log(ctx, action, "Meal", id, map[string]any{"before": is, "after": x.State}, map[string]any{"menuItemId": item.ID, "outletId": outlet.ID})
}

// SetAvailability: PATCH /api/merchant/v1/catalogue/outlets/{outletId}/offerings/{offeringId}/availability:
// sold out for now, or back. The route's policy admitted the member to the
// outlet. Setting what is already so succeeds: a double tap is harmless.
func (h *Handlers) SetAvailability(w http.ResponseWriter, r *http.Request) error {
	var b core.OnOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, m, id := r.Context(), h.Merchants.Member(r), r.PathValue("offeringId")
	now := h.Now()
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		o, err := tx.Q.OfferingForUpdate(ctx, sqlc.OfferingForUpdateParams{ID: id, OutletID: r.PathValue("outletId"), MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if o.IsAvailable == *b.IsAvailable {
			return core.ErrSame
		}
		if err := tx.Q.SetOfferingAvailability(ctx, sqlc.SetOfferingAvailabilityParams{ID: id, IsAvailable: *b.IsAvailable, Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(m.UserID), "meal.availability_changed", "Meal", id, core.Switched(*b.IsAvailable),
			map[string]any{"menuItemId": o.MenuItemId, "outletId": o.OutletId}, now)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "isAvailable": *b.IsAvailable})
}
