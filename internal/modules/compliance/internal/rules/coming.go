package rules

import (
	"slices"
	"time"
)

// Change is a harder demand that is decided and not in force yet.
type Change struct {
	From time.Time
	// Was is what is asked just before; the zero Requirement: nothing.
	Was, Is Requirement
}

// Coming are the changes after now that will act on f harder or sooner than
// what stands just before them, the soonest first: what calls for notice when
// it is decided (Tightens). A demand that gets lighter is none.
func Coming(vs []Version, f Facts, now time.Time) []Change {
	var turns []time.Time
	for _, v := range vs {
		if v.From.After(now) {
			turns = append(turns, v.From)
		}
		if v.To != nil && v.To.After(now) {
			turns = append(turns, *v.To)
		}
	}
	slices.SortFunc(turns, time.Time.Compare)
	var out []Change
	for _, t := range slices.CompactFunc(turns, time.Time.Equal) {
		before := map[string]Requirement{}
		for _, r := range Resolve(vs, f, t.Add(-time.Millisecond)) {
			before[r.DocumentTypeID] = r
		}
		for _, r := range Resolve(vs, f, t) {
			if was := before[r.DocumentTypeID]; harder(was, r) {
				out = append(out, Change{From: t, Was: was, Is: r})
			}
		}
	}
	return out
}
