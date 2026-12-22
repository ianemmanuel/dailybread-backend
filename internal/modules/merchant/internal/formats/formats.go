// Package formats is the operating formats (merchant PLAN G-6): how an outlet
// trades (a kitchen, a restaurant, a stall…). A global catalog that each
// country enables; a format is withdrawn by status and never deleted. An
// outlet keeps the format it was approved with.
package formats

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the ERP's operating-format routes.
type Handlers struct {
	Store *store.Store
	Now   func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

var (
	errNotFound = httpx.NewError(404, "NOT_FOUND", "Operating format not found")
	errGlobal   = httpx.NewError(403, "GLOBAL_SCOPE_REQUIRED", "The operating-format catalog is shared by every country: only a global admin can change it")
	errTaken    = httpx.NewError(409, "DUPLICATE_RECORD", "An operating format with this code already exists")
)

type country struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Status string `json:"status"`
}

type format struct {
	ID          string     `json:"id"`
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Description *string    `json:"description"`
	Status      string     `json:"status"`
	OutletCount *int32     `json:"outletCount,omitempty"`
	Countries   []country  `json:"countries,omitempty"`
	CreatedAt   httpx.Time `json:"createdAt"`
	UpdatedAt   httpx.Time `json:"updatedAt"`
}

func of(f sqlc.OperatingFormat) format {
	out := format{ID: f.ID, Code: f.Code, Name: f.Name, Status: string(f.Status), CreatedAt: httpx.Time(f.CreatedAt.Time), UpdatedAt: httpx.Time(f.UpdatedAt.Time)}
	if f.Description.Valid {
		out.Description = &f.Description.String
	}
	return out
}

// List: GET /api/admin/v1/merchants/operating-formats, with the countries in
// the caller's scope that enable each.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), review.ActorOf(r)
	rows, err := h.Store.Q.ListFormats(ctx)
	if err != nil {
		return err
	}
	links, err := h.Store.Q.ListFormatCountries(ctx, review.Countries(a.Scope))
	if err != nil {
		return err
	}
	by := map[string][]country{}
	for _, l := range links {
		by[l.OperatingFormatId] = append(by[l.OperatingFormatId], country{ID: l.CountryId, Name: l.CountryName, Code: l.CountryCode, Status: l.Status})
	}
	out := make([]format, len(rows))
	for i, x := range rows {
		out[i] = of(sqlc.OperatingFormat{ID: x.ID, Code: x.Code, Name: x.Name, Description: x.Description, Status: x.Status, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt})
		out[i].Countries = by[x.ID]
		if a.Scope.IsGlobal() { // a count over every country is a global admin's
			n := x.OutletCount
			out[i].OutletCount = &n
		}
	}
	manage := a.Perms.Has(iam.PermSettingsOperatingFormatsManage)
	return httpx.Success(w, 200, "Operating formats fetched", map[string]any{"formats": out,
		"canManageCatalog": manage && a.Scope.IsGlobal(), "canManageCountries": manage && a.Scope.IsCountryWide()})
}

type body struct {
	Code        string  `json:"code"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
}

func (b *body) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	if b.Name != nil {
		if *b.Name = strings.TrimSpace(*b.Name); *b.Name == "" || len([]rune(*b.Name)) > 100 {
			errs = append(errs, httpx.FieldError{Field: "name", Message: "is required, at most 100 characters"})
		}
	}
	if b.Description != nil {
		if *b.Description = strings.TrimSpace(*b.Description); len([]rune(*b.Description)) > 500 {
			errs = append(errs, httpx.FieldError{Field: "description", Message: "must be at most 500 characters"})
		}
	}
	if b.Status != nil && *b.Status != "ACTIVE" && *b.Status != "SUSPENDED" && *b.Status != "DEPRECATED" {
		errs = append(errs, httpx.FieldError{Field: "status", Message: "must be ACTIVE, SUSPENDED or DEPRECATED"})
	}
	return errs
}

var codeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,49}$`)

