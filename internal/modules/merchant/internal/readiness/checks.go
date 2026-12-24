// Package readiness is what an approved outlet still needs before it may trade
// (architecture §6; merchant PLAN 4.1): the checks, what each country, city,
// business type and operating format asks (policy.go), and the answer for one
// outlet (assess.go). It decides nothing twice: each fact is its owner's.
// Readiness is about becoming ACTIVE; whether an outlet that is ACTIVE takes
// orders is package trading's.
package readiness

import (
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

// Severity is what a finding stops.
type Severity string

const (
	// Blocker: the outlet cannot be activated by anybody.
	Blocker Severity = "BLOCKER"
	// Review: it is not activated by itself; an admin may decide to.
	Review Severity = "REVIEW"
	// Info stops nothing.
	Info Severity = "INFO"
)

// What readiness can find missing, besides trading's and Geography's codes.
const (
	ScheduleMissing    = "SCHEDULE_MISSING"
	InspectionRequired = "INSPECTION_REQUIRED"
	PayoutUnverified   = "PAYOUT_ACCOUNT_UNVERIFIED"
	SuspensionOpen     = "SUSPENSION_OPEN"
	ManualActivation   = "MANUAL_ACTIVATION"
)

// Item is one finding.
type Item struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
}

// Facts are everything readiness is judged by.
type Facts struct {
	Outlet    trading.Outlet
	Clearance ports.Clearance // live, never the stored one
	Finance   ports.Prerequisites
	Country   ports.Country
	Policy    Policy
}

// Result is an outlet's readiness.
type Result struct {
	Items []Item
	// Activation is AUTOMATIC or MANUAL, as the policy says.
	Activation string
}

// Codes are the findings of a severity.
func (r Result) Codes(s Severity) []string {
	out := []string{}
	for _, i := range r.Items {
		if i.Severity == s {
			out = append(out, i.Code)
		}
	}
	return out
}

// Ready: nothing an admin could not decide on is missing.
func (r Result) Ready() bool { return len(r.Codes(Blocker)) == 0 }

// Automatic: nothing at all needs a person, so the outlet activates by itself.
func (r Result) Automatic() bool { return r.Ready() && len(r.Codes(Review)) == 0 }

// Check judges readiness. Pure.
func Check(f Facts) Result {
	r := Result{Items: []Item{}, Activation: f.Policy.Activation}
	add := func(s Severity, codes ...string) {
		for _, c := range codes {
			r.Items = append(r.Items, Item{Code: c, Severity: s})
		}
	}
	o := f.Outlet

	// The merchant may trade, and customers may be shown who it is.
	if o.MerchantStatus != "ACTIVE" {
		add(Blocker, trading.MerchantNotActive)
	}
	switch o.ProfileReview {
	case "":
		add(Blocker, trading.ProfileMissing)
	case "AUTO_APPROVED", "MANUALLY_APPROVED":
	default:
		add(Blocker, trading.ProfileUnderReview)
	}

	// The outlet's information: its application made the rest mandatory, so the
	// schedule is what can still be missing (I-8). A flagged outlet is an
	// admin's to judge; one that was rejected must be corrected first.
	if !o.Schedule.Week().HasOpenDay() {
		add(Blocker, ScheduleMissing)
	}
	switch o.ReviewStatus {
	case "MANUALLY_REJECTED":
		add(Blocker, trading.ReviewRejected)
	case "AUTO_APPROVED", "MANUALLY_APPROVED":
	default:
		add(Review, trading.UnderReview)
	}
	if o.PlatformSuspended || o.ComplianceSuspended { // it would become SUSPENDED, not ACTIVE
		add(Review, SuspensionOpen)
	}

	// Compliance: the documents always, the premises where somebody asks.
	if !f.Clearance.Cleared {
		add(Blocker, trading.PendingDocuments)
	}
	if (f.Country.InspectionPolicy == "ALL" || f.Policy.Inspection == Required) && !f.Clearance.Inspection.Valid {
		why := InspectionRequired
		if b := f.Clearance.Inspection.Blocker; b != nil {
			why = *b
		}
		add(Blocker, why)
	}

	// An operational service zone. Registration in a future one is allowed;
	// trading in it is not.
	if !o.Place.Ordering.Allowed {
		reasons := o.Place.Ordering.Reasons
		if len(reasons) == 0 {
			reasons = []string{"ARRANGEMENT_NOT_AVAILABLE"}
		}
		add(Blocker, reasons...)
	}

	// Something to sell, with its price: a listing has none without one.
	if o.Listings == 0 {
		add(severityOf(f.Policy.Catalogue), trading.NothingToSell)
	}

	// Finance's confirmation. A held payout is not in it.
	if !f.Finance.Met {
		add(severityOf(f.Policy.Finance), PayoutUnverified)
	}

	if f.Policy.Activation == Manual {
		add(Review, ManualActivation)
	}
	return r
}

func severityOf(level string) Severity {
	switch level {
	case Advisory:
		return Info
	case Reviewed:
		return Review
	}
	return Blocker
}
