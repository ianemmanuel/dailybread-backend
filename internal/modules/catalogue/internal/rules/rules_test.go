package rules

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return "NOT_AN_API_ERROR"
	}
	return ""
}

func p(v int) *int { return &v }

func TestTextAndPrices(t *testing.T) {
	name := func(s string) string { _, err := Name(s, "An item", MaxName); return code(err) }
	price := func(v *int) string { _, err := Price(v); return code(err) }
	extra := func(v *int) string { _, err := ExtraPrice(v); return code(err) }
	for what, c := range map[string][2]string{
		"a name":                 {name("  Pilau "), ""},
		"no name":                {name("  "), "MISSING_FIELDS"},
		"a long name":            {name(strings.Repeat("é", MaxName+1)), "INVALID_NAME"},
		"the longest name":       {name(strings.Repeat("é", MaxName)), ""},
		"a price":                {price(p(1)), ""},
		"no price":               {price(nil), "INVALID_PRICE"},
		"free":                   {price(p(0)), "INVALID_PRICE"},
		"the highest price":      {price(p(MaxPriceMinor)), ""},
		"a phone number":         {price(p(MaxPriceMinor + 1)), "INVALID_PRICE"},
		"a free add-on":          {extra(p(0)), ""},
		"an add-on below zero":   {extra(p(-1)), "INVALID_PRICE"},
		"no preparation time":    {code(PrepMinutes(nil)), ""},
		"no time at all":         {code(PrepMinutes(p(0))), "INVALID_PREP_TIME"},
		"four hours":             {code(PrepMinutes(p(240))), ""},
		"more than four hours":   {code(PrepMinutes(p(241))), "INVALID_PREP_TIME"},
		"the whole list":         {code(Ordering([]string{"b", "a"}, []string{"a", "b"})), ""},
		"part of the list":       {code(Ordering([]string{"b"}, []string{"a", "b"})), "INCOMPLETE_ORDER"},
		"one twice":              {code(Ordering([]string{"a", "a"}, []string{"a", "b"})), "DUPLICATE_IN_ORDER"},
		"a stranger in the list": {code(Ordering([]string{"a", "x"}, []string{"a", "b"})), "NOT_FOUND"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %q, want %q", what, c[0], c[1])
		}
	}
	if s, err := Text(p2("  "), "It", 5); s != nil || err != nil {
		t.Error("blank text is none")
	}
	if got, err := Tags([]string{"a", "b", "a"}, 2, "cuisines"); err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Error(got, err)
	}
	if _, err := Tags([]string{"a", "b", "c"}, 2, "cuisines"); code(err) != "TOO_MANY_TAGS" {
		t.Error(err)
	}
}

func p2(s string) *string { return &s }

