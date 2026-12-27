package moderation

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// A market admin who finds no reason that fits hands one offering to one admin of
// the country, who may use "Other". Pending, then resolved; nothing more.

const (
	noteLeast = 10
	noteMost  = 1000
)

var (
	errMarketOnly = refuse(http.StatusForbidden, "ESCALATION_MARKET_ONLY", `Escalation is for market admins. Country and global admins can act with "Other" themselves.`)
	errRecipient  = refuse(http.StatusBadRequest, "INVALID_RECIPIENT", "That admin cannot receive this escalation")
	errPending    = refuse(http.StatusConflict, "ESCALATION_ALREADY_PENDING", "This offering already has an open escalation")
	errResolved   = refuse(http.StatusConflict, "ESCALATION_ALREADY_RESOLVED", "This escalation is already resolved")
)

type escalation struct {
	ID              string         `json:"id"`
	Status          string         `json:"status"`
	Note            string         `json:"note"`
	RequestedAction *string        `json:"requestedAction"`
	ResolutionNote  *string        `json:"resolutionNote"`
	CreatedAt       httpx.Time     `json:"createdAt"`
	ResolvedAt      *httpx.Time    `json:"resolvedAt"`
	OfferingID      string         `json:"offeringId"`
	MenuItemID      string         `json:"menuItemId"`
	ItemName        string         `json:"itemName"`
	OutletID        string         `json:"outletId"`
	OutletName      string         `json:"outletName"`
	CountryName     string         `json:"countryName"`
	CreatedBy       core.AdminRef  `json:"createdBy"`
	AssignedTo      core.AdminRef  `json:"assignedTo"`
	ResolvedBy      *core.AdminRef `json:"resolvedBy"`
	CanResolve      bool           `json:"canResolve"`
}

func (h *Handlers) escalations(ctx context.Context, a admin, p sqlc.EscalationsParams) ([]escalation, error) {
	p.Countries, p.Reach = a.countries, a.reach
	rows, err := h.Store.Q.Escalations(ctx, p)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, x := range rows {
		ids = append(ids, x.MealEscalation.CreatedById, x.MealEscalation.AssignedToId, x.MealEscalation.ResolvedById.String)
	}
	names, err := h.Admins.Names(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := []escalation{}
	for _, x := range rows {
		e := x.MealEscalation
		v := escalation{ID: e.ID, Status: string(e.Status), Note: e.Note, RequestedAction: core.Str(e.RequestedAction), ResolutionNote: core.Str(e.ResolutionNote),
			CreatedAt: httpx.Time(e.CreatedAt.Time), ResolvedAt: core.Time(e.ResolvedAt), OfferingID: e.MealId, MenuItemID: e.MenuItemId, ItemName: x.ItemName,
			OutletID: e.OutletId, OutletName: x.OutletName, CountryName: x.CountryName, CreatedBy: core.AdminRef{ID: e.CreatedById, Name: names[e.CreatedById]},
			AssignedTo: core.AdminRef{ID: e.AssignedToId, Name: names[e.AssignedToId]}, CanResolve: e.Status == "PENDING" && a.scope.IsCountryWide()}
		if e.ResolvedById.Valid {
			v.ResolvedBy = &core.AdminRef{ID: e.ResolvedById.String, Name: names[e.ResolvedById.String]}
		}
		out = append(out, v)
	}
	return out, nil
}

// Escalations: GET /api/admin/v1/catalogue/escalations
func (h *Handlers) Escalations(w http.ResponseWriter, r *http.Request) error {
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	status, err := oneOf(r, "status", "PENDING", "RESOLVED")
	if err != nil {
		return err
	}
	out, err := h.escalations(r.Context(), a, sqlc.EscalationsParams{Status: status, OfferingID: core.Query(r, "offeringId"), Most: 50})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"escalations": out})
}

// escalating is the market admin and the offering they ask about.
func (h *Handlers) escalating(r *http.Request) (admin, sqlc.AdminOfferingsRow, error) {
	a, err := h.admin(r)
	if err != nil {
		return a, sqlc.AdminOfferingsRow{}, err
	}
	if a.scope.Tier() != iam.TierMarket {
		return a, sqlc.AdminOfferingsRow{}, errMarketOnly
	}
	x, err := h.offering(r.Context(), a, r.PathValue("offeringId"))
	return a, x, err
}

