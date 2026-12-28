package moderation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// exportMost is the most rows an export returns.
const exportMost = 5000

type itemRow struct {
	ID             string  `json:"id"`
	MerchantID     string  `json:"merchantId"`
	Name           string  `json:"name"`
	Description    *string `json:"description"`
	BasePriceMinor int     `json:"basePriceMinor"`
	MainImageURL   *string `json:"mainImageUrl"`
	Status         string  `json:"status"`
	IsCombo        bool    `json:"isCombo"`
	AdminStatus    string  `json:"adminStatus"`
	core.ReviewView
	FlaggedAt   *httpx.Time   `json:"flaggedAt"`
	OutletCount int           `json:"outletCount"`
	Currency    core.Currency `json:"currency"`
	Section     *core.Ref     `json:"section"`
	Merchant    merchantRef   `json:"merchant"`
	CreatedAt   httpx.Time    `json:"createdAt"`
	UpdatedAt   httpx.Time    `json:"updatedAt"`
}

func (h *Handlers) itemQuery(r *http.Request, a admin) (sqlc.AdminItemsParams, error) {
	p := sqlc.AdminItemsParams{Countries: a.countries, Reach: a.reach, MerchantID: core.Query(r, "merchant"), OutletID: core.Query(r, "outlet"), Search: core.Query(r, "search")}
	var err error
	if p.CountryID, err = h.country(r.Context(), a, core.Query(r, "country")); err != nil {
		return p, err
	}
	if p.ReviewStatus, err = oneOf(r, "reviewStatus", reviews...); err != nil {
		return p, err
	}
	if p.AdminStatus, err = oneOf(r, "adminStatus", rules.Active, rules.Suspended, rules.Banned); err != nil {
		return p, err
	}
	if p.Status, err = oneOf(r, "status", rules.Draft, rules.Active, rules.Archived); err != nil {
		return p, err
	}
	p.FlagReason, err = oneOf(r, "flagReason", rules.ItemFlags...)
	return p, err
}

func (h *Handlers) itemRows(ctx context.Context, rows []sqlc.AdminItemsRow) ([]itemRow, error) {
	ids := make([]string, len(rows))
	for i, x := range rows {
		ids[i] = x.CountryId
	}
	money, err := h.currencies(ctx, ids...)
	if err != nil {
		return nil, err
	}
	out := make([]itemRow, len(rows))
	for i, x := range rows {
		out[i] = itemRow{ID: x.ID, MerchantID: x.MerchantId, Name: x.Name, Description: core.Str(x.Description), BasePriceMinor: int(x.BasePriceMinor), MainImageURL: h.photo(x.ImageKey),
			Status: x.Status, IsCombo: x.IsCombo, AdminStatus: x.AdminStatus, ReviewView: core.ReviewOf(x.ReviewStatus, x.FlagReasons, x.RejectionReason), FlaggedAt: core.Time(x.FlaggedAt),
			OutletCount: int(x.Outlets), Currency: money[x.CountryId], Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId},
			CreatedAt: httpx.Time(x.CreatedAt.Time), UpdatedAt: httpx.Time(x.UpdatedAt.Time)}
		if x.SectionId.Valid {
			out[i].Section = &core.Ref{ID: x.SectionId.String, Name: x.SectionName}
		}
	}
	return out, nil
}

// Items: GET /api/admin/v1/catalogue/items
func (h *Handlers) Items(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	p, err := h.itemQuery(r, a)
	if err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p.PageSize, p.PageOffset = int32(size), int32((page-1)*size) //nolint:gosec // bounded by Paging
	rows, err := h.Store.Q.AdminItems(ctx, p)
	if err != nil {
		return err
	}
	counts, err := h.Store.Q.AdminItemCounts(ctx, sqlc.AdminItemCountsParams{Countries: a.countries, Reach: a.reach, CountryID: p.CountryID})
	if err != nil {
		return err
	}
	out, err := h.itemRows(ctx, rows)
	if err != nil {
		return err
	}
	total := int64(0)
	if len(rows) > 0 {
		total = rows[0].Total
	}
	body := core.Paged("items", out, total, page, size)
	body["counts"] = itemCounts(counts) // of the whole scope, so an empty queue can say so
	return httpx.OK(w, body)
}

