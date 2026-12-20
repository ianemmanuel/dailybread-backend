package merchants

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Legal entities (architecture §2.2): the registered legal person behind one
// or more merchants. Several merchants may share one (brands of one company);
// its registration and tax numbers are unique per jurisdiction. A shared
// entity shows the caller only the merchants inside the caller's scope, and
// is never shown to a merchant.

// LegalEntity is the ERP's view of one.
type LegalEntity struct {
	ID                    string          `json:"id"`
	LegalName             string          `json:"legalName"`
	JurisdictionCountryID string          `json:"jurisdictionCountryId"`
	RegistrationNumber    *string         `json:"registrationNumber"`
	TaxRegistrationNumber *string         `json:"taxRegistrationNumber"`
	CreatedAt             httpx.Time      `json:"createdAt"`
	UpdatedAt             httpx.Time      `json:"updatedAt"`
	Merchants             []LinkedAccount `json:"merchants"`
}

// LinkedAccount is a merchant sharing the entity, inside the caller's scope.
type LinkedAccount struct {
	ID                string `json:"id"`
	LegalBusinessName string `json:"legalBusinessName"`
	CountryID         string `json:"countryId"`
	Status            string `json:"status"`
}

type legalBody struct {
	LegalName             string  `json:"legalName"`
	RegistrationNumber    *string `json:"registrationNumber"`
	TaxRegistrationNumber *string `json:"taxRegistrationNumber"`
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func (b *legalBody) Validate() []httpx.FieldError {
	b.LegalName = strings.TrimSpace(b.LegalName)
	b.RegistrationNumber, b.TaxRegistrationNumber = trimPtr(b.RegistrationNumber), trimPtr(b.TaxRegistrationNumber)
	var errs []httpx.FieldError
	if b.LegalName == "" || len(b.LegalName) > 300 {
		errs = append(errs, httpx.FieldError{Field: "legalName", Message: "legalName is required (at most 300 characters)"})
	}
	if b.RegistrationNumber == nil && b.TaxRegistrationNumber == nil {
		errs = append(errs, httpx.FieldError{Field: "registrationNumber", Message: "a registration or tax number is required"})
	}
	return errs
}

func ptr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	s := t.String
	return &s
}

func (h *Handlers) entity(r *http.Request, tx *store.Tx, a admin, id string) (LegalEntity, error) {
	le, err := tx.Q.LegalEntityByID(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return LegalEntity{}, errLegalNotFound
	}
	if err != nil {
		return LegalEntity{}, err
	}
	var countries []string
	if !a.scope.IsGlobal() {
		countries = a.scope.CountryIDs()
		if countries == nil {
			countries = []string{}
		}
	}
	rows, err := tx.Q.MerchantsOfLegalEntity(r.Context(), sqlc.MerchantsOfLegalEntityParams{LegalEntityID: store.Text(id), CountryIds: countries})
	if err != nil {
		return LegalEntity{}, err
	}
	// An entity of another jurisdiction with none of the caller's merchants
	// reads as missing.
	if !a.scope.Covers(le.JurisdictionCountryId, "") && len(rows) == 0 {
		return LegalEntity{}, errLegalNotFound
	}
	out := LegalEntity{
		ID: le.ID, LegalName: le.LegalName, JurisdictionCountryID: le.JurisdictionCountryId,
		RegistrationNumber: ptr(le.RegistrationNumber), TaxRegistrationNumber: ptr(le.TaxRegistrationNumber),
		CreatedAt: httpx.Time(le.CreatedAt.Time), UpdatedAt: httpx.Time(le.UpdatedAt.Time), Merchants: []LinkedAccount{},
	}
	for _, m := range rows {
		out.Merchants = append(out.Merchants, LinkedAccount{m.ID, m.LegalBusinessName, m.CountryId, m.Status})
	}
	return out, nil
}

// GetLegalEntity: GET /api/admin/v1/merchants/legal-entities/{id}
func (h *Handlers) GetLegalEntity(w http.ResponseWriter, r *http.Request) error {
	a := adminOf(r)
	var out LegalEntity
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		var err error
		out, err = h.entity(r, tx, a, r.PathValue("id"))
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "", out)
}

