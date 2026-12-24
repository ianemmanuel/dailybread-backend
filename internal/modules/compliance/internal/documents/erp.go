package documents

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/directory"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/notices"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/requirements"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The decisions (DocumentDecisionKind).
const (
	verified    = "VERIFIED"
	sentBack    = "SENT_BACK"
	invalidated = "INVALIDATED"
)

// Reasons a document is sent back or invalidated: a fixed list, so that they
// can be counted; the merchant reads the words, not the code.
var reasons = map[string]string{
	"ILLEGIBLE":         "The document cannot be read",
	"WRONG_DOCUMENT":    "This is not the document asked for",
	"EXPIRED":           "The document has expired",
	"NAME_MISMATCH":     "The name does not match the business",
	"INCOMPLETE":        "Pages or details are missing",
	"SUSPECTED_FORGERY": "The document could not be authenticated",
	"REVOKED_BY_ISSUER": "The issuer has revoked the document",
	"OTHER":             "Other",
}

var (
	errNotYours   = refuse(403, "NOT_ASSIGNED_REVIEWER", "Another admin has taken the compliance case for this document")
	errForbidden  = refuse(403, "FORBIDDEN", "You do not have permission to do this")
	errDeficient  = refuse(409, "NEW_VERSION_REQUIRED", "This version was sent back because it did not do. The merchant has to upload a new one before it can be approved.")
	errSuperseded = refuse(409, "DOCUMENT_SUPERSEDED", "A newer version of this document exists. Decide on that one.")
	errVersion    = refuse(409, "DOCUMENT_CHANGED", "This is not the version you reviewed. Reload and try again.")
	errNoVersion  = refuse(400, "MISSING_FIELDS", "version is required: the version you reviewed")
	errApproved   = refuse(409, "ALREADY_APPROVED", "This document is already approved")
	errSentBack   = refuse(409, "ALREADY_REJECTED", "This document was already sent back")
	errInvalid    = refuse(409, "ALREADY_INVALIDATED", "This document was already invalidated")
	errNotLive    = refuse(409, "NOT_VERIFIED", "Only a verified document can be invalidated. Send it back instead.")
	errVerified   = refuse(409, "DOCUMENT_VERIFIED", "This document is verified and in force. Invalidate it if it is no longer good.")
	errOver       = refuse(409, "DOCUMENT_EXPIRED", "This document has expired and cannot be approved. Send it back for a current one.")
	errNoExpiry   = refuse(409, "EXPIRY_MISSING", "This document must have an expiry date and has none. Send it back so that the merchant can state it.")
	errReason     = refuse(400, "REASON_REQUIRED", "A reason the merchant can act on is required")
	errReasonCode = refuse(400, "INVALID_REASON_CODE", "Unknown reason code")
	errRoute      = refuse(409, "DECIDED_ELSEWHERE", "An application's document is sent back, not invalidated")
)

type decisionBody struct {
	// Version is the version the reviewer was looking at.
	Version         int    `json:"version"`
	ReasonCode      string `json:"reasonCode"`
	RejectionReason string `json:"rejectionReason"`
	RevisionNotes   string `json:"revisionNotes"`
	InternalNote    string `json:"internalNote"`
}

// Validate implements httpx.Validator.
func (b *decisionBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	for _, f := range []struct {
		n string
		v *string
	}{{"rejectionReason", &b.RejectionReason}, {"revisionNotes", &b.RevisionNotes}, {"internalNote", &b.InternalNote}} {
		if *f.v = strings.TrimSpace(*f.v); len(*f.v) > 2000 {
			errs = append(errs, httpx.FieldError{Field: f.n, Message: "is too long"})
		}
	}
	return errs
}

