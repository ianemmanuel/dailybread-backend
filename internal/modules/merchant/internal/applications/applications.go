// Package applications is the merchant application (merchant PLAN 2.3, 2.4):
// the applicant writes, submits and withdraws it; the ERP reviews it through
// the review engine; its approval creates the merchant. Go is the only writer
// of MerchantApplication and of the MerchantAccount an approval creates.
//
// A finished application never reopens. A new one follows it (linked by
// previousApplicationId), and carries its details over only when the
// rejection was overturned on appeal.
package applications

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Onboarding answers whether a country takes new merchants (Geography).
type Onboarding interface {
	OpenForMerchantOnboarding(ctx context.Context, countryID string) (bool, error)
}

// Objects deletes private files (the platform's object storage).
type Objects interface {
	Enabled() bool
	Delete(ctx context.Context, key string) error
}

// Handlers serve the applicant's routes and the ERP's queue; the review
// actions are the engine's.
type Handlers struct {
	Store     *store.Store
	Geography Onboarding
	Documents review.Documents
	Objects   Objects
	Admins    review.Admins
	Now       func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

var (
	errNone        = httpx.NewError(404, "MERCHANT_APPLICATION_NOT_FOUND", "No application found")
	errNotEditable = httpx.NewError(403, "APPLICATION_NOT_EDITABLE", "This application cannot be edited at its current stage")
	errScope       = httpx.NewError(403, "SCOPE_CHANGE_NOT_ALLOWED", "Country and merchant type can only be changed while your application is in draft. Contact support if you need to change these after a review.")
	errMember      = httpx.NewError(409, "ALREADY_A_MEMBER", "You already belong to a merchant on DailyBread")
	errClosed      = httpx.NewError(422, "COUNTRY_NOT_OPEN", "Merchant applications aren't open in this country right now")
	errType        = httpx.NewError(422, "MERCHANT_TYPE_NOT_AVAILABLE", "This merchant type isn't available in this country")
	errGeoDown     = httpx.NewError(503, "GEOGRAPHY_UNAVAILABLE", "Countries can't be checked right now. Please try again in a moment.")
	errWithdraw    = httpx.NewError(409, "APPLICATION_NOT_WITHDRAWABLE", "This application can no longer be withdrawn")
	errContact     = httpx.NewError(409, "BUSINESS_CONTACT_IN_USE", "This business email or phone number is already used by another merchant")
)

func str(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func tm(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

type label struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Code           string  `json:"code,omitempty"`
	Slug           string  `json:"slug,omitempty"`
	Currency       string  `json:"currency,omitempty"`
	CurrencySymbol *string `json:"currencySymbol,omitempty"`
	PhoneCode      string  `json:"phoneCode,omitempty"`
}

// fields are the application's own values: what its applicant wrote.
func fields(a sqlc.MerchantApplication) map[string]any {
	return map[string]any{"countryId": a.CountryId, "merchantTypeId": a.MerchantTypeId, "otherMerchantType": str(a.OtherMerchantType),
		"legalBusinessName": str(a.LegalBusinessName), "registrationNumber": str(a.RegistrationNumber), "taxId": str(a.TaxId),
		"businessEmail": str(a.BusinessEmail), "businessPhone": str(a.BusinessPhone), "ownerFirstName": str(a.OwnerFirstName),
		"ownerLastName": str(a.OwnerLastName), "ownerPhone": str(a.OwnerPhone), "ownerEmail": str(a.OwnerEmail),
		"businessAddress": str(a.BusinessAddress), "addressLine2": str(a.AddressLine2), "postalCode": str(a.PostalCode)}
}

// present is the application row, without any reviewer.
func present(a sqlc.MerchantApplication) map[string]any {
	out := fields(a)
	for k, v := range map[string]any{"id": a.ID, "userId": str(a.UserId), "status": string(a.Status), "revisionCount": a.RevisionCount,
		"rejectionReason": str(a.RejectionReason), "revisionNotes": str(a.RevisionNotes), "reasonCode": str(a.ReasonCode),
		"submittedAt": tm(a.SubmittedAt), "reviewedAt": tm(a.ReviewedAt), "approvedAt": tm(a.ApprovedAt), "withdrawnAt": tm(a.WithdrawnAt),
		"termsVersion": str(a.TermsVersion), "termsAcceptedAt": tm(a.TermsAcceptedAt), "previousApplicationId": str(a.PreviousApplicationId),
		"appealId": str(a.AppealId), "createdAt": httpx.Time(a.CreatedAt.Time), "updatedAt": httpx.Time(a.UpdatedAt.Time)} {
		out[k] = v
	}
	return out
}

func labels(ctx context.Context, q *sqlc.Queries, a sqlc.MerchantApplication) (country, kind label, err error) {
	c, err := q.CountryLabel(ctx, a.CountryId)
	if err != nil {
		return country, kind, err
	}
	t, err := q.MerchantTypeLabel(ctx, a.MerchantTypeId)
	if err != nil {
		return country, kind, err
	}
	return label{ID: c.ID, Name: c.Name, Code: c.Code, Slug: c.Slug, Currency: c.Currency, CurrencySymbol: str(c.CurrencySymbol), PhoneCode: c.PhoneCode},
		label{ID: t.ID, Name: t.Name, Slug: t.Slug}, nil
}

// document is an application document with its type's name, as Express nests it.
type document struct {
	review.Document
	DocumentType label `json:"documentType"`
}

func documents(rs []review.Requirement) []document {
	out := []document{}
	for _, r := range rs {
		if r.Document != nil {
			out = append(out, document{*r.Document, label{ID: r.DocumentTypeID, Name: r.Name}})
		}
	}
	return out
}

// required are the details a submission needs, with the words for a missing one.
var required = []struct {
	name, label string
	get         func(sqlc.MerchantApplication) pgtype.Text
}{
	{"legalBusinessName", "Legal business name", func(a sqlc.MerchantApplication) pgtype.Text { return a.LegalBusinessName }},
	{"registrationNumber", "Registration number", func(a sqlc.MerchantApplication) pgtype.Text { return a.RegistrationNumber }},
	{"businessEmail", "Business email", func(a sqlc.MerchantApplication) pgtype.Text { return a.BusinessEmail }},
	{"businessPhone", "Business phone", func(a sqlc.MerchantApplication) pgtype.Text { return a.BusinessPhone }},
	{"taxId", "Tax ID", func(a sqlc.MerchantApplication) pgtype.Text { return a.TaxId }},
	{"ownerFirstName", "Owner first name", func(a sqlc.MerchantApplication) pgtype.Text { return a.OwnerFirstName }},
	{"ownerLastName", "Owner last name", func(a sqlc.MerchantApplication) pgtype.Text { return a.OwnerLastName }},
	{"businessAddress", "Business address", func(a sqlc.MerchantApplication) pgtype.Text { return a.BusinessAddress }},
}

func missing(a sqlc.MerchantApplication) []httpx.FieldError {
	out := []httpx.FieldError{}
	for _, f := range required {
		if strings.TrimSpace(f.get(a).String) == "" {
			out = append(out, httpx.FieldError{Field: f.name, Message: f.label + " is required"})
		}
	}
	return out
}

func ok(w http.ResponseWriter, msg string, data any) error { return httpx.Success(w, 200, msg, data) }

func applicant(r *http.Request) string {
	a, _ := iam.ActorFrom(r.Context())
	return a.ID
}

// mine is the login's open application, else its latest.
func mine(ctx context.Context, q *sqlc.Queries, userID string) (sqlc.MerchantApplication, error) {
	a, err := q.CurrentApplicationOf(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errNone
	}
	return a, err
}

// locked is mine, locked. The row is re-read under the lock: its status may
// have moved since.
func locked(ctx context.Context, tx *store.Tx, userID string) (sqlc.MerchantApplication, error) {
	a, err := mine(ctx, tx.Q, userID)
	if err != nil {
		return a, err
	}
	return tx.Q.ApplicationForUpdate(ctx, a.ID)
}

// requirements asks Compliance, in a transaction or outside one.
func requirements(ctx context.Context, d review.Documents, db store.DB, a sqlc.MerchantApplication, now time.Time) ([]review.Requirement, error) {
	if d == nil {
		return nil, errors.New("merchant: no documents source")
	}
	return d.For(ctx, db, Subject(a), now)
}

// Subject is the application as Compliance is told about it.
func Subject(a sqlc.MerchantApplication) review.Subject {
	return review.Subject{Kind: review.KindMerchant, ID: a.ID, Name: a.LegalBusinessName.String, Status: string(a.Status), CountryID: a.CountryId, MerchantTypeID: a.MerchantTypeId}
}

// Get: GET /api/merchant/v1/application
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := mine(ctx, h.Store.Q, applicant(r))
	if err != nil {
		return err
	}
	out := present(a)
	if out["country"], out["merchantType"], err = labels(ctx, h.Store.Q, a); err != nil {
		return err
	}
	rs, err := requirements(ctx, h.Documents, h.Store.DB(), a, h.now())
	if err != nil {
		return err
	}
	out["documents"] = documents(rs)
	out["timeline"] = []review.TimelineEntry{}
	c, err := h.Store.Q.CaseOfMerchantApplication(ctx, a.ID)
	if err == nil {
		if out["timeline"], err = review.Timeline(ctx, h.Store, h.Documents, c.ID); err != nil {
			return err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	out["canWithdraw"] = withdrawable(string(a.Status))
	out["canStartNew"] = a.Status == review.Rejected || a.Status == review.Withdrawn
	if a.Status == review.Approved { // only after an appeal overturned its merchant's ban
		if out["canStartNew"], err = h.Store.Q.MayReapplyAfterBan(ctx, sqlc.MayReapplyAfterBanParams{ApplicationID: a.ID, MerchantUserID: applicant(r)}); err != nil {
			return err
		}
	}
	return httpx.Success(w, 200, "Application fetched successfully", out)
}

func withdrawable(s string) bool { return s == review.Draft || s == review.Submitted }

type scopeBody struct {
	CountryID         string  `json:"countryId"`
	MerchantTypeID    string  `json:"merchantTypeId"`
	OtherMerchantType *string `json:"otherMerchantType"`
}

func (b *scopeBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	if b.CountryID = strings.TrimSpace(b.CountryID); b.CountryID == "" {
		errs = append(errs, httpx.FieldError{Field: "countryId", Message: "Country is required"})
	}
	if b.MerchantTypeID = strings.TrimSpace(b.MerchantTypeID); b.MerchantTypeID == "" {
		errs = append(errs, httpx.FieldError{Field: "merchantTypeId", Message: "Merchant type is required"})
	}
	if b.OtherMerchantType != nil {
		if *b.OtherMerchantType = strings.TrimSpace(*b.OtherMerchantType); len([]rune(*b.OtherMerchantType)) > 120 {
			errs = append(errs, httpx.FieldError{Field: "otherMerchantType", Message: "must be at most 120 characters"})
		}
	}
	return errs
}

func opt(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return store.Text(*s)
}

// offered checks a country takes merchants of the type now. Geography is
// asked outside any transaction; it never falls back to "open".
func (h *Handlers) offered(ctx context.Context, countryID, typeID string) error {
	if h.Geography == nil {
		return errGeoDown
	}
	open, err := h.Geography.OpenForMerchantOnboarding(ctx, countryID)
	if err != nil {
		slog.WarnContext(ctx, "merchant application: geography unavailable", slog.Any("err", err))
		return errGeoDown
	}
	if !open {
		return errClosed
	}
	ok, err := h.Store.Q.MerchantTypeOffered(ctx, sqlc.MerchantTypeOfferedParams{CountryID: countryID, MerchantTypeID: typeID})
	if err == nil && !ok {
		return errType
	}
	return err
}

// Create: POST /api/merchant/v1/application. Idempotent: an open application
// is answered as it is (200).
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b scopeBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, user, now := r.Context(), applicant(r), h.now()
	open := func(q *sqlc.Queries) (*sqlc.MerchantApplication, error) {
		a, err := q.CurrentApplicationOf(ctx, user)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &a, err
	}
	prev, err := open(h.Store.Q)
	if err != nil {
		return err
	}
	if prev == nil || review.Terminal(string(prev.Status)) {
		if err := h.offered(ctx, b.CountryID, b.MerchantTypeID); err != nil {
			return err
		}
	}
	var out sqlc.MerchantApplication
	created := false
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		if err := q.LockApplicant(ctx, user); err != nil {
			return err
		}
		prev, err := open(q)
		if err != nil {
			return err
		}
		if prev != nil && !review.Terminal(string(prev.Status)) {
			out = *prev
			return nil
		}
		if member, err := q.ActiveMembershipExists(ctx, user); err != nil {
			return err
		} else if member {
			return errMember
		}
		p := sqlc.InsertApplicationParams{MerchantUserID: store.Text(user), CountryID: b.CountryID, MerchantTypeID: b.MerchantTypeID,
			OtherMerchantType: opt(b.OtherMerchantType), Now: store.TS(now)}
		if prev != nil {
			p.PreviousID = store.Text(prev.ID)
			appeal, err := q.OverturnedAppealOf(ctx, prev.ID)
			switch {
			case err == nil: // the rejection, or the ban since, was wrong: start from what was sent
				p.AppealID = store.Text(appeal)
				p.LegalBusinessName, p.RegistrationNumber, p.TaxID = prev.LegalBusinessName, prev.RegistrationNumber, prev.TaxId
				p.BusinessEmail, p.BusinessPhone, p.BusinessAddress = prev.BusinessEmail, prev.BusinessPhone, prev.BusinessAddress
				p.AddressLine2, p.PostalCode = prev.AddressLine2, prev.PostalCode
				p.OwnerFirstName, p.OwnerLastName, p.OwnerPhone, p.OwnerEmail = prev.OwnerFirstName, prev.OwnerLastName, prev.OwnerPhone, prev.OwnerEmail
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
		}
		if out, err = q.InsertApplication(ctx, p); err != nil {
			return err
		}
		created = true
		return tx.Audit(ctx, store.MerchantUser(user), "merchant_application.started", "MerchantApplication", out.ID,
			map[string]any{"after": map[string]any{"status": review.Draft, "countryId": out.CountryId, "merchantTypeId": out.MerchantTypeId}},
			map[string]any{"previousApplicationId": str(out.PreviousApplicationId), "appealId": str(out.AppealId)}, now)
	})
	if err != nil {
		return err
	}
	if created {
		return httpx.Success(w, 201, "Application started", present(out))
	}
	return httpx.Success(w, 200, "Application already exists", present(out))
}

type updateBody struct {
	LegalBusinessName  *string `json:"legalBusinessName"`
	RegistrationNumber *string `json:"registrationNumber"`
	TaxID              *string `json:"taxId"`
	BusinessEmail      *string `json:"businessEmail"`
	BusinessPhone      *string `json:"businessPhone"`
	OwnerFirstName     *string `json:"ownerFirstName"`
	OwnerLastName      *string `json:"ownerLastName"`
	OwnerPhone         *string `json:"ownerPhone"`
	OwnerEmail         *string `json:"ownerEmail"`
	BusinessAddress    *string `json:"businessAddress"`
	AddressLine2       *string `json:"addressLine2"`
	PostalCode         *string `json:"postalCode"`
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= 254
}

func (b *updateBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	bad := func(f, m string) { errs = append(errs, httpx.FieldError{Field: f, Message: m}) }
	for _, f := range []struct {
		name     string
		v        *string
		max      int
		optional bool
	}{{"legalBusinessName", b.LegalBusinessName, 200, false}, {"registrationNumber", b.RegistrationNumber, 100, false}, {"taxId", b.TaxID, 100, false},
		{"businessEmail", b.BusinessEmail, 254, false}, {"businessPhone", b.BusinessPhone, 30, false}, {"ownerFirstName", b.OwnerFirstName, 100, false},
		{"ownerLastName", b.OwnerLastName, 100, false}, {"ownerPhone", b.OwnerPhone, 30, true}, {"ownerEmail", b.OwnerEmail, 254, true},
		{"businessAddress", b.BusinessAddress, 300, false}, {"addressLine2", b.AddressLine2, 300, true}, {"postalCode", b.PostalCode, 20, true}} {
		if f.v == nil {
			continue
		}
		*f.v = strings.TrimSpace(*f.v)
		switch n := len([]rune(*f.v)); {
		case n == 0 && !f.optional:
			bad(f.name, "must not be empty")
		case n > f.max:
			bad(f.name, "must be at most "+strconv.Itoa(f.max)+" characters")
		case n > 0 && strings.HasSuffix(f.name, "Email") && !validEmail(*f.v):
			bad(f.name, "must be a valid email address")
		case n > 0 && n < 5 && strings.HasSuffix(f.name, "Phone"):
			bad(f.name, "must be a valid phone number")
		}
	}
	return errs
}

// Update: PATCH /api/merchant/v1/application. Only the fields sent change. An
// application sent back stays NEEDS_REVISION until it is resubmitted: what
// the reviewer asked for is not erased by the first edit.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b updateBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, user, now := r.Context(), applicant(r), h.now()
	var out sqlc.MerchantApplication
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		a, err := locked(ctx, tx, user)
		if err != nil {
			return err
		}
		if !review.Editable(string(a.Status)) {
			return errNotEditable
		}
		set := func(v *string, old pgtype.Text) pgtype.Text {
			if v == nil {
				return old
			}
			return store.Text(*v)
		}
		out, err = tx.Q.UpdateApplicationDetails(ctx, sqlc.UpdateApplicationDetailsParams{ID: a.ID, Now: store.TS(now),
			LegalBusinessName: set(b.LegalBusinessName, a.LegalBusinessName), RegistrationNumber: set(b.RegistrationNumber, a.RegistrationNumber),
			TaxID: set(b.TaxID, a.TaxId), BusinessEmail: set(b.BusinessEmail, a.BusinessEmail), BusinessPhone: set(b.BusinessPhone, a.BusinessPhone),
			OwnerFirstName: set(b.OwnerFirstName, a.OwnerFirstName), OwnerLastName: set(b.OwnerLastName, a.OwnerLastName),
			OwnerPhone: set(b.OwnerPhone, a.OwnerPhone), OwnerEmail: set(b.OwnerEmail, a.OwnerEmail),
			BusinessAddress: set(b.BusinessAddress, a.BusinessAddress), AddressLine2: set(b.AddressLine2, a.AddressLine2), PostalCode: set(b.PostalCode, a.PostalCode)})
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application updated successfully", present(out))
}

