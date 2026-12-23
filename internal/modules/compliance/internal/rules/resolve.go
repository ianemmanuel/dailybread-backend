// Package rules is Compliance's domain rules, pure: which requirements apply
// to a merchant, an outlet or an application (Resolve), and where one stands
// at an instant and what follows from it (Judge). It reads nothing and writes
// nothing.
package rules

import (
	"cmp"
	"slices"
	"time"
)

// Document scopes.
const (
	ScopeMerchant = "MERCHANT"
	ScopeOutlet   = "OUTLET"
)

// Enforcement actions, from the lightest.
const (
	Warn            = "WARN"
	RestrictOrders  = "RESTRICT_ORDERS"
	SuspendOutlet   = "SUSPEND_OUTLET"
	SuspendMerchant = "SUSPEND_MERCHANT"
)

// Version is one version of a rule: a DocumentRequirement row, with its type.
type Version struct {
	ID, RuleID                                 string
	Version                                    int
	DocumentTypeID, Name                       string
	Description, Instructions, SampleURL       string
	CityID, MerchantTypeID, OperatingFormatID  string // "": any
	Required, LegallyMandatory, RequiresExpiry bool
	VerificationMethod, Severity, Action       string
	WarningDays, GraceDays                     int
	From                                       time.Time
	To                                         *time.Time
	// RecordedAt is when the version was written; TypeActiveSince when its
	// document type was last put back to use (nil: it was never taken out).
	RecordedAt      time.Time
	TypeActiveSince *time.Time
}

// Facts are what applicability depends on.
type Facts struct {
	CountryID         string `json:"countryId"`
	CityID            string `json:"cityId"`
	MerchantTypeID    string `json:"merchantTypeId"`
	OperatingFormatID string `json:"operatingFormatId"`
}

// RuleRef names a rule version that decided a requirement.
type RuleRef struct {
	ID      string `json:"id"`
	RuleID  string `json:"ruleId"`
	Version int    `json:"version"`
}

// Requirement is one document type asked for, resolved. It is also what an
// application's snapshot stores, so its JSON is a stored format: fields may be
// added, never renamed.
type Requirement struct {
	DocumentTypeID     string `json:"documentTypeId"`
	Name               string `json:"name"`
	Description        string `json:"description,omitempty"`
	Instructions       string `json:"instructions,omitempty"`
	SampleURL          string `json:"sampleUrl,omitempty"`
	Required           bool   `json:"isRequired"`
	LegallyMandatory   bool   `json:"legallyMandatory"`
	RequiresExpiry     bool   `json:"requiresExpiry"`
	VerificationMethod string `json:"verificationMethod"`
	Severity           string `json:"severity"`
	WarningDays        int    `json:"expiryWarningDays"`
	GraceDays          int    `json:"gracePeriodDays"`
	Action             string `json:"enforcementAction"`
	// IntroducedAt is since when it has been asked for without a break, by
	// whichever rules: an edit never restarts anyone's clock, and a requirement
	// that ended and came back, or whose type did, starts a new one.
	IntroducedAt time.Time `json:"introducedAt"`
	// ExpirySince is since when it has been required with an expiry date; zero
	// when it is not.
	ExpirySince time.Time `json:"expiryRequiredSince,omitzero"`
	// Rules are the versions it came from: the one that decided it first, then
	// the legally mandatory ones that held it up.
	Rules []RuleRef `json:"rules"`
}

// Overridable: an approver may accept its absence, with a justification.
// Never what the law requires, nor what is critical, nor what would suspend
// the merchant the moment it is approved (an override is no waiver).
func (r Requirement) Overridable() bool {
	return !r.LegallyMandatory && r.Severity != "CRITICAL" && r.Action != SuspendMerchant
}

func (v Version) inForce(at time.Time) bool {
	return !v.From.After(at) && (v.To == nil || v.To.After(at))
}

func (v Version) applies(f Facts) bool {
	any := func(want, have string) bool { return want == "" || want == have }
	return any(v.CityID, f.CityID) && any(v.MerchantTypeID, f.MerchantTypeID) && any(v.OperatingFormatID, f.OperatingFormatID)
}

// weight orders specificity: a city outranks a business type, which outranks
// an operating format. Every combination has its own weight.
func (v Version) weight() int {
	w := 0
	for _, x := range []struct {
		id string
		w  int
	}{{v.CityID, 4}, {v.MerchantTypeID, 2}, {v.OperatingFormatID, 1}} {
		if x.id != "" {
			w += x.w
		}
	}
	return w
}

var (
	severities = []string{"LOW", "MEDIUM", "CRITICAL"}
	actions    = []string{Warn, RestrictOrders, SuspendOutlet, SuspendMerchant}
)

func stronger(order []string, a, b string) string {
	if slices.Index(order, b) > slices.Index(order, a) {
		return b
	}
	return a
}

// verifiedBy puts two verification methods together. An admin's check and the
// issuer's do not replace each other, so asking for both is HYBRID.
func verifiedBy(a, b string) string {
	if a == b {
		return a
	}
	return "HYBRID"
}

// Terms are what a rule demands, for comparing two of its versions.
type Terms struct {
	Required, LegallyMandatory, RequiresExpiry bool
	VerificationMethod, Severity, Action       string
}

// WeakenedBy reports whether next demands less than a legally mandatory rule
// does. Rules the law does not ask for may be loosened freely.
func (t Terms) WeakenedBy(next Terms) bool {
	return t.LegallyMandatory && (!next.LegallyMandatory || !next.Required || t.RequiresExpiry && !next.RequiresExpiry ||
		verifiedBy(t.VerificationMethod, next.VerificationMethod) != next.VerificationMethod ||
		stronger(severities, next.Severity, t.Severity) != next.Severity || stronger(actions, next.Action, t.Action) != next.Action)
}

