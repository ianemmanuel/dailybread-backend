package outlets

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/screening"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Outlet applications (merchant PLAN 2.5): the only way an outlet comes to
// exist, and the only way a decommissioned one comes back. Its documents are
// given to the application, before there is an outlet. Approval creates (or
// reopens) the outlet PENDING_ACTIVATION; clearance, inspection and
// activation are still to come.

// Applications serves the merchant's outlet-application routes and the ERP's queue.
type Applications struct {
	Kind   *Kind
	Admins review.Admins
}

// Kind is the outlet application as the review engine decides on it.
type Kind struct {
	// Reg holds the store, Geography and the clock registration uses.
	Reg       *Registration
	Documents review.Documents
}

var _ review.Kind = (*Kind)(nil)

// riskReassessment: bringing a decommissioned outlet back takes two people.
const riskReassessment = "OUTLET_REASSESSMENT"

// The kinds of match (and risk codes): what the merchant closed, or was refused.
const (
	matchDecommissioned = "DECOMMISSIONED_OUTLET"
	matchRejected       = "REJECTED_OUTLET_APPLICATION"

	// samePlaceDegrees is how far (about 150 m) the pin may sit from a closed
	// outlet's or a refused application's and still be the same place. Wider
	// than DUPLICATE_COORDINATES: a nudged pin must not avoid senior review.
	samePlaceDegrees = 0.00135
)

// riskMatches are the merchant's own decommissioned outlets and rejected
// outlet applications that a resembles (PLAN G-8). They send it to senior
// review, whichever kind it is; none rejects it.
func riskMatches(ctx context.Context, q *sqlc.Queries, a sqlc.OutletApplication) ([]review.Match, error) {
	rows, err := q.OutletRiskMatches(ctx, sqlc.OutletRiskMatchesParams{ApplicationID: a.ID, Degrees: samePlaceDegrees})
	if err != nil {
		return nil, err
	}
	out := make([]review.Match, len(rows))
	for i, m := range rows {
		out[i] = review.Match{Kind: m.Kind, ID: m.ID, Name: m.Name, CountryID: m.CountryId, Strong: m.OnLocation}
		for _, x := range []struct {
			hit  bool
			code string
		}{{m.OnLocation, "LOCATION"}, {m.OnAddress, "ADDRESS"}, {m.OnName, "NAME"}} {
			if x.hit {
				out[i].On = append(out[i].On, x.code)
			}
		}
	}
	return out, nil
}

// maxOpen bounds a merchant's unfinished applications.
const maxOpen = 50

var (
	errAppNotFound = apiErr(404, "NOT_FOUND", "Application not found")
	errAppLocked   = apiErr(403, "APPLICATION_NOT_EDITABLE", "This application cannot be edited at its current stage")
	errAppWithdraw = apiErr(409, "APPLICATION_NOT_WITHDRAWABLE", "This application can no longer be withdrawn")
	errFormat      = apiErr(422, "OPERATING_FORMAT_NOT_AVAILABLE", "This operating format isn't available in your country")
	errReopenState = apiErr(409, "OUTLET_NOT_DECOMMISSIONED", "Only a decommissioned outlet can be reassessed")
	errReopenOpen  = apiErr(409, "REASSESSMENT_ALREADY_OPEN", "A reassessment of this outlet is already open")
	errTooMany     = apiErr(409, "TOO_MANY_OPEN_APPLICATIONS", "Finish or withdraw some of your open outlet applications first")
)

func f64(v pgtype.Float8) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}

func appFields(a sqlc.OutletApplication) map[string]any {
	return map[string]any{"operatingFormatId": str(a.OperatingFormatId), "cityId": str(a.CityId), "name": str(a.Name), "addressLine1": str(a.AddressLine1),
		"addressLine2": str(a.AddressLine2), "neighborhood": str(a.Neighborhood), "postalCode": str(a.PostalCode), "latitude": f64(a.Latitude),
		"longitude": f64(a.Longitude), "phone": str(a.Phone), "email": str(a.Email), "bio": str(a.Bio), "deliveryRadius": f64(a.DeliveryRadius),
		"deliveryFeeMinor": i32(a.DeliveryFeeMinor), "minimumOrderMinor": i32(a.MinimumOrderMinor)}
}

func presentApp(a sqlc.OutletApplication) map[string]any {
	out := appFields(a)
	for k, v := range map[string]any{"id": a.ID, "merchantId": a.MerchantId, "countryId": a.CountryId, "kind": string(a.Kind), "outletId": str(a.OutletId),
		"status": string(a.Status), "revisionCount": a.RevisionCount, "submittedAt": tm(a.SubmittedAt), "reviewedAt": tm(a.ReviewedAt),
		"withdrawnAt": tm(a.WithdrawnAt), "createdAt": tm(a.CreatedAt), "updatedAt": tm(a.UpdatedAt)} {
		out[k] = v
	}
	return out
}

type ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code,omitempty"`
}

// refs adds the city's and the format's names.
func refs(ctx context.Context, q *sqlc.Queries, a sqlc.OutletApplication, out map[string]any) error {
	out["city"], out["operatingFormat"] = nil, nil
	if a.CityId.Valid {
		c, err := q.CityLabel(ctx, a.CityId.String)
		if err != nil {
			return err
		}
		out["city"] = ref{ID: c.ID, Name: c.Name}
	}
	if a.OperatingFormatId.Valid {
		f, err := q.FormatLabel(ctx, a.OperatingFormatId.String)
		if err != nil {
			return err
		}
		out["operatingFormat"] = ref{ID: f.ID, Name: f.Name, Code: f.Code}
	}
	return nil
}

