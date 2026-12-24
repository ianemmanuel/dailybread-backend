package readiness

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Policies serve the ERP's readiness policies: one for a country, or narrower
// for a city, a business type, an operating format, or several of them at once.
// A policy is replaced or ended, never deleted, always with a reason. It changes
// what happens to outlets that are still waiting, never one already ACTIVE.
type Policies struct {
	Store     *store.Store
	Geography ports.Geography
	Now       func() time.Time
}

func (h *Policies) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

var (
	errNoPolicy = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Readiness policy not found")
	errNoPlace  = httpx.NewError(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
	errExists   = httpx.NewError(http.StatusConflict, "DUPLICATE_RECORD", "A readiness policy already covers exactly this. Change that one.")
	errChanged  = httpx.NewError(http.StatusConflict, "VERSION_CONFLICT", "This policy changed since you loaded it. Reload and apply your change again.")
)

type policy struct {
	ID                string      `json:"id"`
	CountryID         string      `json:"countryId"`
	CityID            *string     `json:"cityId"`
	MerchantTypeID    *string     `json:"merchantTypeId"`
	OperatingFormatID *string     `json:"operatingFormatId"`
	Activation        *string     `json:"activation"`
	Finance           *string     `json:"finance"`
	Catalogue         *string     `json:"catalogue"`
	Inspection        *string     `json:"inspection"`
	Reason            string      `json:"reason"`
	FinanceLegalBasis *string     `json:"financeLegalBasis"`
	EndedAt           *httpx.Time `json:"endedAt"`
	CreatedAt         httpx.Time  `json:"createdAt"`
	UpdatedAt         httpx.Time  `json:"updatedAt"`
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func render(p sqlc.OutletReadinessPolicy) policy {
	out := policy{ID: p.ID, CountryID: p.CountryId, CityID: text(p.CityId), MerchantTypeID: text(p.MerchantTypeId), OperatingFormatID: text(p.OperatingFormatId),
		Activation: text(p.Activation), Finance: text(p.Finance), Catalogue: text(p.Catalogue), Inspection: text(p.Inspection), Reason: p.Reason,
		FinanceLegalBasis: text(p.FinanceLegalBasis), CreatedAt: httpx.Time(p.CreatedAt.Time), UpdatedAt: httpx.Time(p.UpdatedAt.Time)}
	if p.EndedAt.Valid {
		out.EndedAt = trading.Instant(&p.EndedAt.Time)
	}
	return out
}

// levels are what a policy may state. null says nothing: the broader policies
// and the default stand.
type levels struct {
	Activation *string `json:"activation"`
	Finance    *string `json:"finance"`
	Catalogue  *string `json:"catalogue"`
	Inspection *string `json:"inspection"`
	Reason     string  `json:"reason"`
	// FinanceLegalBasis is the law or regulation that makes a verified payout
	// account a condition of trading. Requiring one takes it, and nothing else
	// may claim it; the table's CHECK holds the same.
	FinanceLegalBasis *string `json:"financeLegalBasis"`
}

// minLegalBasis is too short for any citation: a placeholder is refused.
const minLegalBasis = 10

func (l *levels) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	stated := false
	for _, f := range []struct {
		name  string
		value *string
		of    []string
	}{
		{"activation", l.Activation, []string{Automatic, Manual}},
		{"finance", l.Finance, []string{Advisory, Reviewed, Required}},
		{"catalogue", l.Catalogue, []string{Advisory, Reviewed, Required}},
		{"inspection", l.Inspection, []string{Required}},
	} {
		if f.value == nil {
			continue
		}
		stated = true
		if !slices.Contains(f.of, *f.value) {
			errs = append(errs, httpx.FieldError{Field: f.name, Message: "must be one of " + strings.Join(f.of, ", ")})
		}
	}
	if !stated {
		errs = append(errs, httpx.FieldError{Field: "activation", Message: "state at least one of activation, finance, catalogue and inspection"})
	}
	if l.Reason = strings.TrimSpace(l.Reason); l.Reason == "" || len([]rune(l.Reason)) > 500 {
		errs = append(errs, httpx.FieldError{Field: "reason", Message: "is required, at most 500 characters"})
	}
	if l.FinanceLegalBasis != nil {
		if *l.FinanceLegalBasis = strings.TrimSpace(*l.FinanceLegalBasis); *l.FinanceLegalBasis == "" {
			l.FinanceLegalBasis = nil
		}
	}
	required, basis := l.Finance != nil && *l.Finance == Required, l.FinanceLegalBasis
	switch {
	case required && (basis == nil || len([]rune(*basis)) < minLegalBasis || len([]rune(*basis)) > 500):
		errs = append(errs, httpx.FieldError{Field: "financeLegalBasis", Message: "name the law or regulation that requires a verified payout account before trading, in 10 to 500 characters. Without one, use REVIEW"})
	case !required && basis != nil:
		errs = append(errs, httpx.FieldError{Field: "financeLegalBasis", Message: "is only for finance REQUIRED"})
	}
	return errs
}

// List: GET /api/admin/v1/merchants/readiness-policies. ?ended=true includes
// those that are over.
func (h *Policies) List(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.Store.Q.ListReadinessPolicies(r.Context(), sqlc.ListReadinessPoliciesParams{
		CountryIds: review.Countries(review.ActorOf(r).Scope), EndedToo: r.URL.Query().Get("ended") == "true"})
	if err != nil {
		return err
	}
	out := make([]policy, len(rows))
	for i, p := range rows {
		out[i] = render(p)
	}
	return httpx.Success(w, http.StatusOK, "Readiness policies fetched", map[string]any{"policies": out,
		"default": map[string]string{"activation": Default.Activation, "finance": Default.Finance, "catalogue": Default.Catalogue}})
}

type create struct {
	CountryID         string  `json:"countryId"`
	CityID            *string `json:"cityId"`
	MerchantTypeID    *string `json:"merchantTypeId"`
	OperatingFormatID *string `json:"operatingFormatId"`
	levels
}

// Create: POST /api/admin/v1/merchants/readiness-policies
func (h *Policies) Create(w http.ResponseWriter, r *http.Request) error {
	var b create
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := review.ActorOf(r), h.now()
	if b.CountryID == "" || !a.Covers(b.CountryID) {
		return errNoPlace
	}
	var out sqlc.OutletReadinessPolicy
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		if err := h.scope(r.Context(), tx, b); err != nil {
			return err
		}
		var err error
		out, err = tx.Q.InsertReadinessPolicy(r.Context(), sqlc.InsertReadinessPolicyParams{CountryID: b.CountryID, CityID: store.TextPtr(b.CityID),
			MerchantTypeID: store.TextPtr(b.MerchantTypeID), OperatingFormatID: store.TextPtr(b.OperatingFormatID), Activation: store.TextPtr(b.Activation),
			Finance: store.TextPtr(b.Finance), Catalogue: store.TextPtr(b.Catalogue), Inspection: store.TextPtr(b.Inspection), Reason: b.Reason,
			FinanceLegalBasis: store.TextPtr(b.FinanceLegalBasis), AdminID: store.Text(a.ID), Now: store.TS(now)})
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return errExists
		}
		if err != nil {
			return err
		}
		return tx.Audit(r.Context(), store.Admin(a.ID), "outlet_readiness_policy.created", "OutletReadinessPolicy", out.ID, map[string]any{"after": render(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusCreated, "Readiness policy created", render(out))
}

// scope checks that what the policy covers exists; the country is the admin's.
func (h *Policies) scope(ctx context.Context, tx *store.Tx, b create) error {
	var errs []httpx.FieldError
	if h.Geography == nil {
		return trading.Refusal(ctx, &trading.Unavailable{Of: "geography", Err: trading.ErrNotWired})
	}
	if _, err := h.Geography.CountryRules(ctx, tx.Tx, b.CountryID); errors.Is(err, ports.ErrNoCountry) {
		return errNoPlace
	} else if err != nil {
		return trading.Refusal(ctx, &trading.Unavailable{Of: "geography", Err: err})
	}
	if b.CityID != nil {
		ok, err := h.Geography.CityInCountry(ctx, tx.Tx, *b.CityID, b.CountryID)
		if err != nil {
			return trading.Refusal(ctx, &trading.Unavailable{Of: "geography", Err: err})
		}
		if !ok {
			errs = append(errs, httpx.FieldError{Field: "cityId", Message: "is not a city of this country"})
		}
	}
	found, err := tx.Q.ReadinessScopeExists(ctx, sqlc.ReadinessScopeExistsParams{MerchantTypeID: store.TextPtr(b.MerchantTypeID), OperatingFormatID: store.TextPtr(b.OperatingFormatID)})
	if err != nil {
		return err
	}
	if !found.MerchantType {
		errs = append(errs, httpx.FieldError{Field: "merchantTypeId", Message: "is not a business type"})
	}
	if !found.OperatingFormat {
		errs = append(errs, httpx.FieldError{Field: "operatingFormatId", Message: "is not an operating format"})
	}
	if len(errs) > 0 {
		return httpx.Validation(errs...)
	}
	return nil
}

// lock takes a policy in force in the admin's countries, as it was read.
func (h *Policies) lock(ctx context.Context, tx *store.Tx, a review.Actor, id string, version *httpx.Time) (sqlc.OutletReadinessPolicy, error) {
	p, err := tx.Q.ReadinessPolicyForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.Covers(p.CountryId)) {
		return p, errNoPolicy
	}
	if err == nil && (version == nil || !time.Time(*version).Equal(p.UpdatedAt.Time)) {
		return p, errChanged
	}
	return p, err
}

// Replace: PUT /api/admin/v1/merchants/readiness-policies/{id}. What it covers
// is fixed; every level is stated again, and updatedAt is the version read.
func (h *Policies) Replace(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		levels
		UpdatedAt *httpx.Time `json:"updatedAt"`
	}
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := review.ActorOf(r), h.now()
	var out sqlc.OutletReadinessPolicy
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		before, err := h.lock(r.Context(), tx, a, r.PathValue("id"), b.UpdatedAt)
		if err != nil {
			return err
		}
		out, err = tx.Q.UpdateReadinessPolicy(r.Context(), sqlc.UpdateReadinessPolicyParams{ID: before.ID, Activation: store.TextPtr(b.Activation),
			Finance: store.TextPtr(b.Finance), Catalogue: store.TextPtr(b.Catalogue), Inspection: store.TextPtr(b.Inspection), Reason: b.Reason,
			FinanceLegalBasis: store.TextPtr(b.FinanceLegalBasis), AdminID: store.Text(a.ID), Now: store.TS(now)})
		if err != nil {
			return err
		}
		return tx.Audit(r.Context(), store.Admin(a.ID), "outlet_readiness_policy.changed", "OutletReadinessPolicy", out.ID,
			map[string]any{"before": render(before), "after": render(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Readiness policy updated", render(out))
}

// End: POST /api/admin/v1/merchants/readiness-policies/{id}/end
func (h *Policies) End(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Reason    string      `json:"reason"`
		UpdatedAt *httpx.Time `json:"updatedAt"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Reason = strings.TrimSpace(b.Reason); b.Reason == "" {
		return httpx.Validation(httpx.FieldError{Field: "reason", Message: "is required"})
	}
	a, now := review.ActorOf(r), h.now()
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		before, err := h.lock(r.Context(), tx, a, r.PathValue("id"), b.UpdatedAt)
		if err != nil {
			return err
		}
		if err := store.Stale(tx.Q.EndReadinessPolicy(r.Context(), sqlc.EndReadinessPolicyParams{ID: before.ID, AdminID: store.Text(a.ID), Now: store.TS(now)})); err != nil {
			return err
		}
		return tx.Audit(r.Context(), store.Admin(a.ID), "outlet_readiness_policy.ended", "OutletReadinessPolicy", before.ID,
			map[string]any{"before": render(before)}, map[string]any{"reason": b.Reason}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Readiness policy ended", map[string]bool{"ended": true})
}
