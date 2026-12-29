package moderation

import (
	"context"
	"net/http"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/menus"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/scheduled"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Menus and scheduled changes are read here, never acted on: what the platform
// controls is the items on a menu, each at an outlet, and a menu's words
// (labels.go).

var errMenu = refuse(http.StatusNotFound, "NOT_FOUND", "Menu not found")

type menuRow struct {
	menus.View
	Merchant merchantRef `json:"merchant"`
	// OutsideScopeOutletCount is how many outlets serve it that the admin does not see.
	OutsideScopeOutletCount int `json:"outsideScopeOutletCount"`
}

func (h *Handlers) menus(ctx context.Context, a admin, rows []sqlc.AdminMenusRow) ([]menuRow, error) {
	ids := make([]string, len(rows))
	outlets := map[string][]core.Outlet{} // each merchant's, with their clocks
	for i, x := range rows {
		ids[i] = x.ID
		if _, known := outlets[x.MerchantId]; known {
			continue
		}
		all, err := h.Merchants.Outlets(ctx, h.Store.DB(), x.MerchantId)
		if err != nil {
			return nil, err
		}
		if outlets[x.MerchantId], err = h.Timed(ctx, x.MerchantId, all); err != nil {
			return nil, err
		}
	}
	every := []core.Outlet{}
	for _, x := range rows {
		every = append(every, outlets[x.MerchantId]...)
		outlets[x.MerchantId] = nil // once each
	}
	views, err := menus.Views(ctx, h.Env, h.Store.Q, ids, every)
	if err != nil {
		return nil, err
	}
	out := make([]menuRow, len(views))
	for i, v := range views {
		n := len(v.Outlets)
		if a.reach != nil {
			v.Outlets = slices.DeleteFunc(v.Outlets, func(o menus.Outlet) bool { return !slices.Contains(a.reach, o.ID) })
		}
		x := rows[i]
		out[i] = menuRow{View: v, Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId}, OutsideScopeOutletCount: n - len(v.Outlets)}
	}
	return out, nil
}

// Menus: GET /api/admin/v1/catalogue/menus
func (h *Handlers) Menus(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	p := sqlc.AdminMenusParams{Countries: a.countries, Reach: a.reach, MerchantID: core.Query(r, "merchant"), OutletID: core.Query(r, "outlet"), Search: core.Query(r, "search")}
	if p.CountryID, err = h.country(ctx, a, core.Query(r, "country")); err != nil {
		return err
	}
	if p.Status, err = oneOf(r, "status", "DRAFT", "PUBLISHED", "RETIRED"); err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p.PageSize, p.PageOffset = int32(size), int32((page-1)*size) //nolint:gosec // bounded by Paging
	rows, err := h.Store.Q.AdminMenus(ctx, p)
	if err != nil {
		return err
	}
	out, err := h.menus(ctx, a, rows)
	if err != nil {
		return err
	}
	total := int64(0)
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return httpx.OK(w, core.Paged("menus", out, total, page, size))
}

// Menu: GET /api/admin/v1/catalogue/menus/{menuId}
func (h *Handlers) Menu(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AdminMenus(ctx, sqlc.AdminMenusParams{Countries: a.countries, Reach: a.reach, ID: r.PathValue("menuId"), PageSize: 1})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return errMenu
	}
	out, err := h.menus(ctx, a, rows)
	if err != nil {
		return err
	}
	return httpx.OK(w, out[0])
}

// ScheduledChanges: GET /api/admin/v1/catalogue/scheduled-changes
func (h *Handlers) ScheduledChanges(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	p := sqlc.ScheduledChangesParams{Countries: a.countries, Reach: a.reach, MerchantID: core.Query(r, "merchant")}
	if p.CountryID, err = h.country(ctx, a, core.Query(r, "country")); err != nil {
		return err
	}
	if p.Status, err = scheduled.Status(r); err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p.PageSize, p.PageOffset = int32(size), int32((page-1)*size) //nolint:gosec // bounded by Paging
	rows, err := h.Store.Q.ScheduledChanges(ctx, p)
	if err != nil {
		return err
	}
	countries := make([]string, len(rows))
	for i, x := range rows {
		countries[i] = x.CountryId
	}
	money, err := h.currencies(ctx, countries...)
	if err != nil {
		return err
	}
	type row struct {
		scheduled.View
		Merchant merchantRef   `json:"merchant"`
		Currency core.Currency `json:"currency"`
	}
	out, total := make([]row, len(rows)), int64(0)
	for i, x := range rows {
		out[i], total = row{scheduled.ViewOf(x), merchantRef{x.CatalogueScheduledChange.MerchantId, x.LegalBusinessName, x.CountryId}, money[x.CountryId]}, x.Total
	}
	return httpx.OK(w, core.Paged("scheduledChanges", out, total, page, size))
}
