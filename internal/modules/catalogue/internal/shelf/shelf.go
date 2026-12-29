// Package shelf is what customers are shown of the catalogue: the listable
// offerings of outlets (store/queries/sellable.sql decides which), as each outlet
// arranges and prices them, and what can be had of them at an instant. It leaves
// out everything customers do not see: words that were not cleared, withheld
// choices, and why.
//
// It says nothing of the outlet itself (whether it trades or is open: Merchant
// Management), of offers (Promotions) or of tax (Tax).
package shelf

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/serving"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Place is an outlet as its catalogue is read: its clock, and when it is open.
type Place struct {
	ID       string
	Timezone string
	Open     schedule.Hours // nil: not asked about
}

// Ask is what to read, and for when.
type Ask struct {
	Places []Place
	// At is when it would be had: now, or the time an order is for.
	At time.Time
	// Offerings narrows it to these; nil is everything.
	Offerings []string
	// Feed leaves out what is not needed to choose among many: photos, allergens,
	// menus and next times.
	Feed bool
}

// Outlet is what one outlet shows.
type Outlet struct {
	Menus    []Menu
	Sections []Section // in its order, only those with something in them
	Items    []Item    // in the order of the sections, then the merchant's; without a section last
}

// Menu is a published menu.
type Menu struct {
	ID          string
	Name        string
	Description *string
	Image       *Image
	Serving     Serving
}

// Section is a heading.
type Section struct{ ID, Name string }

// Serving is when something is served, by the menus alone.
type Serving struct {
	Now    bool
	Until  *time.Time // nil: it does not end
	NextAt *time.Time // nil: now, or nobody can say
}

// Image is a public photo.
type Image struct {
	URL, Blur     string
	Width, Height int
}

// Allergen is one that was declared: CONTAINS or MAY_CONTAIN.
type Allergen struct{ ID, Name, Presence string }

// Tag names a cuisine, a dietary tag or a dish type.
type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Item is an item as an outlet sells it.
type Item struct {
	OfferingID, ItemID, OutletID, MerchantID string
	Name                                     string
	Description, PortionSize, Ingredients    *string
	PrepTimeMinutes                          *int
	PriceMinor                               int // its list price at this outlet
	TaxCategoryID                            string
	SectionID                                string // "" for none
	MenuIDs                                  []string
	Position                                 int
	Cuisines, DietaryTags                    []Tag
	DishTypes                                []Tag // the merchant's order; none that was withdrawn
	// Allergens: nil is "not declared", which is never "none"; empty is "declared: none".
	Allergens []Allergen
	Images    []Image
	Groups    []Group
	IsCombo   bool
	Slots     []Slot

	// SoldOut at the instant asked for; BackAt is when it returns by itself.
	SoldOut bool
	BackAt  *time.Time
	Serving Serving
	// Short names the compulsory choices, or parts, it has too little of.
	Short []string
}

// Orderable is whether it can be had then, as far as the catalogue goes.
func (i Item) Orderable() bool { return !i.SoldOut && i.Serving.Now && len(i.Short) == 0 }

// Group is a group of choices.
type Group struct {
	ID, Name, Kind string
	Description    *string
	Min, Max       int
	Choices        []Choice
}

// Choice is one of them.
type Choice struct {
	ID, Name   string
	PriceMinor int // what it adds, or takes off
	Available  bool
	BackAt     *time.Time
	AddOnID    string
	// Declares: it is an add-on, whose allergens are its own (as an item's).
	Declares  bool
	Allergens []Allergen
}

// Slot is a part of a combo.
type Slot struct {
	ID, Name string
	Required bool
	Picks    []Pick
}

// Pick is an item a part offers, with its own choices.
type Pick struct {
	ItemID, OfferingID, Name string
	Description              *string
	UpchargeMinor            int
	Available                bool
	BackAt                   *time.Time
	Image                    *Image
	Allergens                []Allergen
	Groups                   []Group
}

// Reader reads shelves.
type Reader struct{ Images *images.Service }

