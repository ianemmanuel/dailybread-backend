package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type offeringItem struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	DeletedAt    *httpx.Time `json:"deletedAt"`
	AdminStatus  string      `json:"adminStatus"`
	IsCombo      bool        `json:"isCombo"`
	ReviewStatus string      `json:"reviewStatus"`
	MainImageURL *string     `json:"mainImageUrl"`
}

type offeringOutlet struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	DeletedAt *httpx.Time `json:"deletedAt"`
	CityID    string      `json:"cityId"`
	CityName  *string     `json:"cityName"`
}

type offeringMerchant struct {
	ID                string  `json:"id"`
	LegalBusinessName string  `json:"legalBusinessName"`
	DisplayName       *string `json:"displayName"`
}

type offeringRow struct {
	ID               string           `json:"id"`
	MenuItemID       string           `json:"menuItemId"`
	Item             offeringItem     `json:"item"`
	Outlet           offeringOutlet   `json:"outlet"`
	Merchant         offeringMerchant `json:"merchant"`
	Country          core.Ref         `json:"country"`
	ListPriceMinor   int              `json:"listPriceMinor"`
	Price            rules.PriceRule  `json:"price"` // how the outlet prices it
	Currency         core.Currency    `json:"currency"`
	IsAvailable      bool             `json:"isAvailable"`
	SoldOutUntil     *httpx.Time      `json:"soldOutUntil"`
	AdminStatus      string           `json:"adminStatus"`
	AdminSuspendedAt *httpx.Time      `json:"adminSuspendedAt"`
	AdminHiddenAt    *httpx.Time      `json:"adminHiddenAt"`
	RemovedAt        *httpx.Time      `json:"removedAt"`
	// Blockers: why customers are not shown it, none when they are.
	Blockers          []string    `json:"blockers"`
	MerchantUpdatedAt *httpx.Time `json:"merchantUpdatedAt"`
	CreatedAt         httpx.Time  `json:"createdAt"`
	UpdatedAt         httpx.Time  `json:"updatedAt"`
}

func control(l sqlc.Meal, removed bool) rules.Offering {
	o := rules.Offering{Status: string(l.AdminStatus), Removed: removed}
	if l.AdminSuspendedAt.Valid {
		o.SuspendedAt = &l.AdminSuspendedAt.Time
	}
	if l.AdminHiddenAt.Valid {
		o.HiddenAt = &l.AdminHiddenAt.Time
	}
	return o
}

func first(ts ...pgtype.Timestamp) *httpx.Time {
	for _, t := range ts {
		if t.Valid {
			return core.Time(t)
		}
	}
	return nil
}

func (h *Handlers) offeringRow(x sqlc.AdminOfferingsRow, money core.Currency, w where) offeringRow {
	l, now := x.Meal, h.Now()
	return offeringRow{ID: l.ID, MenuItemID: l.MenuItemId,
		Item: offeringItem{ID: l.MenuItemId, Name: x.ItemName, Status: x.ItemStatus, DeletedAt: core.Time(x.ItemDeletedAt), AdminStatus: x.ItemAdminStatus, IsCombo: x.IsCombo,
			ReviewStatus: string(x.ItemReview), MainImageURL: h.photo(x.ImageKey)},
		Outlet:         offeringOutlet{ID: l.OutletId, Name: x.OutletName, DeletedAt: core.Time(x.OutletDeletedAt), CityID: x.CityId, CityName: optional(x.CityName)},
		Merchant:       offeringMerchant{ID: x.MerchantId, LegalBusinessName: x.LegalBusinessName, DisplayName: optional(x.DisplayName)},
		Country:        core.Ref{ID: x.CountryId, Name: x.CountryName},
		ListPriceMinor: core.RuleOf(l).List(int(x.BasePriceMinor)), Price: core.RuleOf(l), Currency: money, IsAvailable: core.Has(l, now), SoldOutUntil: until(l, now),
		AdminStatus: string(l.AdminStatus), AdminSuspendedAt: core.Time(l.AdminSuspendedAt), AdminHiddenAt: core.Time(l.AdminHiddenAt),
		RemovedAt: first(l.DeletedAt, x.ItemDeletedAt, x.OutletDeletedAt),
		// Of the offering's own removal only: a deleted outlet is a fact of the outlet.
		Blockers: control(l, l.DeletedAt.Valid).Blockers(rules.Item{Deleted: x.ItemDeletedAt.Valid, Status: x.ItemStatus, AdminStatus: x.ItemAdminStatus,
			Review: string(x.ItemReview), GroupUnsolved: x.GroupUnsolved, Incomplete: w.incomplete[l.ID], OffMenu: w.placed[l.ID].OffMenu, SectionHidden: w.placed[l.ID].SectionHidden}),
		MerchantUpdatedAt: core.Time(l.MerchantUpdatedAt), CreatedAt: httpx.Time(l.CreatedAt.Time), UpdatedAt: httpx.Time(l.UpdatedAt.Time)}
}

