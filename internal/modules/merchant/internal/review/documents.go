package review

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Document is an application's current document of one type (Compliance's row).
type Document struct {
	ID              string      `json:"id"`
	DocumentTypeID  string      `json:"documentTypeId"`
	DocumentNumber  *string     `json:"documentNumber"`
	DocumentName    *string     `json:"documentName"`
	FileSize        int         `json:"fileSize"`
	MimeType        *string     `json:"mimeType"`
	Status          string      `json:"status"`
	IssueDate       *httpx.Time `json:"issueDate"`
	ExpiryDate      *httpx.Time `json:"expiryDate"`
	CreatedAt       httpx.Time  `json:"createdAt"`
	ReviewedAt      *httpx.Time `json:"reviewedAt"`
	RejectionReason *string     `json:"rejectionReason"`
	RevisionNotes   *string     `json:"revisionNotes"`
	Version         int         `json:"version"`
	// ContentSHA256 is the sealed file's hash; nil for one stored before files
	// were sealed.
	ContentSHA256 *string `json:"contentSha256"`
}

// Requirement is one document type an application is asked for, as
// Compliance answers it.
type Requirement struct {
	DocumentTypeID string  `json:"documentTypeId"`
	Name           string  `json:"name"`
	Description    *string `json:"description"`
	Instructions   *string `json:"instructions"`
	RequiresExpiry bool    `json:"requiresExpiry"`
	Required       bool    `json:"isRequired"`
	// LegallyMandatory: the law asks for it, so nobody can approve over it.
	LegallyMandatory bool      `json:"legallyMandatory"`
	Overridable      bool      `json:"-"`
	Standing         string    `json:"standing"`
	Uploaded         bool      `json:"uploaded"`
	Document         *Document `json:"uploadedDocument"`
}

// The kinds of application.
const (
	KindMerchant = "MERCHANT"
	KindOutlet   = "OUTLET"
)

// Subject is an application as Compliance is told about it: what its
// requirements depend on, and where it is.
type Subject struct {
	Kind, ID, Name, Status string
	// MerchantID is an outlet application's merchant; OutletID the outlet a
	// reassessment is about.
	MerchantID, OutletID                        string
	CountryID, CityID, MerchantTypeID, FormatID string
	// Submitted: it has been sent for review; SubmissionID is the latest one.
	// Only what Compliance asks for carries them.
	Submitted    bool
	SubmissionID string
}

// Documents is Compliance's answer about application documents. Every call
// runs in the caller's transaction.
type Documents interface {
	// For is what an application needs and where each document stands: once
	// submitted, by the requirements frozen then.
	For(ctx context.Context, db store.DB, s Subject, now time.Time) ([]Requirement, error)
	// Freeze fixes the requirements a submission is judged by and names the
	// set. A resubmission keeps its set.
	Freeze(ctx context.Context, tx store.PgTx, s Subject, merchantUserID string, now time.Time) (string, []Requirement, error)
	// Attach gives an approved application's documents to its new owner, and
	// decides the owner's compliance.
	Attach(ctx context.Context, tx store.PgTx, s Subject, ownerID, adminID string, now time.Time) error
	// DiscardDraft deletes a never-submitted merchant application's documents
	// and returns the files to delete after the commit.
	DiscardDraft(ctx context.Context, db store.DB, applicationID string) ([]string, error)
	// TypeInCountry reports whether a document type is one of the country's;
	// TypeNames names them.
	TypeInCountry(ctx context.Context, db store.DB, documentTypeID, countryID string) (bool, error)
	TypeNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
	// Counts is how many documents each application holds.
	Counts(ctx context.Context, db store.DB, applicationIDs []string) (map[string]int, error)
}

// Ready lists the required documents that are not there to be reviewed: never
// uploaded, rejected, or expired. The applicant must fix them before sending.
func Ready(rs []Requirement) []httpx.FieldError {
	var out []httpx.FieldError
	for _, r := range rs {
		if r.Required && r.Standing != "APPROVED" && r.Standing != "PENDING_REVIEW" {
			out = append(out, httpx.FieldError{Field: r.DocumentTypeID, Message: r.Name})
		}
	}
	return out
}

// DocumentFindings are the required documents not approved. Only a
// requirement Compliance does not call critical can be overridden.
func DocumentFindings(rs []Requirement) []Finding {
	var out []Finding
	for _, r := range rs {
		if r.Required && r.Standing != "APPROVED" {
			out = append(out, Finding{Code: "DOCUMENT_" + r.DocumentTypeID, Refuse: "DOCUMENTS_NOT_APPROVED",
				Message: "Required document not approved: " + r.Name, Overridable: r.Overridable})
		}
	}
	return out
}