// visible reads a document an admin may see: its merchant's country, or its
// application, is in their scope. A document that belongs to nobody is
// nobody's to see.
func (h *Handlers) visible(ctx context.Context, a ports.Admin, k store.Kind, id string) (store.Document, map[string]any, error) {
	d, err := k.Document(ctx, h.Store.Q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, nil, errDocument
	}
	if err != nil {
		return d, nil, err
	}
	switch {
	case d.OwnerID != "":
		country, meta := "", map[string]any{}
		if k == store.Outlet {
			o, err := h.State.Merchants.Outlet(ctx, h.Store.DB(), d.OwnerID)
			if errors.Is(err, ports.ErrOutletNotFound) {
				return d, nil, errDocument
			}
			if err != nil {
				return d, nil, err
			}
			country, meta["outletId"], meta["merchantId"] = o.Merchant.CountryID, o.ID, o.Merchant.ID
		} else {
			m, err := h.State.Merchants.Merchant(ctx, h.Store.DB(), d.OwnerID)
			if errors.Is(err, ports.ErrMerchantNotFound) {
				return d, nil, errDocument
			}
			if err != nil {
				return d, nil, err
			}
			country, meta["merchantId"] = m.CountryID, m.ID
		}
		if !a.Covers(country) {
			return d, nil, errDocument
		}
		return d, meta, nil
	case d.ApplicationID != "":
		app, err := h.Applications.Visible(ctx, h.Store.DB(), a.Actor, k, d.ApplicationID, false)
		if err != nil {
			var e *httpx.Error
			if errors.As(err, &e) && e.Status == 404 {
				return d, nil, errDocument
			}
			return d, nil, err
		}
		return d, map[string]any{"applicationId": app.ID, "merchantId": app.MerchantID}, nil
	}
	return d, nil, errDocument
}

// reads reports whether the admin may read documents as such: a live merchant's
// or outlet's files, and any document's hashes, history and internal notes.
// Reviewing an application is not enough for those.
func reads(a ports.Admin) bool {
	return a.Perms.Has(iam.PermMerchantsDocumentsView) || a.Perms.Has(iam.PermMerchantsDocumentsReview)
}

// SignedURL: GET …/signed-url: a short-lived link to the file, recorded before
// it is given.
func (h *Handlers) SignedURL(k store.Kind, pathKey string) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		a := ports.AdminOf(r)
		d, meta, err := h.visible(r.Context(), a, k, r.PathValue(pathKey))
		if err != nil {
			return err
		}
		// An application's reviewer opens its documents; a live merchant's or
		// outlet's need the documents keys.
		if d.OwnerID != "" && !reads(a) {
			return errForbidden
		}
		l, err := h.Files.Open(r.Context(), h.Store, a.By(), subject(d, meta), h.now())
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Signed URL generated", l)
	}
}

// Decide: POST …/approve | reject | invalidate.
//
//   - approve verifies a document waiting for review, never a version that was
//     sent back: that takes a new one. On a live merchant or outlet it
//     replaces the one in force in the same transaction, never before.
//   - reject sends a waiting document back. The one in force is untouched.
//   - invalidate ends a verified document at once, whatever its dates say.
func (h *Handlers) Decide(k store.Kind, pathKey, kind string) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var b decisionBody
		if err := httpx.DecodeValid(w, r, &b); err != nil {
			return err
		}
		if b.Version == 0 {
			return errNoVersion
		}
		words := b.RevisionNotes
		if words == "" {
			words = b.RejectionReason
		}
		if kind != verified {
			if b.ReasonCode == "" {
				b.ReasonCode = "OTHER"
			}
			label, ok := reasons[b.ReasonCode]
			if !ok {
				return errReasonCode
			}
			if b.ReasonCode == "OTHER" && len([]rune(words)) < 10 {
				return errReason
			}
			if b.ReasonCode != "OTHER" {
				b.RejectionReason = label
			} else if b.RejectionReason == "" {
				b.RejectionReason = words
			}
		} else {
			b.ReasonCode, b.RejectionReason, b.RevisionNotes, words = "", "", "", ""
		}
		ctx, a, id, now := r.Context(), ports.AdminOf(r), r.PathValue(pathKey), h.now()
		seen, _, err := h.visible(ctx, a, k, id)
		if err != nil {
			return err
		}
		err = h.Store.Write(ctx, func(tx *store.Tx) error {
			return h.decide(ctx, tx, a, k, seen, kind, b, words, now)
		})
		if err != nil {
			return stateErr(err)
		}
		d, err := k.Document(ctx, h.Store.Q, id)
		if err != nil {
			return err
		}
		msg := map[string]string{verified: "Document approved", sentBack: "Document sent back", invalidated: "Document invalidated"}[kind]
		return httpx.Success(w, 200, msg, view(&d))
	}
}

