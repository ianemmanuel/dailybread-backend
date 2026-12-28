// Package offerings is where a merchant's items are sold (menu architecture
// §7): offered or not at each outlet, by which price rule, and sold out for now.
package offerings

import (
	"context"
	"errors"
	"net/http"
	"slices"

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
	errPrice    = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "price is required for each outlet that offers the item: how it is priced there.")
	errNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "That item isn't offered here")
)

// State is an item at an outlet as the merchant saw it, or wants it.
type State struct {
	Offered bool `json:"offered"`
	// Price is how the outlet prices it; not read where it is not offered.
	Price *rules.PriceRule `json:"price"`
}

func (s State) same(o State) bool {
	return s.Offered == o.Offered && (!s.Offered || s.Price.Same(*o.Price))
}

// clean checks a state by itself: an offered item is priced somehow. An older
// client, which knows only a price of the outlet's own, is refused here rather
// than read as "the item's price".
func (s State) clean(missing error) (State, error) {
	if !s.Offered {
		return State{}, nil
	}
	if s.Price == nil {
		return s, missing
	}
	p, err := s.Price.Clean()
	return State{true, &p}, err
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
		// AcknowledgedChanges are the scheduled changes the merchant was shown.
		AcknowledgedChanges []string `json:"acknowledgedChanges"`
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
		return h.Apply(ctx, c, m, item, b.Offerings, b.AcknowledgedChanges)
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

// Apply makes the changes to an item its caller holds, and checks that it still
// has a price everywhere, and its price floor when it is on the menu.
func (h *Handlers) Apply(ctx context.Context, c *core.Change, m core.Member, item sqlc.MenuItem, changes []Change, acknowledged []string) error {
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
	waiting, err := c.Q.PendingOfItems(ctx, []string{item.ID})
	if err != nil {
		return err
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
		if x.State, err = x.clean(errPrice); err != nil {
			return err
		}
		if x.Expected != nil {
			was, err := x.Expected.clean(errExpected)
			if err != nil {
				return err
			}
			x.Expected = &was
		}
		here := slices.DeleteFunc(slices.Clone(waiting), func(p sqlc.CatalogueScheduledChange) bool { return p.OutletId.String != x.OutletID })
		if err := h.apply(ctx, c, item, outlet, x, here, acknowledged); err != nil {
			return err
		}
	}
	return holds(ctx, c, item)
}

func holds(ctx context.Context, c *core.Change, item sqlc.MenuItem) error {
	now, err := core.Load(ctx, c.Q, []string{item.ID})
	if err != nil {
		return err
	}
	if item.Status != rules.Active {
		return now[0].Prices()
	}
	return now[0].Check()
}

// Price prices an item at an outlet that offers it: a scheduled change, whose
// caller holds the item. core.ErrSame when it is priced so already.
func (h *Handlers) Price(ctx context.Context, c *core.Change, item sqlc.MenuItem, outletID string, rule rules.PriceRule) error {
	row, err := c.Q.OfferingAtForUpdate(ctx, sqlc.OfferingAtForUpdateParams{ItemID: item.ID, OutletID: outletID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.DeletedAt.Valid) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if core.RuleOf(row).Same(rule) {
		return core.ErrSame
	}
	if err := h.apply(ctx, c, item, core.Outlet{ID: outletID}, Change{OutletID: outletID, State: State{true, &rule}}, nil, nil); err != nil {
		return err
	}
	return holds(ctx, c, item)
}

func (h *Handlers) apply(ctx context.Context, c *core.Change, item sqlc.MenuItem, outlet core.Outlet, x Change, waiting []sqlc.CatalogueScheduledChange, acknowledged []string) error {
	row, err := c.Q.OfferingAtForUpdate(ctx, sqlc.OfferingAtForUpdateParams{ItemID: item.ID, OutletID: outlet.ID})
	exists := !errors.Is(err, pgx.ErrNoRows)
	if err != nil && exists {
		return err
	}
	is := State{}
	if exists && !row.DeletedAt.Valid {
		rule := core.RuleOf(row)
		is = State{true, &rule}
	}
	if x.Expected != nil && !x.Expected.same(is) {
		return errChanged
	}
	if is.same(x.State) {
		return nil
	}
	if err := c.Seen(waiting, acknowledged); err != nil {
		return err
	}
	if x.Offered && !is.Offered && outlet.Status == core.Decommissioned {
		return errClosed
	}
	id, action := row.ID, "meal.price_changed"
	rule := core.RuleOf(row) // a withdrawn one keeps its price out of sight
	if x.Offered {
		rule = *x.Price
	}
	exact, fixed, bps := core.Columns(rule)
	switch {
	case !exists:
		action = "meal.offered"
		id, err = c.Q.InsertOffering(ctx, sqlc.InsertOfferingParams{OutletID: outlet.ID, ItemID: item.ID, MerchantID: item.MerchantId, Exact: exact, Fixed: fixed, Bps: bps, Now: store.TS(c.Now)})
	default:
		// The same row comes back when an item is offered again: meal plans, and the
		// platform's controls, are on it.
		p := sqlc.SetOfferingParams{ID: row.ID, Exact: exact, Fixed: fixed, Bps: bps, Now: store.TS(c.Now)}
		if !is.Offered {
			action = "meal.offered"
		}
		if !x.Offered {
			action, p.DeletedAt = "meal.withdrawn", store.TS(c.Now)
		}
		err = c.Q.SetOffering(ctx, p)
	}
	if err != nil {
		return err
	}
	return c.Log(ctx, action, "Meal", id, map[string]any{"before": is, "after": x.State}, map[string]any{"menuItemId": item.ID, "outletId": outlet.ID})
}

// SetAvailability: PATCH /api/merchant/v1/catalogue/outlets/{outletId}/offerings/{offeringId}/availability:
// sold out, until a time on the outlet's clock or until someone says, or back. The route's policy admitted the member to the
// outlet. Setting what is already so succeeds: a double tap is harmless.
func (h *Handlers) SetAvailability(w http.ResponseWriter, r *http.Request) error {
	var b core.OnOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, m, id, outlet, now := r.Context(), h.Merchants.Member(r), r.PathValue("offeringId"), r.PathValue("outletId"), h.Now()
	until, err := h.Until(ctx, h.Store.DB(), m.MerchantID, outlet, b.Until, now)
	if err != nil {
		return err
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		o, err := tx.Q.OfferingForUpdate(ctx, sqlc.OfferingForUpdateParams{ID: id, OutletID: outlet, MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		// Something whose time has come is back, whatever the row still says.
		was := core.Has(sqlc.Meal{IsAvailable: o.IsAvailable, SoldOutUntil: o.SoldOutUntil}, now)
		if was == *b.IsAvailable && (was || core.SameTime(o.SoldOutUntil, store.TSPtr(until))) {
			return core.ErrSame
		}
		if err := tx.Q.SetOfferingAvailability(ctx, sqlc.SetOfferingAvailabilityParams{ID: id, IsAvailable: *b.IsAvailable, Until: store.TSPtr(until), Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(m.UserID), "meal.availability_changed", "Meal", id, core.SwitchedAt(was, o.SoldOutUntil, *b.IsAvailable, until),
			map[string]any{"menuItemId": o.MenuItemId, "outletId": o.OutletId}, now)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "isAvailable": *b.IsAvailable, "soldOutUntil": core.Time(store.TSPtr(until))})
}