// ChangeScope: PATCH /api/merchant/v1/application/change-scope. A draft that
// was never submitted may change country or type; its documents answered the
// old requirements, so they go.
func (h *Handlers) ChangeScope(w http.ResponseWriter, r *http.Request) error {
	var b scopeBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, user, now := r.Context(), applicant(r), h.now()
	cur, err := mine(ctx, h.Store.Q, user)
	if err != nil {
		return err
	}
	if cur.Status != review.Draft {
		return errScope
	}
	if err := h.offered(ctx, b.CountryID, b.MerchantTypeID); err != nil {
		return err
	}
	var out sqlc.MerchantApplication
	var keys []string
	changed := false
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		a, err := locked(ctx, tx, user)
		if err != nil {
			return err
		}
		if a.Status != review.Draft {
			return errScope
		}
		if _, err := tx.Q.CaseOfMerchantApplication(ctx, a.ID); err == nil {
			return errScope // submitted before (an Express-era revision reads DRAFT): its documents are history
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if changed = a.CountryId != b.CountryID || a.MerchantTypeId != b.MerchantTypeID; changed {
			if keys, err = h.Documents.DiscardDraft(ctx, tx.Tx, a.ID); err != nil {
				return err
			}
		}
		if out, err = tx.Q.ChangeApplicationScope(ctx, sqlc.ChangeApplicationScopeParams{ID: a.ID, CountryID: b.CountryID, MerchantTypeID: b.MerchantTypeID,
			OtherMerchantType: opt(b.OtherMerchantType), Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(user), "merchant_application.scope_changed", "MerchantApplication", a.ID,
			map[string]any{"before": map[string]any{"countryId": a.CountryId, "merchantTypeId": a.MerchantTypeId},
				"after": map[string]any{"countryId": b.CountryID, "merchantTypeId": b.MerchantTypeID}},
			map[string]any{"documentsCleared": len(keys)}, now)
	})
	if err != nil {
		return err
	}
	if h.Objects != nil && h.Objects.Enabled() {
		for _, k := range keys { // after the commit: a file outliving its row is harmless
			if err := h.Objects.Delete(context.WithoutCancel(ctx), k); err != nil {
				slog.WarnContext(ctx, "discarded application document not deleted from storage", slog.Any("err", err))
			}
		}
	}
	if changed {
		return httpx.Success(w, 200, "Application scope updated — previously uploaded documents were cleared", present(out))
	}
	return httpx.Success(w, 200, "Application scope updated", present(out))
}

