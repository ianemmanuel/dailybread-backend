// Package documents is the documents of merchants, outlets and their
// applications: what the merchant app uploads and sees, and what the ERP
// opens and decides on. Application documents are decided inside their
// application's review (its reviewer, its custody); the documents of a live
// merchant or outlet need the documents:review permission.
package documents

import (
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func tm(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// View is a document as its merchant sees it. Nothing internal is in it: no
// storage key, no hash, no reviewer, no internal note.
type View struct {
	ID               string      `json:"id"`
	DocumentTypeID   string      `json:"documentTypeId"`
	DocumentTypeName string      `json:"documentTypeName"`
	DocumentNumber   *string     `json:"documentNumber"`
	DocumentName     *string     `json:"documentName"`
	FileSize         int         `json:"fileSize"`
	MimeType         *string     `json:"mimeType"`
	Status           string      `json:"status"`
	IssueDate        *httpx.Time `json:"issueDate"`
	ExpiryDate       *httpx.Time `json:"expiryDate"`
	UploadedAt       httpx.Time  `json:"uploadedAt"`
	ReviewedAt       *httpx.Time `json:"reviewedAt"`
	RejectionReason  *string     `json:"rejectionReason"`
	RevisionNotes    *string     `json:"revisionNotes"`
	Version          int         `json:"version"`
	SupersededAt     *httpx.Time `json:"supersededAt"`
}

func view(d *store.Document) *View {
	if d == nil {
		return nil
	}
	return &View{ID: d.ID, DocumentTypeID: d.TypeID, DocumentTypeName: d.TypeName, DocumentNumber: d.Number, DocumentName: d.Name, FileSize: d.Size, MimeType: d.MimeType,
		Status: d.Status, IssueDate: tm(d.IssueDate), ExpiryDate: tm(d.ExpiryDate), UploadedAt: httpx.Time(d.UploadedAt), ReviewedAt: tm(d.ReviewedAt),
		RejectionReason: d.RejectionReason, RevisionNotes: d.Notes, Version: d.Version, SupersededAt: tm(d.SupersededAt)}
}

// Row is one requirement of a live merchant or outlet, for its merchant.
type Row struct {
	DocumentTypeID   string  `json:"documentTypeId"`
	DocumentTypeName string  `json:"documentTypeName"`
	Required         bool    `json:"isRequired"`
	LegallyMandatory bool    `json:"legallyMandatory"`
	RequiresExpiry   bool    `json:"requiresExpiry"`
	Description      *string `json:"description"`
	Instructions     *string `json:"instructions"`
	SampleURL        *string `json:"sampleUrl"`
	Severity         string  `json:"severity"`
	ActionStatus     string  `json:"actionStatus"`
	// CurrentDocument is the one in force (or the only one there is);
	// PendingDocument a newer one waiting for review, or sent back.
	CurrentDocument *View `json:"currentDocument"`
	PendingDocument *View `json:"pendingDocument"`
	DaysLeft        *int  `json:"daysLeft"`
	// Blocking: this requirement stops trading now. Deadline is when it will,
	// if nothing changes.
	Blocking bool        `json:"blocking"`
	Deadline *httpx.Time `json:"deadline"`
	Waived   bool        `json:"waived"`
	// Coming is the next harder demand, decided and not in force yet. A document
	// that is only asked for then has its own row, as one nobody has to have.
	Coming *Coming `json:"upcomingChange"`
}

// Coming is what a document will be asked for by, and from when.
type Coming struct {
	EffectiveFrom    httpx.Time `json:"effectiveFrom"`
	LegallyMandatory bool       `json:"legallyMandatory"`
	RequiresExpiry   bool       `json:"requiresExpiry"`
	EnforcementLevel string     `json:"enforcementAction"`
	// Met: what is verified now meets it. Deadline is when it stops trading if
	// nothing changes.
	Met      bool        `json:"met"`
	Deadline *httpx.Time `json:"deadline"`
}

func coming(c *state.Coming) *Coming {
	if c == nil {
		return nil
	}
	out := &Coming{EffectiveFrom: httpx.Time(c.From), LegallyMandatory: c.Is.LegallyMandatory, RequiresExpiry: c.Is.RequiresExpiry, EnforcementLevel: c.Is.Action,
		Met: c.Then.Standing == rules.Approved}
	if at := c.Then.ConsequenceAt; at != nil && !c.Then.Waived {
		if at.Before(c.From) {
			at = &c.From
		}
		out.Deadline = tm(at)
	}
	return out
}

// The portal's words for where a requirement stands.
func actionStatus(i state.Item) string {
	waiting := i.Pending != nil && i.Pending.Status == store.Pending
	sentBack := i.Pending != nil && !waiting
	switch i.Standing {
	case rules.Approved:
		if i.DaysLeft != nil && *i.DaysLeft <= i.Requirement.WarningDays && !waiting {
			return "EXPIRING_SOON"
		}
		return "APPROVED"
	case rules.Expired, rules.Invalidated, rules.ExpiryMissing:
		if waiting && (i.Standing != rules.ExpiryMissing || i.Pending.ExpiryDate != nil) {
			return "PENDING_REVIEW"
		}
		if sentBack {
			return "REJECTED"
		}
		return i.Standing
	case rules.Missing:
		if !i.Requirement.Required {
			return "NOT_UPLOADED"
		}
	}
	return i.Standing
}

func row(i state.Item) Row {
	r := i.Requirement
	out := Row{DocumentTypeID: r.DocumentTypeID, DocumentTypeName: r.Name, Required: r.Required, LegallyMandatory: r.LegallyMandatory, RequiresExpiry: r.RequiresExpiry,
		Description: orNil(r.Description), Instructions: orNil(r.Instructions), SampleURL: orNil(r.SampleURL), Severity: r.Severity, ActionStatus: actionStatus(i),
		CurrentDocument: view(i.Current), PendingDocument: view(i.Pending), DaysLeft: i.DaysLeft, Blocking: i.Gates(), Waived: i.Waived}
	if out.CurrentDocument == nil {
		out.CurrentDocument, out.PendingDocument = out.PendingDocument, nil
	}
	if i.ConsequenceAt != nil && !i.Enforced && !i.Waived && r.Action != rules.Warn {
		out.Deadline = tm(i.ConsequenceAt)
	}
	return out
}

func rows(s *state.State) []Row {
	out := make([]Row, len(s.Items))
	have := map[string]bool{}
	for i, it := range s.Items {
		out[i] = row(it)
		have[it.Requirement.DocumentTypeID] = true
	}
	for _, c := range s.Coming {
		if !have[c.Is.DocumentTypeID] {
			out = append(out, row(c.Now))
			have[c.Is.DocumentTypeID] = true
		}
	}
	for i := range out {
		out[i].Coming = coming(s.ComingFor(out[i].DocumentTypeID))
	}
	return out
}

// Asked is one requirement of an application, for its applicant.
type Asked struct {
	DocumentTypeID   string  `json:"documentTypeId"`
	Name             string  `json:"name"`
	Description      *string `json:"description"`
	Instructions     *string `json:"instructions"`
	SampleURL        *string `json:"sampleUrl"`
	Required         bool    `json:"isRequired"`
	LegallyMandatory bool    `json:"legallyMandatory"`
	RequiresExpiry   bool    `json:"requiresExpiry"`
	Standing         string  `json:"standing"`
	Uploaded         bool    `json:"uploaded"`
	UploadedDocument *View   `json:"uploadedDocument"`
}

func asked(rs []applications.Requirement) []Asked {
	out := make([]Asked, len(rs))
	for i, r := range rs {
		out[i] = Asked{DocumentTypeID: r.DocumentTypeID, Name: r.Name, Description: orNil(r.Description), Instructions: orNil(r.Instructions), SampleURL: orNil(r.SampleURL),
			Required: r.Required, LegallyMandatory: r.LegallyMandatory, RequiresExpiry: r.RequiresExpiry, Standing: r.Standing, Uploaded: r.Document != nil, UploadedDocument: view(r.Document)}
	}
	return out
}

func progress(rs []applications.Requirement) map[string]any {
	total, done, all := 0, 0, 0
	for _, r := range rs {
		if r.Document != nil {
			all++
		}
		if r.Required {
			total++
			if r.Document != nil {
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