func (h *Handlers) decide(ctx context.Context, tx *store.Tx, a ports.Admin, k store.Kind, seen store.Document, kind string, b decisionBody, words string, now time.Time) error {
	live, submission, owner := seen.OwnerID != "", "", ""
	var zone *time.Location
	dated := false // its requirement asks for an expiry date
	if live {
		// Who holds only an application's review key decides nothing here.
		if !a.Perms.Has(iam.PermMerchantsDocumentsReview) {
			return errForbidden
		}
		if err := h.State.Lock(ctx, tx.Tx, k, seen.OwnerID); err != nil {
			return err
		}
		s, err := h.read(ctx, tx.Tx, k, seen.OwnerID, now)
		if err != nil {
			return err
		}
		zone, owner = s.Zone, s.OutletName
		if k == store.Merchant {
			owner = s.MerchantName
		}
		dated = slices.ContainsFunc(s.Items, func(i state.Item) bool {
			return i.Requirement.DocumentTypeID == seen.TypeID && i.Requirement.RequiresExpiry
		})
	} else {
		if kind == invalidated {
			return errRoute
		}
		app, err := h.Applications.Reviewing(ctx, tx.Tx, a.Actor, k, seen.ApplicationID)
		if err != nil {
			return err
		}
		submission = app.SubmissionID
		req, _, err := applications.AskedOf(ctx, tx.Q, app, seen.TypeID, now)
		if err != nil {
			return err
		}
		dated = req.RequiresExpiry
		if zone, err = h.State.Zone(ctx, tx.Tx, app.Facts.CountryID); err != nil {
			return err
		}
	}
	d, err := k.Lock(ctx, tx.Q, seen.ID)
	if err != nil {
		return err
	}
	switch {
	case d.SupersededAt != nil:
		return errSuperseded
	case d.Version != b.Version || d.OwnerID != seen.OwnerID:
		return errVersion
	}
	if live {
		if err := h.handled(ctx, tx, a, k, d); err != nil {
			return err
		}
	}
	to := ""
	switch kind {
	case verified:
		if d.Status == store.Approved {
			return errApproved
		}
		// Sending a document back always says this file will not do (reasons): a
		// question that needs no new file is asked by returning the application,
		// which leaves its documents as they are.
		if d.Status == store.Rejected {
			return errDeficient
		}
		if d.Status != store.Pending {
			return errVersion
		}
		if d.ExpiryDate != nil && !now.Before(rules.EndOfExpiry(*d.ExpiryDate, zone)) {
			return errOver
		}
		if dated && d.ExpiryDate == nil {
			return errNoExpiry
		}
		to = store.Approved
		if live {
			docs, err := k.Documents(ctx, tx.Q, d.OwnerID)
			if err != nil {
				return err
			}
			current, _ := store.Slots(docs)
			if old := current[d.TypeID]; old != nil {
				if err := k.Supersede(ctx, tx.Q, old.ID, d.ID, now); err != nil {
					return err
				}
				if err := tx.Audit(ctx, a.By(), "document.superseded", k.Entity(), old.ID,
					map[string]any{"before": map[string]any{"status": old.Status}, "after": map[string]any{"status": store.Superseded}},
					map[string]any{"supersededBy": d.ID, "version": old.Version}, now); err != nil {
					return err
				}
			}
		}
	case sentBack:
		if d.Status == store.Rejected {
			return errSentBack
		}
		if live && !d.Waiting() {
			return errVerified
		}
		if d.Status != store.Pending && d.Status != store.Approved {
			return errVersion
		}
		to = store.Rejected
	case invalidated:
		if d.Status == store.Invalidated {
			return errInvalid
		}
		if d.Waiting() {
			return errNotLive
		}
		to = store.Invalidated
	}
	if err := k.Decide(ctx, tx.Q, store.Decision{ID: d.ID, Version: d.Version, Was: d.Status, To: to, Reason: orNil(b.RejectionReason), Message: orNil(words), At: now}); err != nil {
		return err
	}
	// Without words of the reviewer's own, the reason speaks for itself.
	if words == "" {
		words = b.RejectionReason
	}
	p := sqlc.InsertDocumentDecisionParams{DocumentVersion: int32(d.Version), ContentSha256: store.TextPtr(d.SHA256), Kind: kind, PreviousStatus: d.Status, //nolint:gosec // a small count
		ReasonCode: store.Text(b.ReasonCode), Message: store.Text(words), InternalNote: store.Text(b.InternalNote), ReviewSubmissionID: store.Text(submission), AdminID: a.ID, Now: store.TS(now)}
	if k == store.Outlet {
		p.OutletDocumentID = store.Text(d.ID)
	} else {
		p.MerchantDocumentID = store.Text(d.ID)
	}
	did, err := tx.Q.InsertDocumentDecision(ctx, p)
	if err != nil {
		return err
	}
	verb := map[string]string{verified: "document.approved", sentBack: "document.sent_back", invalidated: "document.invalidated"}[kind]
	meta := map[string]any{"decisionId": did, "version": d.Version, "contentSha256": d.SHA256, "documentTypeId": d.TypeID}
	if b.ReasonCode != "" {
		meta["reasonCode"] = b.ReasonCode
	}
	if submission != "" {
		meta["submissionId"], meta["applicationId"] = submission, d.ApplicationID
	}
	if err := tx.Audit(ctx, a.By(), verb, k.Entity(), d.ID,
		map[string]any{"before": map[string]any{"status": d.Status}, "after": map[string]any{"status": to}}, meta, now); err != nil {
		return err
	}
	if err := tx.Enqueue(ctx, events.TopicDocumentChanged, d.ID, events.DocumentChanged{Kind: string(k), DocumentID: d.ID, Action: strings.TrimPrefix(verb, "document.")}); err != nil {
		return err
	}
	if !live {
		return nil // its applicant hears of the application's decision
	}
	s, err := h.State.Settle(ctx, tx, k, d.OwnerID, a.By(), now)
	if err != nil {
		return err
	}
	return notices.Send(ctx, tx, decided(s, d, kind, owner, words), now)
}

