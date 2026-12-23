package documents

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/evidence"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the merchant app's and the ERP's document routes.
type Handlers struct {
	Store        *store.Store
	State        *state.Service
	Files        *evidence.Files
	Applications ports.Applications
	Admins       ports.Admins
	Now          func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errDocument    = refuse(404, "DOCUMENT_NOT_FOUND", "Document not found")
	errTypeInvalid = refuse(400, "DOCUMENT_TYPE_INVALID", "This document is not asked for here")
	errExpiry      = refuse(400, "EXPIRY_REQUIRED", "This document needs its expiry date")
	errExpired     = refuse(400, "DOCUMENT_EXPIRED", "This document has already expired. Upload a current one.")
	errNotEditable = refuse(403, "APPLICATION_NOT_EDITABLE", "This application cannot be edited at its current stage")
	errCity        = refuse(409, "CITY_REQUIRED", "Set the outlet's location first: the documents depend on its city")
	errOutlet      = refuse(404, "NOT_FOUND", "Outlet not found")
	errMerchant    = refuse(404, "NOT_FOUND", "Merchant not found")
	errApplication = refuse(404, "NOT_FOUND", "Application not found")
	errClosed      = refuse(409, "OUTLET_DECOMMISSIONED", "This outlet is closed")
	errStale       = refuse(409, "DOCUMENT_CHANGED", "This document changed in the meantime. Reload and try again.")
)

func stateErr(err error) error {
	switch {
	case errors.Is(err, state.ErrOutletNotFound):
		return errOutlet
	case errors.Is(err, state.ErrMerchantNotFound):
		return errMerchant
	case errors.Is(err, store.ErrStale):
		return errStale
	}
	return err
}

// owner is who a merchant-app request's documents are for: a live merchant or
// outlet, or an application.
type owner struct {
	kind store.Kind
	id   string             // the merchant or outlet; "" for an application
	app  *ports.Application // an application
	who  store.Actor
}

func (o owner) path() string {
	k := "merchants"
	if o.kind == store.Outlet {
		k = "outlets"
	}
	if o.app != nil {
		return evidence.Owner(strings.TrimSuffix(k, "s")+"-applications", o.app.ID)
	}
	return evidence.Owner(k, o.id)
}

func (o owner) meta() map[string]any {
	if o.app != nil {
		return map[string]any{"applicationId": o.app.ID}
	}
	if o.kind == store.Outlet {
		return map[string]any{"outletId": o.id}
	}
	return map[string]any{"merchantId": o.id}
}

// Target finds a request's owner. With lock it runs in tx and holds the
// owner's row, so everything it checked stays true until the commit.
type Target func(ctx context.Context, h *Handlers, r *http.Request, db store.DB, lock bool) (owner, error)

func userOf(r *http.Request) string {
	a, _ := iam.ActorFrom(r.Context())
	return a.ID
}

// OwnMerchant is the acting merchant's own documents.
func OwnMerchant(ctx context.Context, _ *Handlers, r *http.Request, db store.DB, lock bool) (owner, error) {
	m, err := iam.ActingMerchant(r)
	if err != nil {
		return owner{}, err
	}
	if lock {
		if err := state.LockMerchant(ctx, sqlc.New(db), m.MerchantID); err != nil {
			return owner{}, stateErr(err)
		}
	}
	return owner{kind: store.Merchant, id: m.MerchantID, who: store.MerchantUser(userOf(r))}, nil
}