// ExportItems: GET /api/admin/v1/catalogue/items/export: the list's own filters.
func (h *Handlers) ExportItems(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	p, err := h.itemQuery(r, a)
	if err != nil {
		return err
	}
	p.PageSize = exportMost
	rows, err := h.Store.Q.AdminItems(ctx, p)
	if err != nil {
		return err
	}
	list, err := h.itemRows(ctx, rows)
	if err != nil {
		return err
	}
	cells := make([][]string, len(list))
	for i, x := range list {
		section := ""
		if x.Section != nil {
			section = x.Section.Name
		}
		// An amount means nothing without its currency and scale: each row names both.
		cells[i] = []string{x.Name, x.Merchant.LegalBusinessName, section, strconv.Itoa(x.BasePriceMinor), x.Currency.Code, strconv.Itoa(x.Currency.MinorUnitDigits),
			x.Status, x.ReviewStatus, strings.Join(x.FlagReasons, " | "), x.AdminStatus, strconv.Itoa(x.OutletCount), rows[i].CreatedAt.Time.UTC().Format("2006-01-02")}
	}
	return core.WriteCSV(w, "menu-items", h.Now(), []string{"Item", "Merchant", "Section", "Price (minor units)", "Currency", "Currency minor unit digits", "On the menu", "Review",
		"Flag reasons", "Platform status", "Outlets", "Created"}, cells)
}

func (h *Handlers) item(ctx context.Context, a admin, id string) (sqlc.AdminItemInScopeRow, error) {
	x, err := h.Store.Q.AdminItemInScope(ctx, sqlc.AdminItemInScopeParams{ID: id, Countries: a.countries, Reach: a.reach})
	if errors.Is(err, pgx.ErrNoRows) {
		return x, errItem
	}
	return x, err
}

// groupPart is a group on an item, as a moderator reads it.
type groupPart struct {
	core.GroupView
	// BlocksItem: every item using it is off the marketplace until it is resolved.
	BlocksItem bool `json:"blocksItem"`
	// UsedByCount: how many items the decision would move.
	UsedByCount int `json:"usedByCount"`
}

func (h *Handlers) groupParts(ctx context.Context, views []core.GroupView) ([]groupPart, error) {
	ids := make([]string, len(views))
	for i, g := range views {
		ids[i] = g.ID
	}
	used, err := h.Store.Q.ItemsOfGroups(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]groupPart, len(views))
	for i, g := range views {
		out[i] = groupPart{GroupView: g, BlocksItem: !rules.Visible(g.ReviewStatus)}
		for _, u := range used {
			if u.GroupId == g.ID {
				out[i].UsedByCount++
			}
		}
	}
	return out, nil
}

type itemOutlet struct {
	OfferingID         string          `json:"offeringId"`
	OutletID           string          `json:"outletId"`
	OutletName         string          `json:"outletName"`
	OutletAddress      string          `json:"outletAddress"`
	OutletCity         *string         `json:"outletCity"`
	OutletStatus       string          `json:"outletStatus"`
	OutletReviewStatus string          `json:"outletReviewStatus"`
	OutletClearance    string          `json:"outletClearance"`
	IsAvailable        bool            `json:"isAvailable"`
	SoldOutUntil       *httpx.Time     `json:"soldOutUntil"`
	Price              rules.PriceRule `json:"price"`
	ListPriceMinor     int             `json:"listPriceMinor"`
	AdminStatus        string          `json:"adminStatus"`
	AdminHiddenAt      *httpx.Time     `json:"adminHiddenAt"`
}