// Read is what each outlet shows, by outlet id; one with nothing listable is
// absent. Everything is read on db.
func (r Reader) Read(ctx context.Context, db store.DB, ask Ask) (map[string]Outlet, error) {
	q, ids := sqlc.New(db), make([]string, len(ask.Places))
	for i, p := range ask.Places {
		ids[i] = p.ID
	}
	listed, err := store.Listable(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	want := []string{}
	for _, id := range ids {
		for _, o := range listed[id] {
			if ask.Offerings == nil || slices.Contains(ask.Offerings, o) {
				want = append(want, o)
			}
		}
	}
	if len(want) == 0 {
		return map[string]Outlet{}, nil
	}
	b, err := r.load(ctx, q, ask, ids, want)
	if err != nil {
		return nil, err
	}
	out := map[string]Outlet{}
	for _, p := range ask.Places {
		if o, any := b.outlet(p); any {
			out[p.ID] = o
		}
	}
	return out, nil
}

// book is everything read for one answer.
type book struct {
	ask       Ask
	items     map[string]core.Item
	offered   map[string][]sqlc.Meal // by outlet
	sections  map[string][]sqlc.SectionsOfOutletsRow
	menus     map[string]serving.Outlet
	photos    map[string][]Image
	cuisines  map[string][]Tag
	tags      map[string][]Tag
	dishes    map[string][]Tag
	allergens map[string][]Allergen
	addOns    map[string]sqlc.AddOn
	addOnHas  map[string][]Allergen
	image     func(sqlc.CatalogueMenu) *Image
}

func (r Reader) load(ctx context.Context, q *sqlc.Queries, ask Ask, outletIDs, offeringIDs []string) (*book, error) {
	b := &book{ask: ask, items: map[string]core.Item{}, offered: map[string][]sqlc.Meal{}, sections: map[string][]sqlc.SectionsOfOutletsRow{},
		photos: map[string][]Image{}, cuisines: map[string][]Tag{}, tags: map[string][]Tag{}, dishes: map[string][]Tag{}, allergens: map[string][]Allergen{},
		addOns: map[string]sqlc.AddOn{}, addOnHas: map[string][]Allergen{}}
	b.image = func(m sqlc.CatalogueMenu) *Image { return one(r.Images.MenuView(m)) }
	offerings, err := q.OfferingsByID(ctx, offeringIDs)
	if err != nil {
		return nil, err
	}
	seen, itemIDs := map[string]bool{}, []string{}
	for _, o := range offerings {
		b.offered[o.OutletId] = append(b.offered[o.OutletId], o)
		if !seen[o.MenuItemId] {
			seen[o.MenuItemId], itemIDs = true, append(itemIDs, o.MenuItemId)
		}
	}
	found, err := core.Load(ctx, q, itemIDs)
	if err != nil {
		return nil, err
	}
	addOns := []string{}
	note := func(i core.Item) {
		for _, g := range i.Groups {
			for _, c := range g.Choices {
				if c.AddOnId != "" && !slices.Contains(addOns, c.AddOnId) {
					addOns = append(addOns, c.AddOnId)
				}
			}
		}
	}
	described := slices.Clone(itemIDs) // the items, and what their combos are made of
	for _, i := range found {
		b.items[i.Row.ID] = i
		if ask.Feed {
			continue
		}
		note(i)
		for _, s := range i.Slots {
			for _, p := range s.Picks {
				note(p.Item)
				if !seen[p.Item.Row.ID] {
					seen[p.Item.Row.ID], described = true, append(described, p.Item.Row.ID)
				}
			}
		}
	}
	cuisines, err := q.CuisinesOfItems(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, c := range cuisines {
		b.cuisines[c.MenuItemId] = append(b.cuisines[c.MenuItemId], Tag{c.ID, c.Name, c.Slug})
	}
	tags, err := q.DietaryTagsOfItems(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, t := range tags {
		b.tags[t.MenuItemId] = append(b.tags[t.MenuItemId], Tag{t.ID, t.Name, t.Slug})
	}
	dishes, err := q.DishTypesOfItems(ctx, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, t := range dishes {
		if !t.Withdrawn {
			b.dishes[t.MenuItemId] = append(b.dishes[t.MenuItemId], Tag{t.ID, t.Name, t.Slug})
		}
	}
	if b.menus, err = serving.Load(ctx, q, outletIDs); err != nil {
		return nil, err
	}
	sections, err := q.SectionsOfOutlets(ctx, outletIDs)
	if err != nil {
		return nil, err
	}
	for _, s := range sections {
		b.sections[s.OutletId] = append(b.sections[s.OutletId], s)
	}
	if ask.Feed {
		return b, nil
	}
	photos, err := q.ImagesOfItems(ctx, described)
	if err != nil {
		return nil, err
	}
	for _, p := range photos {
		v := r.Images.View(p)
		if x := one(&v); x != nil {
			b.photos[p.MenuItemId] = append(b.photos[p.MenuItemId], *x)
		}
	}
	allergens, err := q.AllergensOfItems(ctx, described)
	if err != nil {
		return nil, err
	}
	for _, a := range allergens {
		b.allergens[a.MenuItemId] = append(b.allergens[a.MenuItemId], Allergen{a.ID, a.Name, a.Presence})
	}
	rows, err := q.AddOnsByID(ctx, addOns)
	if err != nil {
		return nil, err
	}
	for _, a := range rows {
		b.addOns[a.ID] = a
	}
	declared, err := q.AllergensOfAddOns(ctx, addOns)
	if err != nil {
		return nil, err
	}
	for _, a := range declared {
		b.addOnHas[a.AddOnId] = append(b.addOnHas[a.AddOnId], Allergen{a.ID, a.Name, a.Presence})
	}
	return b, nil
}

func one(v *images.View) *Image {
	if v == nil || v.URL == nil {
		return nil
	}
	return &Image{URL: *v.URL, Blur: v.BlurDataURL, Width: v.Width, Height: v.Height}
}

// declared is what was said of allergens: nil while nothing was.
func declared(at pgtype.Timestamp, list []Allergen) []Allergen {
	if !at.Valid {
		return nil
	}
	if list == nil {
		return []Allergen{}
	}
	return list
}

func (b *book) outlet(p Place) (Outlet, bool) {
	offered := b.offered[p.ID]
	if len(offered) == 0 {
		return Outlet{}, false
	}
	out, says := Outlet{Menus: []Menu{}, Sections: []Section{}, Items: []Item{}}, b.menus[p.ID]
	clock := serving.Clock{At: b.ask.At, Open: p.Open, NowOnly: b.ask.Feed}
	loc, err := schedule.Location(p.Timezone)
	if err != nil {
		// Nothing is timed on a clock nobody set: what menus serve cannot be told.
		loc = nil
	}
	clock.Loc = loc
	served := func(string) serving.Serving { return serving.Serving{} }
	if loc != nil || !says.Governed {
		served = clock.Served(says)
	}
	if loc != nil && !b.ask.Feed {
		for _, m := range says.Menus {
			if !slices.ContainsFunc(offered, func(o sqlc.Meal) bool { return m.Items[o.MenuItemId] }) {
				continue // nothing on it can be shown
			}
			v := Menu{ID: m.Row.ID, Name: rules.MenuHeading(m.Row.Name, string(m.Row.ReviewStatus)), Image: b.image(m.Row), Serving: times(clock.Menu(m))}
			if rules.Visible(string(m.Row.ReviewStatus)) {
				v.Description = core.Str(m.Row.Description)
			}
			out.Menus = append(out.Menus, v)
		}
	}
	order := map[string]int{}
	for n, s := range b.sections[p.ID] {
		order[s.ID] = n
	}
	used := map[string]bool{}
	for _, o := range offered {
		i, live := b.items[o.MenuItemId]
		if !live {
			continue
		}
		x := b.item(i, o)
		if _, known := order[x.SectionID]; !known {
			x.SectionID = ""
		}
		x.Serving = times(served(i.Row.ID))
		for _, m := range says.Menus {
			if m.Items[i.Row.ID] {
				x.MenuIDs = append(x.MenuIDs, m.Row.ID)
			}
		}
		used[x.SectionID] = true
		out.Items = append(out.Items, x)
	}
	place := func(id string) int {
		if n, known := order[id]; known {
			return n
		}
		return len(order)
	}
	slices.SortFunc(out.Items, func(x, y Item) int {
		return cmp.Or(cmp.Compare(place(x.SectionID), place(y.SectionID)), cmp.Compare(x.Position, y.Position), cmp.Compare(x.Name, y.Name), cmp.Compare(x.OfferingID, y.OfferingID))
	})
	for _, s := range b.sections[p.ID] {
		if used[s.ID] {
			out.Sections = append(out.Sections, Section{s.ID, rules.SectionHeading(s.Name, string(s.ReviewStatus))})
		}
	}
	return out, len(out.Items) > 0
}

func list[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func times(s serving.Serving) Serving {
	out := Serving{Now: s.Now}
	if s.Until != nil {
		t := time.Time(*s.Until)
		out.Until = &t
	}
	if s.NextAt != nil {
		t := time.Time(*s.NextAt)
		out.NextAt = &t
	}
	return out
}

func (b *book) item(i core.Item, o sqlc.Meal) Item {
	r, at := i.Row, b.ask.At
	section := o.SectionId.String
	if !o.SectionId.Valid {
		section = r.SectionId.String
	}
	out := Item{OfferingID: o.ID, ItemID: r.ID, OutletID: o.OutletId, MerchantID: r.MerchantId, Name: r.Name, Description: core.Str(r.Description),
		PortionSize: core.Str(r.PortionSize), Ingredients: core.Str(r.Ingredients), PrepTimeMinutes: core.Int(r.PrepTimeMinutes),
		PriceMinor: core.RuleOf(o).List(int(r.BasePriceMinor)), TaxCategoryID: r.TaxCategoryId.String, SectionID: section, MenuIDs: []string{}, Position: int(r.Position),
		Cuisines: list(b.cuisines[r.ID]), DietaryTags: list(b.tags[r.ID]), DishTypes: list(b.dishes[r.ID]), Allergens: declared(r.AllergensDeclaredAt, b.allergens[r.ID]), Images: list(b.photos[r.ID]),
		Groups: b.groups(i, o.OutletId), IsCombo: r.IsCombo, Slots: []Slot{}, Short: i.Missing(o.OutletId, at)}
	if out.SoldOut = !core.Has(o, at); out.SoldOut {
		out.BackAt = back(o.SoldOutUntil)
	}
	for _, s := range i.Slots {
		x := Slot{ID: s.Row.ID, Name: s.Row.Name, Required: s.Row.IsRequired, Picks: []Pick{}}
		for _, p := range s.Picks {
			own, live := p.Item.At(o.OutletId)
			if !live {
				continue
			}
			v := Pick{ItemID: p.Item.Row.ID, OfferingID: own.ID, Name: p.Item.Row.Name, Description: core.Str(p.Item.Row.Description), UpchargeMinor: p.UpchargeMinor,
				Available: p.Item.Orderable(o.OutletId, at), Allergens: declared(p.Item.Row.AllergensDeclaredAt, b.allergens[p.Item.Row.ID]), Groups: b.groups(p.Item, o.OutletId)}
			if !core.Has(own, at) {
				v.BackAt = back(own.SoldOutUntil)
			}
			if photos := b.photos[p.Item.Row.ID]; len(photos) > 0 {
				v.Image = &photos[0]
			}
			x.Picks = append(x.Picks, v)
		}
		if len(x.Picks) > 0 {
			out.Slots = append(out.Slots, x)
		}
	}
	return out
}

func back(until pgtype.Timestamp) *time.Time {
	if !until.Valid {
		return nil
	}
	return &until.Time
}

// groups are the choices customers see. An add-on that is archived or not cleared
// is not one of them, and add-ons nobody can see are no group.
func (b *book) groups(i core.Item, outletID string) []Group {
	out := []Group{}
	for _, g := range i.Groups {
		x := Group{ID: g.Row.ID, Name: g.Row.Name, Kind: string(g.Row.Kind), Description: core.Str(g.Row.Description), Min: int(g.Row.MinSelect), Max: int(g.Row.MaxSelect), Choices: []Choice{}}
		for _, c := range g.Choices {
			if c.AddOnId != "" && (c.AddOnArchived || !rules.Visible(c.AddOnReview)) {
				continue
			}
			v := Choice{ID: c.ID, Name: c.Name, PriceMinor: int(c.PriceMinor), Available: c.OfferedTo(outletID, b.ask.At), AddOnID: c.AddOnId}
			if until, off := c.OffAt[outletID]; off && !v.Available && c.IsAvailable && c.AddOnAvailable {
				v.BackAt = back(until)
			}
			if a, known := b.addOns[c.AddOnId]; known {
				v.Declares, v.Allergens = true, declared(a.AllergensDeclaredAt, b.addOnHas[a.ID])
			}
			x.Choices = append(x.Choices, v)
		}
		if x.Kind == rules.AddOn {
			if len(x.Choices) == 0 {
				continue
			}
			x.Max = min(x.Max, len(x.Choices))
		}
		out = append(out, x)
	}
	return out
}