// OwnOutlet is the outlet in the path, one of the acting merchant's that the
// member's scope covers (404 otherwise).
func OwnOutlet(ctx context.Context, _ *Handlers, r *http.Request, db store.DB, lock bool) (owner, error) {
	m, err := iam.ActingMerchant(r)
	if err != nil {
		return owner{}, err
	}
	id := r.PathValue("id")
	if !m.Outlets.Covers(id) {
		return owner{}, errOutlet
	}
	q := sqlc.New(db)
	if lock {
		if err := state.LockOutlet(ctx, q, id); err != nil {
			return owner{}, stateErr(err)
		}
	}
	o, err := q.OutletSubject(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && o.MerchantId != m.MerchantID {
		return owner{}, errOutlet
	}
	return owner{kind: store.Outlet, id: id, who: store.MerchantUser(userOf(r))}, err
}

// OwnApplication is the login's merchant application.
func OwnApplication(ctx context.Context, h *Handlers, r *http.Request, db store.DB, lock bool) (owner, error) {
	a, err := h.Applications.Applicant(ctx, db, userOf(r), lock)
	return owner{kind: store.Merchant, app: &a, who: store.MerchantUser(userOf(r))}, err
}

// OwnOutletApplication is an outlet application of the acting merchant.
func OwnOutletApplication(ctx context.Context, h *Handlers, r *http.Request, db store.DB, lock bool) (owner, error) {
	m, err := iam.ActingMerchant(r)
	if err != nil {
		return owner{}, err
	}
	a, err := h.Applications.OutletApplication(ctx, db, m.MerchantID, r.PathValue("applicationId"), lock)
	if err == nil && a.OutletID != "" && !m.Outlets.Covers(a.OutletID) {
		err = errApplication // a reassessment of an outlet that is not in their scope
	}
	return owner{kind: store.Outlet, app: &a, who: store.MerchantUser(userOf(r))}, err
}

// asks returns the terms of one document type for the owner, refusing one it
// is not asked for, and an owner that takes no documents now.
func (h *Handlers) asks(ctx context.Context, db store.DB, o owner, typeID string, now time.Time) (rules.Requirement, *time.Location, error) {
	var rs []rules.Requirement
	zone := time.UTC
	if o.app != nil {
		if !o.app.Editable() {
			return rules.Requirement{}, zone, errNotEditable
		}
		if o.kind == store.Outlet && o.app.Facts.CityID == "" {
			return rules.Requirement{}, zone, errCity
		}
		as, err := applications.For(ctx, db, *o.app, now)
		if err != nil {
			return rules.Requirement{}, zone, err
		}
		for _, a := range as {
			rs = append(rs, a.Requirement)
		}
		c, err := sqlc.New(db).CountryName(ctx, o.app.Facts.CountryID)
		if err != nil {
			return rules.Requirement{}, zone, err
		}
		if l, err := time.LoadLocation(c.Zone); err == nil {
			zone = l
		}
	} else {
		s, err := h.read(ctx, db, o.kind, o.id, now)
		if err != nil {
			return rules.Requirement{}, zone, err
		}
		if s.Lifecycle == "DECOMMISSIONED" {
			return rules.Requirement{}, zone, errClosed
		}
		zone = s.Zone
		for _, i := range s.Items {
			rs = append(rs, i.Requirement)
		}
		for _, c := range s.Coming { // after what is asked now: one not asked yet can be sent ahead
			rs = append(rs, c.Is)
		}
	}
	for _, r := range rs {
		if r.DocumentTypeID == typeID {
			return r, zone, nil
		}
	}
	return rules.Requirement{}, zone, errTypeInvalid
}

func (h *Handlers) read(ctx context.Context, db store.DB, k store.Kind, id string, now time.Time) (*state.State, error) {
	if k == store.Outlet {
		s, err := h.State.Outlet(ctx, db, id, now)
		return s, stateErr(err)
	}
	s, err := h.State.Merchant(ctx, db, id, now)
	return s, stateErr(err)
}

type presignBody struct {
	DocumentTypeID string `json:"documentTypeId"`
	FileType       string `json:"fileType"`
	MimeType       string `json:"mimeType"`
	FileName       string `json:"fileName"`
	// FileSize is the file's size in bytes: the upload address takes that many.
	FileSize int64 `json:"fileSize"`
}

// Presign: POST …/presign: where to put one file. Nothing exists yet.
func (h *Handlers) Presign(t Target) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var b presignBody
		if err := httpx.Decode(w, r, &b); err != nil {
			return err
		}
		if b.FileType == "" {
			b.FileType = b.MimeType
		}
		o, err := t(r.Context(), h, r, h.Store.DB(), false)
		if err != nil {
			return err
		}
		if _, _, err := h.asks(r.Context(), h.Store.DB(), o, b.DocumentTypeID, h.now()); err != nil {
			return err
		}
		u, err := h.Files.Begin(r.Context(), o.path(), b.FileType, b.FileSize, evidence.DocumentTypes)
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Upload URL generated", u)
	}
}

type registerBody struct {
	DocumentTypeID string  `json:"documentTypeId"`
	UploadID       string  `json:"uploadId"`
	DocumentName   *string `json:"documentName"`
	DocumentNumber *string `json:"documentNumber"`
	IssueDate      *string `json:"issueDate"`
	ExpiryDate     *string `json:"expiryDate"`

	issue, expiry *time.Time
}

