package items

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// The parts of a combo (architecture §9): each is one pick from a list of the
// merchant's own items, compulsory or not. The combo has one price, and a pick
// may add to it; a picked item keeps its own choices, and their prices.

var (
	errGroupsOnCombo = refuse(http.StatusBadRequest, "COMBO_HAS_NO_GROUPS", "A combo has no choices of its own: the items in it keep theirs.")
	errNotCombo      = refuse(http.StatusBadRequest, "NOT_A_COMBO", "Only a combo is made of other items. Create a combo instead.")
	errNested        = refuse(http.StatusBadRequest, "COMBO_IN_COMBO", "A combo can't be part of another combo.")
	errPickTwice     = refuse(http.StatusBadRequest, "DUPLICATE_SLOT_ITEM", "The same item appears twice in one part of the combo.")
	errSlot          = refuse(http.StatusNotFound, "SLOT_NOT_FOUND", "One of the combo's parts doesn't exist any more. Reload and try again.")
)

// cleanSlots checks what needs no database.
func (b *body) cleanSlots() (err error) {
	if b.IsCombo && len(b.GroupIDs) > 0 {
		return errGroupsOnCombo
	}
	if len(b.Slots) > rules.MaxSlots {
		return refuse(http.StatusBadRequest, "TOO_MANY_SLOTS", "A combo can have up to "+strconv.Itoa(rules.MaxSlots)+" parts.")
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i := range b.Slots {
		s := &b.Slots[i]
		if s.Name, err = rules.Name(s.Name, "A part of a combo", rules.MaxSlotName); err != nil {
			return err
		}
		if names[rules.Fold(s.Name)] {
			return refuse(http.StatusBadRequest, "DUPLICATE_SLOT_NAME", "Two parts of the combo are called \""+s.Name+"\".")
		}
		names[rules.Fold(s.Name)] = true
		if s.ID != "" && ids[s.ID] {
			return errSlot
		}
		ids[s.ID] = true
		if len(s.Items) > rules.MaxSlotItems {
			return refuse(http.StatusBadRequest, "TOO_MANY_SLOT_ITEMS", "A part of a combo can offer up to "+strconv.Itoa(rules.MaxSlotItems)+" items.")
		}
		seen := map[string]bool{}
		for _, x := range s.Items {
			if seen[x.ItemID] {
				return errPickTwice
			}
			seen[x.ItemID] = true
			if _, err := rules.ExtraPrice(x.UpchargeMinor); err != nil {
				return refuse(http.StatusBadRequest, "INVALID_PRICE", "What an item adds to a combo's price is zero or more.")
			}
		}
	}
	return nil
}

// parts checks the submitted parts against what there is: the merchant's own
// items, none of them a combo.
func parts(ctx context.Context, c *core.Change, item sqlc.MenuItem, b *body) error {
	if !item.IsCombo {
		if len(b.Slots) > 0 {
			return errNotCombo
		}
		return nil
	}
	if len(b.GroupIDs) > 0 {
		return errGroupsOnCombo
	}
	ids := []string{}
	for _, s := range b.Slots {
		for _, x := range s.Items {
			ids = append(ids, x.ItemID)
		}
	}
	ids = rules.Unique(ids)
	own, err := c.Q.OwnItems(ctx, sqlc.OwnItemsParams{Ids: ids, MerchantID: c.MerchantID})
	if err != nil {
		return err
	}
	if len(own) != len(ids) {
		return core.ErrItemNotFound
	}
	if slices.ContainsFunc(own, func(x sqlc.OwnItemsRow) bool { return x.IsCombo }) {
		return errNested
	}
	return nil
}

// saveSlots writes the parts in the submitted order; one that stays keeps its
// id. renamed: their words are not the ones that were screened.
func saveSlots(ctx context.Context, c *core.Change, item sqlc.MenuItem, b *body) (renamed bool, err error) {
	if !item.IsCombo {
		return false, nil
	}
	has, err := c.Q.SlotsOfCombos(ctx, []string{item.ID})
	if err != nil {
		return false, err
	}
	keep, was, is := []string{}, []string{}, []string{}
	for _, s := range has {
		was = append(was, rules.Fold(s.Name))
	}
	for _, s := range b.Slots {
		is = append(is, rules.Fold(s.Name))
		if s.ID != "" {
			keep = append(keep, s.ID)
		}
	}
	if err := c.Q.DropSlots(ctx, sqlc.DropSlotsParams{ComboID: item.ID, Keep: keep}); err != nil {
		return false, err
	}
	for i, s := range b.Slots {
		id, at := s.ID, int32(i) //nolint:gosec // at most MaxSlots
		if id == "" {
			if id, err = c.Q.InsertSlot(ctx, sqlc.InsertSlotParams{ComboID: item.ID, MerchantID: c.MerchantID, Name: s.Name, IsRequired: s.Required, Position: at, Now: store.TS(c.Now)}); err != nil {
				return false, err
			}
		} else if n, err := c.Q.UpdateSlot(ctx, sqlc.UpdateSlotParams{ID: id, ComboID: item.ID, Name: s.Name, IsRequired: s.Required, Position: at, Now: store.TS(c.Now)}); err != nil {
			return false, err
		} else if n == 0 {
			return false, errSlot
		}
		if err := c.Q.ClearSlotItems(ctx, id); err != nil {
			return false, err
		}
		for n, x := range s.Items {
			if err := c.Q.AddSlotItem(ctx, sqlc.AddSlotItemParams{SlotID: id, MenuItemID: x.ItemID, MerchantID: c.MerchantID,
				UpchargeMinor: int32(*x.UpchargeMinor), Position: int32(n)}); err != nil { //nolint:gosec // bounded by the rules
				return false, err
			}
		}
	}
	slices.Sort(was)
	slices.Sort(is)
	return !slices.Equal(was, is), nil
}
