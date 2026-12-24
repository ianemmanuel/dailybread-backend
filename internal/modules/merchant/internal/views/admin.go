package views

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The ERP's outlets. Scope is a country's: another country's outlet is not
// there, and an admin of a single market sees none.

var errCountry = httpx.NewError(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")

type merchantRef struct {
	ID                string `json:"id"`
	LegalBusinessName string `json:"legalBusinessName"`
	CountryID         string `json:"countryId"`
}

// adminOutlet adds what the merchant is not shown.
type adminOutlet struct {
	outlet
	Merchant           merchantRef `json:"merchant"`
	SuspendedAt        *httpx.Time `json:"suspendedAt"`
	SuspendedUntil     *httpx.Time `json:"suspendedUntil"`
	SuspensionReason   *string     `json:"suspensionReason"`
	DecommissionedAt   *httpx.Time `json:"decommissionedAt"`
	DecommissionReason *string     `json:"decommissionReason"`
	ActivatedAt        *httpx.Time `json:"activatedAt"`
	// ActivatedByItself: nobody decided it.
	ActivatedByItself bool `json:"activatedByItself"`
}

func renderAdmin(r sqlc.OutletRecordsRow, o outlet) adminOutlet {
	return adminOutlet{outlet: o, Merchant: merchantRef{r.MerchantId, r.LegalBusinessName, r.CountryId},
		SuspendedAt: instant(r.AdminSuspendedAt), SuspendedUntil: instant(r.AdminSuspendUntil), SuspensionReason: text(r.AdminSuspensionReason),
		DecommissionedAt: instant(r.DecommissionedAt), DecommissionReason: text(r.DecommissionReason),
		ActivatedAt: instant(r.ActivatedAt), ActivatedByItself: r.ActivatedAt.Valid && !r.ActivatedByAdminId.Valid}
}

var reviews = []string{"AUTO_APPROVED", "FLAGGED", "MANUALLY_APPROVED", "MANUALLY_REJECTED"}

// adminFilter reads the ERP list's parameters inside the admin's scope.
func (h *Handlers) adminFilter(r *http.Request, size, most int) (sqlc.OutletPageParams, int, error) {
	v := r.URL.Query()
	p, page, err := filter(r, v.Get("status"), size, most)
	if err != nil {
		return p, 0, err
	}
	p.CountryIds = review.Countries(review.ActorOf(r).Scope)
	p.MerchantID, p.ReviewStatus, p.FlaggedFirst = v.Get("merchant"), v.Get("reviewStatus"), true
	if p.ReviewStatus != "" && !slices.Contains(reviews, p.ReviewStatus) {
		return p, 0, httpx.Validation(httpx.FieldError{Field: "reviewStatus", Message: "is not a review status"})
	}
	if ref := v.Get("country"); ref != "" {
		p.CountryID, err = h.Store.Q.CountryIDByRefInScope(r.Context(), sqlc.CountryIDByRefInScopeParams{Ref: ref, CountryIds: p.CountryIds})
		if errors.Is(err, pgx.ErrNoRows) {
			return p, 0, errCountry
		}
	}
	return p, page, err
}

// AdminList: GET /api/admin/v1/merchants/outlets
func (h *Handlers) AdminList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, page, err := h.adminFilter(r, 20, 100)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.OutletPage(ctx, p)
	if err != nil {
		return err
	}
	ids, total := split(rows)
	found, err := h.read(ctx, ids, h.now())
	if err != nil {
		return err
	}
	out := make([]adminOutlet, len(found))
	for i, e := range found {
		out[i] = renderAdmin(e.record, render(e.record, e.trade))
	}
	n, err := h.Store.Q.OutletCounts(ctx, sqlc.OutletCountsParams{CountryIds: p.CountryIds, CountryID: p.CountryID})
	if err != nil {
		return err
	}
	size := int64(p.PageSize)
	return httpx.Success(w, http.StatusOK, "Outlets fetched", map[string]any{
		"outlets": out, "total": total, "page": page, "pageSize": size, "totalPages": (total + size - 1) / size,
		"counts": map[string]int64{"flagged": n.Flagged, "suspended": n.Suspended, "suspendedByCompliance": n.ByCompliance,
			"decommissioned": n.Decommissioned, "pendingDocuments": n.PendingDocuments},
	})
}

const exportRows = 5000

// AdminExport: GET /api/admin/v1/merchants/outlets/export, the list's filters.
func (h *Handlers) AdminExport(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, _, err := h.adminFilter(r, exportRows, exportRows)
	if err != nil {
		return err
	}
	p.PageSize, p.PageOffset = exportRows, 0
	rows, err := h.Store.Q.OutletPage(ctx, p)
	if err != nil {
		return err
	}
	ids, _ := split(rows)
	records, err := h.Store.Q.OutletRecords(ctx, ids)
	if err != nil {
		return err
	}
	byID := make(map[string]sqlc.OutletRecordsRow, len(records))
	for _, x := range records {
		byID[x.ID] = x
	}
	lines := make([][]string, 0, len(ids))
	for _, id := range ids {
		x, ok := byID[id]
		if !ok {
			continue // deleted meanwhile
		}
		lines = append(lines, []string{x.Name, x.LegalBusinessName, x.ReviewStatus, x.Status, strings.Join(x.FlagReasons, "; "),
			x.RejectionReason.String, x.AdminSuspensionReason.String, x.DecommissionReason.String, x.CreatedAt.Time.UTC().Format("2006-01-02")})
	}
	return review.WriteCSV(w, "merchant-outlets", h.now(),
		[]string{"Outlet", "Merchant", "Review Status", "Status", "Flag Reasons", "Rejection Reason", "Suspension Reason", "Decommission Reason", "Created"}, lines)
}

// AdminGet: GET /api/admin/v1/merchants/outlets/{outletId}
func (h *Handlers) AdminGet(w http.ResponseWriter, r *http.Request) error {
	ctx, now := r.Context(), h.now()
	found, err := h.read(ctx, []string{r.PathValue("outletId")}, now)
	if err != nil {
		return err
	}
	if len(found) == 0 || !review.ActorOf(r).Covers(found[0].trade.CountryID) {
		return errNotFound
	}
	d, err := h.detail(ctx, found[0], now)
	if err != nil {
		return err
	}
	// The embedded outlet is the shallower one either way; the rest is beside it.
	return httpx.Success(w, http.StatusOK, "Outlet fetched", struct {
		adminOutlet
		Place     trading.PlaceView `json:"place"`
		Readiness readinessView     `json:"readiness"`
		MealPlans mealPlansView     `json:"mealPlans"`
		Hours     any               `json:"operatingHours"`
		Cuisines  []tag             `json:"cuisines"`
	}{renderAdmin(found[0].record, d.outlet), d.Place, d.Readiness, d.MealPlans, d.Hours, d.Cuisines})
}