// Recipients: GET /api/admin/v1/catalogue/offerings/{offeringId}/escalation-recipients
func (h *Handlers) Recipients(w http.ResponseWriter, r *http.Request) error {
	_, x, err := h.escalating(r)
	if err != nil {
		return err
	}
	out, err := h.Admins.CountryModerators(r.Context(), h.Store.DB(), x.CountryId)
	if err != nil {
		return err
	}
	if out == nil {
		out = []core.AdminRef{}
	}
	return httpx.OK(w, map[string]any{"recipients": out})
}

// Escalate: POST /api/admin/v1/catalogue/offerings/{offeringId}/escalate
func (h *Handlers) Escalate(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		AssignedToID    string `json:"assignedToId"`
		Note            string `json:"note"`
		RequestedAction string `json:"requestedAction"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx := r.Context()
	a, x, err := h.escalating(r)
	if err != nil {
		return err
	}
	b.Note = strings.TrimSpace(b.Note)
	if n := len([]rune(b.Note)); n < noteLeast || n > noteMost {
		return refuse(http.StatusBadRequest, "ESCALATION_NOTE_REQUIRED", "Say why, in 10 to 1000 characters")
	}
	if b.RequestedAction != "" && !slices.Contains(reasonActions, b.RequestedAction) {
		return refuse(http.StatusBadRequest, "INVALID_REQUESTED_ACTION", "Unknown requested action")
	}
	id := ""
	// Under the merchant's lock, so that two cannot both find none open.
	err = h.Change(ctx, x.MerchantId, store.Admin(a.id), func(c *core.Change) error {
		can, err := h.Admins.CountryModerators(ctx, c.Tx.Tx, x.CountryId)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(can, func(m core.AdminRef) bool { return m.ID == b.AssignedToID }) {
			return errRecipient
		}
		if open, err := c.Q.HasPendingEscalation(ctx, x.Meal.ID); err != nil {
			return err
		} else if open {
			return errPending
		}
		if id, err = c.Q.InsertEscalation(ctx, sqlc.InsertEscalationParams{OfferingID: x.Meal.ID, ItemID: x.Meal.MenuItemId, OutletID: x.Meal.OutletId, CountryID: x.CountryId,
			RequestedAction: store.Text(b.RequestedAction), Note: b.Note, CreatedBy: a.id, AssignedTo: b.AssignedToID, Now: store.TS(c.Now)}); err != nil {
			return err
		}
		return c.Log(ctx, "meal_escalation.created", "MealEscalation", id, map[string]any{"after": map[string]any{"status": "PENDING", "assignedToId": b.AssignedToID}},
			map[string]any{"mealId": x.Meal.ID, "menuItemId": x.Meal.MenuItemId, "countryId": x.CountryId, "requestedAction": optional(b.RequestedAction)})
	})
	if err != nil {
		return err
	}
	out, err := h.escalations(ctx, a, sqlc.EscalationsParams{ID: id, Most: 1})
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return errOffering
	}
	return httpx.Created(w, out[0])
}

// Resolve: POST /api/admin/v1/catalogue/escalations/{id}/resolve
func (h *Handlers) Resolve(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Note string `json:"note"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("id")
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	if !a.scope.IsCountryWide() {
		return refuse(http.StatusForbidden, "ESCALATION_RESOLVE_FORBIDDEN", "A country or global admin resolves escalations")
	}
	b.Note = strings.TrimSpace(b.Note)
	if len([]rune(b.Note)) > noteMost {
		return httpx.Validation(httpx.FieldError{Field: "note", Message: "must be at most 1000 characters"})
	}
	find := func() (escalation, error) {
		out, err := h.escalations(ctx, a, sqlc.EscalationsParams{ID: id, Most: 1})
		if err != nil {
			return escalation{}, err
		}
		if len(out) == 0 {
			return escalation{}, refuse(http.StatusNotFound, "NOT_FOUND", "Escalation not found")
		}
		return out[0], nil
	}
	e, err := find()
	if err != nil {
		return err
	}
	now := h.Now()
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		n, err := tx.Q.ResolveEscalation(ctx, sqlc.ResolveEscalationParams{ID: id, AdminID: a.id, Note: store.Text(b.Note), Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errResolved
		}
		return tx.Audit(ctx, store.Admin(a.id), "meal_escalation.resolved", "MealEscalation", id,
			map[string]any{"before": map[string]any{"status": "PENDING"}, "after": map[string]any{"status": "RESOLVED"}},
			map[string]any{"mealId": e.OfferingID, "resolutionNote": optional(b.Note)}, now)
	})
	if err != nil {
		return err
	}
	if e, err = find(); err != nil {
		return err
	}
	return httpx.OK(w, e)
}