// Progress is the applicant's upload progress (Express getUploadProgress).
func Progress(rs []Requirement) map[string]any {
	total, done, all := 0, 0, 0
	for _, r := range rs {
		if r.Uploaded {
			all++
		}
		if r.Required {
			total++
			if r.Uploaded {
				done++
			}
		}
	}
	pct := 100
	if total > 0 {
		pct = (done*100 + total/2) / total
	}
	return map[string]any{"requiredTotal": total, "uploadedRequired": done, "uploadedTotal": all, "isComplete": done == total, "percentage": pct}
}

// Submission is what a submission freezes.
type Submission struct {
	MerchantUserID string
	Snapshot       any
	Documents      []Requirement
	Matches        []Match
	// Risk are the codes that make the case high-risk beside the matches.
	Risk         []string
	TermsVersion string
	// RequirementSetID is the frozen requirements it is judged by.
	RequirementSetID string
}

// RiskCodes are the matches' kinds, each once.
func RiskCodes(ms []Match) []string {
	var out []string
	for _, m := range ms {
		if !slices.Contains(out, m.Kind) {
			out = append(out, m.Kind)
		}
	}
	return out
}

// Record writes a submission on its case: the immutable copy of what was
// submitted, and what it has in common with refused or closed businesses.
func Record(ctx context.Context, tx *store.Tx, c sqlc.ReviewCase, s Submission, now time.Time) (int32, error) {
	snapshot, err := json.Marshal(s.Snapshot)
	if err != nil {
		return 0, err
	}
	docs := []map[string]any{}
	for _, r := range s.Documents {
		if d := r.Document; d != nil {
			docs = append(docs, map[string]any{"documentTypeId": r.DocumentTypeID, "name": r.Name, "isRequired": r.Required,
				"documentId": d.ID, "documentNumber": d.DocumentNumber, "contentSha256": d.ContentSHA256, "documentName": d.DocumentName,
				"mimeType": d.MimeType, "status": d.Status, "issueDate": d.IssueDate, "expiryDate": d.ExpiryDate, "version": d.Version})
		}
	}
	documents, err := json.Marshal(docs)
	if err != nil {
		return 0, err
	}
	if s.Matches == nil {
		s.Matches = []Match{}
	}
	matches, err := json.Marshal(s.Matches)
	if err != nil {
		return 0, err
	}
	row, err := tx.Q.InsertReviewSubmission(ctx, sqlc.InsertReviewSubmissionParams{CaseID: c.ID, Now: store.TS(now),
		MerchantUserID: store.Text(s.MerchantUserID), Snapshot: snapshot, Documents: documents, RiskMatches: matches, TermsVersion: store.Text(s.TermsVersion),
		RequirementSetID: store.Text(s.RequirementSetID)})
	if err != nil {
		return 0, err
	}
	reasons := slices.Clone(c.RiskReasons)
	for _, code := range append(RiskCodes(s.Matches), s.Risk...) {
		if !slices.Contains(reasons, code) {
			reasons = append(reasons, code)
		}
	}
	if len(reasons) > len(c.RiskReasons) {
		if err := tx.Q.SetCaseRisk(ctx, sqlc.SetCaseRiskParams{ID: c.ID, Reasons: reasons, Now: store.TS(now)}); err != nil {
			return 0, err
		}
	}
	return row.Round, nil
}

// TimelineEntry is one step of an application as its applicant sees it: no
// reviewer, no internal note, no risk.
type TimelineEntry struct {
	Event   string     `json:"event"`
	At      httpx.Time `json:"at"`
	Message *string    `json:"message"`
	Items   []ItemView `json:"items"`
}

// Timeline is an application's history for its applicant, oldest first.
func Timeline(ctx context.Context, st *store.Store, docs Documents, caseID string) ([]TimelineEntry, error) {
	q := st.Q
	subs, err := q.CaseSubmissions(ctx, caseID)
	if err != nil {
		return nil, err
	}
	ds, err := q.CaseDecisions(ctx, caseID)
	if err != nil {
		return nil, err
	}
	items, err := Items(ctx, st, docs, caseID)
	if err != nil {
		return nil, err
	}
	out := []TimelineEntry{}
	for i, s := range subs {
		ev := "SUBMITTED"
		if i > 0 {
			ev = "RESUBMITTED"
		}
		out = append(out, TimelineEntry{Event: ev, At: httpx.Time(s.SubmittedAt.Time), Items: []ItemView{}})
	}
	for _, d := range ds {
		if d.Kind == sqlc.ReviewDecisionKindAPPROVALRECOMMENDED {
			continue // internal
		}
		e := TimelineEntry{Event: string(d.Kind), At: httpx.Time(d.DecidedAt.Time), Message: sp(d.Message), Items: items[d.ID]}
		if e.Items == nil {
			e.Items = []ItemView{}
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b TimelineEntry) int { return time.Time(a.At).Compare(time.Time(b.At)) })
	return out, nil
}
