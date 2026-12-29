package moderation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/addons"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/groups"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The queues of what items share: groups and add-ons. Their verdict is their own,
// because the words are theirs and other items may use them too.

type groupRow struct {
	groups.View
	BlocksItem     bool          `json:"blocksItem"`
	FlaggedAt      *httpx.Time   `json:"flaggedAt"`
	Merchant       merchantRef   `json:"merchant"`
	Currency       core.Currency `json:"currency"`
	CanActItemWide bool          `json:"canActItemWide"`
}

func (h *Handlers) groupRows(ctx context.Context, a admin, p sqlc.AdminGroupsParams) ([]groupRow, int64, error) {
	p.Countries, p.Reach = a.countries, a.reach
	rows, err := h.Store.Q.AdminGroups(ctx, p)
	if err != nil || len(rows) == 0 {
		return []groupRow{}, 0, err
	}
	ids, countries := make([]string, len(rows)), make([]string, len(rows))
	for i, x := range rows {
		ids[i], countries[i] = x.ID, x.CountryId
	}
	views, err := groups.Views(ctx, h.Store.Q, ids)
	if err != nil {
		return nil, 0, err
	}
	money, err := h.currencies(ctx, countries...)
	if err != nil {
		return nil, 0, err
	}
	out := []groupRow{}
	for _, x := range rows {
		if n := slices.IndexFunc(views, func(v groups.View) bool { return v.ID == x.ID }); n >= 0 {
			out = append(out, groupRow{View: views[n], BlocksItem: !rules.Visible(views[n].ReviewStatus), FlaggedAt: core.Time(x.FlaggedAt),
				Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId}, Currency: money[x.CountryId], CanActItemWide: a.scope.IsCountryWide()})
		}
	}
	return out, rows[0].Total, nil
}

// filter is the queues' common filters.
type filter struct {
	country, merchant, review, search string
	page, size                        int
}

func (h *Handlers) filter(r *http.Request, a admin) (f filter, err error) {
	f = filter{merchant: core.Query(r, "merchant"), search: core.Query(r, "search")}
	if f.country, err = h.country(r.Context(), a, core.Query(r, "country")); err != nil {
		return f, err
	}
	if f.review, err = oneOf(r, "reviewStatus", reviews...); err != nil {
		return f, err
	}
	f.page, f.size, err = core.Paging(r, 20, 100)
	return f, err
}

