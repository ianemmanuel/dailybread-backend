package moderation

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// What happened to a merchant's catalogue, for admins only: read from the audit
// rows each change writes with itself. Nothing here writes.

// HistoryKinds are what has a history of its own.
var HistoryKinds = []string{"items", "offerings", "menus", "modifier-groups", "add-ons"}

var errKind = refuse(http.StatusNotFound, "NOT_FOUND", "There is no such history")

type subject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Outlet is where, of an offering.
	Outlet *core.Ref `json:"outlet"`
	Status string    `json:"status"`
	// RemovedAt: deleted, archived or retired; null while it is there.
	RemovedAt *httpx.Time `json:"removedAt"`
	Merchant  merchantRef `json:"merchant"`
	CreatedAt httpx.Time  `json:"createdAt"`
	UpdatedAt httpx.Time  `json:"updatedAt"`
}

func (h *Handlers) subjects(r *http.Request, a admin, p sqlc.HistorySubjectsParams) ([]subject, int64, error) {
	p.Countries, p.Reach = a.countries, a.reach
	rows, err := h.Store.Q.HistorySubjects(r.Context(), p)
	out, total := make([]subject, len(rows)), int64(0)
	for i, x := range rows {
		total = x.Total
		out[i] = subject{ID: x.ID, Name: x.Name, Status: x.Status, RemovedAt: core.Time(x.GoneAt), Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId},
			CreatedAt: httpx.Time(x.CreatedAt.Time), UpdatedAt: httpx.Time(x.UpdatedAt.Time)}
		if x.OutletId != "" {
			out[i].Outlet = &core.Ref{ID: x.OutletId, Name: x.OutletName}
		}
	}
	return out, total, err
}

// Histories: GET /api/admin/v1/catalogue/history/{kind}: everything of a kind
// there is, and was.
func (h *Handlers) Histories(w http.ResponseWriter, r *http.Request) error {
	kind := r.PathValue("kind")
	if !slices.Contains(HistoryKinds, kind) {
		return errKind
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	state, err := oneOf(r, "state", "current", "removed")
	if err != nil {
		return err
	}
	out, total, err := h.subjects(r, a, sqlc.HistorySubjectsParams{Kind: kind, CountryID: f.country, MerchantID: f.merchant, State: state, Search: f.search,
		PageSize: int32(f.size), PageOffset: int32((f.page - 1) * f.size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	return httpx.OK(w, core.Paged("subjects", out, total, f.page, f.size))
}

type event struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	// About is what the row is of: the subject, or what is part of it.
	About struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"about"`
	Outlet *core.Ref `json:"outlet"`
	Actor  struct {
		Type string  `json:"type"` // ADMIN, MERCHANT or SYSTEM
		Name *string `json:"name"` // null: nobody, or somebody no longer known
	} `json:"actor"`
	Changes json.RawMessage `json:"changes"` // {before, after}
	Reason  pastReason      `json:"reason"`
	// ScheduledChangeID: it was made at the time a scheduled change was set for.
	ScheduledChangeID *string    `json:"scheduledChangeId"`
	CreatedAt         httpx.Time `json:"createdAt"`
}

// History: GET /api/admin/v1/catalogue/history/{kind}/{id}: what happened to it,
// the latest first.
func (h *Handlers) History(w http.ResponseWriter, r *http.Request) error {
	ctx, kind, id := r.Context(), r.PathValue("kind"), r.PathValue("id")
	if !slices.Contains(HistoryKinds, kind) {
		return errKind
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	page, size, err := core.Paging(r, 20, 100)
	if err != nil {
		return err
	}
	about, _, err := h.subjects(r, a, sqlc.HistorySubjectsParams{Kind: kind, ID: id, PageSize: 1})
	if err != nil {
		return err
	}
	if len(about) == 0 {
		return errKind
	}
	rows, err := h.Store.Q.History(ctx, sqlc.HistoryParams{Kind: kind, ID: id, Reach: a.reach, PageSize: int32(size), PageOffset: int32((page - 1) * size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	admins, users, total := []string{}, []string{}, int64(0)
	for _, x := range rows {
		total = x.Total
		if x.AdminId != "" {
			admins = append(admins, x.AdminId)
		} else if x.MerchantUserId != "" {
			users = append(users, x.MerchantUserId)
		}
	}
	names, err := h.Admins.Names(ctx, admins)
	if err != nil {
		return err
	}
	people, err := h.Merchants.UserNames(ctx, h.Store.DB(), users)
	if err != nil {
		return err
	}
	out := make([]event, len(rows))
	for i, x := range rows {
		e := event{ID: x.ID, Action: x.Action, Changes: json.RawMessage("null"), Reason: readReason(x.Metadata), CreatedAt: httpx.Time(x.CreatedAt.Time)}
		e.About.Type, e.About.ID, e.About.Name = x.EntityType, x.EntityId, x.EntityName
		if len(x.Changes) > 0 {
			e.Changes = x.Changes
		}
		if x.OutletId != "" {
			e.Outlet = &core.Ref{ID: x.OutletId, Name: x.OutletName}
		}
		switch {
		case x.AdminId != "":
			e.Actor.Type, e.Actor.Name = "ADMIN", optional(names[x.AdminId])
		case x.MerchantUserId != "":
			e.Actor.Type, e.Actor.Name = "MERCHANT", optional(people[x.MerchantUserId])
		default:
			e.Actor.Type = "SYSTEM"
		}
		var m struct {
			Scheduled *string `json:"scheduledChangeId"`
		}
		_ = json.Unmarshal(x.Metadata, &m)
		e.ScheduledChangeID = m.Scheduled
		out[i] = e
	}
	body := core.Paged("events", out, total, page, size)
	money, err := h.currencies(ctx, about[0].Merchant.CountryID)
	if err != nil {
		return err
	}
	// The amounts in the changes are in the merchant's currency.
	body["subject"], body["currency"] = about[0], money[about[0].Merchant.CountryID]
	return httpx.OK(w, body)
}