// day reads a calendar date, as "2026-05-01" or an ISO instant of it, as the
// UTC midnight dates are stored at.
func day(s *string) (*time.Time, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, true
	}
	v := strings.TrimSpace(*s)
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		if t, err = time.Parse(time.RFC3339, v); err != nil {
			return nil, false
		}
		y, m, d := t.UTC().Date()
		t = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return &t, t.Year() >= 1900 && t.Year() <= 2200
}

// Validate implements httpx.Validator.
func (b *registerBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	bad := func(f, m string) { errs = append(errs, httpx.FieldError{Field: f, Message: m}) }
	if b.DocumentTypeID == "" {
		bad("documentTypeId", "is required")
	}
	if b.UploadID == "" {
		bad("uploadId", "is required")
	}
	for _, f := range []struct {
		n   string
		v   *string
		max int
	}{{"documentName", b.DocumentName, 255}, {"documentNumber", b.DocumentNumber, 100}} {
		if f.v == nil {
			continue
		}
		if *f.v = strings.TrimSpace(*f.v); len([]rune(*f.v)) > f.max {
			bad(f.n, "is too long")
		}
	}
	var ok bool
	if b.issue, ok = day(b.IssueDate); !ok {
		bad("issueDate", "must be a date")
	}
	if b.expiry, ok = day(b.ExpiryDate); !ok {
		bad("expiryDate", "must be a date")
	}
	if b.issue != nil && b.expiry != nil && b.expiry.Before(*b.issue) {
		bad("expiryDate", "must be after the issue date")
	}
	return errs
}

// dated checks the dates against the terms: a document that needs an expiry
// has one, and is not over.
func (b *registerBody) dated(r rules.Requirement, now time.Time, zone *time.Location) error {
	if r.RequiresExpiry && b.expiry == nil {
		return errExpiry
	}
	if b.expiry != nil && rules.DaysUntil(*b.expiry, now, zone) < 0 {
		return errExpired
	}
	if b.issue != nil && rules.DaysUntil(*b.issue, now, zone) > 0 {
		return httpx.Validation(httpx.FieldError{Field: "issueDate", Message: "cannot be in the future"})
	}
	return nil
}

// Register: POST …/upsert: the uploaded file becomes a document waiting for
// review. On a live merchant or outlet it replaces only an earlier one still
// waiting; the verified one stays in force until this one is verified.
func (h *Handlers) Register(t Target) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var b registerBody
		if err := httpx.DecodeValid(w, r, &b); err != nil {
			return err
		}
		ctx, now := r.Context(), h.now()
		o, err := t(ctx, h, r, h.Store.DB(), false)
		if err != nil {
			return err
		}
		check := func(db store.DB, o owner) error {
			req, zone, err := h.asks(ctx, db, o, b.DocumentTypeID, now)
			if err != nil {
				return err
			}
			return b.dated(req, now, zone)
		}
		if err := check(h.Store.DB(), o); err != nil {
			return err // before any file is moved
		}
		sealed, err := h.Files.Seal(ctx, o.path(), b.UploadID, evidence.DocumentTypes)
		if err != nil {
			return err
		}
		var id, dropped string
		replaced := false
		err = h.Store.Write(ctx, func(tx *store.Tx) error {
			o, err := t(ctx, h, r, tx.Tx, true)
			if err != nil {
				return err
			}
			if err := check(tx.Tx, o); err != nil {
				return err
			}
			id, dropped, replaced, err = h.record(ctx, tx, o, b, sealed, now)
			return err
		})
		if err != nil {
			err = stateErr(evidence.Taken(err))
			h.Files.Drop(ctx, sealed, err)
			return err
		}
		h.Files.Keep(ctx, sealed)
		if dropped != "" {
			h.Files.Discard(ctx, dropped)
		}
		d, err := o.kind.Document(ctx, h.Store.Q, id)
		if err != nil {
			return err
		}
		out := map[string]any{"document": view(&d), "replaced": replaced}
		for k, v := range map[string]any{"id": d.ID, "documentTypeId": d.TypeID, "status": d.Status, "version": d.Version} {
			out[k] = v
		}
		if o.app != nil {
			as, err := applications.For(ctx, h.Store.DB(), *o.app, now)
			if err != nil {
				return err
			}
			out["progress"] = progress(as)
		}
		return httpx.Success(w, 200, "Document uploaded", out)
	}
}