// handled refuses a document whose compliance case another admin has taken:
// one person sees an issue through.
func (h *Handlers) handled(ctx context.Context, tx *store.Tx, a ports.Admin, k store.Kind, d store.Document) error {
	merchantID, outletID := d.OwnerID, ""
	if k == store.Outlet {
		o, err := h.State.Merchants.Outlet(ctx, tx.Tx, d.OwnerID)
		if err != nil {
			return err
		}
		merchantID, outletID = o.Merchant.ID, o.ID
	}
	cs, err := tx.Q.UnresolvedCases(ctx, sqlc.UnresolvedCasesParams{MerchantID: merchantID, OutletID: store.Text(outletID)})
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.DocumentTypeId == d.TypeID && c.Status == "CLAIMED" && c.AssignedReviewerId.String != a.ID {
			return errNotYours
		}
	}
	return nil
}

// decided is what a decision tells the merchant.
func decided(s *state.State, d store.Document, kind, owner, words string) notices.Notice {
	n := notices.Notice{MerchantID: s.MerchantID, OutletID: s.OutletID, Path: "/settings/documents", Metadata: map[string]any{"documentTypeId": d.TypeID, "documentId": d.ID}}
	if s.Kind == store.Outlet {
		n.Path = "/outlets/" + s.OutletID
	}
	switch kind {
	case verified:
		n.Type, n.Title, n.Message = "DOCUMENT_APPROVED", d.TypeName+" is approved", d.TypeName+" for "+owner+" has been verified."
		if s.Kind == store.Outlet {
			n.Type = "OUTLET_DOCUMENT_APPROVED"
		}
	case sentBack:
		n.Type, n.Title, n.Message = "DOCUMENT_SENT_BACK", d.TypeName+" needs a change", d.TypeName+" for "+owner+" was sent back. Upload a new version."
		if s.Kind == store.Outlet {
			n.Type = "OUTLET_DOCUMENT_REJECTED"
		}
	default:
		n.Type, n.Title, n.Message = "DOCUMENT_INVALIDATED", d.TypeName+" is no longer accepted", d.TypeName+" for "+owner+" is no longer accepted. Upload a new one now."
	}
	if words != "" {
		n.Message += "\n\n" + words
	}
	return n
}

