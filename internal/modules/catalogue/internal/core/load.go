package core

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// Choice is a live choice, its add-on's state included, and the outlets that are
// out of it: until when, or a NULL time while nobody has said.
type Choice struct {
	sqlc.ChoicesOfGroupsRow
	OffAt map[string]pgtype.Timestamp
}

// Group is a live group with its live choices, add-ons included.
type Group struct {
	Row     sqlc.ModifierGroup
	Choices []Choice
}

// Slot is one part of a combo with the live items it offers.
type Slot struct {
	Row   sqlc.ComboSlot
	Picks []Pick
}

// Pick is an item a slot offers, and what it adds to the combo's price.
type Pick struct {
	UpchargeMinor int
	Item          Item
}

// Item is a live item with its groups, in its order, and where it is offered.
type Item struct {
	Row                   sqlc.MenuItem
	TypeName, SectionName string
	TypeActive            bool
	Groups                []Group
	Slots                 []Slot // of a combo
	Offerings             []sqlc.Meal
}

// Load reads live items; one that is not there is absent.
func Load(ctx context.Context, q *sqlc.Queries, ids []string) ([]Item, error) {
	if len(ids) == 0 {
		return []Item{}, nil
	}
	rows, err := q.ItemsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	links, err := q.GroupsOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	offered, err := q.OfferingsOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	groupIDs := make([]string, len(links))
	for i, l := range links {
		groupIDs[i] = l.ModifierGroup.ID
	}
	choices, err := choicesOf(ctx, q, groupIDs)
	if err != nil {
		return nil, err
	}
	out, at := make([]Item, len(rows)), map[string]int{}
	for i, r := range rows {
		out[i], at[r.MenuItem.ID] = Item{Row: r.MenuItem, TypeName: r.TypeName, TypeActive: r.TypeActive, SectionName: r.SectionName}, i
	}
	for _, l := range links {
		if i, ok := at[l.MenuItemId]; ok {
			out[i].Groups = append(out[i].Groups, Group{l.ModifierGroup, choices[l.ModifierGroup.ID]})
		}
	}
	for _, o := range offered {
		if i, ok := at[o.MenuItemId]; ok {
			out[i].Offerings = append(out[i].Offerings, o)
		}
	}
	return out, loadSlots(ctx, q, out)
}

// loadSlots fills the combos among items. A component is never a combo, so this
// goes one level down.
func loadSlots(ctx context.Context, q *sqlc.Queries, items []Item) error {
	combos := []string{}
	for _, i := range items {
		if i.Row.IsCombo {
			combos = append(combos, i.Row.ID)
		}
	}
	if len(combos) == 0 {
		return nil
	}
	slots, err := q.SlotsOfCombos(ctx, combos)
	if err != nil {
		return err
	}
	picks, err := q.ItemsOfSlots(ctx, combos)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, p := range picks {
		ids = append(ids, p.MenuItemId)
	}
	found, err := Load(ctx, q, rules.Unique(ids))
	if err != nil {
		return err
	}
	byID := map[string]Item{}
	for _, f := range found {
		byID[f.Row.ID] = f
	}
	of := map[string][]Pick{}
	for _, p := range picks {
		if c, live := byID[p.MenuItemId]; live {
			of[p.SlotId] = append(of[p.SlotId], Pick{int(p.UpchargeMinor), c})
		}
	}
	for n := range items {
		for _, s := range slots {
			if s.ComboId == items[n].Row.ID {
				items[n].Slots = append(items[n].Slots, Slot{s, of[s.ID]})
			}
		}
	}
	return nil
}

// LoadGroups reads live groups.
func LoadGroups(ctx context.Context, q *sqlc.Queries, ids []string) ([]Group, error) {
	rows, err := q.GroupsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	choices, err := choicesOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Group, len(rows))
	for i, r := range rows {
		out[i] = Group{r, choices[r.ID]}
	}
	return out, nil
}