func appMissing(a sqlc.OutletApplication) []httpx.FieldError {
	out := []httpx.FieldError{}
	for _, f := range []struct {
		name, label string
		ok          bool
	}{{"name", "Outlet name", strings.TrimSpace(a.Name.String) != ""}, {"operatingFormatId", "Operating format", a.OperatingFormatId.Valid},
		{"cityId", "City", a.CityId.Valid}, {"addressLine1", "Address", strings.TrimSpace(a.AddressLine1.String) != ""},
		{"location", "Map location", a.Latitude.Valid && a.Longitude.Valid}} {
		if !f.ok {
			out = append(out, httpx.FieldError{Field: f.name, Message: f.label + " is required"})
		}
	}
	return out
}

type appBody struct {
	outletBody
	OperatingFormatID *string `json:"operatingFormatId"`
	// OutletID starts a reassessment of a decommissioned outlet.
	OutletID string `json:"outletId"`
}

// merge applies what was sent to the row: an absent field is untouched, an
// empty one cleared.
func (b *appBody) merge(a sqlc.OutletApplication) (sqlc.OutletApplication, error) {
	set := func(p *string, old *pgtype.Text) {
		if p != nil {
			*old = store.Text(strings.TrimSpace(*p))
		}
	}
	set(b.OperatingFormatID, &a.OperatingFormatId)
	set(b.CityID, &a.CityId)
	set(b.Name, &a.Name)
	set(b.AddressLine1, &a.AddressLine1)
	set(b.AddressLine2, &a.AddressLine2)
	set(b.Neighborhood, &a.Neighborhood)
	set(b.PostalCode, &a.PostalCode)
	set(b.Phone, &a.Phone)
	set(b.Email, &a.Email)
	set(b.Bio, &a.Bio)
	coord := func(l loose, old *pgtype.Float8) {
		if l.Present {
			*old = pgtype.Float8{Float64: l.Num, Valid: !l.Null}
		}
	}
	coord(b.Latitude, &a.Latitude)
	coord(b.Longitude, &a.Longitude)
	if b.DeliveryRadius.Present {
		km, err := radius(b.DeliveryRadius)
		if err != nil {
			return a, err
		}
		a.DeliveryRadius = radiusCol(km)
	}
	if b.MinimumOrderMinor.Present {
		a.MinimumOrderMinor = minor(b.MinimumOrderMinor)
	}
	if b.DeliveryFeeMinor.Present {
		a.DeliveryFeeMinor = minor(b.DeliveryFeeMinor)
	}
	return a, nil
}

// checkRefs refuses a city or format the merchant cannot choose, as it is saved.
func checkRefs(ctx context.Context, q *sqlc.Queries, a sqlc.OutletApplication) error {
	if a.CityId.Valid {
		if err := cityOK(ctx, q, a.CityId.String, a.CountryId); err != nil {
			return err
		}
	}
	if a.OperatingFormatId.Valid {
		ok, err := q.FormatInCountry(ctx, sqlc.FormatInCountryParams{ID: a.OperatingFormatId.String, CountryID: a.CountryId})
		if err != nil {
			return err
		}
		if !ok {
			return errFormat
		}
	}
	return nil
}

func cityOK(ctx context.Context, q *sqlc.Queries, cityID, countryID string) error {
	city, err := q.CityForOutlet(ctx, cityID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return apiErr(404, "NOT_FOUND", "City not found")
	case err != nil:
		return err
	case city.CountryId != countryID:
		return apiErr(400, "CITY_COUNTRY_MISMATCH", "City does not belong to your registered country")
	case city.Status != "ACTIVE":
		return apiErr(400, "CITY_INACTIVE", "This city is not currently active")
	}
	return nil
}

// owned reads the merchant's own application; another merchant's, or a
// reassessment of an outlet outside the member's scope, is 404.
func owned(c access.Caller, a sqlc.OutletApplication, err error) error {
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (a.MerchantId != c.MerchantID || a.OutletId.Valid && !c.CoversOutlet(a.OutletId.String))) {
		return errAppNotFound
	}
	return err
}

func (h *Applications) mine(ctx context.Context, tx *store.Tx, c access.Caller, id string) (sqlc.OutletApplication, error) {
	a, err := tx.Q.OutletApplicationForUpdate(ctx, id)
	return a, owned(c, a, err)
}

func (k *Kind) merchant(ctx context.Context, q *sqlc.Queries, id string) (sqlc.MerchantForOutletApplicationRow, error) {
	m, err := q.MerchantForOutletApplication(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, errAccountGone
	}
	return m, err
}

func (k *Kind) requirements(ctx context.Context, db store.DB, a sqlc.OutletApplication, merchantType string, now time.Time) ([]review.Requirement, error) {
	if k.Documents == nil {
		return nil, errors.New("merchant: no documents source")
	}
	return k.Documents.For(ctx, db, Subject(a, merchantType), now)
}