// where is what outlets' menus, sections and combos say of offerings.
type where struct {
	placed     map[string]sqlc.OfferingPlacementRow
	incomplete map[string]bool
}

func (h *Handlers) where(ctx context.Context, rows []sqlc.AdminOfferingsRow) (where, error) {
	ids, combos := make([]string, len(rows)), []string{}
	for i, x := range rows {
		if ids[i] = x.Meal.ID; x.IsCombo {
			combos = append(combos, x.Meal.MenuItemId)
		}
	}
	out := where{incomplete: map[string]bool{}}
	var err error
	if out.placed, err = core.Placements(ctx, h.Store.Q, ids); err != nil {
		return out, err
	}
	items, err := core.Load(ctx, h.Store.Q, rules.Unique(combos)) // a deleted one says so itself
	for _, i := range items {
		for _, x := range rows {
			if x.Meal.MenuItemId == i.Row.ID {
				out.incomplete[x.Meal.ID] = i.Incomplete(x.Meal.OutletId)
			}
		}
	}
	return out, err
}

// Offerings: GET /api/admin/v1/catalogue/offerings
func (h *Handlers) Offerings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	p := sqlc.AdminOfferingsParams{Countries: a.countries, Reach: a.reach, MerchantID: core.Query(r, "merchant"), OutletID: core.Query(r, "outlet"), Search: core.Query(r, "search"), Now: store.TS(h.Now())}
	if p.CountryID, err = h.country(ctx, a, core.Query(r, "country")); err != nil {
		return err
	}
	if p.State, err = oneOf(r, "merchantState", "available", "unavailable", "draft", "archived", "removed", "all"); err != nil {
		return err
	}
	if p.Control, err = oneOf(r, "control", "none", "hidden", "suspended"); err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	p.PageSize, p.PageOffset = int32(size), int32((page-1)*size) //nolint:gosec // bounded by Paging
	rows, err := h.Store.Q.AdminOfferings(ctx, p)
	if err != nil {
		return err
	}
	counts, err := h.Store.Q.AdminOfferingCounts(ctx, sqlc.AdminOfferingCountsParams{Countries: a.countries, Reach: a.reach, CountryID: p.CountryID, Now: p.Now})
	if err != nil {
		return err
	}
	countries, total := make([]string, len(rows)), int64(0)
	for i, x := range rows {
		countries[i], total = x.CountryId, x.Total
	}
	money, err := h.currencies(ctx, countries...)
	if err != nil {
		return err
	}
	at, err := h.where(ctx, rows)
	if err != nil {
		return err
	}
	out := make([]offeringRow, len(rows))
	for i, x := range rows {
		out[i] = h.offeringRow(x, money[x.CountryId], at)
	}
	body := core.Paged("offerings", out, total, page, size)
	body["counts"] = offeringCounts(counts)
	return httpx.OK(w, body)
}

// offering reads one in scope. A withdrawn one still opens: an audit entry must
// lead to what it was about.
func (h *Handlers) offering(ctx context.Context, a admin, id string) (sqlc.AdminOfferingsRow, error) {
	rows, err := h.Store.Q.AdminOfferings(ctx, sqlc.AdminOfferingsParams{Countries: a.countries, Reach: a.reach, ID: id, State: "all", PageSize: 1})
	if err != nil {
		return sqlc.AdminOfferingsRow{}, err
	}
	if len(rows) == 0 || id == "" {
		return sqlc.AdminOfferingsRow{}, errOffering
	}
	return rows[0], nil
}

// past is one entry of an offering's history.
type past struct {
	ID        string     `json:"id"`
	Action    string     `json:"action"`
	By        *string    `json:"by"`
	CreatedAt httpx.Time `json:"createdAt"`
}

type decision struct {
	past
	Reason pastReason `json:"reason"`
}

