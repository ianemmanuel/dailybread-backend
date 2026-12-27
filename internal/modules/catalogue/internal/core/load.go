package core

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
)

// Group is a live group with its live choices, add-ons included.
type Group struct {
	Row     sqlc.ModifierGroup
	Choices []sqlc.ChoicesOfGroupsRow
}

// Item is a live item with its groups, in its order, and where it is offered.
type Item struct {
	Row                   sqlc.MenuItem
	TypeName, SectionName string
	TypeActive            bool
	Groups                []Group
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
	return out, nil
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

func choicesOf(ctx context.Context, q *sqlc.Queries, groupIDs []string) (map[string][]sqlc.ChoicesOfGroupsRow, error) {
	out := map[string][]sqlc.ChoicesOfGroupsRow{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	rows, err := q.ChoicesOfGroups(ctx, groupIDs)
	for _, r := range rows {
		out[r.GroupId] = append(out[r.GroupId], r)
	}
	return out, err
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

func (i Item) lowestList() int {
	prices := make([]*int, len(i.Offerings))
	for n, o := range i.Offerings {
		prices[n] = Int(o.PriceMinorOverride)
	}
	return rules.LowestListPrice(int(i.Row.BasePriceMinor), prices)
}

// Lowest is the least a customer could pay for the item anywhere.
func (i Item) Lowest() int { return rules.LowestPrice(i.lowestList(), i.rules()) }

// Check is whether the item, with its groups, may be on the menu.
func (i Item) Check() error { return rules.Groups(i.Row.Name, i.lowestList(), i.rules()) }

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