// LegalLoss is the first instant from now on at which after demands less than a
// legally mandatory version in before does. Both are the versions of one rule:
// as they are, and as a change would leave them.
func LegalLoss(before, after []Version, now time.Time) (time.Time, bool) {
	in := func(vs []Version, at time.Time) *Version {
		for i := range vs {
			if vs[i].inForce(at) {
				return &vs[i]
			}
		}
		return nil
	}
	turns := []time.Time{now}
	for _, v := range slices.Concat(before, after) {
		turns = append(turns, v.From)
		if v.To != nil {
			turns = append(turns, *v.To)
		}
	}
	slices.SortFunc(turns, time.Time.Compare)
	for _, t := range turns {
		if t.Before(now) {
			continue
		}
		if was := in(before, t); was != nil && was.LegallyMandatory {
			if is := in(after, t); is == nil || was.terms().WeakenedBy(is.terms()) {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

func (v Version) terms() Terms {
	return Terms{Required: v.Required, LegallyMandatory: v.LegallyMandatory, RequiresExpiry: v.RequiresExpiry,
		VerificationMethod: v.VerificationMethod, Severity: v.Severity, Action: v.Action}
}

// Resolve is the precedence rule (documented in docs/merchant/PLAN.md, Part 3):
//
//  1. a version counts when it is in force and its city, business type and
//     operating format each match or are "any";
//  2. per document type the most specific one decides everything;
//  3. then every matching legally mandatory version is a floor: the document
//     is required and legally mandatory, with at least that severity, action
//     and warning, verified in every way any asks for, and with an expiry when
//     any asks for one;
//  4. what the law requires has no grace, whatever a rule says.
//
// So a narrower rule may refine or add, and never remove what the law asks
// for. The answer is ordered by name, then id.
//
// vs are the versions there have been, the ended ones too: how long a
// requirement has applied is read from them.
func Resolve(vs []Version, f Facts, at time.Time) []Requirement {
	byType := map[string][]Version{}
	for _, v := range vs {
		if v.applies(f) && (v.To == nil || v.To.After(v.From)) {
			byType[v.DocumentTypeID] = append(byType[v.DocumentTypeID], v)
		}
	}
	out := make([]Requirement, 0, len(byType))
	for _, c := range byType {
		r, ok := decide(c, at)
		if !ok {
			continue
		}
		r.IntroducedAt = unbroken(c, at, func(x Requirement) bool { return x.Required == r.Required })
		if r.Required && r.RequiresExpiry {
			// Express asked for the date and never acted on its absence, so for a
			// rule older than its record the demand starts with the record.
			known := slices.Clone(c)
			for i := range known {
				if known[i].RecordedAt.After(known[i].From) {
					known[i].From = known[i].RecordedAt
				}
			}
			r.ExpirySince = unbroken(known, at, func(x Requirement) bool { return x.Required && x.RequiresExpiry })
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Requirement) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.DocumentTypeID, b.DocumentTypeID))
	})
	return out
}

// unbroken is since when one document type's versions have answered yes, up to
// at, without a break, and no earlier than the type was last put back to use.
func unbroken(vs []Version, at time.Time, yes func(Requirement) bool) time.Time {
	var turns []time.Time
	for _, v := range vs {
		if !v.From.After(at) {
			turns = append(turns, v.From)
		}
		if v.To != nil && !v.To.After(at) {
			turns = append(turns, *v.To)
		}
	}
	slices.SortFunc(turns, func(a, b time.Time) int { return b.Compare(a) })
	since := at
	for _, t := range turns {
		if r, ok := decide(vs, t); !ok || !yes(r) {
			break
		}
		since = t
	}
	for _, v := range vs {
		if a := v.TypeActiveSince; a != nil && a.After(since) && !a.After(at) {
			since = *a
		}
	}
	return since
}

// decide applies the precedence rule to one document type's versions.
func decide(vs []Version, at time.Time) (Requirement, bool) {
	c := make([]Version, 0, len(vs))
	for _, v := range vs {
		if v.inForce(at) {
			c = append(c, v)
		}
	}
	if len(c) == 0 {
		return Requirement{}, false
	}
	slices.SortFunc(c, func(a, b Version) int {
		return cmp.Or(cmp.Compare(b.weight(), a.weight()), b.From.Compare(a.From), cmp.Compare(b.Version, a.Version), cmp.Compare(a.ID, b.ID))
	})
	w := c[0]
	r := Requirement{DocumentTypeID: w.DocumentTypeID, Name: w.Name, Description: w.Description, Instructions: w.Instructions, SampleURL: w.SampleURL,
		Required: w.Required, LegallyMandatory: w.LegallyMandatory, RequiresExpiry: w.RequiresExpiry, VerificationMethod: w.VerificationMethod,
		Severity: w.Severity, WarningDays: w.WarningDays, GraceDays: w.GraceDays, Action: w.Action,
		Rules: []RuleRef{{ID: w.ID, RuleID: w.RuleID, Version: w.Version}}}
	for _, v := range c[1:] {
		if v.LegallyMandatory {
			r.Required, r.LegallyMandatory = true, true
			r.Severity, r.Action = stronger(severities, r.Severity, v.Severity), stronger(actions, r.Action, v.Action)
			r.VerificationMethod = verifiedBy(r.VerificationMethod, v.VerificationMethod)
			r.RequiresExpiry = r.RequiresExpiry || v.RequiresExpiry
			r.WarningDays = max(r.WarningDays, v.WarningDays)
			r.Rules = append(r.Rules, RuleRef{ID: v.ID, RuleID: v.RuleID, Version: v.Version})
		}
	}
	if r.LegallyMandatory {
		r.Required, r.GraceDays = true, 0
	}
	return r, true
}
