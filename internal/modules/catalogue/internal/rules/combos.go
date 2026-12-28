package rules

import (
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Limits of a combo.
const (
	MaxSlots     = 10
	MaxSlotItems = 30
	MaxSlotName  = 60
)

// Slot is one pick of a combo: which items, and what each adds to its price.
type Slot struct {
	Name     string
	Required bool
	Picks    []Pick
}

// Pick is an item a slot offers.
type Pick struct {
	UpchargeMinor int
	Groups        []Group // the item's own: its choices, and their prices, stay in a combo
	// OnMenu: it is one the merchant sells now.
	OnMenu bool
}

func (s Slot) cheapest() int {
	low, any := 0, false
	for _, p := range s.Picks {
		if v := LowestPrice(p.UpchargeMinor, p.Groups); !any || v < low {
			low, any = v, true
		}
	}
	if !s.Required {
		return min(low, 0)
	}
	return low
}

// LowestCombo is the least a customer could pay for a combo listed at price.
func LowestCombo(price int, slots []Slot) int {
	for _, s := range slots {
		price += s.cheapest()
	}
	return price
}

// Combo checks a combo's slots together, and that no legal selection brings it,
// listed at lowest, to zero or below.
func Combo(name string, lowest int, slots []Slot) error {
	if len(slots) > MaxSlots {
		return bad("TOO_MANY_SLOTS", "A combo can have up to %d parts.", MaxSlots)
	}
	names := map[string]bool{}
	for _, s := range slots {
		if names[Fold(s.Name)] {
			return bad("DUPLICATE_SLOT_NAME", "%q would have two parts called %q.", name, s.Name)
		}
		names[Fold(s.Name)] = true
		if len(s.Picks) == 0 {
			return bad("SLOT_EMPTY", "Add at least one item to %q.", s.Name)
		}
		if len(s.Picks) > MaxSlotItems {
			return bad("TOO_MANY_SLOT_ITEMS", "A part of a combo can offer up to %d items.", MaxSlotItems)
		}
	}
	if LowestCombo(lowest, slots) <= 0 {
		return bad("OPTIONS_ZERO_OUT_DISH", "With these choices a customer could bring %q to zero or below. Raise its price or reduce the discounts.", name)
	}
	return nil
}

// ComboReady checks a combo that is about to go on sale, or is: something to
// pick, and from every compulsory part something that is on the menu itself.
func ComboReady(slots []Slot) error {
	var missing []httpx.FieldError
	if len(slots) == 0 {
		missing = append(missing, httpx.FieldError{Field: "slots", Message: "Add what the combo is made of."})
	}
	for _, s := range slots {
		on := !s.Required
		for _, p := range s.Picks {
			on = on || p.OnMenu
		}
		if !on {
			missing = append(missing, httpx.FieldError{Field: "slots", Message: "Nothing in \"" + s.Name + "\" is on the menu."})
		}
	}
	if len(missing) == 0 {
		return nil
	}
	e := bad("ITEM_INCOMPLETE", "This combo isn't ready to go on the menu yet.")
	e.Fields = missing
	return e
}
