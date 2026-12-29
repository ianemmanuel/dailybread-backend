// Package outletmenu is what one outlet does its own way (menu architecture
// §§7.4-7.6): the choices and add-ons it is out of, how it arranges the
// merchant's sections, and which section an item is in there. The arrangement is
// the outlet's, shared by every menu it serves.
package outletmenu

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/serving"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Handlers serve the merchant's routes under one outlet.
type Handlers struct{ *core.Env }

var (
	errArranged = httpx.NewError(http.StatusConflict, "ARRANGEMENT_CHANGED", "This outlet's sections changed since you opened them. Reload and make your change again.")
	errMoved    = httpx.NewError(http.StatusConflict, "OFFERING_CHANGED", "This item's section changed since you opened it. Reload and make your change again.")
	errOffering = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "That item isn't offered here")
	errClosed   = httpx.NewError(http.StatusConflict, "OUTLET_CLOSED", "That outlet is closed for good, so nothing can change there.")
)

type section struct {
	core.Ref
	Hidden bool `json:"hidden"`
	// Heading is what customers read over it: a neutral one while its name is held.
	Heading string `json:"heading"`
}

// menu is a published menu this outlet serves, and when.
type menu struct {
	core.Ref
	Heading string           `json:"heading"`
	Serving *serving.Serving `json:"serving"` // null while the outlet has no clock
}

// Arrangement is an outlet's order of the merchant's sections, null while it
// follows the merchant's, and those it does not show.
type Arrangement struct {
	Order  []string `json:"order"`
	Hidden []string `json:"hidden"`
}

func (a Arrangement) same(o Arrangement) bool {
	x, y := slices.Sorted(slices.Values(a.Hidden)), slices.Sorted(slices.Values(o.Hidden))
	return (a.Order == nil) == (o.Order == nil) && slices.Equal(a.Order, o.Order) && slices.Equal(x, y)
}

func arrangement(ctx context.Context, q *sqlc.Queries, merchantID, outletID string) ([]section, Arrangement, error) {
	rows, err := q.SectionsAt(ctx, sqlc.SectionsAtParams{OutletID: outletID, MerchantID: merchantID})
	if err != nil {
		return nil, Arrangement{}, err
	}
	list, a, own := []section{}, Arrangement{Hidden: []string{}}, false
	order := []string{}
	for _, r := range rows {
		list = append(list, section{core.Ref{ID: r.ID, Name: r.Name}, r.IsHidden, rules.SectionHeading(r.Name, string(r.ReviewStatus))})
		order = append(order, r.ID)
		own = own || r.OwnPosition.Valid
		if r.IsHidden {
			a.Hidden = append(a.Hidden, r.ID)
		}
	}
	if own {
		a.Order = order
	}
	return list, a, nil
}

// choice is one of a group's choices, or an add-on, at the outlet.
type choice struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	GroupName string      `json:"groupName,omitempty"`
	Available bool        `json:"isAvailable"` // not sold out here
	Until     *httpx.Time `json:"soldOutUntil"`
	// SoldOutEverywhere: the merchant switched it off for every outlet, which no
	// outlet can undo.
	SoldOutEverywhere bool `json:"soldOutEverywhere"`
}