// ─── Reading ─────────────────────────────────────────────────────────────────

// Full is a document as an admin sees it.
type Full struct {
	View
	// Sealed: hashed and copied by us when it arrived. A file older than that is
	// hashed since hashedAt only.
	SHA256        *string     `json:"contentSha256"`
	SealedAt      *httpx.Time `json:"sealedAt"`
	HashedAt      *httpx.Time `json:"hashedAt"`
	InvalidatedAt *httpx.Time `json:"invalidatedAt"`
}

// full is d for an admin; the record of its file only for one who reads
// documents.
func full(d *store.Document, record bool) *Full {
	if d == nil {
		return nil
	}
	if !record {
		return &Full{View: *view(d), InvalidatedAt: tm(d.InvalidatedAt)}
	}
	return &Full{View: *view(d), SHA256: d.SHA256, SealedAt: tm(d.SealedAt), HashedAt: tm(d.HashedAt), InvalidatedAt: tm(d.InvalidatedAt)}
}

// Judged is one requirement of a live merchant or outlet, for the ERP.
type Judged struct {
	Row
	Issue            *string         `json:"issue"`
	Standing         string          `json:"standing"`
	EnforcementLevel string          `json:"enforcementAction"`
	GraceDays        int             `json:"gracePeriodDays"`
	InGrace          bool            `json:"inGracePeriod"`
	Protected        bool            `json:"protectedByReview"`
	WaiverID         *string         `json:"waiverId"`
	Current          *Full           `json:"currentDocument"`
	Pending          *Full           `json:"pendingDocument"`
	Rules            []rules.RuleRef `json:"rules"`
}

// StateView is a live merchant's or outlet's compliance, for the ERP.
type StateView struct {
	MerchantID   string          `json:"merchantId"`
	MerchantName string          `json:"merchantName"`
	OutletID     *string         `json:"outletId"`
	OutletName   *string         `json:"outletName"`
	Status       string          `json:"status"`
	Clearance    *string         `json:"clearanceStatus"`
	Requirements []Judged        `json:"requirements"`
	Inspection   *InspectionView `json:"inspection"`
	NextChange   *httpx.Time     `json:"nextChangeAt"`
	Capabilities map[string]bool `json:"capabilities"`
}

// InspectionView is an outlet's inspection standing.
type InspectionView struct {
	Policy     string      `json:"policy"`
	Valid      bool        `json:"valid"`
	Status     *string     `json:"status"`
	ValidUntil *httpx.Time `json:"validUntil"`
}