// Create: POST /api/admin/v1/merchants/operating-formats. A new format is
// offered nowhere until a country enables it.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := review.ActorOf(r), h.now()
	if !a.Scope.IsGlobal() {
		return errGlobal
	}
	b.Code = strings.ToUpper(strings.TrimSpace(b.Code))
	if !codeRe.MatchString(b.Code) {
		return httpx.Validation(httpx.FieldError{Field: "code", Message: "letters, digits and underscores, starting with a letter"})
	}
	if b.Name == nil {
		return httpx.Validation(httpx.FieldError{Field: "name", Message: "is required"})
	}
	var out sqlc.OperatingFormat
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		p := sqlc.InsertFormatParams{Code: b.Code, Name: *b.Name, AdminID: store.Text(a.ID), Now: store.TS(now)}
		if b.Description != nil {
			p.Description = store.Text(*b.Description)
		}
		var err error
		if out, err = tx.Q.InsertFormat(r.Context(), p); err != nil {
			return err
		}
		return tx.Audit(r.Context(), store.Admin(a.ID), "operating_format.created", "OperatingFormat", out.ID, map[string]any{"after": of(out)}, nil, now)
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "OperatingFormat_code_key" {
		return errTaken
	}
	if err != nil {
		return err
	}
	return httpx.Success(w, 201, "Operating format created", of(out))
}

func locked(ctx context.Context, tx *store.Tx, id string) (sqlc.OperatingFormat, error) {
	f, err := tx.Q.FormatForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, errNotFound
	}
	return f, err
}

// Update: PATCH /api/admin/v1/merchants/operating-formats/{id}. The code never changes.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := review.ActorOf(r), h.now()
	if !a.Scope.IsGlobal() {
		return errGlobal
	}
	var out sqlc.OperatingFormat
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		cur, err := locked(r.Context(), tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		p := sqlc.UpdateFormatParams{ID: cur.ID, Name: cur.Name, Description: cur.Description, Status: cur.Status, Now: store.TS(now)}
		if b.Name != nil {
			p.Name = *b.Name
		}
		if b.Description != nil {
			p.Description = store.Text(*b.Description)
		}
		if b.Status != nil {
			p.Status = sqlc.TaxonomyStatus(*b.Status)
		}
		if out, err = tx.Q.UpdateFormat(r.Context(), p); err != nil {
			return err
		}
		return tx.Audit(r.Context(), store.Admin(a.ID), "operating_format.updated", "OperatingFormat", out.ID, map[string]any{"before": of(cur), "after": of(out)}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Operating format updated", of(out))
}

// SetCountry: PUT /api/admin/v1/merchants/operating-formats/{id}/countries/{countryId}
// with {"status": "ACTIVE" | "INACTIVE"}: a country's own choice.
func (h *Handlers) SetCountry(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Status != "ACTIVE" && b.Status != "INACTIVE" {
		return httpx.Validation(httpx.FieldError{Field: "status", Message: "must be ACTIVE or INACTIVE"})
	}
	ctx, a, now := r.Context(), review.ActorOf(r), h.now()
	countryID, err := review.Query{CountryRef: r.PathValue("countryId")}.Country(ctx, h.Store.Q, review.Countries(a.Scope))
	if err != nil {
		return err
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		f, err := locked(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := tx.Q.SetFormatCountry(ctx, sqlc.SetFormatCountryParams{FormatID: f.ID, CountryID: countryID.String, Status: sqlc.GeoStatus(b.Status), Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.Admin(a.ID), "operating_format.country_changed", "OperatingFormat", f.ID,
			map[string]any{"after": map[string]any{"status": b.Status}}, map[string]any{"countryId": countryID.String}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Operating format updated for the country", map[string]any{"id": r.PathValue("id"), "countryId": countryID.String, "status": b.Status})
}