// Get: GET /api/merchant/v1/catalogue/outlets/{outletId}/menu: what the outlet
// offers, as it offers it.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx, m, q := r.Context(), h.Merchants.Member(r), h.Store.Q
	outlet, err := h.OwnOutlet(ctx, h.Store.DB(), m, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	timed, err := h.Timed(ctx, m.MerchantID, []core.Outlet{outlet})
	if err != nil {
		return err
	}
	list, own, err := arrangement(ctx, q, m.MerchantID, outlet.ID)
	if err != nil {
		return err
	}
	ids, err := q.ItemsAtOutlet(ctx, sqlc.ItemsAtOutletParams{OutletID: outlet.ID, MerchantID: m.MerchantID})
	if err != nil {
		return err
	}
	items, err := h.Views(ctx, q, ids, timed)
	if err != nil {
		return err
	}
	choices, addOns := []choice{}, []choice{}
	seen := map[string]bool{}
	for _, i := range items {
		for _, g := range i.Groups {
			for _, c := range g.Choices {
				x, to := choice{ID: c.ID, Name: c.Name, GroupName: g.Name, Available: true, SoldOutEverywhere: !c.IsAvailable}, &choices
				if c.AddOn != nil {
					if c.AddOn.Archived {
						continue
					}
					x.ID, x.GroupName, to = c.AddOn.ID, "", &addOns
				}
				if seen[x.ID] {
					continue
				}
				seen[x.ID] = true
				for _, o := range c.SoldOutAt {
					x.Available, x.Until = false, o.Until
				}
				*to = append(*to, x)
			}
		}
	}
	served, err := serving.Load(ctx, q, []string{outlet.ID})
	if err != nil {
		return err
	}
	says, published := served[outlet.ID], []menu{}
	for _, x := range says.Menus {
		v := menu{Ref: core.Ref{ID: x.Row.ID, Name: x.Row.Name}, Heading: rules.MenuHeading(x.Row.Name, string(x.Row.ReviewStatus))}
		if zone := timed[0].Timezone; zone != nil {
			if loc, err := schedule.Location(*zone); err == nil {
				s := serving.Clock{At: h.Now(), Loc: loc}.Menu(x)
				v.Serving = &s
			}
		}
		published = append(published, v)
	}
	// Whether customers are offered the outlet at all, and may order now: Merchant
	// Management's answer, beside what each item says for itself.
	trading, open, err := h.Merchants.Trading(ctx, h.Store.DB(), outlet.ID, h.Now())
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"governedByMenus": says.Governed, "menus": published, "isTrading": trading, "isOpenNow": open, "outlet": timed[0], "sections": list, "arrangement": own, "items": items, "choices": choices, "addOns": addOns})
}

// ─── Sold out here ───────────────────────────────────────────────────────────

// flip is a switch of a choice or an add-on at one outlet.
type flip struct {
	entity, id, action string
	metadata           map[string]any
	// row reads how it is; pgx.ErrNoRows: never switched off here.
	row   func(c *core.Change, outlet string) (pgtype.Timestamp, error)
	off   func(c *core.Change, outlet string, until pgtype.Timestamp) error
	clear func(c *core.Change, outlet string) error
	// after refuses what the switch would do.
	after func(c *core.Change, outlet string) error
}