// Present is a state for the ERP; what the admin may do with it included.
func Present(s *state.State, a ports.Admin) StateView {
	out := StateView{MerchantID: s.MerchantID, MerchantName: s.MerchantName, OutletID: orNil(s.OutletID), OutletName: orNil(s.OutletName), Status: s.Status,
		NextChange: tm(s.NextChange), Requirements: make([]Judged, len(s.Items)), Capabilities: map[string]bool{
			"canView": a.Perms.Has(iam.PermMerchantsDocumentsView), "canReview": a.Perms.Has(iam.PermMerchantsDocumentsReview)}}
	if s.Kind == store.Outlet {
		c := s.Clearance()
		out.Clearance = &c
	}
	for i, it := range s.Items {
		r := row(it)
		out.Requirements[i] = Judged{Row: r, Issue: orNil(it.Issue), Standing: it.Standing, EnforcementLevel: it.Requirement.Action, GraceDays: it.Requirement.GraceDays,
			InGrace: it.InGrace, Protected: it.Protected, WaiverID: orNil(it.WaiverID), Current: full(it.Current, reads(a)), Pending: full(it.Pending, reads(a)), Rules: it.Requirement.Rules}
	}
	if s.Inspection != nil {
		out.Inspection = &InspectionView{Policy: s.Inspection.Policy, Valid: s.Inspection.Valid, Status: orNil(s.Inspection.Status), ValidUntil: tm(s.Inspection.ValidUntil)}
	}
	return out
}

// OfOutlet: GET /api/admin/v1/merchants/outlets/{outletId}/documents.
func (h *Handlers) OfOutlet(w http.ResponseWriter, r *http.Request) error {
	return h.of(w, r, store.Outlet, r.PathValue("outletId"), errOutlet)
}

// OfMerchant: GET /api/admin/v1/merchants/accounts/{id}/documents.
func (h *Handlers) OfMerchant(w http.ResponseWriter, r *http.Request) error {
	return h.of(w, r, store.Merchant, r.PathValue("id"), errMerchant)
}

func (h *Handlers) of(w http.ResponseWriter, r *http.Request, k store.Kind, id string, missing error) error {
	a := ports.AdminOf(r)
	s, err := h.read(r.Context(), h.Store.DB(), k, id, h.now())
	if err != nil {
		return err
	}
	if !a.Covers(s.CountryID) {
		return missing
	}
	return httpx.Success(w, 200, "Documents fetched", Present(s, a))
}

type decisionView struct {
	ID             string     `json:"id"`
	DocumentID     string     `json:"documentId"`
	Version        int        `json:"documentVersion"`
	SHA256         *string    `json:"contentSha256"`
	Kind           string     `json:"decision"`
	PreviousStatus string     `json:"previousStatus"`
	ReasonCode     *string    `json:"reasonCode"`
	Message        *string    `json:"message"`
	InternalNote   *string    `json:"internalNote"`
	DecidedBy      *string    `json:"decidedByName"`
	DecidedAt      httpx.Time `json:"decidedAt"`
}

// History: GET …/history: every version of the same document for the same
// owner or application, and every decision on them. It names reviewers and
// carries internal notes and hashes, so it is for who reads documents: the
// reviewer of an application sees its documents, not this.
func (h *Handlers) History(k store.Kind, pathKey string) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, a := r.Context(), ports.AdminOf(r)
		d, _, err := h.visible(ctx, a, k, r.PathValue(pathKey))
		if err != nil {
			return err
		}
		if !reads(a) {
			return errForbidden
		}
		app := d.ApplicationID
		if d.OwnerID != "" {
			app = "" // the owner's versions are all its own
		}
		ds, err := k.Versions(ctx, h.Store.Q, d.TypeID, d.OwnerID, app)
		if err != nil {
			return err
		}
		ids, versions := make([]string, len(ds)), make([]*Full, len(ds))
		for i := range ds {
			ids[i], versions[i] = ds[i].ID, full(&ds[i], true)
		}
		rows, err := k.Decisions(ctx, h.Store.Q, ids)
		if err != nil {
			return err
		}
		admins := make([]string, len(rows))
		for i, x := range rows {
			admins[i] = x.DecidedByAdminId
		}
		names, err := h.Admins.AdminNames(ctx, admins)
		if err != nil {
			return err
		}
		out := make([]decisionView, len(rows))
		for i, x := range rows {
			out[i] = decisionView{ID: x.ID, DocumentID: x.DocumentId.String, Version: int(x.DocumentVersion), SHA256: store.Ptr(x.ContentSha256), Kind: x.Kind,
				PreviousStatus: x.PreviousStatus, ReasonCode: store.Ptr(x.ReasonCode), Message: store.Ptr(x.Message), InternalNote: store.Ptr(x.InternalNote),
				DecidedBy: orNil(names[x.DecidedByAdminId]), DecidedAt: httpx.Time(x.DecidedAt.Time)}
		}
		return httpx.Success(w, 200, "Document history fetched", map[string]any{"versions": versions, "decisions": out})
	}
}