// Subject is the application as Compliance is told about it.
func Subject(a sqlc.OutletApplication, merchantType string) review.Subject {
	s := review.Subject{Kind: review.KindOutlet, ID: a.ID, Name: a.Name.String, Status: string(a.Status), MerchantID: a.MerchantId, CountryID: a.CountryId,
		CityID: a.CityId.String, MerchantTypeID: merchantType, FormatID: a.OperatingFormatId.String}
	if a.Kind == sqlc.OutletApplicationKindREASSESSMENT {
		s.OutletID = a.OutletId.String
	}
	return s
}

func docList(rs []review.Requirement) []map[string]any {
	out := []map[string]any{}
	for _, r := range rs {
		if d := r.Document; d != nil {
			out = append(out, map[string]any{"id": d.ID, "documentTypeId": d.DocumentTypeID, "documentNumber": d.DocumentNumber,
				"documentName": d.DocumentName, "fileSize": d.FileSize, "mimeType": d.MimeType, "status": d.Status, "issueDate": d.IssueDate, "expiryDate": d.ExpiryDate,
				"createdAt": d.CreatedAt, "reviewedAt": d.ReviewedAt, "rejectionReason": d.RejectionReason, "revisionNotes": d.RevisionNotes, "version": d.Version,
				"documentType": ref{ID: r.DocumentTypeID, Name: r.Name}})
		}
	}
	return out
}

// view is one application for its merchant, with what is still needed.
func (h *Applications) view(ctx context.Context, a sqlc.OutletApplication) (map[string]any, error) {
	k, q := h.Kind, h.Kind.Reg.Store.Q
	out := presentApp(a)
	if err := refs(ctx, q, a, out); err != nil {
		return nil, err
	}
	m, err := k.merchant(ctx, q, a.MerchantId)
	if err != nil {
		return nil, err
	}
	rs, err := k.requirements(ctx, k.Reg.Store.DB(), a, m.MerchantTypeId, k.Reg.now())
	if err != nil {
		return nil, err
	}
	fs, ds := appMissing(a), review.Ready(rs)
	docs := []map[string]string{}
	for _, d := range ds {
		docs = append(docs, map[string]string{"documentTypeId": d.Field, "name": d.Message})
	}
	editable := review.Editable(string(a.Status))
	out["requirements"], out["progress"], out["missingFields"], out["missingRequired"] = rs, review.Progress(rs), fs, docs
	out["canEdit"], out["canSubmit"] = editable, editable && len(fs) == 0 && len(ds) == 0
	out["canWithdraw"] = a.Status == review.Draft || a.Status == review.Submitted
	out["timeline"] = []review.TimelineEntry{}
	c, err := q.CaseOfOutletApplication(ctx, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out["timeline"], err = review.Timeline(ctx, k.Reg.Store, k.Documents, c.ID)
	return out, err
}

func (h *Applications) answer(w http.ResponseWriter, r *http.Request, status int, msg string, a sqlc.OutletApplication) error {
	out, err := h.view(r.Context(), a)
	if err != nil {
		return err
	}
	return httpx.Success(w, status, msg, out)
}

// List: GET /api/merchant/v1/outlet-applications
func (h *Applications) List(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	rows, err := h.Kind.Reg.Store.Q.MerchantOutletApplications(r.Context(), c.MerchantID)
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, x := range rows {
		if x.OutletId.Valid && !c.CoversOutlet(x.OutletId.String) {
			continue
		}
		out = append(out, map[string]any{"id": x.ID, "kind": string(x.Kind), "outletId": str(x.OutletId), "name": str(x.Name), "status": string(x.Status),
			"cityName": str(x.CityName), "operatingFormatName": str(x.FormatName), "submittedAt": tm(x.SubmittedAt), "createdAt": tm(x.CreatedAt), "updatedAt": tm(x.UpdatedAt)})
	}
	return httpx.Success(w, 200, "Outlet applications fetched", out)
}

// Get: GET /api/merchant/v1/outlet-applications/{id}
func (h *Applications) Get(w http.ResponseWriter, r *http.Request) error {
	a, err := h.Kind.Reg.Store.Q.OutletApplicationByID(r.Context(), r.PathValue("id"))
	if err := owned(access.From(r), a, err); err != nil {
		return err
	}
	return h.answer(w, r, 200, "Outlet application fetched", a)
}

// Formats: GET /api/merchant/v1/operating-formats, those the merchant's country offers.
func (h *Applications) Formats(w http.ResponseWriter, r *http.Request) error {
	q := h.Kind.Reg.Store.Q
	m, err := h.Kind.merchant(r.Context(), q, access.From(r).MerchantID)
	if err != nil {
		return err
	}
	rows, err := q.FormatsOfferedIn(r.Context(), m.CountryId)
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, f := range rows {
		out = append(out, map[string]any{"id": f.ID, "code": f.Code, "name": f.Name, "description": str(f.Description)})
	}
	return httpx.Success(w, 200, "Operating formats fetched", out)
}

// Create: POST /api/merchant/v1/outlet-applications. With an outletId, a
// reassessment of that decommissioned outlet, starting from its details.
func (h *Applications) Create(w http.ResponseWriter, r *http.Request) error {
	var b appBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, c, now := r.Context(), access.From(r), h.Kind.Reg.now()
	var out sqlc.OutletApplication
	err := h.Kind.Reg.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		if _, err := q.MerchantLockForOutlets(ctx, c.MerchantID); errors.Is(err, pgx.ErrNoRows) {
			return errAccountGone
		} else if err != nil {
			return err
		}
		m, err := h.Kind.merchant(ctx, q, c.MerchantID)
		if err != nil {
			return err
		}
		if m.Status != "ACTIVE" {
			return errAccountStatus
		}
		if n, err := q.OpenOutletApplicationCount(ctx, c.MerchantID); err != nil {
			return err
		} else if n >= maxOpen {
			return errTooMany
		}
		a := sqlc.OutletApplication{MerchantId: c.MerchantID, CountryId: m.CountryId, Kind: sqlc.OutletApplicationKindNEWOUTLET}
		if b.OutletID != "" {
			o, err := q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: b.OutletID, MerchantID: c.MerchantID})
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.CoversOutlet(o.ID)) {
				return errNotYours
			}
			if err != nil {
				return err
			}
			if o.Status != "DECOMMISSIONED" {
				return errReopenState
			}
			a = sqlc.OutletApplication{MerchantId: c.MerchantID, CountryId: m.CountryId, Kind: sqlc.OutletApplicationKindREASSESSMENT, OutletId: store.Text(o.ID),
				OperatingFormatId: o.OperatingFormatId, CityId: store.Text(o.CityId), Name: store.Text(o.Name), AddressLine1: store.Text(o.AddressLine1),
				AddressLine2: o.AddressLine2, Neighborhood: o.Neighborhood, PostalCode: o.PostalCode, Latitude: pgtype.Float8{Float64: o.Latitude, Valid: true},
				Longitude: pgtype.Float8{Float64: o.Longitude, Valid: true}, Phone: o.Phone, Email: o.Email, Bio: o.Bio, DeliveryRadius: o.DeliveryRadius,
				DeliveryFeeMinor: o.DeliveryFeeMinor, MinimumOrderMinor: o.MinimumOrderMinor}
		}
		inherited := a
		if a, err = b.merge(a); err != nil {
			return err
		}
		// What the closed outlet had may no longer be offered: that is for the
		// submission to say. Only what was sent now is refused now.
		sent := a
		if a.CityId == inherited.CityId {
			sent.CityId = pgtype.Text{}
		}
		if a.OperatingFormatId == inherited.OperatingFormatId {
			sent.OperatingFormatId = pgtype.Text{}
		}
		if err := checkRefs(ctx, q, sent); err != nil {
			return err
		}
		out, err = q.InsertOutletApplication(ctx, sqlc.InsertOutletApplicationParams{MerchantID: a.MerchantId, CountryID: a.CountryId, Kind: a.Kind, OutletID: a.OutletId,
			OperatingFormatID: a.OperatingFormatId, CityID: a.CityId, Name: a.Name, AddressLine1: a.AddressLine1, AddressLine2: a.AddressLine2, Neighborhood: a.Neighborhood,
			PostalCode: a.PostalCode, Latitude: a.Latitude, Longitude: a.Longitude, Phone: a.Phone, Email: a.Email, Bio: a.Bio, DeliveryRadius: a.DeliveryRadius,
			DeliveryFeeMinor: a.DeliveryFeeMinor, MinimumOrderMinor: a.MinimumOrderMinor, MerchantUserID: store.Text(c.MerchantUserID), Now: store.TS(now)})
		if conflict(err, "OutletApplication_outletId_open_key") {
			return errReopenOpen
		}
		if err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet_application.started", "OutletApplication", out.ID,
			map[string]any{"after": map[string]any{"status": review.Draft, "kind": string(out.Kind)}}, map[string]any{"merchantId": c.MerchantID, "outletId": str(out.OutletId)}, now)
	})
	if err != nil {
		return err
	}
	return h.answer(w, r, 201, "Outlet application started", out)
}

