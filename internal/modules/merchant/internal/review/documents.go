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
	StorageKey      string      `json:"storageKey"`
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
}

// Requirement is one document type an application is asked for, as
// Compliance answers it.
type Requirement struct {
	DocumentTypeID string    `json:"documentTypeId"`
	Name           string    `json:"name"`
	Description    *string   `json:"description"`
	Instructions   *string   `json:"instructions"`
	RequiresExpiry bool      `json:"requiresExpiry"`
	Required       bool      `json:"isRequired"`
	Overridable    bool      `json:"-"`
	Standing       string    `json:"standing"`
	Uploaded       bool      `json:"uploaded"`
	Document       *Document `json:"uploadedDocument"`
}

// Documents is Compliance's answer about application documents. Every call
// runs in the caller's transaction.
type Documents interface {
	ForMerchant(ctx context.Context, db store.DB, applicationID, countryID, merchantTypeID string, now time.Time) ([]Requirement, error)
	ForOutlet(ctx context.Context, db store.DB, applicationID, outletID, countryID, cityID, merchantTypeID string, now time.Time) ([]Requirement, error)
	AttachToMerchant(ctx context.Context, db store.DB, applicationID, merchantID string, now time.Time) error
	AttachToOutlet(ctx context.Context, db store.DB, applicationID, outletID string, now time.Time) error
	DiscardDraft(ctx context.Context, db store.DB, applicationID string) ([]string, error)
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
				"documentId": d.ID, "documentNumber": d.DocumentNumber, "storageKey": d.StorageKey, "documentName": d.DocumentName,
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
		MerchantUserID: store.Text(s.MerchantUserID), Snapshot: snapshot, Documents: documents, RiskMatches: matches, TermsVersion: store.Text(s.TermsVersion)})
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
func Timeline(ctx context.Context, q *sqlc.Queries, caseID string) ([]TimelineEntry, error) {
	subs, err := q.CaseSubmissions(ctx, caseID)
	if err != nil {
		return nil, err
	}
	ds, err := q.CaseDecisions(ctx, caseID)
	if err != nil {
		return nil, err
	}
	items, err := Items(ctx, q, caseID)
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