// Queue: GET /api/admin/v1/merchants/documents: the documents of merchants and
// outlets, those waiting for review first and the longest waiting at the top.
func (h *Handlers) Queue(w http.ResponseWriter, r *http.Request) error {
	a, q := ports.AdminOf(r), r.URL.Query()
	page, size := requirements.Paging(r, 20)
	status := q.Get("status")
	if status == "" {
		status = store.Pending
	}
	if status == "ALL" {
		status = ""
	} else if !slices.Contains([]string{store.Pending, store.Approved, store.Rejected, store.Expired, store.Invalidated}, status) {
		return refuse(400, "INVALID_STATUS", "Unknown status")
	}
	ctx, db, st, about, merchant := r.Context(), h.Store.DB(), store.Text(status), store.Text(q.Get("subject")), store.Text(q.Get("merchantId"))
	merchants, err := h.Store.Q.QueuedMerchants(ctx, sqlc.QueuedMerchantsParams{Status: st, MerchantID: merchant})
	if err != nil {
		return err
	}
	outlets, err := h.Store.Q.QueuedOutlets(ctx, st)
	if err != nil {
		return err
	}
	book, err := directory.Open(ctx, db, h.State.Merchants, h.State.Countries, ports.Lookup{MerchantIDs: merchants, OutletIDs: outlets,
		CountryIDs: directory.Within(a.Countries(), q.Get("countryId")), MerchantID: merchant.String, Live: true})
	if err != nil {
		return err
	}
	c := book.Columns()
	p := sqlc.CountDocumentQueueParams{Status: st, Subject: about, Search: store.Text(strings.TrimSpace(q.Get("search"))),
		MerchantIds: c.MerchantIDs, MerchantNames: c.MerchantNames, OutletIds: c.OutletIDs, OutletNames: c.OutletNames, OutletMerchantNames: c.OutletMerchantNames}
	total, err := h.Store.Q.CountDocumentQueue(ctx, p)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.DocumentQueue(ctx, sqlc.DocumentQueueParams{Status: p.Status, Subject: p.Subject, Search: p.Search,
		MerchantIds: p.MerchantIds, MerchantNames: p.MerchantNames, OutletIds: p.OutletIds, OutletNames: p.OutletNames, OutletMerchantNames: p.OutletMerchantNames,
		RowLimit: int32(size), RowOffset: int32((page - 1) * size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(rows))
	for i, x := range rows {
		var outlet any
		m := book.Merchants[x.OwnerId]
		if x.Subject == string(store.Outlet) {
			o := book.Outlets[x.OwnerId]
			m, outlet = o.Merchant, map[string]any{"id": o.ID, "name": o.Name}
		}
		out[i] = map[string]any{"subject": x.Subject, "id": x.ID, "documentType": map[string]any{"id": x.DocumentTypeId, "name": x.DocumentTypeName},
			"merchant": map[string]any{"id": m.ID, "legalBusinessName": m.Name}, "country": map[string]any{"id": m.CountryID, "name": book.Countries[m.CountryID]},
			"outlet": outlet, "documentName": store.Ptr(x.DocumentName), "status": x.Status, "expiryDate": tm(store.Time(x.ExpiryDate)), "uploadedAt": httpx.Time(x.UploadedAt.Time),
			"version": x.Version, "isRenewal": x.Renewal}
	}
	return httpx.Success(w, 200, "Documents fetched", map[string]any{"documents": out, "total": total, "page": page, "pageSize": size,
		"totalPages": max(1, (int(total)+size-1)/size), "canReview": a.Perms.Has(iam.PermMerchantsDocumentsReview)})
}