// Update: PATCH /api/merchant/v1/outlet-applications/{id}
func (h *Applications) Update(w http.ResponseWriter, r *http.Request) error {
	var b appBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, c, now := r.Context(), access.From(r), h.Kind.Reg.now()
	var out sqlc.OutletApplication
	err := h.Kind.Reg.Store.Write(ctx, func(tx *store.Tx) error {
		cur, err := h.mine(ctx, tx, c, r.PathValue("id"))
		if err != nil {
			return err
		}
		if !review.Editable(string(cur.Status)) {
			return errAppLocked
		}
		a, err := b.merge(cur)
		if err != nil {
			return err
		}
		sent := a
		if a.CityId == cur.CityId {
			sent.CityId = pgtype.Text{}
		}
		if a.OperatingFormatId == cur.OperatingFormatId {
			sent.OperatingFormatId = pgtype.Text{}
		}
		if err := checkRefs(ctx, tx.Q, sent); err != nil {
			return err
		}
		out, err = tx.Q.UpdateOutletApplication(ctx, sqlc.UpdateOutletApplicationParams{ID: a.ID, OperatingFormatID: a.OperatingFormatId, CityID: a.CityId, Name: a.Name,
			AddressLine1: a.AddressLine1, AddressLine2: a.AddressLine2, Neighborhood: a.Neighborhood, PostalCode: a.PostalCode, Latitude: a.Latitude, Longitude: a.Longitude,
			Phone: a.Phone, Email: a.Email, Bio: a.Bio, DeliveryRadius: a.DeliveryRadius, DeliveryFeeMinor: a.DeliveryFeeMinor, MinimumOrderMinor: a.MinimumOrderMinor, Now: store.TS(now)})
		return err
	})
	if err != nil {
		return err
	}
	return h.answer(w, r, 200, "Outlet application saved", out)
}