// record writes the new version in the owner's transaction. dropped is the
// file of a draft's document that was overwritten.
func (h *Handlers) record(ctx context.Context, tx *store.Tx, o owner, b registerBody, f *evidence.Sealed, now time.Time) (id, dropped string, replaced bool, err error) {
	k, appID := o.kind, ""
	var live []store.Document
	if o.app != nil {
		appID = o.app.ID
		live, err = k.ApplicationDocuments(ctx, tx.Q, appID)
	} else {
		live, err = k.Documents(ctx, tx.Q, o.id)
	}
	if err != nil {
		return "", "", false, err
	}
	all, err := k.Versions(ctx, tx.Q, b.DocumentTypeID, o.id, appID)
	if err != nil {
		return "", "", false, err
	}
	version := store.NextVersion(all)
	var old *store.Document
	for i := range live {
		// An application has one document per type; a live owner's verified one
		// is not touched here.
		if d := &live[i]; d.TypeID == b.DocumentTypeID && (o.app != nil || d.Waiting()) {
			old = d
		}
	}
	if old != nil {
		replaced = true
		if old, err = locked(ctx, tx, k, old.ID); err != nil {
			return "", "", false, err
		}
		if o.app != nil && !o.app.Submitted {
			dropped = old.StorageKey
			err = k.DeleteDraft(ctx, tx.Q, old.ID)
		} else {
			err = k.Supersede(ctx, tx.Q, old.ID, "", now)
		}
		if err != nil {
			return "", "", false, err
		}
	}
	id, err = k.Insert(ctx, tx.Q, store.NewDocument{OwnerID: o.id, ApplicationID: appID, TypeID: b.DocumentTypeID, MerchantUserID: o.who.MerchantUserID,
		Number: b.DocumentNumber, Name: b.DocumentName, StorageKey: f.Key, MimeType: f.MimeType, SHA256: f.SHA256, ETag: f.ETag, UploadID: f.UploadID, Size: f.Size,
		Version: version, IssueDate: b.issue, ExpiryDate: b.expiry, At: now})
	if err != nil {
		return "", "", false, err
	}
	meta := o.meta()
	meta["documentTypeId"], meta["version"], meta["contentSha256"], meta["fileSize"], meta["mimeType"] = b.DocumentTypeID, version, f.SHA256, f.Size, f.MimeType
	if old != nil {
		meta["replacedDocumentId"] = old.ID
		if dropped == "" {
			if err := k.Name(ctx, tx.Q, old.ID, id, now); err != nil {
				return "", "", false, err
			}
		}
	}
	if err := tx.Audit(ctx, o.who, "document.submitted", k.Entity(), id, nil, meta, now); err != nil {
		return "", "", false, err
	}
	if err := tx.Enqueue(ctx, events.TopicDocumentChanged, id, events.DocumentChanged{Kind: string(k), DocumentID: id, Action: "submitted"}); err != nil {
		return "", "", false, err
	}
	if o.app == nil {
		if _, err := h.State.Settle(ctx, tx, k, o.id, o.who, now); err != nil {
			return "", "", false, err
		}
	}
	return id, dropped, replaced, nil
}

func locked(ctx context.Context, tx *store.Tx, k store.Kind, id string) (*store.Document, error) {
	d, err := k.Lock(ctx, tx.Q, id)
	if err != nil {
		return nil, err
	}
	if d.SupersededAt != nil {
		return nil, errStale
	}
	return &d, nil
}

// mine reads one of the owner's documents: its application's, or its own. A
// reassessment also reads its outlet's.
func (h *Handlers) mine(ctx context.Context, q *sqlc.Queries, o owner, id string) (store.Document, error) {
	d, err := o.kind.Document(ctx, q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errDocument
	}
	if err != nil {
		return d, err
	}
	ok := o.app == nil && d.OwnerID == o.id
	if o.app != nil {
		ok = d.ApplicationID == o.app.ID || o.app.OutletID != "" && d.OwnerID == o.app.OutletID
	}
	if !ok {
		return d, errDocument
	}
	return d, nil
}

