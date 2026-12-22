// Package clearance is Compliance's outlet clearance (merchant PLAN 1.7/1.8):
// whether an outlet may be cleared to trade, given its documents. It is the
// only place the rule exists. Express's copy (merchant.outletClearance.ts) is
// retired; its document workflows ask this package, through the internal
// routes, to recompute after they change a document.
//
// The rule, unchanged from Express: an outlet is CLEARED unless it has a
// required, in-force, CRITICAL-severity OUTLET document type whose current
// document is not APPROVED and unexpired. LOW and MEDIUM requirements are
// shown elsewhere but never gate trading.
package clearance

import "time"

// Statuses of the stored verdict (Outlet.clearanceStatus).
const (
	Cleared          = "CLEARED"
	PendingDocuments = "PENDING_DOCUMENTS"
)

// Item statuses of one critical document type.
const (
	Missing       = "MISSING"
	PendingReview = "PENDING_REVIEW"
	Approved      = "APPROVED"
	Expired       = "EXPIRED"
	Rejected      = "REJECTED"
)

// Requirement is a document type that applies to an outlet: a
// DocumentTypeConfig row for its country, city (or country-wide) and
// merchant type. LinkRequired is the merchant-type link's own isRequired,
// when the type is linked to the outlet's merchant type; it wins over the
// type's default.
type Requirement struct {
	ID           string
	Name         string
	Required     bool
	Severity     string
	EnforcedFrom *time.Time
	LinkRequired *bool
}

// Doc is an outlet's current (not superseded) document of a type.
type Doc struct {
	TypeID string
	Status string // the DocumentStatus enum
	Expiry *time.Time
}

// Item is one in-force critical requirement and where it stands.
type Item struct {
	DocumentTypeID string `json:"documentTypeId"`
	Name           string `json:"name"`
	Status         string `json:"status"`
}

// Verdict is the clearance of one outlet at one instant.
type Verdict struct {
	Status string `json:"status"`
	// Documents is every in-force required critical type, in the order given.
	Documents []Item `json:"documents"`
}

// EnforcedCritical selects the requirements that gate trading now.
func EnforcedCritical(reqs []Requirement, now time.Time) []Requirement {
	var out []Requirement
	for _, r := range reqs {
		required := r.Required
		if r.LinkRequired != nil {
			required = *r.LinkRequired
		}
		if r.Severity == "CRITICAL" && required && (r.EnforcedFrom == nil || !r.EnforcedFrom.After(now)) {
			out = append(out, r)
		}
	}
	return out
}

func itemStatus(d *Doc, now time.Time) string {
	switch {
	case d == nil || d.Status == "WITHDRAWN":
		return Missing
	case d.Status == "REJECTED":
		return Rejected
	case d.Status == "EXPIRED" || (d.Expiry != nil && !d.Expiry.After(now)):
		return Expired
	case d.Status == "PENDING":
		return PendingReview
	case d.Status == "APPROVED":
		return Approved
	}
	return Missing
}

// Standing is where one current document stands (an Item status).
func Standing(status string, expiry *time.Time, now time.Time) string {
	return itemStatus(&Doc{Status: status, Expiry: expiry}, now)
}

// Evaluate is the rule. docs may hold several per type (a replacement not yet
// superseded, say): the later one in the slice stands, as in Express.
func Evaluate(reqs []Requirement, docs []Doc, now time.Time) Verdict {
	byType := make(map[string]*Doc, len(docs))
	for i := range docs {
		byType[docs[i].TypeID] = &docs[i]
	}
	v := Verdict{Status: Cleared, Documents: []Item{}}
	for _, r := range EnforcedCritical(reqs, now) {
		st := itemStatus(byType[r.ID], now)
		if st != Approved {
			v.Status = PendingDocuments
		}
		v.Documents = append(v.Documents, Item{DocumentTypeID: r.ID, Name: r.Name, Status: st})
	}
	return v
}