// CreateLegalEntity creates the merchant's legal entity in its country and
// links it: POST /api/admin/v1/merchants/accounts/{id}/legal-entity.
// A duplicate registration or tax number in the jurisdiction is 409
// DUPLICATE_RECORD; link the existing entity instead.
func (h *Handlers) CreateLegalEntity(w http.ResponseWriter, r *http.Request) error {
	var b legalBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := adminOf(r), h.now()
	var out LegalEntity
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		id, err := tx.Q.InsertLegalEntity(r.Context(), sqlc.InsertLegalEntityParams{
			LegalName: b.LegalName, CountryID: acc.CountryId,
			RegistrationNumber: store.TextPtr(b.RegistrationNumber), TaxRegistrationNumber: store.TextPtr(b.TaxRegistrationNumber),
			AdminID: store.Text(a.id), Now: store.TS(now),
		})
		if err != nil {
			return err
		}
		if err := tx.Audit(r.Context(), store.Admin(a.id), "legal_entity.created", "LegalEntity", id,
			map[string]any{"after": b}, map[string]any{"merchantId": acc.ID}, now); err != nil {
			return err
		}
		if err := h.link(r, tx, a, acc, &id, now); err != nil {
			return err
		}
		out, err = h.entity(r, tx, a, id)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusCreated, "Legal entity created", out)
}

// LinkLegalEntity: PUT /api/admin/v1/merchants/accounts/{id}/legal-entity
// with {"legalEntityId": "…"}; the entity's jurisdiction must be the
// merchant's country.
func (h *Handlers) LinkLegalEntity(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		LegalEntityID string `json:"legalEntityId"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if strings.TrimSpace(b.LegalEntityID) == "" {
		return httpx.Validation(httpx.FieldError{Field: "legalEntityId", Message: "legalEntityId is required"})
	}
	a, now := adminOf(r), h.now()
	var out LegalEntity
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		le, err := tx.Q.LegalEntityByID(r.Context(), b.LegalEntityID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && le.JurisdictionCountryId != acc.CountryId) {
			return errLegalNotFound
		}
		if err != nil {
			return err
		}
		if err := h.link(r, tx, a, acc, &le.ID, now); err != nil {
			return err
		}
		out, err = h.entity(r, tx, a, le.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Legal entity linked", out)
}

// UnlinkLegalEntity: DELETE /api/admin/v1/merchants/accounts/{id}/legal-entity.
// The entity itself is kept (another merchant, or history, may name it).
func (h *Handlers) UnlinkLegalEntity(w http.ResponseWriter, r *http.Request) error {
	a, now := adminOf(r), h.now()
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		if !acc.LegalEntityId.Valid {
			return errLegalNotFound
		}
		return h.link(r, tx, a, acc, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Legal entity unlinked", map[string]bool{"success": true})
}

func (h *Handlers) link(r *http.Request, tx *store.Tx, a admin, acc sqlc.AccountForAdminUpdateRow, id *string, now time.Time) error {
	if _, err := tx.Q.SetMerchantLegalEntity(r.Context(), sqlc.SetMerchantLegalEntityParams{
		ID: acc.ID, LegalEntityID: store.TextPtr(id), Now: store.TS(now),
	}); err != nil {
		return err
	}
	var before, after any
	if acc.LegalEntityId.Valid {
		before = acc.LegalEntityId.String
	}
	if id != nil {
		after = *id
	}
	action := "merchant_account.legal_entity_linked"
	if id == nil {
		action = "merchant_account.legal_entity_unlinked"
	}
	if err := tx.Audit(r.Context(), store.Admin(a.id), action, "MerchantAccount", acc.ID,
		map[string]any{"before": map[string]any{"legalEntityId": before}, "after": map[string]any{"legalEntityId": after}}, nil, now); err != nil {
		return err
	}
	return h.changed(r.Context(), tx, acc, "legal_entity_changed")
}
