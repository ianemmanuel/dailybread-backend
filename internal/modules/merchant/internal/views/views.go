// Package views is the outlets as the merchant app and the ERP show them
// (merchant PLAN 4.9): lists, one outlet, and the ERP's export. Each carries the
// answers of the packages that own them (trading, readiness, profiles), so no
// client works any of them out.
package views

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/controls"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/profiles"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var errNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")

// Handlers serve the outlet reads.
type Handlers struct {
	Store     *store.Store
	Trading   *trading.Service
	Readiness *readiness.Assessor
	Controls  *controls.Handlers
	Tags      ports.FoodTags
	Now       func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type tag struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// outlet is what both apps are told about one.
type outlet struct {
	ID                string   `json:"id"`
	MerchantID        string   `json:"merchantId"`
	Name              string   `json:"name"`
	Slug              *string  `json:"slug"`
	Avatar            *string  `json:"avatar"`
	Bio               *string  `json:"bio"`
	CityID            string   `json:"cityId"`
	City              named    `json:"city"`
	AddressLine1      string   `json:"addressLine1"`
	AddressLine2      *string  `json:"addressLine2"`
	Neighborhood      *string  `json:"neighborhood"`
	PostalCode        *string  `json:"postalCode"`
	Latitude          float64  `json:"latitude"`
	Longitude         float64  `json:"longitude"`
	DeliveryRadius    *float64 `json:"deliveryRadius"`
	DeliveryFeeMinor  *int32   `json:"deliveryFeeMinor"`
	MinimumOrderMinor *int32   `json:"minimumOrderMinor"`
	Phone             *string  `json:"phone"`
	Email             *string  `json:"email"`
	IsMainOutlet      bool     `json:"isMainOutlet"`
	Ratings           float64  `json:"ratings"`
	TotalReviews      int32    `json:"totalReviews"`
	Status            string   `json:"status"`
	// SuspendedByCompliance: a document requirement is one of the reasons.
	SuspendedByCompliance bool         `json:"suspendedByCompliance"`
	ReviewStatus          string       `json:"reviewStatus"`
	ClearanceStatus       string       `json:"clearanceStatus"`
	FlagReasons           []string     `json:"flagReasons"`
	FlaggedAt             *httpx.Time  `json:"flaggedAt"`
	RejectionReason       *string      `json:"rejectionReason"`
	CreatedAt             httpx.Time   `json:"createdAt"`
	Trading               trading.View `json:"trading"`
}

func ptr[T any](v T, valid bool) *T {
	if !valid {
		return nil
	}
	return &v
}

func text(t pgtype.Text) *string { return ptr(t.String, t.Valid) }

func instant(t pgtype.Timestamp) *httpx.Time { return ptr(httpx.Time(t.Time), t.Valid) }

func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func render(r sqlc.OutletRecordsRow, t trading.Outlet) outlet {
	return outlet{ID: r.ID, MerchantID: r.MerchantId, Name: r.Name, Slug: text(r.Slug), Avatar: text(r.Avatar), Bio: text(r.Bio),
		CityID: r.CityId, City: named{r.CityId, r.CityName}, AddressLine1: r.AddressLine1, AddressLine2: text(r.AddressLine2),
		Neighborhood: text(r.Neighborhood), PostalCode: text(r.PostalCode), Latitude: r.Latitude, Longitude: r.Longitude,
		DeliveryRadius: ptr(r.DeliveryRadius.Float64, r.DeliveryRadius.Valid), DeliveryFeeMinor: ptr(r.DeliveryFeeMinor.Int32, r.DeliveryFeeMinor.Valid),
		MinimumOrderMinor: ptr(r.MinimumOrderMinor.Int32, r.MinimumOrderMinor.Valid), Phone: text(r.Phone), Email: text(r.Email),
		IsMainOutlet: r.IsMainOutlet, Ratings: r.Ratings, TotalReviews: r.TotalReviews, Status: r.Status, SuspendedByCompliance: t.ComplianceSuspended,
		ReviewStatus: r.ReviewStatus, ClearanceStatus: r.ClearanceStatus, FlagReasons: list(r.FlagReasons), FlaggedAt: instant(r.FlaggedAt),
		RejectionReason: text(r.RejectionReason), CreatedAt: httpx.Time(r.CreatedAt.Time), Trading: trading.ViewOf(t)}
}

type entry struct {
	record sqlc.OutletRecordsRow
	trade  trading.Outlet
}

// read loads outlets in the order of ids.
func (h *Handlers) read(ctx context.Context, ids []string, now time.Time) ([]entry, error) {
	rows, err := h.Store.Q.OutletRecords(ctx, ids)
	if err != nil {
		return nil, err
	}
	trades, err := h.Trading.Outlets(ctx, h.Store.DB(), ids, now)
	if err != nil {
		return nil, trading.Refusal(ctx, err)
	}
	byID := make(map[string]sqlc.OutletRecordsRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	out := make([]entry, 0, len(trades))
	for _, t := range trades {
		if r, ok := byID[t.ID]; ok {
			out = append(out, entry{r, t})
		}
	}
	return out, nil
}

var statuses = []string{"PENDING_ACTIVATION", "ACTIVE", "SUSPENDED", "DECOMMISSIONED"}

// suspendedByCompliance is the status filter for outlets a document stops.
const suspendedByCompliance = "SUSPENDED_COMPLIANCE"

// filter reads the parameters both lists take.
func filter(r *http.Request, status string, size, most int) (sqlc.OutletPageParams, int, error) {
	v := r.URL.Query()
	p := sqlc.OutletPageParams{Search: strings.TrimSpace(v.Get("search")), Status: status}
	switch {
	case status == suspendedByCompliance:
		p.Status, p.ByCompliance = "", true
	case status != "" && !slices.Contains(statuses, status):
		return p, 0, httpx.Validation(httpx.FieldError{Field: "status", Message: "is not an outlet status"})
	}
	page := 1
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 {
		page = min(n, 1_000_000)
	}
	if n, err := strconv.Atoi(v.Get("pageSize")); err == nil && n > 0 {
		size = min(n, most)
	}
	p.PageSize, p.PageOffset = int32(size), int32((page-1)*size) //nolint:gosec // both bounded
	return p, page, nil
}

func split(rows []sqlc.OutletPageRow) (ids []string, total int64) {
	ids = make([]string, len(rows))
	for i, r := range rows {
		ids[i], total = r.ID, r.Total
	}
	return ids, total
}

// members is the outlets the caller's membership covers; nil for all of them.
func members(c access.Caller) []string {
	if c.Outlets.All {
		return nil
	}
	return append([]string{}, c.Outlets.IDs...)
}

// List: GET /api/merchant/v1/outlets
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, c := r.Context(), access.From(r)
	p, page, err := filter(r, r.URL.Query().Get("status"), 12, 50)
	if err != nil {
		return err
	}
	p.MerchantID, p.OutletIds, p.CityID = c.MerchantID, members(c), r.URL.Query().Get("cityId")
	rows, err := h.Store.Q.OutletPage(ctx, p)
	if err != nil {
		return err
	}
	ids, total := split(rows)
	found, err := h.read(ctx, ids, h.now())
	if err != nil {
		return err
	}
	out := make([]outlet, len(found))
	for i, e := range found {
		out[i] = render(e.record, e.trade)
	}
	return httpx.Success(w, http.StatusOK, "Outlets fetched", map[string]any{"outlets": out, "total": total, "page": page, "pageSize": p.PageSize})
}

// Cities: GET /api/merchant/v1/outlets/cities, for the list's filter.
func (h *Handlers) Cities(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	rows, err := h.Store.Q.OutletCitiesOf(r.Context(), sqlc.OutletCitiesOfParams{MerchantID: c.MerchantID, OutletIds: members(c)})
	if err != nil {
		return err
	}
	out := make([]named, len(rows))
	for i, x := range rows {
		out[i] = named{x.ID, x.Name}
	}
	return httpx.Success(w, http.StatusOK, "Outlet cities fetched", out)
}

// readinessView is what an outlet still needs before it is ACTIVE.
type readinessView struct {
	// Ready: an admin could activate it. Automatic: it needs nobody.
	Ready      bool               `json:"ready"`
	Automatic  bool               `json:"automatic"`
	Activation string             `json:"activation"`
	Items      []readiness.Item   `json:"items"`
	Documents  []requiredDocument `json:"documents"`
}

type requiredDocument struct {
	DocumentTypeID string `json:"documentTypeId"`
	Name           string `json:"name"`
	Status         string `json:"status"`
}

type mealPlansView struct {
	Eligible             bool        `json:"eligible"`
	Blockers             []string    `json:"blockers"`
	InspectionPolicy     string      `json:"inspectionPolicy"`
	InspectionRequired   bool        `json:"inspectionRequired"`
	InspectionStatus     *string     `json:"inspectionStatus"`
	InspectionValidUntil *httpx.Time `json:"inspectionValidUntil"`
}

// detail is one outlet with everything that decides what it may do.
type detail struct {
	outlet
	Place     trading.PlaceView `json:"place"`
	Readiness readinessView     `json:"readiness"`
	MealPlans mealPlansView     `json:"mealPlans"`
	Hours     controls.Hours    `json:"operatingHours"`
	Cuisines  []tag             `json:"cuisines"`
}

func (h *Handlers) detail(ctx context.Context, e entry, now time.Time) (detail, error) {
	db, id := h.Store.DB(), e.trade.ID
	a, err := h.Readiness.Of(ctx, db, e.trade, now)
	if err != nil {
		return detail{}, trading.Refusal(ctx, err)
	}
	d := detail{outlet: render(e.record, e.trade), Place: trading.PlaceOf(e.trade.Place), Hours: controls.HoursOf(e.trade), Cuisines: []tag{},
		Readiness: readinessView{Ready: a.Ready(), Automatic: a.Automatic(), Activation: a.Activation, Items: a.Items, Documents: []requiredDocument{}}}
	for _, x := range a.Clearance.Documents {
		d.Readiness.Documents = append(d.Readiness.Documents, requiredDocument{x.DocumentTypeID, x.Name, x.Status})
	}
	i := a.Clearance.Inspection
	plans := trading.MealPlansOf(e.trade, i)
	d.MealPlans = mealPlansView{Eligible: plans.Eligible, Blockers: plans.Blockers, InspectionPolicy: a.Country.InspectionPolicy,
		InspectionRequired: a.Country.InspectionPolicy != "NONE", InspectionStatus: i.Status, InspectionValidUntil: trading.Instant(i.ValidUntil)}

	// What it cooks: its profile's cuisines and those of what it lists.
	profile, err := profiles.EffectiveOf(ctx, db, map[string]string{id: e.trade.MerchantID})
	if err != nil {
		return d, err
	}
	dishes, err := h.Trading.Catalogue.Cuisines(ctx, db, []string{id})
	if err != nil {
		return d, trading.Refusal(ctx, &trading.Unavailable{Of: "catalogue", Err: err})
	}
	names, err := h.Tags.TagsByID(ctx, db, append(slices.Clone(profile[id].CuisineIDs), dishes[id]...))
	if err != nil {
		return d, err
	}
	for _, c := range names {
		d.Cuisines = append(d.Cuisines, tag{c.ID, c.Slug, c.Name})
	}
	return d, nil
}

// Get: GET /api/merchant/v1/outlets/{id}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx, c, now := r.Context(), access.From(r), h.now()
	found, err := h.read(ctx, []string{r.PathValue("id")}, now)
	if err != nil {
		return err
	}
	if len(found) == 0 || found[0].trade.MerchantID != c.MerchantID {
		return errNotFound
	}
	d, err := h.detail(ctx, found[0], now)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet fetched", struct {
		detail
		Availability controls.Availability `json:"availability"`
	}{d, h.Controls.AvailabilityOf(found[0].trade)})
}