// Groups: GET /api/admin/v1/catalogue/modifier-groups
func (h *Handlers) Groups(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	out, total, err := h.groupRows(ctx, a, sqlc.AdminGroupsParams{CountryID: f.country, MerchantID: f.merchant, ReviewStatus: f.review, Search: f.search,
		PageSize: int32(f.size), PageOffset: int32((f.page - 1) * f.size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	counts, err := h.Store.Q.AdminGroupCounts(ctx, sqlc.AdminGroupCountsParams{Countries: a.countries, Reach: a.reach, CountryID: f.country})
	if err != nil {
		return err
	}
	body := core.Paged("groups", out, total, f.page, f.size)
	body["counts"] = queueCounts{counts.Flagged, counts.Rejected}
	return httpx.OK(w, body)
}

// Group: GET /api/admin/v1/catalogue/modifier-groups/{groupId}
func (h *Handlers) Group(w http.ResponseWriter, r *http.Request) error {
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	out, err := h.group(r.Context(), a, r.PathValue("groupId"))
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func (h *Handlers) group(ctx context.Context, a admin, id string) (groupRow, error) {
	rows, _, err := h.groupRows(ctx, a, sqlc.AdminGroupsParams{ID: id, PageSize: 1})
	if err != nil {
		return groupRow{}, err
	}
	if len(rows) == 0 {
		return groupRow{}, errGroup
	}
	return rows[0], nil
}

func itemsPhrase(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

// ApproveGroup: POST /api/admin/v1/catalogue/modifier-groups/{groupId}/approve
func (h *Handlers) ApproveGroup(w http.ResponseWriter, r *http.Request) error {
	return h.judgeGroup(w, r, true)
}

// SendBackGroup: POST /api/admin/v1/catalogue/modifier-groups/{groupId}/send-back
func (h *Handlers) SendBackGroup(w http.ResponseWriter, r *http.Request) error {
	return h.judgeGroup(w, r, false)
}

func (h *Handlers) judgeGroup(w http.ResponseWriter, r *http.Request, approve bool) error {
	b, err := decide(w, r)
	if err != nil {
		return err
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("groupId")
	x, err := h.group(ctx, a, id)
	if err != nil {
		return err
	}
	if err := a.wide(); err != nil {
		return err
	}
	err = h.Change(ctx, x.Merchant.ID, store.Admin(a.id), func(c *core.Change) error {
		g, err := c.Q.GroupForUpdate(ctx, sqlc.GroupForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errGroup
		}
		if err != nil {
			return err
		}
		if err := core.Same(b.UpdatedAt, g.UpdatedAt.Time); err != nil {
			return err
		}
		used, err := c.Q.ItemsOfGroups(ctx, []string{id})
		if err != nil {
			return err
		}
		items := make([]string, len(used))
		for i, u := range used {
			items[i] = u.ID
		}
		p := sqlc.SetGroupVerdictParams{ID: id, AdminID: a.id, Now: store.TS(c.Now), ReviewStatus: rules.ManuallyApproved}
		action, kind, why := "modifier_group.approved", sqlc.MerchantNotificationType("MEAL_OPTIONS_APPROVED"), (*reason)(nil)
		title, message := fmt.Sprintf("Your %q options are cleared", g.Name), fmt.Sprintf("We've reviewed these options and they're good to go on %s.", itemsPhrase(len(items)))
		if approve && g.ReviewStatus == rules.ManuallyApproved {
			return errApproved
		}
		if !approve {
			x, err := h.choose(ctx, c, a, b, sendBackGroup, x.Merchant.CountryID)
			if err != nil {
				return err
			}
			why, p.ReviewStatus, p.RejectionReason = &x, rules.ManuallyRejected, store.Text(x.MerchantMessage)
			action, kind = "modifier_group.sent_back", "MEAL_OPTIONS_REJECTED"
			title, message = fmt.Sprintf("Your %q options need changes", g.Name), fmt.Sprintf("%s\n\nUntil they're fixed, %s using them can't sell.", x.MerchantMessage, itemsPhrase(len(items)))
		}
		if err := c.Q.SetGroupVerdict(ctx, p); err != nil {
			return err
		}
		if err := c.Recheck(ctx, items, false); err != nil {
			return err
		}
		if err := tell(ctx, c, kind, title, message); err != nil {
			return err
		}
		return c.Log(ctx, action, "ModifierGroup", id, review(g.ReviewStatus, string(p.ReviewStatus)), noted(why, b.InternalNote, map[string]any{"menuItemIds": items}))
	})
	if err != nil {
		return err
	}
	return h.Group(w, r)
}

type addOnRow struct {
	addons.View
	// Withheld: customers are not shown it. Its items stay on sale.
	Withheld       bool          `json:"withheld"`
	FlaggedAt      *httpx.Time   `json:"flaggedAt"`
	Merchant       merchantRef   `json:"merchant"`
	Currency       core.Currency `json:"currency"`
	CanActItemWide bool          `json:"canActItemWide"`
}

func (h *Handlers) addOnRows(ctx context.Context, a admin, p sqlc.AdminAddOnsParams) ([]addOnRow, int64, error) {
	p.Countries, p.Reach = a.countries, a.reach
	rows, err := h.Store.Q.AdminAddOns(ctx, p)
	if err != nil || len(rows) == 0 {
		return []addOnRow{}, 0, err
	}
	ids, countries := make([]string, len(rows)), make([]string, len(rows))
	for i, x := range rows {
		ids[i], countries[i] = x.ID, x.CountryId
	}
	views, err := addons.Views(ctx, h.Store.Q, ids)
	if err != nil {
		return nil, 0, err
	}
	money, err := h.currencies(ctx, countries...)
	if err != nil {
		return nil, 0, err
	}
	out := []addOnRow{}
	for _, x := range rows {
		if n := slices.IndexFunc(views, func(v addons.View) bool { return v.ID == x.ID }); n >= 0 {
			out = append(out, addOnRow{View: views[n], Withheld: views[n].Archived || !rules.Visible(views[n].ReviewStatus), FlaggedAt: core.Time(x.FlaggedAt),
				Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId}, Currency: money[x.CountryId], CanActItemWide: a.scope.IsCountryWide()})
		}
	}
	return out, rows[0].Total, nil
}

// AddOns: GET /api/admin/v1/catalogue/add-ons
func (h *Handlers) AddOns(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	out, total, err := h.addOnRows(ctx, a, sqlc.AdminAddOnsParams{CountryID: f.country, MerchantID: f.merchant, ReviewStatus: f.review, Search: f.search,
		PageSize: int32(f.size), PageOffset: int32((f.page - 1) * f.size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	counts, err := h.Store.Q.AdminAddOnCounts(ctx, sqlc.AdminAddOnCountsParams{Countries: a.countries, Reach: a.reach, CountryID: f.country})
	if err != nil {
		return err
	}
	body := core.Paged("addOns", out, total, f.page, f.size)
	body["counts"] = queueCounts{counts.Flagged, counts.Rejected}
	return httpx.OK(w, body)
}

// ApproveAddOn: POST /api/admin/v1/catalogue/add-ons/{addOnId}/approve
func (h *Handlers) ApproveAddOn(w http.ResponseWriter, r *http.Request) error {
	return h.judgeAddOn(w, r, true)
}

// SendBackAddOn: POST /api/admin/v1/catalogue/add-ons/{addOnId}/send-back. The
// reasons are a group's.
func (h *Handlers) SendBackAddOn(w http.ResponseWriter, r *http.Request) error {
	return h.judgeAddOn(w, r, false)
}

func (h *Handlers) judgeAddOn(w http.ResponseWriter, r *http.Request, approve bool) error {
	b, err := decide(w, r)
	if err != nil {
		return err
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("addOnId")
	find := func() (addOnRow, error) {
		rows, _, err := h.addOnRows(ctx, a, sqlc.AdminAddOnsParams{ID: id, PageSize: 1})
		if err != nil {
			return addOnRow{}, err
		}
		if len(rows) == 0 {
			return addOnRow{}, errAddOn
		}
		return rows[0], nil
	}
	x, err := find()
	if err != nil {
		return err
	}
	if err := a.wide(); err != nil {
		return err
	}
	err = h.Change(ctx, x.Merchant.ID, store.Admin(a.id), func(c *core.Change) error {
		was, err := c.Q.AddOnForUpdate(ctx, sqlc.AddOnForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if err != nil {
			return err
		}
		if err := core.Same(b.UpdatedAt, was.UpdatedAt.Time); err != nil {
			return err
		}
		p := sqlc.SetAddOnVerdictParams{ID: id, AdminID: a.id, Now: store.TS(c.Now), ReviewStatus: rules.ManuallyApproved}
		action, kind, why := "add_on.approved", sqlc.MerchantNotificationType("MEAL_OPTIONS_APPROVED"), (*reason)(nil)
		title, message := fmt.Sprintf("Your add-on %q is cleared", was.Name), "We've reviewed this add-on and it's good to go."
		if approve && was.ReviewStatus == rules.ManuallyApproved {
			return errApproved
		}
		if !approve {
			y, err := h.choose(ctx, c, a, b, sendBackGroup, x.Merchant.CountryID)
			if err != nil {
				return err
			}
			why, p.ReviewStatus, p.RejectionReason = &y, rules.ManuallyRejected, store.Text(y.MerchantMessage)
			action, kind = "add_on.sent_back", "MEAL_OPTIONS_REJECTED"
			title, message = fmt.Sprintf("Your add-on %q needs changes", was.Name), y.MerchantMessage+"\n\nUntil it's fixed, customers aren't offered it. The items that use it stay on sale."
		}
		if err := c.Q.SetAddOnVerdict(ctx, p); err != nil {
			return err
		}
		if err := tell(ctx, c, kind, title, message); err != nil {
			return err
		}
		items, err := c.Q.ItemsOfAddOn(ctx, id)
		if err != nil {
			return err
		}
		return c.Log(ctx, action, "AddOn", id, review(was.ReviewStatus, string(p.ReviewStatus)), noted(why, b.InternalNote, map[string]any{"menuItemIds": items}))
	})
	if err != nil {
		return err
	}
	if x, err = find(); err != nil {
		return err
	}
	return httpx.OK(w, x)
}