func (h *Handlers) flip(w http.ResponseWriter, r *http.Request, find func(ctx context.Context, c *core.Change) (flip, error)) error {
	var b core.OnOff
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, m := r.Context(), h.Merchants.Member(r)
	outlet, err := h.OwnOutlet(ctx, h.Store.DB(), m, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	if outlet.Status == core.Decommissioned {
		return errClosed
	}
	until, err := h.Until(ctx, h.Store.DB(), m.MerchantID, outlet.ID, b.Until, h.Now())
	if err != nil {
		return err
	}
	id := ""
	// Under the merchant's lock, as the group's own rule is.
	err = h.Author(ctx, m, func(c *core.Change) error {
		f, err := find(ctx, c)
		if err != nil {
			return err
		}
		id = f.id
		was, err := f.row(c, outlet.ID)
		exists := !errors.Is(err, pgx.ErrNoRows)
		if err != nil && exists {
			return err
		}
		on := !exists || !core.Off(was, c.Now)
		if on == *b.IsAvailable && (on || core.SameTime(was, store.TSPtr(until))) {
			return core.ErrSame
		}
		if *b.IsAvailable {
			err = f.clear(c, outlet.ID)
		} else if err = f.off(c, outlet.ID, store.TSPtr(until)); err == nil && f.after != nil {
			err = f.after(c, outlet.ID)
		}
		if err != nil {
			return err
		}
		f.metadata["outletId"] = outlet.ID
		return c.Log(ctx, f.action, f.entity, f.id, core.SwitchedAt(on, was, *b.IsAvailable, until), f.metadata)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "outletId": outlet.ID, "isAvailable": *b.IsAvailable, "soldOutUntil": core.Time(store.TSPtr(until))})
}

// SetChoice: PATCH /api/merchant/v1/catalogue/outlets/{outletId}/modifier-options/{optionId}/availability
func (h *Handlers) SetChoice(w http.ResponseWriter, r *http.Request) error {
	return h.flip(w, r, func(ctx context.Context, c *core.Change) (flip, error) {
		o, err := c.Q.ChoiceForUpdate(ctx, sqlc.ChoiceForUpdateParams{ID: r.PathValue("optionId"), MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return flip{}, core.ErrChoiceNotFound
		}
		if err != nil {
			return flip{}, err
		}
		items, err := c.Q.ItemsOfGroup(ctx, o.GroupId)
		return flip{entity: "ModifierOption", id: o.ID, action: "modifier_option.outlet_availability_changed", metadata: map[string]any{"groupId": o.GroupId, "affectedItemIds": items},
			row: func(c *core.Change, outlet string) (pgtype.Timestamp, error) {
				x, err := c.Q.ChoiceOffAt(ctx, sqlc.ChoiceOffAtParams{OutletID: outlet, OptionID: o.ID})
				return x.Until, err
			},
			off: func(c *core.Change, outlet string, until pgtype.Timestamp) error {
				return c.Q.SetChoiceOff(ctx, sqlc.SetChoiceOffParams{OutletID: outlet, OptionID: o.ID, MerchantID: c.MerchantID, Until: until, Now: store.TS(c.Now)})
			},
			clear: func(c *core.Change, outlet string) error {
				return c.Q.ClearChoiceOff(ctx, sqlc.ClearChoiceOffParams{OutletID: outlet, OptionID: o.ID})
			},
			after: func(c *core.Change, outlet string) error { return enough(ctx, c, o.GroupId, outlet) }}, err
	})
}

// enough refuses to leave a compulsory group with too little to choose from at an
// outlet: the item itself is what is sold out then.
func enough(ctx context.Context, c *core.Change, groupID, outlet string) error {
	gs, err := core.LoadGroups(ctx, c.Q, []string{groupID})
	if err != nil {
		return err
	}
	if g := (core.Item{Groups: gs}); len(g.Missing(outlet, c.Now)) > 0 {
		return httpx.NewError(http.StatusBadRequest, "REQUIRED_GROUP_UNSATISFIABLE",
			"Customers must choose from \""+gs[0].Row.Name+"\", so this can't be sold out too. Mark the items sold out instead.")
	}
	return nil
}

// SetAddOn: PATCH /api/merchant/v1/catalogue/outlets/{outletId}/add-ons/{addOnId}/availability.
// An add-on is always optional, so no item is affected.
func (h *Handlers) SetAddOn(w http.ResponseWriter, r *http.Request) error {
	return h.flip(w, r, func(ctx context.Context, c *core.Change) (flip, error) {
		a, err := c.Q.AddOnForUpdate(ctx, sqlc.AddOnForUpdateParams{ID: r.PathValue("addOnId"), MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return flip{}, core.ErrAddOnNotFound
		}
		if err != nil {
			return flip{}, err
		}
		items, err := c.Q.ItemsOfAddOn(ctx, a.ID)
		return flip{entity: "AddOn", id: a.ID, action: "add_on.outlet_availability_changed", metadata: map[string]any{"affectedItemIds": items},
			row: func(c *core.Change, outlet string) (pgtype.Timestamp, error) {
				x, err := c.Q.AddOnOffAt(ctx, sqlc.AddOnOffAtParams{OutletID: outlet, AddOnID: a.ID})
				return x.Until, err
			},
			off: func(c *core.Change, outlet string, until pgtype.Timestamp) error {
				return c.Q.SetAddOnOff(ctx, sqlc.SetAddOnOffParams{OutletID: outlet, AddOnID: a.ID, MerchantID: c.MerchantID, Until: until, Now: store.TS(c.Now)})
			},
			clear: func(c *core.Change, outlet string) error {
				return c.Q.ClearAddOnOff(ctx, sqlc.ClearAddOnOffParams{OutletID: outlet, AddOnID: a.ID})
			}}, err
	})
}

// ─── Sections here ───────────────────────────────────────────────────────────

// Arrange: PUT /api/merchant/v1/catalogue/outlets/{outletId}/sections: the
// outlet's own order, or null for the merchant's, and what it does not show.
func (h *Handlers) Arrange(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Arrangement
		Expected *Arrangement `json:"expected"`
	}
	if err := core.Whole(w, r, &b, "order", "hidden", "expected"); err != nil {
		return err
	}
	if b.Expected == nil {
		return httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "expected is required: the arrangement you were looking at.")
	}
	ctx, m, want := r.Context(), h.Merchants.Member(r), b.Arrangement
	outlet, err := h.OwnOutlet(ctx, h.Store.DB(), m, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	want.Hidden = rules.Unique(want.Hidden)
	err = h.Author(ctx, m, func(c *core.Change) error {
		list, is, err := arrangement(ctx, c.Q, m.MerchantID, outlet.ID)
		if err != nil {
			return err
		}
		if !b.Expected.same(is) {
			return errArranged
		}
		all := make([]string, len(list))
		for i, s := range list {
			all[i] = s.ID
		}
		if want.Order != nil {
			if err := rules.Ordering(want.Order, all); err != nil {
				return err
			}
		}
		for _, id := range want.Hidden {
			if !slices.Contains(all, id) {
				return core.ErrSectionNotFound
			}
		}
		if want.same(is) {
			return core.ErrSame
		}
		if err := c.Q.ClearSectionsAt(ctx, outlet.ID); err != nil {
			return err
		}
		for _, id := range all {
			p := sqlc.PlaceSectionAtParams{OutletID: outlet.ID, SectionID: id, MerchantID: c.MerchantID, IsHidden: slices.Contains(want.Hidden, id), Now: store.TS(c.Now)}
			if want.Order != nil {
				at := slices.Index(want.Order, id)
				p.Position = core.Int4(&at)
			} else if !p.IsHidden {
				continue // as the merchant has it: nothing to keep
			}
			if err := c.Q.PlaceSectionAt(ctx, p); err != nil {
				return err
			}
		}
		return c.Log(ctx, "outlet_section.arranged", "Outlet", outlet.ID, map[string]any{"before": is, "after": want}, nil)
	})
	if err := core.Done(err); err != nil {
		return err
	}
	list, own, err := arrangement(ctx, h.Store.Q, m.MerchantID, outlet.ID)
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"sections": list, "arrangement": own})
}