// Submit: POST /api/merchant/v1/outlet-applications/{id}/submit. An
// application that could not be approved (a closed city, a point Geography
// refuses, a missing document) never enters the queue.
func (h *Applications) Submit(w http.ResponseWriter, r *http.Request) error {
	k := h.Kind
	ctx, c, now := r.Context(), access.From(r), k.Reg.now()
	id := r.PathValue("id")
	err := k.Reg.Store.Write(ctx, func(tx *store.Tx) error {
		q := tx.Q
		a, err := h.mine(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if !review.Editable(string(a.Status)) {
			return errAppLocked
		}
		m, err := k.merchant(ctx, q, a.MerchantId)
		if err != nil {
			return err
		}
		if m.Status != "ACTIVE" {
			return errAccountStatus
		}
		if fs := appMissing(a); len(fs) > 0 {
			return &httpx.Error{Status: 400, Code: "APPLICATION_INCOMPLETE", Message: "Please complete all required fields before submitting", Fields: fs}
		}
		if err := checkRefs(ctx, q, a); err != nil {
			return err
		}
		if err := k.Reg.checkRegistration(ctx, tx.Tx, a.CountryId, a.Latitude.Float64, a.Longitude.Float64, now); err != nil {
			return err
		}
		if k.Documents == nil {
			return errors.New("merchant: no documents source")
		}
		set, rs, err := k.Documents.Freeze(ctx, tx.Tx, Subject(a, m.MerchantTypeId), c.MerchantUserID, now)
		if err != nil {
			return err
		}
		if ds := review.Ready(rs); len(ds) > 0 {
			return &httpx.Error{Status: 400, Code: "MISSING_REQUIRED_DOCUMENTS", Message: "Please upload all required documents before submitting", Fields: ds}
		}
		rc, err := q.CaseOfOutletApplication(ctx, a.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			rc, err = q.InsertReviewCase(ctx, sqlc.InsertReviewCaseParams{OutletApplicationID: store.Text(a.ID), CountryID: a.CountryId, Now: store.TS(now)})
		}
		if err != nil {
			return err
		}
		if err := store.Stale(q.SubmitOutletApplication(ctx, sqlc.SubmitOutletApplicationParams{ID: a.ID, Now: store.TS(now)})); err != nil {
			return err
		}
		var risk []string
		if a.Kind == sqlc.OutletApplicationKindREASSESSMENT {
			risk = []string{riskReassessment}
		}
		ms, err := riskMatches(ctx, q, a)
		if err != nil {
			return err
		}
		round, err := review.Record(ctx, tx, rc, review.Submission{MerchantUserID: c.MerchantUserID, Snapshot: appFields(a), Documents: rs, Matches: ms, Risk: risk, RequirementSetID: set}, now)
		if err != nil {
			return err
		}
		verb := "submitted"
		if round > 1 {
			verb = "resubmitted"
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet_application."+verb, "OutletApplication", a.ID,
			map[string]any{"before": map[string]any{"status": string(a.Status)}, "after": map[string]any{"status": review.Submitted}},
			map[string]any{"round": round, "merchantId": a.MerchantId}, now); err != nil {
			return err
		}
		return k.Notify(ctx, tx, a.ID, review.EventSubmitted)
	})
	if err != nil {
		return err
	}
	a, err := k.Reg.Store.Q.OutletApplicationByID(ctx, id)
	if err != nil {
		return err
	}
	return h.answer(w, r, 200, "Outlet application submitted", a)
}

// Withdraw: POST /api/merchant/v1/outlet-applications/{id}/withdraw
func (h *Applications) Withdraw(w http.ResponseWriter, r *http.Request) error {
	ctx, c, now := r.Context(), access.From(r), h.Kind.Reg.now()
	var out sqlc.OutletApplication
	err := h.Kind.Reg.Store.Write(ctx, func(tx *store.Tx) error {
		a, err := h.mine(ctx, tx, c, r.PathValue("id"))
		if err != nil {
			return err
		}
		if a.Status != review.Draft && a.Status != review.Submitted {
			return errAppWithdraw
		}
		if out, err = tx.Q.WithdrawOutletApplication(ctx, sqlc.WithdrawOutletApplicationParams{ID: a.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "outlet_application.withdrawn", "OutletApplication", a.ID,
			map[string]any{"before": map[string]any{"status": string(a.Status)}, "after": map[string]any{"status": review.Withdrawn}},
			map[string]any{"merchantId": a.MerchantId}, now)
	})
	if err != nil {
		return err
	}
	return h.answer(w, r, 200, "Outlet application withdrawn", out)
}

// ---- the review ----

// Names implements review.Kind.
func (*Kind) Names() review.Names {
	return review.Names{Entity: "OutletApplication", Verb: "outlet_application",
		Perms: review.Perms{Read: iam.PermMerchantsOutletApplicationsRead, Review: iam.PermMerchantsOutletApplicationsReview,
			Approve: iam.PermMerchantsOutletApplicationsApprove, Reject: iam.PermMerchantsOutletApplicationsReject, Claim: iam.PermMerchantsOutletApplicationsClaim,
			Reassign: iam.PermMerchantsOutletApplicationsReassign, Escalate: iam.PermMerchantsOutletApplicationsEscalate,
			Receive: iam.PermMerchantsOutletApplicationsReceiveEscalation, HighRisk: iam.PermMerchantsOutletApplicationsApproveHighRisk,
			Override: iam.PermMerchantsOutletApplicationsOverride},
		Fields: []string{"operatingFormatId", "cityId", "name", "addressLine1", "addressLine2", "neighborhood", "postalCode", "location", "phone", "email", "bio",
			"deliveryRadius", "deliveryFeeMinor", "minimumOrderMinor"}}
}

func reviewApp(a sqlc.OutletApplication) review.App {
	return review.App{ID: a.ID, CountryID: a.CountryId, Status: string(a.Status), SubmittedAt: a.SubmittedAt.Time}
}

// Lock implements review.Kind.
func (*Kind) Lock(ctx context.Context, tx *store.Tx, id string) (review.App, error) {
	a, err := tx.Q.OutletApplicationForUpdate(ctx, id)
	return reviewApp(a), err
}

// Peek implements review.Kind.
func (k *Kind) Peek(ctx context.Context, id string) (review.App, error) {
	a, err := k.Reg.Store.Q.OutletApplicationByID(ctx, id)
	return reviewApp(a), err
}

// Case implements review.Kind.
func (*Kind) Case(ctx context.Context, q *sqlc.Queries, id string) (sqlc.ReviewCase, error) {
	return q.CaseOfOutletApplication(ctx, id)
}

func move(ctx context.Context, tx *store.Tx, id, to, outletID string, now time.Time) error {
	from := sqlc.OutletApplicationStatusUNDERREVIEW
	if to == review.UnderReview {
		from = sqlc.OutletApplicationStatusSUBMITTED
	}
	return store.Stale(tx.Q.MoveOutletApplication(ctx, sqlc.MoveOutletApplicationParams{ID: id, Status: sqlc.OutletApplicationStatus(to), FromStatus: from,
		OutletID: store.Text(outletID), Now: store.TS(now)}))
}

// Move implements review.Kind.
func (*Kind) Move(ctx context.Context, tx *store.Tx, id string, d review.Decision) error {
	return move(ctx, tx, id, d.To, "", d.At)
}

// Notify implements review.Kind.
func (*Kind) Notify(ctx context.Context, tx *store.Tx, id, event string) error {
	return tx.Enqueue(ctx, events.TopicApplicationNotice, id, events.ApplicationNotice{Kind: events.NoticeOutlet, ApplicationID: id, Event: event})
}

// asFinding turns a refusal into a finding; any other error stays one.
func asFinding(err error) (*review.Finding, error) {
	var e *httpx.Error
	if errors.As(err, &e) && e.Status < 500 {
		return &review.Finding{Code: e.Code, Message: e.Message}, nil
	}
	return nil, err
}

func (k *Kind) assess(ctx context.Context, q *sqlc.Queries, db store.DB, a sqlc.OutletApplication, now time.Time) (review.Assessment, []review.Match, error) {
	var out review.Assessment
	if a.Kind == sqlc.OutletApplicationKindREASSESSMENT {
		out.RiskReasons = []string{riskReassessment}
		o, err := q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: a.OutletId.String, MerchantID: a.MerchantId})
		if err != nil {
			return out, nil, err
		}
		if o.Status != "DECOMMISSIONED" {
			out.Findings = append(out.Findings, review.Finding{Code: "OUTLET_NOT_DECOMMISSIONED", Message: "The outlet is no longer decommissioned"})
		}
	}
	m, err := k.merchant(ctx, q, a.MerchantId)
	if err != nil {
		return out, nil, err
	}
	if m.Status != "ACTIVE" {
		out.Findings = append(out.Findings, review.Finding{Code: "MERCHANT_NOT_ACTIVE", Message: "The merchant is not active"})
	}
	if fs := appMissing(a); len(fs) > 0 {
		out.Findings = append(out.Findings, review.Finding{Code: "APPLICATION_INCOMPLETE", Message: "The application is not complete"})
	} else {
		for _, check := range []func() error{
			func() error { return checkRefs(ctx, q, a) },
			func() error {
				return k.Reg.checkRegistration(ctx, db, a.CountryId, a.Latitude.Float64, a.Longitude.Float64, now)
			},
		} {
			if err := check(); err != nil {
				f, err := asFinding(err)
				if err != nil {
					return out, nil, err
				}
				out.Findings = append(out.Findings, *f)
			}
		}
	}
	rs, err := k.requirements(ctx, db, a, m.MerchantTypeId, now)
	if err != nil {
		return out, nil, err
	}
	out.Findings = append(out.Findings, review.DocumentFindings(rs)...)
	ms, err := riskMatches(ctx, q, a)
	if err != nil {
		return out, nil, err
	}
	out.RiskReasons = append(out.RiskReasons, review.RiskCodes(ms)...)
	return out, ms, nil
}

