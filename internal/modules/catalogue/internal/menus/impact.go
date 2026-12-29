package menus

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// OutletImpact is what publishing or retiring a menu does to what customers are
// shown at one outlet.
type OutletImpact struct {
	core.Ref
	// AdoptsMenus: it is this outlet's first published menu, so from then on it
	// sells only what is on a published menu.
	AdoptsMenus bool `json:"adoptsMenus"`
	// Hides and Shows are the items customers stop, and start, being shown.
	Hides []core.Ref `json:"hides"`
	Shows []core.Ref `json:"shows"`
	// Left is how many items it still sells; none takes it off the marketplace.
	Left int `json:"left"`
}

// Impact: POST /api/merchant/v1/catalogue/menus/{menuId}/status/impact: what
// SetStatus would change for customers. It makes the change and gives it up, so
// the two cannot disagree.
func (h *Handlers) Impact(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, id, out := r.Context(), r.PathValue("menuId"), []OutletImpact{}
	err := h.Author(ctx, h.Merchants.Member(r), func(c *core.Change) error {
		menu, err := Lock(ctx, c, id)
		if err != nil {
			return err
		}
		v, err := h.now(ctx, c, id)
		if err != nil {
			return err
		}
		ids := []string{}
		for _, o := range v.Outlets {
			ids = append(ids, o.ID)
		}
		governed, err := c.Q.GovernedOutlets(ctx, ids)
		if err != nil {
			return err
		}
		before, err := store.Listable(ctx, c.Tx.Tx, ids)
		if err != nil {
			return err
		}
		if err := h.Move(ctx, c, menu, b.Status); err != nil {
			return err
		}
		after, err := store.Listable(ctx, c.Tx.Tx, ids)
		if err != nil {
			return err
		}
		named, err := names(ctx, c, before, after)
		if err != nil {
			return err
		}
		for _, o := range v.Outlets {
			x := OutletImpact{Ref: core.Ref{ID: o.ID, Name: o.Name}, AdoptsMenus: !slices.Contains(governed, o.ID) && b.Status == "PUBLISHED",
				Hides: without(before[o.ID], after[o.ID], named), Shows: without(after[o.ID], before[o.ID], named), Left: len(after[o.ID])}
			out = append(out, x)
		}
		return core.ErrPreview
	})
	if !errors.Is(err, core.ErrPreview) {
		return err
	}
	return httpx.OK(w, map[string]any{"outlets": out})
}

func names(ctx context.Context, c *core.Change, sets ...map[string][]string) (map[string]core.Ref, error) {
	ids := []string{}
	for _, s := range sets {
		for _, listed := range s {
			ids = append(ids, listed...)
		}
	}
	rows, err := c.Q.NamesOfOfferings(ctx, ids)
	out := make(map[string]core.Ref, len(rows))
	for _, x := range rows {
		out[x.ID] = core.Ref{ID: x.MenuItemId, Name: x.Name}
	}
	return out, err
}

func without(a, b []string, named map[string]core.Ref) []core.Ref {
	out := []core.Ref{}
	for _, id := range a {
		if !slices.Contains(b, id) {
			out = append(out, named[id])
		}
	}
	slices.SortFunc(out, func(a, b core.Ref) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return out
}
