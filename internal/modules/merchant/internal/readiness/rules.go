package readiness

// How strictly a policy asks for something.
const (
	Advisory = "ADVISORY"
	Reviewed = "REVIEW"
	Required = "REQUIRED"
)

// How an outlet with nothing missing is activated.
const (
	Automatic = "AUTOMATIC"
	Manual    = "MANUAL"
)

// Policy is what applies to one outlet. What the architecture makes mandatory
// everywhere is not in it: an active merchant with a public profile, a
// schedule, compliance clearance and an operational zone.
type Policy struct {
	Activation string // AUTOMATIC | MANUAL
	Finance    string // ADVISORY | REVIEW | REQUIRED
	Catalogue  string // ADVISORY | REVIEW | REQUIRED
	Inspection string // "" (the country's inspection policy alone) | REQUIRED
}

// Default is what applies where no policy speaks (merchant PLAN 4.1). A
// catalogue is part of order readiness. A verified payout account is not: being
// paid and being allowed to trade are separate decisions (§6, decided
// 2026-12-24), so a missing or unverified one is worth knowing and holds nothing
// back. A country may ask an admin to look (REVIEW), or require it where its law
// does (Policies: financeLegalBasis).
var Default = Policy{Activation: Automatic, Finance: Advisory, Catalogue: Required}

// Stated is one stored policy: "" where it says nothing.
type Stated Policy

var strictness = map[string]int{Advisory: 1, Reviewed: 2, Required: 3, Automatic: 1, Manual: 2}

// Resolve combines every policy that covers an outlet: a narrower one adds to a
// broader one and never weakens it, so of what they state the strictest stands,
// and where none speaks the default does.
func Resolve(stated []Stated) Policy {
	strictest := func(of func(Stated) string, otherwise string) string {
		out := ""
		for _, s := range stated {
			if v := of(s); strictness[v] > strictness[out] {
				out = v
			}
		}
		if out == "" {
			return otherwise
		}
		return out
	}
	return Policy{
		Activation: strictest(func(s Stated) string { return s.Activation }, Default.Activation),
		Finance:    strictest(func(s Stated) string { return s.Finance }, Default.Finance),
		Catalogue:  strictest(func(s Stated) string { return s.Catalogue }, Default.Catalogue),
		Inspection: strictest(func(s Stated) string { return s.Inspection }, Default.Inspection),
	}
}