// pastReason is why, as it was written then: the snapshot, or the bare text of
// the oldest entries.
type pastReason struct {
	Code            *string `json:"code"`
	Label           *string `json:"label"`
	MerchantMessage *string `json:"merchantMessage"`
	IsOther         bool    `json:"isOther"`
	InternalNote    *string `json:"internalNote"`
	LegacyText      *string `json:"legacyText"`
}

func readReason(metadata []byte) pastReason {
	var m struct {
		Reason       json.RawMessage `json:"reason"`
		InternalNote *string         `json:"internalNote"`
	}
	out := pastReason{}
	if json.Unmarshal(metadata, &m) != nil {
		return out
	}
	var text string
	if json.Unmarshal(m.Reason, &text) == nil && text != "" {
		out.LegacyText = &text
	} else if json.Unmarshal(m.Reason, &out) != nil {
		out = pastReason{}
	}
	out.InternalNote = m.InternalNote
	return out
}

type activity struct {
	past
	Changes json.RawMessage `json:"changes"`
}

func (h *Handlers) history(ctx context.Context, id string) ([]decision, []activity, error) {
	byAdmin, err := h.Store.Q.OfferingHistory(ctx, sqlc.OfferingHistoryParams{ID: id, ByAdmin: true})
	if err != nil {
		return nil, nil, err
	}
	byMerchant, err := h.Store.Q.OfferingHistory(ctx, sqlc.OfferingHistoryParams{ID: id})
	if err != nil {
		return nil, nil, err
	}
	admins, users := make([]string, len(byAdmin)), make([]string, len(byMerchant))
	for i, x := range byAdmin {
		admins[i] = x.AdminId
	}
	for i, x := range byMerchant {
		users[i] = x.MerchantUserId
	}
	names, err := h.Admins.Names(ctx, admins)
	if err != nil {
		return nil, nil, err
	}
	people, err := h.Merchants.UserNames(ctx, h.Store.DB(), users)
	if err != nil {
		return nil, nil, err
	}
	decisions, activities := []decision{}, []activity{}
	for _, x := range byAdmin {
		decisions = append(decisions, decision{past{x.ID, x.Action, optional(names[x.AdminId]), httpx.Time(x.CreatedAt.Time)}, readReason(x.Metadata)})
	}
	for _, x := range byMerchant {
		changes := json.RawMessage(x.Changes)
		if len(changes) == 0 {
			changes = json.RawMessage("null")
		}
		activities = append(activities, activity{past{x.ID, x.Action, optional(people[x.MerchantUserId]), httpx.Time(x.CreatedAt.Time)}, changes})
	}
	return decisions, activities, nil
}

// Offering: GET /api/admin/v1/catalogue/offerings/{offeringId}
func (h *Handlers) Offering(w http.ResponseWriter, r *http.Request) error {
	ctx, id := r.Context(), r.PathValue("offeringId")
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	x, err := h.offering(ctx, a, id)
	if err != nil {
		return err
	}
	money, err := h.currencies(ctx, x.CountryId)
	if err != nil {
		return err
	}
	views, err := h.Views(ctx, h.Store.Q, []string{x.Meal.MenuItemId}, nil) // none when the item is deleted
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AdminItemOutlets(ctx, x.Meal.MenuItemId)
	if err != nil {
		return err
	}
	trading, open, err := h.Merchants.Trading(ctx, h.Store.DB(), x.Meal.OutletId, h.Now())
	if err != nil {
		return err
	}
	at, err := h.where(ctx, []sqlc.AdminOfferingsRow{x})
	if err != nil {
		return err
	}
	decisions, activities, err := h.history(ctx, id)
	if err != nil {
		return err
	}
	latest, err := h.escalations(ctx, a, sqlc.EscalationsParams{OfferingID: id, Most: 1})
	if err != nil {
		return err
	}
	type outlet struct {
		offeringOutlet
		AddressLine1    string  `json:"addressLine1"`
		Neighborhood    *string `json:"neighborhood"`
		Status          string  `json:"status"`
		ReviewStatus    string  `json:"reviewStatus"`
		ClearanceStatus string  `json:"clearanceStatus"`
		IsTrading       bool    `json:"isTrading"`
		IsOpenNow       bool    `json:"isOpenNow"`
	}
	out := struct {
		offeringRow
		Outlet outlet `json:"outlet"`
		// Definition is the whole item, null once the merchant deleted it.
		Definition *core.ItemView `json:"definition"`
		// Listable: customers can be shown it, as far as the menu goes.
		Listable        bool       `json:"listable"`
		ItemOutletCount int        `json:"itemOutletCount"`
		Decisions       []decision `json:"decisions"`
		Activity        []activity `json:"activity"`
		Escalation      any        `json:"escalation"`
	}{offeringRow: h.offeringRow(x, money[x.CountryId], at), ItemOutletCount: len(rows), Decisions: decisions, Activity: activities}
	out.Outlet = outlet{out.offeringRow.Outlet, x.AddressLine1, core.Str(x.Neighborhood), x.OutletStatus, x.OutletReviewStatus, x.OutletClearance, trading, open}
	out.Listable = len(out.Blockers) == 0
	if len(views) > 0 {
		out.Definition = &views[0]
	}
	e := map[string]any{"canEscalate": a.scope.Tier() == iam.TierMarket, "latest": nil}
	if len(latest) > 0 {
		e["latest"] = latest[0]
	}
	out.Escalation = e
	return httpx.OK(w, out)
}