func TestSelection(t *testing.T) {
	for _, c := range []struct {
		name                         string
		kind                         string
		min, max, choices, available int
		want                         string
	}{
		{"optional", Modifier, 0, 1, 3, 3, ""},
		{"compulsory", Modifier, 1, 2, 3, 3, ""},
		{"min over max", Modifier, 2, 1, 3, 3, "INVALID_RULE"},
		{"max over the choices", Modifier, 0, 4, 3, 3, "INVALID_RULE"},
		{"max zero", Modifier, 0, 0, 3, 3, "INVALID_RULE"},
		{"negative min", Modifier, -1, 1, 3, 3, "INVALID_RULE"},
		{"empty", Modifier, 0, 1, 0, 0, "NO_OPTIONS"},
		{"too many", Modifier, 0, 1, 31, 31, "TOO_MANY_OPTIONS"},
		{"compulsory, too few left", Modifier, 2, 2, 3, 1, "REQUIRED_GROUP_UNSATISFIABLE"},
		{"optional, all sold out", Modifier, 0, 1, 3, 0, ""},
		{"a variant", Variant, 1, 1, 2, 2, ""},
		{"an optional variant", Variant, 0, 1, 2, 2, "INVALID_RULE"},
		{"two variants", Variant, 1, 2, 2, 2, "INVALID_RULE"},
		{"add-ons", AddOn, 0, 3, 3, 0, ""},
		{"compulsory add-ons", AddOn, 1, 3, 3, 3, "INVALID_RULE"},
		{"no kind", "", 0, 1, 1, 1, "INVALID_FIELD"},
	} {
		if got := code(Selection(c.kind, c.min, c.max, c.choices, c.available)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if code(ChoiceNames([]string{"Large", "large "})) != "DUPLICATE_OPTION" || ChoiceNames([]string{"A", "B"}) != nil {
		t.Error("choice names")
	}
}

func own(prices ...int) []Choice {
	out := []Choice{}
	for i, v := range prices {
		out = append(out, Choice{Name: string(rune('A' + i)), PriceMinor: v, Available: true})
	}
	return out
}

func TestTheFloor(t *testing.T) {
	for _, c := range []struct {
		name   string
		groups []Group
		want   int
	}{
		{"nothing", nil, 1000},
		{"upcharges nobody has to take", []Group{{Min: 0, Max: 2, Choices: own(200, 300)}}, 1000},
		{"a forced upcharge", []Group{{Min: 1, Max: 1, Choices: own(200, 300)}}, 1200},
		{"a forced choice takes the cheapest", []Group{{Min: 1, Max: 1, Choices: own(-100, 300)}}, 900},
		// The Express rule counted both, -350, and refused a legitimate price.
		{"pick one of two discounts", []Group{{Min: 1, Max: 1, Choices: own(-200, -150)}}, 800},
		{"optional, pick one of two discounts", []Group{{Min: 0, Max: 1, Choices: own(-200, -150)}}, 800},
		{"both discounts may be taken", []Group{{Min: 0, Max: 2, Choices: own(-200, -150, 50)}}, 650},
		{"forced past the discounts", []Group{{Min: 2, Max: 3, Choices: own(-200, 100, 300)}}, 900},
		{"across groups", []Group{{Min: 1, Max: 1, Choices: own(-200)}, {Min: 0, Max: 1, Choices: own(-300, 10)}}, 500},
		{"a sold-out discount comes back", []Group{{Min: 0, Max: 1, Choices: []Choice{{PriceMinor: -400}}}}, 600},
	} {
		if got := LowestPrice(1000, c.groups); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestGroupsOfAnItem(t *testing.T) {
	cheese := func(name string) Group {
		return Group{Name: name, Kind: AddOn, Max: 1, Choices: []Choice{{Name: "Cheese", AddOnID: "cheese", PriceMinor: 50, Available: true}}}
	}
	many := make([]Group, MaxGroupsPerItem+1)
	for i := range many {
		many[i] = Group{Name: string(rune('a' + i)), Max: 1, Choices: own(0)}
	}
	for _, c := range []struct {
		name   string
		lowest int
		groups []Group
		want   string
	}{
		{"fine", 100, []Group{{Name: "Size", Min: 1, Max: 1, Choices: own(0, 10)}, cheese("Extras")}, ""},
		{"ten groups", 100, many[:MaxGroupsPerItem], ""},
		{"eleven groups", 100, many, "TOO_MANY_GROUPS"},
		{"one name twice", 100, []Group{{Name: "Size", Max: 1, Choices: own(0)}, {Name: "size ", Max: 1, Choices: own(0)}}, "DUPLICATE_GROUP_NAME"},
		{"one add-on twice", 100, []Group{cheese("Extras"), cheese("Toppings")}, "DUPLICATE_ADD_ON_ON_ITEM"},
		{"to zero", 100, []Group{{Name: "Size", Max: 1, Choices: own(-100)}}, "OPTIONS_ZERO_OUT_DISH"},
		{"to one", 101, []Group{{Name: "Size", Max: 1, Choices: own(-100)}}, ""},
		{"compulsory and sold out", 100, []Group{{Name: "Size", Min: 1, Max: 1, Choices: []Choice{{Name: "S"}}}}, "REQUIRED_GROUP_UNSATISFIABLE"},
	} {
		if got := code(Groups("Pilau", c.lowest, c.groups)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestActivationNamesWhatIsMissing(t *testing.T) {
	if Activation("Pilau", 1, true) != nil {
		t.Error("a complete item")
	}
	var e *httpx.Error
	if err := Activation("", 0, false); !errors.As(err, &e) || e.Code != "ITEM_INCOMPLETE" || len(e.Fields) != 3 {
		t.Errorf("%+v", err)
	}
}

func TestContentKey(t *testing.T) {
	a := ContentKey(" Hot  Sauces", nil, []string{"Mild", "HOT"})
	if a != ContentKey("hot sauces", p2(" "), []string{"hot", "mild", "Hot "}) {
		t.Error("the same words")
	}
	if a == ContentKey("hot sauces", p2("new"), []string{"hot", "mild"}) || a == ContentKey("hot sauces", nil, []string{"hot"}) {
		t.Error("other words")
	}
}

func TestNextReview(t *testing.T) {
	blocked, cleared, edited := GroupChange{Blocked: true}, GroupChange{}, GroupChange{Blocked: true, Rescreened: true}
	r := func(status string, sentBack bool, flags ...string) Review {
		return Review{Status: status, Flags: flags, SentBack: sentBack}
	}
	const n, g = FlagName, FlagGroup
	for _, c := range []struct {
		name   string
		from   Review
		change GroupChange
		want   Review
		moved  bool
	}{
		{"a group blocks a clean item", r(AutoApproved, false), blocked, r(Flagged, false, g), true},
		{"the only reason clears", r(Flagged, false, g), cleared, r(AutoApproved, false), true},
		{"its own words remain", r(Flagged, false, n, g), cleared, r(Flagged, false, n), true},
		{"still blocked", r(Flagged, false, g), blocked, r(Flagged, false, g), false},
		{"nothing", r(AutoApproved, false), cleared, r(AutoApproved, false), false},
		{"an approval gives way", r(ManuallyApproved, false), blocked, r(Flagged, false, g), true},
		{"an approval is kept", r(ManuallyApproved, false, g), cleared, r(ManuallyApproved, false), true},
		{"a send-back answered through the group", r(ManuallyRejected, true, g), cleared, r(Flagged, true), true},
		{"answered, and flagged again", r(ManuallyRejected, true, g), edited, r(Flagged, true, g), true},
		{"a send-back about its own words", r(ManuallyRejected, true, n), cleared, r(ManuallyRejected, true, n), false},
		{"a new block on a send-back", r(ManuallyRejected, true), blocked, r(ManuallyRejected, true, g), true},
		{"a block put back is no answer", r(ManuallyRejected, true, g), blocked, r(ManuallyRejected, true, g), false},
		{"answered, so an admin's to clear", r(Flagged, true), cleared, r(Flagged, true), false},
		{"answered, and edited again", r(Flagged, true), GroupChange{Rescreened: true}, r(Flagged, true), false},
		{"answered, and a shared group approved", r(Flagged, true, g), cleared, r(Flagged, true), true},
		{"answered, and blocked", r(Flagged, true), blocked, r(Flagged, true, g), true},
		{"a wrong row corrects itself", r(AutoApproved, false, g), blocked, r(Flagged, false, g), true},
	} {
		got, moved := NextReview(c.from, c.change)
		if got.Status != c.want.Status || got.SentBack != c.want.SentBack || strings.Join(got.Flags, ",") != strings.Join(c.want.Flags, ",") || moved != c.moved {
			t.Errorf("%s: %+v %v, want %+v %v", c.name, got, moved, c.want, c.moved)
		}
	}
	if Visible(Flagged) || Visible(ManuallyRejected) || !Visible(AutoApproved) || !Visible(ManuallyApproved) {
		t.Error("visible")
	}
	if Approvable(nil) != nil || code(Approvable([]string{"Sauces"})) != "MODIFIER_GROUP_UNRESOLVED" {
		t.Error("approvable")
	}
}

func TestStatuses(t *testing.T) {
	all := []string{Draft, Active, Archived}
	allowed := 0
	for _, from := range all {
		for _, to := range all {
			if MerchantTransition(from, to) == nil {
				allowed++
			}
		}
	}
	if allowed != 3 || MerchantTransition(Active, Draft) == nil || MerchantTransition(Draft, Archived) == nil {
		t.Errorf("%d merchant transitions", allowed)
	}
	names := map[string]string{}
	platform := []string{Active, Suspended, Banned}
	for _, from := range platform {
		for _, to := range platform {
			if a, err := Sanction(from, to); err == nil {
				names[from+">"+to] = a
			} else if from == to && code(err) != "ALREADY_IN_STATE" {
				t.Error(err)
			}
		}
	}
	if !reflect.DeepEqual(names, map[string]string{"ACTIVE>SUSPENDED": "suspend", "SUSPENDED>ACTIVE": "reinstate", "ACTIVE>BANNED": "ban", "SUSPENDED>BANNED": "ban", "BANNED>ACTIVE": "unban"}) {
		t.Error(names)
	}
	if _, err := Sanction(Active, "NONSENSE"); code(err) != "INVALID_STATUS_TRANSITION" {
		t.Error(err)
	}
}

func TestOfferingControls(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	on, hidden, suspended := Offering{Status: Active}, Offering{Status: Active, HiddenAt: &now}, Offering{Status: Suspended, SuspendedAt: &now}
	gone := func(o Offering) Offering { o.Removed = true; return o }
	for _, c := range []struct {
		name   string
		from   Offering
		action string
		want   string
		to     Offering
	}{
		{"hide", on, "hide", "", hidden},
		{"unhide", hidden, "unhide", "", on},
		{"suspend", on, "suspend", "", suspended},
		{"reinstate", suspended, "reinstate", "", on},
		{"hide twice", hidden, "hide", "ALREADY_IN_STATE", hidden},
		{"unhide what is shown", on, "unhide", "ALREADY_IN_STATE", on},
		{"suspend twice", suspended, "suspend", "ALREADY_IN_STATE", suspended},
		{"reinstate what is on", on, "reinstate", "INVALID_STATUS_TRANSITION", on},
		{"suspend a banned one", Offering{Status: Banned}, "suspend", "INVALID_STATUS_TRANSITION", Offering{Status: Banned}},
		{"hide a withdrawn one", gone(on), "hide", "LISTING_REMOVED", gone(on)},
		{"suspend a withdrawn one", gone(on), "suspend", "LISTING_REMOVED", gone(on)},
		{"unhide a withdrawn one", gone(hidden), "unhide", "", gone(on)},
		{"reinstate a withdrawn one", gone(suspended), "reinstate", "", gone(on)},
		{"hide a suspended one", suspended, "hide", "", Offering{Status: Suspended, SuspendedAt: &now, HiddenAt: &now}},
	} {
		got, err := c.from.Control(c.action, now)
		if code(err) != c.want || !reflect.DeepEqual(got, c.to) {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	clean := Item{Status: Active, AdminStatus: Active, Review: AutoApproved}
	with := func(f func(*Item)) Item { i := clean; f(&i); return i }
	for want, got := range map[string][]string{
		"":                   on.Blockers(clean),
		"LISTING_REMOVED":    gone(on).Blockers(clean),
		"LISTING_HIDDEN":     hidden.Blockers(clean),
		"LISTING_SUSPENDED":  suspended.Blockers(clean),
		"DISH_DELETED":       on.Blockers(with(func(i *Item) { i.Deleted = true })),
		"DISH_DRAFT":         on.Blockers(with(func(i *Item) { i.Status = Draft })),
		"DISH_ARCHIVED":      on.Blockers(with(func(i *Item) { i.Status = Archived })),
		"DISH_SUSPENDED":     on.Blockers(with(func(i *Item) { i.AdminStatus = Suspended })),
		"DISH_BANNED":        on.Blockers(with(func(i *Item) { i.AdminStatus = Banned })),
		"DISH_UNDER_REVIEW":  on.Blockers(with(func(i *Item) { i.Review = Flagged })),
		"DISH_SENT_BACK":     on.Blockers(with(func(i *Item) { i.Review = ManuallyRejected })),
		"OPTIONS_UNRESOLVED": on.Blockers(with(func(i *Item) { i.GroupUnsolved = true })),
		"COMBO_INCOMPLETE":   on.Blockers(with(func(i *Item) { i.Incomplete = true })),
		"NOT_ON_MENU":        on.Blockers(with(func(i *Item) { i.OffMenu = true })),
		"SECTION_HIDDEN":     on.Blockers(with(func(i *Item) { i.SectionHidden = true })),
	} {
		if strings.Join(got, ",") != want {
			t.Errorf("%v, want %q", got, want)
		}
	}
}
