package rules

import (
	"slices"
	"time"
)

// Tightened is when a change to the rules first acts on somebody harder or
// sooner than they stand: by the law, and by a requirement of our own. nil: it
// never does.
type Tightened struct {
	ByLaw, Ordinary *time.Time
}

// Tightens compares one document type's rules as they are (before) with what a
// change would make of them (after), for everyone the rules can tell apart, at
// every instant from now on at which either changes.
//
// A requirement tightens when it can stop trading and did not, or does so by a
// heavier action, with less grace, over an expiry date nobody asked for, or
// under the law, which nothing holds off. One that only warns stops nobody.
//
// What was already coming is no news: an instant counts only when it is harder
// than the rules had it at that same instant, and than what stood just before.
// So a scheduled change keeps the notice it was given, bringing it forward does
// not, and neither does ending a lenient rule that covered a harder one.
func Tightens(before, after []Version, now time.Time) Tightened {
	turns := []time.Time{now}
	for _, v := range slices.Concat(before, after) {
		if v.From.After(now) {
			turns = append(turns, v.From)
		}
		if v.To != nil && v.To.After(now) {
			turns = append(turns, *v.To)
		}
	}
	slices.SortFunc(turns, time.Time.Compare)
	everyone := kinds(slices.Concat(before, after))
	var out Tightened
	for _, t := range slices.Compact(turns) {
		for _, f := range everyone {
			is := askedOf(after, f, t)
			// What stood just before now is what the rules were, not what the
			// change says they had been (a type put back to use had been out of it).
			if !harder(askedOf(before, f, t), is) || t.After(now) && !harder(askedOf(after, f, t.Add(-time.Millisecond)), is) {
				continue
			}
			when := &out.Ordinary
			if is.LegallyMandatory {
				when = &out.ByLaw
			}
			if *when == nil {
				at := t
				*when = &at
			}
		}
	}
	return out
}

// kinds are the facts the versions can tell apart: every city, business type
// and format they name, and one that none of them names.
func kinds(vs []Version) []Facts {
	const other = "\x00"
	cities, types, formats := []string{other}, []string{other}, []string{other}
	add := func(to *[]string, id string) {
		if id != "" && !slices.Contains(*to, id) {
			*to = append(*to, id)
		}
	}
	for _, v := range vs {
		add(&cities, v.CityID)
		add(&types, v.MerchantTypeID)
		add(&formats, v.OperatingFormatID)
	}
	var out []Facts
	for _, c := range cities {
		for _, t := range types {
			for _, f := range formats {
				out = append(out, Facts{CityID: c, MerchantTypeID: t, OperatingFormatID: f})
			}
		}
	}
	return out
}

// askedOf is what the versions of one document type ask of f; the zero
// Requirement when nothing.
func askedOf(vs []Version, f Facts, at time.Time) Requirement {
	var c []Version
	for _, v := range vs {
		if v.applies(f) {
			c = append(c, v)
		}
	}
	r, _ := decide(c, at)
	return r
}

func harder(was, is Requirement) bool {
	acts := func(r Requirement) bool { return r.Required && r.Action != Warn }
	switch {
	case !acts(is):
		return false
	case !acts(was):
		return true
	}
	return stronger(actions, was.Action, is.Action) != was.Action || is.GraceDays < was.GraceDays ||
		is.RequiresExpiry && !was.RequiresExpiry || is.LegallyMandatory && !was.LegallyMandatory
}