func subject(d store.Document, meta map[string]any) evidence.Subject {
	m := map[string]any{"documentTypeId": d.TypeID}
	for k, v := range meta {
		m[k] = v
	}
	return evidence.Subject{Entity: d.Kind.Entity(), ID: d.ID, Key: d.StorageKey, MimeType: d.MimeType, Version: d.Version, SHA256: d.SHA256, Owner: m}
}

// Preview: GET …/{documentId}/preview: a short-lived link to one's own file.
func (h *Handlers) Preview(t Target, pathKey string) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		o, err := t(r.Context(), h, r, h.Store.DB(), false)
		if err != nil {
			return err
		}
		d, err := h.mine(r.Context(), h.Store.Q, o, r.PathValue(pathKey))
		if err != nil {
			return err
		}
		l, err := h.Files.Open(r.Context(), h.Store, o.who, subject(d, o.meta()), h.now())
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Preview URL generated", l)
	}
}

// Remove: DELETE …/{documentId}: takes an application's document back while the
// application can be edited. One no reviewer was ever sent is deleted; any
// other is withdrawn, and its record and file stay.
func (h *Handlers) Remove(t Target, pathKey string) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, now, id, dropped := r.Context(), h.now(), r.PathValue(pathKey), ""
		var app ports.Application
		err := h.Store.Write(ctx, func(tx *store.Tx) error {
			o, err := t(ctx, h, r, tx.Tx, true)
			if err != nil {
				return err
			}
			app = *o.app
			if !app.Editable() {
				return errNotEditable
			}
			d, err := h.mine(ctx, tx.Q, o, id)
			if err != nil {
				return err
			}
			if d.ApplicationID != app.ID || d.SupersededAt != nil {
				return errDocument
			}
			if _, err := locked(ctx, tx, o.kind, id); err != nil {
				return err
			}
			verb := "document.withdrawn"
			if app.Submitted {
				err = o.kind.Withdraw(ctx, tx.Q, id, now)
			} else {
				verb, dropped = "document.deleted", d.StorageKey
				err = o.kind.DeleteDraft(ctx, tx.Q, id)
			}
			if err != nil {
				return err
			}
			meta := o.meta()
			meta["documentTypeId"], meta["version"], meta["contentSha256"] = d.TypeID, d.Version, d.SHA256
			if err := tx.Audit(ctx, o.who, verb, o.kind.Entity(), id, nil, meta, now); err != nil {
				return err
			}
			return tx.Enqueue(ctx, events.TopicDocumentChanged, id, events.DocumentChanged{Kind: string(o.kind), DocumentID: id, Action: strings.TrimPrefix(verb, "document.")})
		})
		if err != nil {
			return stateErr(err)
		}
		if dropped != "" {
			h.Files.Discard(ctx, dropped)
		}
		as, err := applications.For(ctx, h.Store.DB(), app, now)
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Document removed", map[string]any{"progress": progress(as)})
	}
}

// Requirements: GET /api/merchant/v1/documents/requirements.
func (h *Handlers) Requirements(w http.ResponseWriter, r *http.Request) error {
	o, err := OwnApplication(r.Context(), h, r, h.Store.DB(), false)
	if err != nil {
		return err
	}
	as, err := applications.For(r.Context(), h.Store.DB(), *o.app, h.now())
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Requirements fetched", map[string]any{
		"application": map[string]any{"id": o.app.ID, "status": o.app.Status}, "requirements": asked(as), "progress": progress(as)})
}

// Status: GET …/status: every requirement of a live merchant or outlet, and
// where it stands.
func (h *Handlers) Status(t Target) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		o, err := t(r.Context(), h, r, h.Store.DB(), false)
		if err != nil {
			return err
		}
		s, err := h.read(r.Context(), h.Store.DB(), o.kind, o.id, h.now())
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Document status fetched", rows(s))
	}
}

// Versions: GET …/types/{documentTypeId}/versions: what was submitted for one
// document over time, newest first.
func (h *Handlers) Versions(t Target) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		o, err := t(r.Context(), h, r, h.Store.DB(), false)
		if err != nil {
			return err
		}
		ds, err := o.kind.Versions(r.Context(), h.Store.Q, r.PathValue("documentTypeId"), o.id, "")
		if err != nil {
			return err
		}
		out := make([]*View, len(ds))
		for i := range ds {
			out[i] = view(&ds[i])
		}
		return httpx.Success(w, 200, "Versions fetched", out)
	}
}
