package rules

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The kinds of group (architecture §6.1).
const (
	Variant  = "VARIANT"
	Modifier = "MODIFIER"
	AddOn    = "ADD_ON"
)

// Choice is one choice of a group as it is priced: its own difference, or an
// add-on's price (the group's, else the add-on's).
type Choice struct {
	Name       string
	PriceMinor int
	Available  bool
	AddOnID    string // "" for the group's own choice
}

// Group is a group as an item offers it.
type Group struct {
	ID, Name, Kind string
	Min, Max       int
	Choices        []Choice
}

// Selection checks how many choices a customer may take. available counts the
// choices that can be had now.
func Selection(kind string, min, max, choices, available int) error {
	switch kind {
	case Variant:
		if min != 1 || max != 1 {
			return bad("INVALID_RULE", "A customer picks exactly one version.")
		}
	case AddOn:
		if min != 0 {
			return bad("INVALID_RULE", "Add-ons are always optional.")
		}
	case Modifier:
	default:
		return bad("INVALID_FIELD", "Choose what this group is for.")
	}
	switch {
	case choices == 0:
		return bad("NO_OPTIONS", "Add at least one choice. An empty group can't be shown to a customer.")
	case choices > MaxChoicesPerGroup:
		return bad("TOO_MANY_OPTIONS", "A group can hold up to %d choices.", MaxChoicesPerGroup)
	case min < 0:
		return bad("INVALID_RULE", "The minimum number of choices must be zero or more.")
	case max < 1:
		return bad("INVALID_RULE", "The maximum number of choices must be at least one.")
	case min > max:
		return bad("INVALID_RULE", "The minimum number of choices can't be more than the maximum.")
	case max > choices:
		return bad("INVALID_RULE", "A customer can't pick %d when the group has %d.", max, choices)
	case available < min:
		return bad("REQUIRED_GROUP_UNSATISFIABLE", "This group asks for %d, but only %d can be had. Every item using it would be impossible to order.", min, available)
	}
	return nil
}

// ChoiceNames refuses a name twice in one group, ignoring case.
func ChoiceNames(names []string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if seen[Fold(n)] {
			return bad("DUPLICATE_OPTION", "%q appears twice in this group.", n)
		}
		seen[Fold(n)] = true
	}
	return nil
}

// cheapest is the least a legal selection from g adds to a price: its Min
// cheapest choices, and any further ones below zero up to its Max.
func (g Group) cheapest() int {
	p := make([]int, len(g.Choices))
	for i, c := range g.Choices {
		p[i] = c.PriceMinor
	}
	sort.Ints(p)
	sum := 0
	for i, v := range p {
		if i < g.Min || (i < g.Max && v < 0) {
			sum += v
		}
	}
	return sum
}

// LowestPrice is the least a customer could pay for one item listed at price.
// Sold-out choices count: they come back.
func LowestPrice(price int, groups []Group) int {
	for _, g := range groups {
		price += g.cheapest()
	}
	return price
}

// ListPrice is what an item is listed at, at an outlet that may have its own price.
func ListPrice(base int, override *int) int {
	if override != nil {
		return *override
	}
	return base
}

// LowestListPrice is the lowest an item is listed at where it is offered, or its
// base price where it is offered nowhere: what the floor must hold at.
func LowestListPrice(base int, overrides []*int) int {
	if len(overrides) == 0 {
		return base
	}
	low := ListPrice(base, overrides[0])
	for _, o := range overrides[1:] {
		low = min(low, ListPrice(base, o))
	}
	return low
}

// Groups checks the groups of one item together: how many, their names, one
// add-on once, each possible to satisfy, and that no legal selection brings the
// item, listed at lowest, to zero or below.
func Groups(item string, lowest int, groups []Group) error {
	if len(groups) > MaxGroupsPerItem {
		return bad("TOO_MANY_GROUPS", "An item can use up to %d groups.", MaxGroupsPerItem)
	}
	names, from := map[string]bool{}, map[string]string{}
	for _, g := range groups {
		if names[Fold(g.Name)] {
			return bad("DUPLICATE_GROUP_NAME", "%q would have two groups called %q.", item, g.Name)
		}
		names[Fold(g.Name)] = true
		available := 0
		for _, c := range g.Choices {
			if c.Available {
				available++
			}
			if c.AddOnID == "" {
				continue
			}
			if other, twice := from[c.AddOnID]; twice {
				return conflict("DUPLICATE_ADD_ON_ON_ITEM", "%q would offer %q in both %q and %q.", item, c.Name, other, g.Name)
			}
			from[c.AddOnID] = g.Name
		}
		if available < g.Min {
			return bad("REQUIRED_GROUP_UNSATISFIABLE", "%q asks for %d of %q, but only %d can be had.", item, g.Min, g.Name, available)
		}
	}
	if LowestPrice(lowest, groups) <= 0 {
		return bad("OPTIONS_ZERO_OUT_DISH", "With these choices a customer could bring %q to zero or below. Raise its price or reduce the discounts.", item)
	}
	return nil
}

// Activation checks an item that is about to go on sale (architecture §5.1).
// Everything missing is named at once.
func Activation(name string, basePrice int, hasType bool) error {
	var missing []httpx.FieldError
	if strings.TrimSpace(name) == "" {
		missing = append(missing, httpx.FieldError{Field: "name", Message: "Give it a name."})
	}
	if basePrice <= 0 {
		missing = append(missing, httpx.FieldError{Field: "basePriceMinor", Message: "Give it a price above zero."})
	}
	if !hasType {
		missing = append(missing, httpx.FieldError{Field: "typeId", Message: "Say what type of item it is."})
	}
	if len(missing) == 0 {
		return nil
	}
	e := httpx.NewError(http.StatusBadRequest, "ITEM_INCOMPLETE", "This item isn't ready to go on the menu yet.")
	e.Fields = missing
	return e
}

// ContentKey is a group's or an add-on's screened words, normalised. Prices,
// order and availability are not in it: they decide no verdict.
func ContentKey(name string, description *string, choices []string) string {
	d := ""
	if description != nil {
		d = normal(*description)
	}
	names := []string{}
	for _, c := range choices {
		names = append(names, normal(c))
	}
	slices.Sort(names)
	b, _ := json.Marshal([]any{normal(name), d, slices.Compact(names)})
	return string(b)
}
