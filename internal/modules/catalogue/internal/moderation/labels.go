package moderation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The queue of labels: the names of published menus and of sections. Held, one is
// replaced by a neutral heading and nothing under it goes off sale, so a verdict
// is about the words and nothing else.

var errLabel = refuse(http.StatusNotFound, "NOT_FOUND", "Label not found")

type labelRow struct {
	Kind        string  `json:"kind"` // MENU or SECTION
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	core.ReviewView
	// ShownAs is what customers read in its place now: its name once cleared.
	ShownAs    string      `json:"shownAs"`
	FlaggedAt  *httpx.Time `json:"flaggedAt"`
	ReviewedAt *httpx.Time `json:"reviewedAt"`
	// ItemCount and OutletCount are what is under it, all still on sale.
	ItemCount      int         `json:"itemCount"`
	OutletCount    int         `json:"outletCount"`
	Merchant       merchantRef `json:"merchant"`
	CanActItemWide bool        `json:"canActItemWide"`
	UpdatedAt      httpx.Time  `json:"updatedAt"`
}

func (h *Handlers) labels(ctx context.Context, a admin, p sqlc.AdminLabelsParams) ([]labelRow, int64, error) {
	p.Countries, p.Reach = a.countries, a.reach
	rows, err := h.Store.Q.AdminLabels(ctx, p)
	if err != nil || len(rows) == 0 {
		return []labelRow{}, 0, err
	}
	out := make([]labelRow, len(rows))
	for i, x := range rows {
		shown := rules.MenuHeading(x.Name, string(x.ReviewStatus))
		if x.Kind == core.SectionLabel {
			shown = rules.SectionHeading(x.Name, string(x.ReviewStatus))
		}
		out[i] = labelRow{Kind: x.Kind, ID: x.ID, Name: x.Name, Description: core.Str(x.Description), ReviewView: core.ReviewOf(x.ReviewStatus, x.FlagReasons, x.RejectionReason),
			ShownAs: shown, FlaggedAt: core.Time(x.FlaggedAt), ReviewedAt: core.Time(x.ReviewedAt), ItemCount: int(x.Items), OutletCount: int(x.Outlets),
			Merchant: merchantRef{x.MerchantId, x.LegalBusinessName, x.CountryId}, CanActItemWide: a.scope.IsCountryWide(), UpdatedAt: httpx.Time(x.UpdatedAt.Time)}
	}
	return out, rows[0].Total, nil
}

// Labels: GET /api/admin/v1/catalogue/labels
func (h *Handlers) Labels(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	kind, err := oneOf(r, "kind", core.MenuLabel, core.SectionLabel)
	if err != nil {
		return err
	}
	out, total, err := h.labels(ctx, a, sqlc.AdminLabelsParams{Kind: kind, CountryID: f.country, MerchantID: f.merchant, ReviewStatus: f.review, Search: f.search,
		PageSize: int32(f.size), PageOffset: int32((f.page - 1) * f.size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	counts, err := h.Store.Q.AdminLabelCounts(ctx, sqlc.AdminLabelCountsParams{Countries: a.countries, Reach: a.reach, CountryID: f.country})
	if err != nil {
		return err
	}
	body := core.Paged("labels", out, total, f.page, f.size)
	body["counts"] = queueCounts{counts.Flagged, counts.Rejected}
	return httpx.OK(w, body)
}

// ApproveLabel: POST /api/admin/v1/catalogue/labels/{kind}/{labelId}/approve
func (h *Handlers) ApproveLabel(w http.ResponseWriter, r *http.Request) error {
	return h.judgeLabel(w, r, true)
}

// SendBackLabel: POST /api/admin/v1/catalogue/labels/{kind}/{labelId}/send-back.
// The reasons are a group's: they are about words.
func (h *Handlers) SendBackLabel(w http.ResponseWriter, r *http.Request) error {
	return h.judgeLabel(w, r, false)
}

func (h *Handlers) judgeLabel(w http.ResponseWriter, r *http.Request, approve bool) error {
	b, err := decide(w, r)
	if err != nil {
		return err
	}
	a, err := h.admin(r)
	if err != nil {
		return err
	}
	ctx, id, kind := r.Context(), r.PathValue("labelId"), strings.ToUpper(r.PathValue("kind"))
	find := func() (labelRow, error) {
		if id == "" || (kind != core.MenuLabel && kind != core.SectionLabel) {
			return labelRow{}, errLabel
		}
		rows, _, err := h.labels(ctx, a, sqlc.AdminLabelsParams{Kind: kind, ID: id, PageSize: 1})
		if err != nil {
			return labelRow{}, err
		}
		if len(rows) == 0 {
			return labelRow{}, errLabel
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
		what, entity, action, was, err := "menu", "CatalogueMenu", "catalogue_menu", sqlc.ProfileReviewStatus(""), error(nil)
		var seen httpx.Time
		if kind == core.MenuLabel {
			m, e := c.Q.MenuForUpdate(ctx, sqlc.MenuForUpdateParams{ID: id, MerchantID: c.MerchantID})
			was, seen, err = m.ReviewStatus, httpx.Time(m.UpdatedAt.Time), e
		} else {
			s, e := c.Q.SectionForUpdate(ctx, sqlc.SectionForUpdateParams{ID: id, MerchantID: c.MerchantID})
			what, entity, action, was, seen, err = "section", "MenuSection", "menu_section", s.ReviewStatus, httpx.Time(s.UpdatedAt.Time), e
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return errLabel
		}
		if err != nil {
			return err
		}
		if err := core.Same(b.UpdatedAt, time.Time(seen)); err != nil {
			return err
		}
		if approve && was == rules.ManuallyApproved {
			return errApproved
		}
		to, notice, why := sqlc.ProfileReviewStatus(rules.ManuallyApproved), sqlc.MerchantNotificationType("MEAL_OPTIONS_APPROVED"), (*reason)(nil)
		title, message, rejection := fmt.Sprintf("Your %s name %q is cleared", what, x.Name), "We've reviewed it, and customers see it as you wrote it.", ""
		if !approve {
			y, err := choose(ctx, c.Q, a, b, sendBackGroup, x.Merchant.CountryID)
			if err != nil {
				return err
			}
			why, to, notice, rejection = &y, rules.ManuallyRejected, "MEAL_OPTIONS_REJECTED", y.MerchantMessage
			title, message = fmt.Sprintf("Your %s name %q needs changes", what, x.Name), y.MerchantMessage+"\n\nUntil it's changed, customers see a general heading instead. Everything in it stays on sale."
		}
		if kind == core.MenuLabel {
			err = c.Q.SetMenuVerdict(ctx, sqlc.SetMenuVerdictParams{ID: id, AdminID: a.id, ReviewStatus: to, RejectionReason: store.Text(rejection), Now: store.TS(c.Now)})
		} else {
			err = c.Q.SetSectionVerdict(ctx, sqlc.SetSectionVerdictParams{ID: id, AdminID: a.id, ReviewStatus: to, RejectionReason: store.Text(rejection), Now: store.TS(c.Now)})
		}
		if err != nil {
			return err
		}
		if err := tell(ctx, c, notice, title, message); err != nil {
			return err
		}
		verb := ".name_approved"
		if !approve {
			verb = ".name_sent_back"
		}
		return c.Log(ctx, action+verb, entity, id, review(was, string(to)), noted(why, b.InternalNote, map[string]any{"name": x.Name}))
	})
	if err != nil {
		return err
	}
	if x, err = find(); err != nil {
		return err
	}
	return httpx.OK(w, x)
}