func choicesOf(ctx context.Context, q *sqlc.Queries, groupIDs []string) (map[string][]Choice, error) {
	out := map[string][]Choice{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	rows, err := q.ChoicesOfGroups(ctx, groupIDs)
	if err != nil {
		return nil, err
	}
	off, err := q.ChoicesOff(ctx, groupIDs)
	if err != nil {
		return nil, err
	}
	at := map[string]map[string]pgtype.Timestamp{}
	for _, o := range off {
		if at[o.OptionId] == nil {
			at[o.OptionId] = map[string]pgtype.Timestamp{}
		}
		at[o.OptionId][o.OutletId] = o.Until
	}
	for _, r := range rows {
		out[r.GroupId] = append(out[r.GroupId], Choice{r, at[r.ID]})
	}
	return out, nil
}

// Rule is the group as the rules read it. An archived add-on still counts: it
// can come back.
func (g Group) Rule() rules.Group {
	out := rules.Group{ID: g.Row.ID, Name: g.Row.Name, Kind: string(g.Row.Kind), Min: int(g.Row.MinSelect), Max: int(g.Row.MaxSelect)}
	for _, c := range g.Choices {
		out.Choices = append(out.Choices, rules.Choice{Name: c.Name, PriceMinor: int(c.PriceMinor), Available: c.IsAvailable && c.AddOnAvailable, AddOnID: c.AddOnId})
	}
	return out
}

func (i Item) rules() []rules.Group {
	out := make([]rules.Group, len(i.Groups))
	for n, g := range i.Groups {
		out[n] = g.Rule()
	}
	return out
}

func (i Item) slots() []rules.Slot {
	out := make([]rules.Slot, len(i.Slots))
	for n, s := range i.Slots {
		out[n] = rules.Slot{Name: s.Row.Name, Required: s.Row.IsRequired}
		for _, p := range s.Picks {
			out[n].Picks = append(out[n].Picks, rules.Pick{UpchargeMinor: p.UpchargeMinor, Groups: p.Item.rules(),
				OnMenu: p.Item.Row.Status == rules.Active && p.Item.Row.AdminStatus == rules.Active})
		}
	}
	return out
}

// RuleOf is how an outlet prices an item.
func RuleOf(o sqlc.Meal) rules.PriceRule {
	return RuleFrom(o.PriceMinorOverride, o.PriceAdjustmentMinor, o.PriceAdjustmentBps)
}

// RuleFrom is the rule three columns hold; at most one of them is set.
func RuleFrom(exact, fixed, bps pgtype.Int4) rules.PriceRule {
	switch {
	case exact.Valid:
		return rules.PriceRule{Mode: rules.Exact, AmountMinor: Int(exact)}
	case fixed.Valid:
		return rules.PriceRule{Mode: rules.Fixed, AmountMinor: Int(fixed)}
	case bps.Valid:
		return rules.PriceRule{Mode: rules.Percentage, Bps: Int(bps)}
	}
	return rules.Inherit
}

// Columns are a rule as it is stored.
func Columns(r rules.PriceRule) (exact, fixed, bps pgtype.Int4) {
	switch r.Mode {
	case rules.Exact:
		exact = Int4(r.AmountMinor)
	case rules.Fixed:
		fixed = Int4(r.AmountMinor)
	case rules.Percentage:
		bps = Int4(r.Bps)
	}
	return exact, fixed, bps
}

// lowestList is the lowest the item is listed at where it is offered, or its own
// price where it is offered nowhere: what the floor must hold at.
func (i Item) lowestList() int {
	base := int(i.Row.BasePriceMinor)
	if len(i.Offerings) == 0 {
		return base
	}
	low := RuleOf(i.Offerings[0]).List(base)
	for _, o := range i.Offerings[1:] {
		low = min(low, RuleOf(o).List(base))
	}
	return low
}

// Lowest is the least a customer could pay for the item anywhere.
func (i Item) Lowest() int {
	if i.Row.IsCombo {
		return rules.LowestCombo(i.lowestList(), i.slots())
	}
	return rules.LowestPrice(i.lowestList(), i.rules())
}

// Prices refuses an item one of whose outlets would sell it for no price. It
// holds for a draft too: a price nobody can charge is never stored.
func (i Item) Prices() error {
	for _, o := range i.Offerings {
		if _, err := RuleOf(o).At(int(i.Row.BasePriceMinor)); err != nil {
			return err
		}
	}
	return nil
}

// Check is whether the item, with its groups or its parts, may be on the menu.
func (i Item) Check() error {
	if err := i.Prices(); err != nil {
		return err
	}
	if i.Row.IsCombo {
		return rules.Combo(i.Row.Name, i.lowestList(), i.slots())
	}
	return rules.Groups(i.Row.Name, i.lowestList(), i.rules())
}

// Ready is whether the item may go on the menu, or stay there as it was edited.
func (i Item) Ready() error {
	if err := rules.Activation(i.Row.Name, int(i.Row.BasePriceMinor), i.Row.TypeId.Valid); err != nil {
		return err
	}
	if i.Row.IsCombo {
		if err := rules.ComboReady(i.slots()); err != nil {
			return err
		}
	}
	return i.Check()
}

// ─── What can be had at one outlet now ───────────────────────────────────────

// Off reports whether a switch thrown until then (NULL: until someone says) is
// still off.
func Off(until pgtype.Timestamp, now time.Time) bool { return !until.Valid || until.Time.After(now) }

// SameTime compares two nullable times.
func SameTime(a, b pgtype.Timestamp) bool {
	return a.Valid == b.Valid && (!a.Valid || a.Time.Equal(b.Time))
}

// Has is whether an outlet has an item it offers: not sold out, or back by now.
func Has(o sqlc.Meal, now time.Time) bool { return o.IsAvailable || !Off(o.SoldOutUntil, now) }

// offeredTo is whether a choice can be picked at an outlet.
func (c Choice) offeredTo(outletID string, now time.Time) bool {
	if !c.IsAvailable || !c.AddOnAvailable || c.AddOnArchived || (c.AddOnId != "" && !rules.Visible(c.AddOnReview)) {
		return false
	}
	until, off := c.OffAt[outletID]
	return !off || !Off(until, now)
}

// Missing are the compulsory choices, or parts of a combo, an outlet has too
// little of for anyone to order the item there now. Derived, never stored: it
// is back when they are.
func (i Item) Missing(outletID string, now time.Time) []string {
	out := []string{}
	for _, g := range i.Groups {
		n := 0
		for _, c := range g.Choices {
			if c.offeredTo(outletID, now) {
				n++
			}
		}
		if n < int(g.Row.MinSelect) {
			out = append(out, g.Row.Name)
		}
	}
	for _, s := range i.Slots {
		if s.Row.IsRequired && !slices.ContainsFunc(s.Picks, func(p Pick) bool { return p.Item.orderable(outletID, now) }) {
			out = append(out, s.Row.Name)
		}
	}
	return out
}

// orderable is whether a customer could be sold the item at an outlet now.
func (i Item) orderable(outletID string, now time.Time) bool {
	if i.Row.Status != rules.Active || i.Row.AdminStatus != rules.Active || !rules.Visible(string(i.Row.ReviewStatus)) ||
		slices.ContainsFunc(i.Groups, func(g Group) bool { return !rules.Visible(string(g.Row.ReviewStatus)) }) {
		return false
	}
	return slices.ContainsFunc(i.Offerings, func(o sqlc.Meal) bool {
		return o.OutletId == outletID && o.AdminStatus == rules.Active && !o.AdminHiddenAt.Valid && Has(o, now)
	}) && len(i.Missing(outletID, now)) == 0
}

// Int is a nullable integer as a pointer.
func Int(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

// Int4 is a pointer as a nullable integer.
func Int4(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true} //nolint:gosec // bounded by the rules
}

// Str is a nullable text as a pointer.
func Str(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}