// until is when a sold-out offering is back by itself.
func until(o sqlc.Meal, now time.Time) *httpx.Time {
	if core.Has(o, now) {
		return nil
	}
	return core.Time(o.SoldOutUntil)
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Item: GET /api/admin/v1/catalogue/items/{itemId}
func (h *Handlers) Item(w http.ResponseWriter, r *http.Request) error {
	ctx, id := r.Context(), r.PathValue("itemId")
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	x, err := h.item(ctx, a, id)
	if err != nil {
		return err
	}
	views, err := h.Views(ctx, h.Store.Q, []string{id}, nil)
	if err != nil {
		return err
	}
	if len(views) == 0 {
		return errItem
	}
	groups, err := h.groupParts(ctx, views[0].Groups)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AdminItemOutlets(ctx, id)
	if err != nil {
		return err
	}
	money, err := h.currencies(ctx, x.CountryId)
	if err != nil {
		return err
	}
	outlets, now := []itemOutlet{}, h.Now()
	for _, o := range rows {
		if a.reach != nil && !slices.Contains(a.reach, o.OutletId) {
			continue // counted below: a row there would only answer 404
		}
		rule, here := core.RuleFrom(o.PriceMinorOverride, o.PriceAdjustmentMinor, o.PriceAdjustmentBps), sqlc.Meal{IsAvailable: o.IsAvailable, SoldOutUntil: o.SoldOutUntil}
		outlets = append(outlets, itemOutlet{OfferingID: o.ID, OutletID: o.OutletId, OutletName: o.OutletName, OutletAddress: o.AddressLine1, OutletCity: optional(o.CityName),
			OutletStatus: o.OutletStatus, OutletReviewStatus: o.OutletReviewStatus, OutletClearance: o.OutletClearance, IsAvailable: core.Has(here, now), SoldOutUntil: until(here, now),
			Price: rule, ListPriceMinor: rule.List(int(o.BasePriceMinor)), AdminStatus: o.AdminStatus, AdminHiddenAt: core.Time(o.AdminHiddenAt)})
	}
	return httpx.OK(w, struct {
		core.ItemView
		Groups                  []groupPart   `json:"groups"`
		Offerings               *struct{}     `json:"offerings,omitempty"` // the outlets below say it with more
		Merchant                merchantRef   `json:"merchant"`
		Currency                core.Currency `json:"currency"`
		FlaggedAt               *httpx.Time   `json:"flaggedAt"`
		AdminSuspendedAt        *httpx.Time   `json:"adminSuspendedAt"`
		AdminBannedAt           *httpx.Time   `json:"adminBannedAt"`
		Outlets                 []itemOutlet  `json:"outlets"`
		OutletCount             int           `json:"outletCount"`
		OutsideScopeOutletCount int           `json:"outsideScopeOutletCount"`
		CanActItemWide          bool          `json:"canActItemWide"`
	}{ItemView: views[0], Groups: groups, Merchant: merchantRef{x.MenuItem.MerchantId, x.LegalBusinessName, x.CountryId}, Currency: money[x.CountryId],
		FlaggedAt: core.Time(x.MenuItem.FlaggedAt), AdminSuspendedAt: core.Time(x.MenuItem.AdminSuspendedAt), AdminBannedAt: core.Time(x.MenuItem.AdminBannedAt),
		Outlets: outlets, OutletCount: len(rows), OutsideScopeOutletCount: len(rows) - len(outlets), CanActItemWide: a.scope.IsCountryWide()})
}

// on runs a decision about an item: in scope, item-wide, and on the row as it is
// now, under its merchant's lock.
func (h *Handlers) on(r *http.Request, a admin, fn func(ctx context.Context, c *core.Change, item sqlc.MenuItem, countryID string) error) error {
	ctx, id := r.Context(), r.PathValue("itemId")
	x, err := h.item(ctx, a, id)
	if err != nil {
		return err
	}
	if err := a.wide(); err != nil {
		return err
	}
	return h.Change(ctx, x.MenuItem.MerchantId, store.Admin(a.id), func(c *core.Change) error {
		item, err := c.Q.ItemForUpdate(ctx, sqlc.ItemForUpdateParams{ID: id, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errItem
		}
		if err != nil {
			return err
		}
		return fn(ctx, c, item, x.CountryId)
	})
}

// ApproveItem: POST /api/admin/v1/catalogue/items/{itemId}/approve
func (h *Handlers) ApproveItem(w http.ResponseWriter, r *http.Request) error {
	return h.judgeItem(w, r, true)
}

// SendBackItem: POST /api/admin/v1/catalogue/items/{itemId}/send-back. It asks
// for a revision: the merchant's next edit is screened and may return here.
func (h *Handlers) SendBackItem(w http.ResponseWriter, r *http.Request) error {
	return h.judgeItem(w, r, false)
}

func (h *Handlers) judgeItem(w http.ResponseWriter, r *http.Request, approve bool) error {
	b, err := decide(w, r)
	if err != nil {
		return err
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	err = h.on(r, a, func(ctx context.Context, c *core.Change, item sqlc.MenuItem, countryID string) error {
		if err := core.Same(b.UpdatedAt, item.UpdatedAt.Time); err != nil {
			return err
		}
		if item.Status == rules.Draft {
			return errDraft
		}
		p := sqlc.SetItemVerdictParams{ID: item.ID, AdminID: a.id, Now: store.TS(c.Now)}
		if !approve {
			why, err := choose(ctx, c.Q, a, b, sendBackItem, countryID)
			if err != nil {
				return err
			}
			p.ReviewStatus, p.RejectionReason = rules.ManuallyRejected, store.Text(why.MerchantMessage)
			if err := c.Q.SetItemVerdict(ctx, p); err != nil {
				return err
			}
			if err := tell(ctx, c, "MEAL_REJECTED", item.Name+" needs changes before it can sell", why.MerchantMessage); err != nil {
				return err
			}
			return c.Log(ctx, "menu_item.sent_back", "MenuItem", item.ID, review(item.ReviewStatus, rules.ManuallyRejected), noted(&why, b.InternalNote, nil))
		}
		if item.ReviewStatus == rules.ManuallyApproved {
			return errApproved
		}
		now, err := core.Load(ctx, c.Q, []string{item.ID})
		if err != nil {
			return err
		}
		held := []string{}
		for _, g := range now[0].Groups {
			if !rules.Visible(string(g.Row.ReviewStatus)) {
				held = append(held, g.Row.Name)
			}
		}
		if err := rules.Approvable(held); err != nil {
			return err
		}
		p.ReviewStatus = rules.ManuallyApproved
		if err := c.Q.SetItemVerdict(ctx, p); err != nil {
			return err
		}
		if err := tell(ctx, c, "MEAL_APPROVED", item.Name+" is cleared", "We've reviewed this item and it's good to go. It'll show on your menu as normal."); err != nil {
			return err
		}
		return c.Log(ctx, "menu_item.approved", "MenuItem", item.ID, review(item.ReviewStatus, rules.ManuallyApproved), noted(nil, b.InternalNote, nil))
	})
	if err != nil {
		return err
	}
	return h.Item(w, r)
}

// sanctions are what each does and says. The admin's reason is not told: it is
// kept in the audit trail.
var sanctions = map[string]struct {
	audit, reason  string
	notice         sqlc.MerchantNotificationType
	title, message string
}{
	"suspend":   {"menu_item.suspended", suspendItem, "MEAL_SUSPENDED", "%s has been paused by DailyBread", "It's off the marketplace at every location until we lift this. You can still edit it."},
	"ban":       {"menu_item.banned", banItem, "MEAL_BANNED", "%s has been removed by DailyBread", "It can no longer be sold or edited."},
	"reinstate": {"menu_item.reinstated", "", "MEAL_REINSTATED", "%s is back on your menu", "We've lifted the pause. It can sell again wherever you offer it."},
	"unban":     {"menu_item.unbanned", "", "MEAL_REINSTATED", "%s is back on your menu", "We've lifted the removal. You can edit it again, and it can sell wherever you offer it."},
}

// SanctionItem: POST /api/admin/v1/catalogue/items/{itemId}/status: suspend,
// ban, or lift either, from the state the admin saw.
func (h *Handlers) SanctionItem(w http.ResponseWriter, r *http.Request) error {
	b, err := decide(w, r)
	if err != nil {
		return err
	}
	if b.ExpectedStatus == "" {
		return errExpected
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	err = h.on(r, a, func(ctx context.Context, c *core.Change, item sqlc.MenuItem, countryID string) error {
		if b.ExpectedStatus != string(item.AdminStatus) {
			return errStatus
		}
		action, err := rules.Sanction(string(item.AdminStatus), b.Status)
		if err != nil {
			return err
		}
		s := sanctions[action]
		var why *reason
		if s.reason != "" {
			x, err := choose(ctx, c.Q, a, b, s.reason, countryID)
			if err != nil {
				return err
			}
			why = &x
		}
		if err := c.Q.SetItemSanction(ctx, sqlc.SetItemSanctionParams{ID: item.ID, AdminStatus: sqlc.MealStatus(b.Status), Now: store.TS(c.Now)}); err != nil {
			return err
		}
		if err := tell(ctx, c, s.notice, fmt.Sprintf(s.title, item.Name), s.message); err != nil {
			return err
		}
		return c.Log(ctx, s.audit, "MenuItem", item.ID,
			map[string]any{"before": map[string]any{"adminStatus": item.AdminStatus}, "after": map[string]any{"adminStatus": b.Status}}, noted(why, b.InternalNote, nil))
	})
	if err != nil {
		return err
	}
	return h.Item(w, r)
}