// Assess implements review.Kind. It holds the merchant's row, so the merchant
// cannot be suspended or banned between the check and the approval. A match
// that appeared since the submission raises the case to HIGH here.
func (k *Kind) Assess(ctx context.Context, tx *store.Tx, id string, now time.Time) (review.Assessment, error) {
	a, err := tx.Q.OutletApplicationByID(ctx, id)
	if err != nil {
		return review.Assessment{}, err
	}
	if _, err := tx.Q.MerchantLockForOutlets(ctx, a.MerchantId); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return review.Assessment{}, err
	}
	out, _, err := k.assess(ctx, tx.Q, tx.Tx, a, now)
	return out, err
}

// Approve implements review.Kind: the outlet, PENDING_ACTIVATION, with the
// application's documents, and the clearance Compliance decides from them in
// the same transaction. Nothing activates it.
func (k *Kind) Approve(ctx context.Context, tx *store.Tx, id, adminID string, now time.Time) (any, func(context.Context), error) {
	q := tx.Q
	a, err := q.OutletApplicationByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	reopen := a.Kind == sqlc.OutletApplicationKindREASSESSMENT
	flags, err := screening.Flags(ctx, q, screening.Subject{ID: a.OutletId.String, MerchantID: a.MerchantId, CityID: a.CityId.String,
		Name: a.Name.String, Bio: a.Bio, Latitude: a.Latitude.Float64, Longitude: a.Longitude.Float64})
	if err != nil {
		return nil, nil, err
	}
	main, err := q.HasMainOutlet(ctx, a.MerchantId)
	if err != nil {
		return nil, nil, err
	}
	var flaggedAt pgtype.Timestamp
	if flags == nil {
		flags = []string{}
	} else {
		flaggedAt = store.TS(now)
	}
	var o sqlc.Outlet
	action, change := "created", "outlet.created"
	if reopen {
		action, change = "reopened", "outlet.reopened"
		o, err = q.ReopenOutlet(ctx, sqlc.ReopenOutletParams{ID: a.OutletId.String, MerchantID: a.MerchantId, OperatingFormatID: a.OperatingFormatId.String, CityID: a.CityId.String,
			Name: a.Name.String, AddressLine1: a.AddressLine1.String, AddressLine2: a.AddressLine2, Neighborhood: a.Neighborhood, PostalCode: a.PostalCode,
			Latitude: a.Latitude.Float64, Longitude: a.Longitude.Float64, Phone: a.Phone, Email: a.Email, Bio: a.Bio, DeliveryRadius: a.DeliveryRadius,
			MinimumOrderMinor: a.MinimumOrderMinor, DeliveryFeeMinor: a.DeliveryFeeMinor, IsMainOutlet: !main, ReviewStatus: screening.Status(flags), FlagReasons: flags,
			FlaggedAt: flaggedAt, Now: store.TS(now)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, errReopenState
		}
	} else {
		o, err = q.InsertOutlet(ctx, sqlc.InsertOutletParams{MerchantID: a.MerchantId, CityID: a.CityId.String, OperatingFormatID: a.OperatingFormatId, Name: a.Name.String,
			AddressLine1: a.AddressLine1.String, AddressLine2: a.AddressLine2, Neighborhood: a.Neighborhood, PostalCode: a.PostalCode, Latitude: a.Latitude.Float64,
			Longitude: a.Longitude.Float64, Phone: a.Phone, Email: a.Email, Bio: a.Bio, DeliveryRadius: a.DeliveryRadius, MinimumOrderMinor: a.MinimumOrderMinor,
			DeliveryFeeMinor: a.DeliveryFeeMinor, IsMainOutlet: !main, ReviewStatus: screening.Status(flags), FlagReasons: flags, FlaggedAt: flaggedAt, Now: store.TS(now)})
	}
	if err != nil {
		return nil, nil, err
	}
	m, err := k.merchant(ctx, q, a.MerchantId)
	if err != nil {
		return nil, nil, err
	}
	if err := move(ctx, tx, id, review.Approved, o.ID, now); err != nil {
		return nil, nil, err
	}
	if err := tx.Audit(ctx, store.Admin(adminID), change, "Outlet", o.ID,
		map[string]any{"after": map[string]any{"status": string(o.Status), "name": o.Name, "cityId": o.CityId, "isMainOutlet": o.IsMainOutlet, "reviewStatus": string(o.ReviewStatus)}},
		map[string]any{"merchantId": a.MerchantId, "applicationId": id}, now); err != nil {
		return nil, nil, err
	}
	if len(flags) > 0 {
		if err := tx.Audit(ctx, store.System, "outlet.flagged", "Outlet", o.ID, map[string]any{"after": map[string]any{"flagReasons": flags}},
			map[string]any{"context": action}, now); err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Enqueue(ctx, events.TopicOutletChanged, o.ID, events.OutletChanged{OutletID: o.ID, MerchantID: a.MerchantId, Action: action}); err != nil {
		return nil, nil, err
	}
	// Last: it decides the outlet's clearance too, from everything above. It
	// never activates it.
	if err := k.Documents.Attach(ctx, tx.Tx, Subject(a, m.MerchantTypeId), o.ID, adminID, now); err != nil {
		return nil, nil, err
	}
	return map[string]any{"outletId": o.ID, "status": string(o.Status)}, nil, nil
}

// Present implements review.Kind: the ERP's application detail.
func (k *Kind) Present(ctx context.Context, id string, scope iam.Scope) (map[string]any, error) {
	st, now := k.Reg.Store, k.Reg.now()
	a, err := st.Q.OutletApplicationByID(ctx, id)
	if err != nil {
		return nil, err
	}
	out := presentApp(a)
	if err := refs(ctx, st.Q, a, out); err != nil {
		return nil, err
	}
	m, err := k.merchant(ctx, st.Q, a.MerchantId)
	if err != nil {
		return nil, err
	}
	out["merchant"] = map[string]any{"id": m.ID, "legalBusinessName": m.LegalBusinessName, "status": m.Status}
	c, err := st.Q.CountryLabel(ctx, a.CountryId)
	if err != nil {
		return nil, err
	}
	out["country"] = ref{ID: c.ID, Name: c.Name, Code: c.Code}
	rs, err := k.requirements(ctx, st.DB(), a, m.MerchantTypeId, now)
	if err != nil {
		return nil, err
	}
	out["documents"], out["requirements"], out["matches"] = docList(rs), rs, []review.Match{}
	if review.Terminal(string(a.Status)) {
		return out, nil
	}
	as, ms, err := k.assess(ctx, st.Q, st.DB(), a, now)
	if errors.Is(err, errGeoDown) { // shown, not guessed: the approval itself answers 503
		as.Findings = append(as.Findings, review.Finding{Code: "GEOGRAPHY_UNAVAILABLE", Message: "The location can't be checked right now"})
		ms, err = riskMatches(ctx, st.Q, a)
	}
	if err != nil {
		return nil, err
	}
	out["findings"], out["matches"] = append([]review.Finding{}, as.Findings...), review.Mask(ms, scope)
	return out, nil
}

var (
	appStatuses = []string{review.Submitted, review.UnderReview, review.NeedsRevision, review.Approved, review.Rejected, review.Withdrawn}
	appQueues   = []string{"mine", "unassigned", "escalated", "high_risk"}
)

func (h *Applications) query(r *http.Request) (review.Query, sqlc.ListOutletApplicationsParams, error) {
	a := review.ActorOf(r)
	q, err := review.ParseQuery(r, appStatuses, appQueues)
	if err != nil {
		return q, sqlc.ListOutletApplicationsParams{}, err
	}
	scope := review.Countries(a.Scope)
	country, err := q.Country(r.Context(), h.Kind.Reg.Store.Q, scope)
	p := sqlc.ListOutletApplicationsParams{CountryIds: scope, CountryID: country, Status: store.Text(q.Status), Queue: q.Queue, ActorID: a.ID, Search: store.Text(q.Search)}
	p.RowLimit, p.RowOffset = q.Limits()
	return q, p, err
}

// Queue: GET /api/admin/v1/merchants/outlet-applications
func (h *Applications) Queue(w http.ResponseWriter, r *http.Request) error {
	ctx, db := r.Context(), h.Kind.Reg.Store.Q
	q, p, err := h.query(r)
	if err != nil {
		return err
	}
	total, err := db.CountOutletApplications(ctx, sqlc.CountOutletApplicationsParams{CountryIds: p.CountryIds, CountryID: p.CountryID, Status: p.Status,
		Queue: p.Queue, ActorID: p.ActorID, Search: p.Search})
	if err != nil {
		return err
	}
	rows, err := db.ListOutletApplications(ctx, p)
	if err != nil {
		return err
	}
	ids := make([]pgtype.Text, len(rows))
	for i, x := range rows {
		ids[i] = x.AssignedReviewerId
	}
	name, err := review.NamesOf(ctx, h.Admins, ids...)
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(rows))
	for i, x := range rows {
		out[i] = map[string]any{"id": x.ID, "kind": x.Kind, "outletId": str(x.OutletId), "name": str(x.Name), "addressLine1": str(x.AddressLine1), "status": x.Status,
			"submittedAt": tm(x.SubmittedAt), "createdAt": tm(x.CreatedAt), "revisionCount": x.RevisionCount, "countryId": x.CountryId,
			"merchant": map[string]any{"id": x.MerchantId, "legalBusinessName": x.LegalBusinessName, "status": x.MerchantStatus},
			"country":  ref{ID: x.CountryId, Name: x.CountryName, Code: x.CountryCode}, "cityName": str(x.CityName), "operatingFormatName": str(x.FormatName),
			"assignedReviewerId": str(x.AssignedReviewerId), "assignedReviewerName": name(x.AssignedReviewerId), "assignedAt": tm(x.AssignedAt),
			"escalatedByAdminId": str(x.EscalatedByAdminId), "escalatedAt": tm(x.EscalatedAt), "riskLevel": x.RiskLevel}
	}
	return httpx.Success(w, 200, "Outlet applications fetched", q.Paged("applications", out, total))
}

// Export: GET /api/admin/v1/merchants/outlet-applications/export
func (h *Applications) Export(w http.ResponseWriter, r *http.Request) error {
	_, p, err := h.query(r)
	if err != nil {
		return err
	}
	p.RowLimit, p.RowOffset = review.ExportLimit, 0
	rows, err := h.Kind.Reg.Store.Q.ListOutletApplications(r.Context(), p)
	if err != nil {
		return err
	}
	out := make([][]string, len(rows))
	for i, x := range rows {
		out[i] = []string{x.Name.String, x.LegalBusinessName, x.Kind, x.CountryName, x.CityName.String, x.FormatName.String, x.Status, review.Day(x.SubmittedAt),
			x.AssignedReviewerId.String, x.RiskLevel, review.Day(x.CreatedAt)}
	}
	return review.WriteCSV(w, "outlet-applications", h.Kind.Reg.now(), []string{"Outlet", "Merchant", "Kind", "Country", "City", "Format", "Status", "Submitted",
		"Assigned Reviewer Id", "Risk", "Created"}, out)
}