// Preview: GET /api/merchant/v1/application/preview
func (h *Handlers) Preview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := mine(ctx, h.Store.Q, applicant(r))
	if err != nil {
		return err
	}
	rs, err := requirements(ctx, h.Documents, h.Store.DB(), a, h.now())
	if err != nil {
		return err
	}
	app := present(a)
	if app["country"], app["merchantType"], err = labels(ctx, h.Store.Q, a); err != nil {
		return err
	}
	fs, ds := missing(a), review.Ready(rs)
	docs := []map[string]string{}
	for _, d := range ds {
		docs = append(docs, map[string]string{"documentTypeId": d.Field, "name": d.Message})
	}
	return httpx.Success(w, 200, "Preview fetched successfully", map[string]any{"application": app, "requirements": rs,
		"progress": review.Progress(rs), "missingRequired": docs, "missingFields": fs,
		"canSubmit": review.Editable(string(a.Status)) && len(fs) == 0 && len(ds) == 0})
}

// Submit: POST /api/merchant/v1/application/submit. Freezes what was sent as
// a submission on the review case; a resubmission goes back to the reviewer
// who holds the case.
func (h *Handlers) Submit(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		TermsVersion string `json:"termsVersion"`
	}
	if r.ContentLength != 0 {
		if err := httpx.Decode(w, r, &b); err != nil {
			return err
		}
	}
	if len(b.TermsVersion) > 50 {
		return httpx.Validation(httpx.FieldError{Field: "termsVersion", Message: "must be at most 50 characters"})
	}
	ctx, user, now := r.Context(), applicant(r), h.now()
	cur, err := mine(ctx, h.Store.Q, user)
	if err != nil {
		return err
	}
	if !review.Editable(string(cur.Status)) {
		return errNotEditable
	}
	if cur.Status == review.Draft { // a revision already under review may finish even if the country closed
		if err := h.offered(ctx, cur.CountryId, cur.MerchantTypeId); err != nil {
			return err
		}
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		a, err := locked(ctx, tx, user)
		if err != nil {
			return err
		}
		if a.ID != cur.ID || !review.Editable(string(a.Status)) {
			return errNotEditable
		}
		if fs := missing(a); len(fs) > 0 {
			return &httpx.Error{Status: 400, Code: "APPLICATION_INCOMPLETE", Message: "Please complete all required fields before submitting", Fields: fs}
		}
		if h.Documents == nil {
			return errors.New("merchant: no documents source")
		}
		set, rs, err := h.Documents.Freeze(ctx, tx.Tx, Subject(a), user, now)
		if err != nil {
			return err
		}
		if ds := review.Ready(rs); len(ds) > 0 {
			return &httpx.Error{Status: 400, Code: "MISSING_REQUIRED_DOCUMENTS", Message: "Please upload all required documents before submitting", Fields: ds}
		}
		holders, err := q.ContactHolders(ctx, sqlc.ContactHoldersParams{Email: a.BusinessEmail.String, Phone: a.BusinessPhone.String, CountryID: a.CountryId})
		if err != nil {
			return err
		}
		for _, x := range holders {
			if x.Status != "BANNED" { // a banned merchant's contact is a match for the reviewer, not a hint for the applicant
				return errContact
			}
		}
		matches, err := riskMatches(ctx, q, a.ID)
		if err != nil {
			return err
		}
		c, err := q.CaseOfMerchantApplication(ctx, a.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			c, err = q.InsertReviewCase(ctx, sqlc.InsertReviewCaseParams{MerchantApplicationID: store.Text(a.ID), CountryID: a.CountryId, Now: store.TS(now)})
		}
		if err != nil {
			return err
		}
		out, err := q.SubmitApplication(ctx, sqlc.SubmitApplicationParams{ID: a.ID, Now: store.TS(now), TermsVersion: store.Text(b.TermsVersion)})
		if err != nil {
			return err
		}
		round, err := review.Record(ctx, tx, c, review.Submission{MerchantUserID: user, Snapshot: fields(a), Documents: rs, Matches: matches,
			TermsVersion: out.TermsVersion.String, RequirementSetID: set}, now)
		if err != nil {
			return err
		}
		verb := "submitted"
		if round > 1 {
			verb = "resubmitted"
		}
		if err := tx.Audit(ctx, store.MerchantUser(user), "merchant_application."+verb, "MerchantApplication", a.ID,
			map[string]any{"before": map[string]any{"status": string(a.Status)}, "after": map[string]any{"status": review.Submitted}},
			map[string]any{"round": round, "countryId": a.CountryId}, now); err != nil {
			return err
		}
		return notice(ctx, tx, a.ID, review.EventSubmitted)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application submitted successfully", map[string]any{"id": cur.ID, "status": review.Submitted})
}

// Withdraw: POST /api/merchant/v1/application/withdraw. Until a review
// starts (PLAN G-8); the record stays.
func (h *Handlers) Withdraw(w http.ResponseWriter, r *http.Request) error {
	ctx, user, now := r.Context(), applicant(r), h.now()
	var out sqlc.MerchantApplication
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		a, err := locked(ctx, tx, user)
		if err != nil {
			return err
		}
		if !withdrawable(string(a.Status)) {
			return errWithdraw
		}
		if out, err = tx.Q.WithdrawApplication(ctx, sqlc.WithdrawApplicationParams{ID: a.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(user), "merchant_application.withdrawn", "MerchantApplication", a.ID,
			map[string]any{"before": map[string]any{"status": string(a.Status)}, "after": map[string]any{"status": review.Withdrawn}}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application withdrawn", present(out))
}