// Move: PUT /api/merchant/v1/catalogue/outlets/{outletId}/offerings/{offeringId}/section:
// the section an item is in at this outlet; null: the item's own.
func (h *Handlers) Move(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		SectionID *string `json:"sectionId"`
		Expected  *string `json:"expected"`
	}
	if err := core.Whole(w, r, &b, "sectionId", "expected"); err != nil {
		return err
	}
	ctx, m, id := r.Context(), h.Merchants.Member(r), r.PathValue("offeringId")
	outlet, err := h.OwnOutlet(ctx, h.Store.DB(), m, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	err = h.Author(ctx, m, func(c *core.Change) error {
		o, err := c.Q.OfferingForUpdate(ctx, sqlc.OfferingForUpdateParams{ID: id, OutletID: outlet.ID, MerchantID: m.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errOffering
		}
		if err != nil {
			return err
		}
		if o.SectionId != store.TextPtr(b.Expected) {
			return errMoved
		}
		to := store.TextPtr(b.SectionID)
		if o.SectionId == to {
			return core.ErrSame
		}
		if to.Valid {
			if _, err := c.Q.SectionForUpdate(ctx, sqlc.SectionForUpdateParams{ID: to.String, MerchantID: c.MerchantID}); errors.Is(err, pgx.ErrNoRows) {
				return core.ErrSectionNotFound
			} else if err != nil {
				return err
			}
		}
		if err := c.Q.SetOfferingSection(ctx, sqlc.SetOfferingSectionParams{ID: id, SectionID: to, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "meal.section_changed", "Meal", id, map[string]any{"before": map[string]any{"sectionId": core.Str(o.SectionId)}, "after": map[string]any{"sectionId": b.SectionID}},
			map[string]any{"menuItemId": o.MenuItemId, "outletId": o.OutletId})
	})
	if err := core.Done(err); err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"id": id, "sectionId": b.SectionID})
}