// controls are what each does and says. Hiding is quiet; a suspension is told,
// without its reason.
var controls = map[string]struct {
	audit, reason  string
	notice         sqlc.MerchantNotificationType
	title, message string
}{
	"hide":      {audit: "meal.hidden", reason: hideOffering},
	"unhide":    {audit: "meal.unhidden"},
	"suspend":   {"meal.suspended", suspendOffer, "MEAL_SUSPENDED", "%s has been paused at %s by DailyBread", "It's off the marketplace at this location until we lift this. Your other locations are not affected, and you can still edit it."},
	"reinstate": {"meal.reinstated", "", "MEAL_REINSTATED", "%s is back on your menu at %s", "We've lifted the pause at this location."},
}

// Control: POST /api/admin/v1/catalogue/offerings/{offeringId}/hide, /unhide,
// /suspend and /reinstate. The route names the action, so that no request can
// pick a stronger one than its permission admitted.
func (h *Handlers) Control(action string) httpx.HandlerFunc {
	s := controls[action]
	return func(w http.ResponseWriter, r *http.Request) error {
		b, err := decide(w, r)
		if err != nil {
			return err
		}
		if b.ExpectedStatus == "" || b.ExpectedHidden == nil {
			return errExpected
		}
		ctx, id := r.Context(), r.PathValue("offeringId")
		a, err := h.admin(r)
		if err != nil {
			return err
		}
		x, err := h.offering(ctx, a, id)
		if err != nil {
			return err
		}
		err = h.Change(ctx, x.MerchantId, store.Admin(a.id), func(c *core.Change) error {
			l, err := c.Q.OfferingForControl(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return errOffering
			}
			if err != nil {
				return err
			}
			if string(l.AdminStatus) != b.ExpectedStatus || l.AdminHiddenAt.Valid != *b.ExpectedHidden {
				return errStatus
			}
			next, err := control(l, l.DeletedAt.Valid || x.ItemDeletedAt.Valid || x.OutletDeletedAt.Valid).Control(action, c.Now)
			if err != nil {
				return err
			}
			var why *reason
			if s.reason != "" {
				y, err := h.choose(ctx, c, a, b, s.reason, x.CountryId)
				if err != nil {
					return err
				}
				why = &y
			}
			if err := c.Q.SetOfferingControl(ctx, sqlc.SetOfferingControlParams{ID: id, AdminStatus: sqlc.MealStatus(next.Status), SuspendedAt: store.TSPtr(next.SuspendedAt),
				HiddenAt: store.TSPtr(next.HiddenAt), Now: store.TS(c.Now)}); err != nil {
				return err
			}
			title := ""
			if s.title != "" {
				title = fmt.Sprintf(s.title, x.ItemName, x.OutletName)
			}
			if err := tell(ctx, c, s.notice, title, s.message); err != nil {
				return err
			}
			state := func(status string, hiddenAt *time.Time) map[string]any {
				return map[string]any{"adminStatus": status, "hidden": hiddenAt != nil}
			}
			was := control(l, false)
			return c.Log(ctx, s.audit, "Meal", id, map[string]any{"before": state(was.Status, was.HiddenAt), "after": state(next.Status, next.HiddenAt)},
				noted(why, b.InternalNote, map[string]any{"outletId": l.OutletId, "menuItemId": l.MenuItemId, "merchantId": x.MerchantId}))
		})
		if err != nil {
			return err
		}
		return h.Offering(w, r)
	}
}
