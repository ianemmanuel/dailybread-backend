package rules

import (
	"encoding/json"
	"os"
	"testing"
)

// The Express backend runs the same file (modules/meals/lib/testdata/prices.json)
// until the storefront and the cart are Go's.
func TestSharedPrices(t *testing.T) {
	b, err := os.ReadFile("testdata/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name           string
		BasePriceMinor int
		Rule           PriceRule
		ListPriceMinor *int
	}
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) == 0 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		rule, err := c.Rule.Clean()
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		got, err := rule.At(c.BasePriceMinor)
		if c.ListPriceMinor == nil {
			if code(err) != "INVALID_PRICE" {
				t.Errorf("%s: %d %v, want a refusal", c.Name, got, err)
			}
		} else if err != nil || got != *c.ListPriceMinor {
			t.Errorf("%s: %d %v, want %d", c.Name, got, err, *c.ListPriceMinor)
		}
	}
}

func TestPriceRules(t *testing.T) {
	for name, c := range map[string]struct {
		rule PriceRule
		want string
	}{
		"inherited":                 {Inherit, ""},
		"no mode":                   {PriceRule{}, "INVALID_FIELD"},
		"inherited, with an amount": {PriceRule{Mode: Inherited, AmountMinor: p(5)}, "INVALID_FIELD"},
		"exact, without one":        {PriceRule{Mode: Exact}, "INVALID_FIELD"},
		"exact, with a percentage":  {PriceRule{Mode: Exact, AmountMinor: p(5), Bps: p(5)}, "INVALID_FIELD"},
		"exact nothing":             {PriceRule{Mode: Exact, AmountMinor: p(0)}, "INVALID_PRICE"},
		"fixed nothing":             {PriceRule{Mode: Fixed, AmountMinor: p(0)}, "INVALID_PRICE"},
		"fixed far off":             {PriceRule{Mode: Fixed, AmountMinor: p(-MaxPriceMinor - 1)}, "INVALID_PRICE"},
		"no percent":                {PriceRule{Mode: Percentage, Bps: p(0)}, "INVALID_PRICE"},
		"all of it off":             {PriceRule{Mode: Percentage, Bps: p(-10000)}, "INVALID_PRICE"},
		"nearly all of it off":      {PriceRule{Mode: Percentage, Bps: p(-9999)}, ""},
		"a slip of the finger":      {PriceRule{Mode: Percentage, Bps: p(MaxPriceMinor + 1)}, "INVALID_PRICE"},
	} {
		if _, err := c.rule.Clean(); code(err) != c.want {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if !Inherit.Same(PriceRule{Mode: Inherited}) || (PriceRule{Mode: Fixed, AmountMinor: p(5)}).Same(PriceRule{Mode: Exact, AmountMinor: p(5)}) ||
		(PriceRule{Mode: Fixed, AmountMinor: p(5)}).Same(PriceRule{Mode: Fixed, AmountMinor: p(6)}) {
		t.Error("two rules are the same when they say the same")
	}
}

func TestCombos(t *testing.T) {
	size := Group{Name: "Size", Kind: Variant, Min: 1, Max: 1, Choices: []Choice{{Name: "Small", PriceMinor: -100}, {Name: "Large", PriceMinor: 200}}}
	burger, fries := Pick{Groups: []Group{size}, OnMenu: true}, Pick{UpchargeMinor: 50, OnMenu: true}
	main := Slot{Name: "Main", Required: true, Picks: []Pick{fries, burger}}
	side := Slot{Name: "Side", Picks: []Pick{burger}}
	if got := LowestCombo(1000, []Slot{main}); got != 900 {
		t.Errorf("a compulsory part costs its cheapest pick: %d", got)
	}
	if got := LowestCombo(1000, []Slot{{Name: "Main", Required: true, Picks: []Pick{fries}}, {Name: "Side", Picks: []Pick{fries}}}); got != 1050 {
		t.Errorf("an optional part is left out unless it takes something off: %d", got)
	}
	if got := LowestCombo(1000, []Slot{main, side}); got != 800 {
		t.Errorf("an optional part that takes something off is taken: %d", got)
	}
	archived := Slot{Name: "Main", Required: true, Picks: []Pick{{}}}
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"fine":                      {Combo("Lunch", 1000, []Slot{main, side}), ""},
		"free":                      {Combo("Lunch", 100, []Slot{main}), "OPTIONS_ZERO_OUT_DISH"},
		"one unit":                  {Combo("Lunch", 101, []Slot{main}), ""},
		"an empty part":             {Combo("Lunch", 1000, []Slot{{Name: "Main"}}), "SLOT_EMPTY"},
		"a name twice":              {Combo("Lunch", 1000, []Slot{main, {Name: "main ", Picks: []Pick{fries}}}), "DUPLICATE_SLOT_NAME"},
		"too many parts":            {Combo("Lunch", 1000, make([]Slot, MaxSlots+1)), "TOO_MANY_SLOTS"},
		"too many items":            {Combo("Lunch", 1000, []Slot{{Name: "Main", Picks: make([]Pick, MaxSlotItems+1)}}), "TOO_MANY_SLOT_ITEMS"},
		"ready":                     {ComboReady([]Slot{main, side}), ""},
		"made of nothing":           {ComboReady(nil), "ITEM_INCOMPLETE"},
		"nothing to pick on sale":   {ComboReady([]Slot{archived}), "ITEM_INCOMPLETE"},
		"optional, nothing on sale": {ComboReady([]Slot{main, {Name: "Side", Picks: []Pick{{}}}}), ""},
	} {
		if code(c.err) != c.want {
			t.Errorf("%s: %v, want %q", name, c.err, c.want)
		}
	}
}
