package rules

import "slices"

// How an outlet prices an item (architecture §7.3).
const (
	Inherited  = "INHERITED"  // the item's own price
	Exact      = "EXACT"      // a price of the outlet's own
	Fixed      = "FIXED"      // an amount above or below the item's price
	Percentage = "PERCENTAGE" // a share above or below it, in basis points
)

// PriceRule is what an outlet asks for an item, as stated and never as computed:
// under the last two its price follows the item's.
type PriceRule struct {
	Mode string `json:"mode"`
	// AmountMinor is an EXACT price, or a FIXED difference, which may be negative.
	AmountMinor *int `json:"amountMinor"`
	Bps         *int `json:"bps"`
}

// Inherit is the rule of an outlet that has none.
var Inherit = PriceRule{Mode: Inherited}

const whole = 10_000 // 100% in basis points

// Clean checks a submitted rule by itself: whether its price is one depends on
// the item (At).
func (r PriceRule) Clean() (PriceRule, error) {
	if !slices.Contains([]string{Inherited, Exact, Fixed, Percentage}, r.Mode) {
		return r, bad("INVALID_FIELD", "Choose how this outlet's price is set.")
	}
	if (r.AmountMinor != nil) != (r.Mode == Exact || r.Mode == Fixed) || (r.Bps != nil) != (r.Mode == Percentage) {
		return r, bad("INVALID_FIELD", "Send an amount for a price or a difference, a percentage for a percentage, and neither for the item's own price.")
	}
	switch r.Mode {
	case Exact:
		_, err := Price(r.AmountMinor)
		return r, err
	case Fixed:
		if v := *r.AmountMinor; v == 0 {
			return r, bad("INVALID_PRICE", "A difference of nothing is the item's own price. Choose that instead.")
		} else if v > MaxPriceMinor || v < -MaxPriceMinor {
			return r, bad("INVALID_PRICE", "That price looks wrong. Please check it.")
		}
	case Percentage:
		if v := *r.Bps; v == 0 {
			return r, bad("INVALID_PRICE", "A difference of nothing is the item's own price. Choose that instead.")
		} else if v <= -whole {
			return r, bad("INVALID_PRICE", "A price can't be lowered by 100%% or more.")
		} else if v > MaxPriceMinor {
			return r, bad("INVALID_PRICE", "That price looks wrong. Please check it.")
		}
	}
	return r, nil
}

// Same reports whether two rules say the same.
func (r PriceRule) Same(o PriceRule) bool {
	eq := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return r.Mode == o.Mode && eq(r.AmountMinor, o.AmountMinor) && eq(r.Bps, o.Bps)
}

// List is what the item is listed at under the rule, for an item priced at base.
// A percentage is rounded half up to the smallest unit of the currency, as
// Finance rounds (product ADR-0004). The Merchant Portal previews the same rule
// while a price is typed, and is held equal by a copy of testdata/prices.json.
func (r PriceRule) List(base int) int {
	switch r.Mode {
	case Exact:
		return *r.AmountMinor
	case Fixed:
		return base + *r.AmountMinor
	case Percentage:
		return (base*(whole+*r.Bps) + whole/2) / whole // never negative: Clean keeps bps above -100%
	}
	return base
}

// At is List, refused when it is no price: below the smallest unit, or above the ceiling.
func (r PriceRule) At(base int) (int, error) {
	p := r.List(base)
	switch {
	case p < 1:
		return 0, bad("INVALID_PRICE", "With that difference an outlet would sell this for nothing or less. Raise the price or reduce the difference.")
	case p > MaxPriceMinor:
		return 0, bad("INVALID_PRICE", "With that difference an outlet's price looks wrong. Please check it.")
	}
	return p, nil
}
