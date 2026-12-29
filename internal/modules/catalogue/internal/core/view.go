package core

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/serving"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Ref names something.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ReviewView is a content review as the merchant and the ERP read it.
type ReviewView struct {
	ReviewStatus    string   `json:"reviewStatus"`
	FlagReasons     []string `json:"flagReasons"`
	RejectionReason *string  `json:"rejectionReason"`
}

// ReviewOf renders a review.
func ReviewOf(status sqlc.ProfileReviewStatus, flags []string, message pgtype.Text) ReviewView {
	if flags == nil {
		flags = []string{}
	}
	return ReviewView{string(status), flags, Str(message)}
}

// ChoiceView is one choice. An add-on's shows the add-on's own name.
type ChoiceView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// PriceMinor is what choosing it adds.
	PriceMinor int `json:"priceMinor"`
	// GroupPriceMinor is what this group asks for an add-on; nil: the add-on's own price.
	GroupPriceMinor *int `json:"groupPriceMinor"`
	// IsAvailable: not sold out everywhere. SoldOutAt are the outlets that are out of it.
	IsAvailable bool        `json:"isAvailable"`
	SoldOutAt   []SoldOutAt `json:"soldOutAt"`
	AddOn       *AddOnPart  `json:"addOn"`
}

// SoldOutAt is an outlet that is out of a choice, until then; null: until someone says.
type SoldOutAt struct {
	OutletID string      `json:"outletId"`
	Until    *httpx.Time `json:"until"`
}

// AddOnPart is the add-on behind a choice.
type AddOnPart struct {
	ID           string `json:"id"`
	PriceMinor   int    `json:"priceMinor"`
	Archived     bool   `json:"archived"`
	ReviewStatus string `json:"reviewStatus"`
	// Withheld: customers are not shown this choice.
	Withheld bool `json:"withheld"`
}

// GroupView is a group with its choices.
type GroupView struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Kind        string  `json:"kind"`
	MinSelect   int     `json:"minSelect"`
	MaxSelect   int     `json:"maxSelect"`
	Required    bool    `json:"required"`
	ReviewView
	Choices   []ChoiceView `json:"choices"`
	CreatedAt httpx.Time   `json:"createdAt"`
	UpdatedAt httpx.Time   `json:"updatedAt"`
}

// View renders a group.
func (g Group) View() GroupView { return g.at(nil, time.Time{}) }

// at renders a group with what the named outlets are out of now.
func (g Group) at(outlets map[string]string, now time.Time) GroupView {
	r := g.Row
	out := GroupView{ID: r.ID, Name: r.Name, Description: Str(r.Description), Kind: string(r.Kind), MinSelect: int(r.MinSelect), MaxSelect: int(r.MaxSelect),
		Required: r.MinSelect > 0, ReviewView: ReviewOf(r.ReviewStatus, r.FlagReasons, r.RejectionReason), Choices: []ChoiceView{},
		CreatedAt: httpx.Time(r.CreatedAt.Time), UpdatedAt: httpx.Time(r.UpdatedAt.Time)}
	for _, c := range g.Choices {
		v := ChoiceView{ID: c.ID, Name: c.Name, PriceMinor: int(c.PriceMinor), IsAvailable: c.IsAvailable && c.AddOnAvailable, SoldOutAt: []SoldOutAt{}}
		for _, o := range slices.Sorted(maps.Keys(c.OffAt)) {
			if _, shown := outlets[o]; shown && Off(c.OffAt[o], now) {
				v.SoldOutAt = append(v.SoldOutAt, SoldOutAt{o, Time(c.OffAt[o])})
			}
		}
		if c.AddOnId != "" {
			v.GroupPriceMinor = Int(c.PriceDeltaMinor)
			v.AddOn = &AddOnPart{ID: c.AddOnId, PriceMinor: int(c.AddOnPriceMinor), Archived: c.AddOnArchived, ReviewStatus: c.AddOnReview,
				Withheld: c.AddOnArchived || !rules.Visible(c.AddOnReview)}
		}
		out.Choices = append(out.Choices, v)
	}
	return out
}

// OfferingView is an item at one outlet.
type OfferingView struct {
	ID         string `json:"id"`
	OutletID   string `json:"outletId"`
	OutletName string `json:"outletName"`
	// Price is how the outlet prices it, ListPriceMinor what that comes to.
	Price          rules.PriceRule `json:"price"`
	ListPriceMinor int             `json:"listPriceMinor"`
	// IsAvailable: not sold out now. SoldOutUntil: when it is back by itself.
	IsAvailable  bool        `json:"isAvailable"`
	SoldOutUntil *httpx.Time `json:"soldOutUntil"`
	// Missing are the compulsory choices, or parts of a combo, this outlet has too
	// little of now: nobody can order the item here until it has.
	Missing []string `json:"missing"`
	// SectionID is the section this outlet moved it to; null: the item's own.
	SectionID     *string      `json:"sectionId"`
	AdminStatus   string       `json:"adminStatus"`
	PendingChange *PendingView `json:"pendingChange"`
	// Blockers is why customers are not shown it here; none when they are.
	Blockers []string `json:"blockers"`
	// Serving is when the outlet's menus serve it; always, where it has none. null
	// while the outlet has no clock, or customers are not shown it.
	Serving *serving.Serving `json:"serving"`
}

// SlotView is one part of a combo.
type SlotView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Required bool       `json:"required"`
	Items    []SlotItem `json:"items"`
}

// SlotItem is an item a part offers, and what it adds to the combo's price.
type SlotItem struct {
	ItemID        string `json:"itemId"`
	Name          string `json:"name"`
	Status        string `json:"status"`
	UpchargeMinor int    `json:"upchargeMinor"`
}

// ItemView is an item as its merchant reads it.
type ItemView struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Description     *string `json:"description"`
	PortionSize     *string `json:"portionSize"`
	Ingredients     *string `json:"ingredients"`
	PrepTimeMinutes *int    `json:"prepTimeMinutes"`
	BasePriceMinor  int     `json:"basePriceMinor"`
	Position        int     `json:"position"`
	Status          string  `json:"status"`
	AdminStatus     string  `json:"adminStatus"`
	ReviewView
	IsCombo      bool           `json:"isCombo"`
	Slots        []SlotView     `json:"slots"` // of a combo
	Type         *TypeRef       `json:"type"`
	Section      *Ref           `json:"section"`
	Allergens    []DeclaredView `json:"allergens"` // null: not declared; []: declared none
	Cuisines     []Ref          `json:"cuisines"`
	DietaryTags  []Ref          `json:"dietaryTags"`
	DishTypes    []TypeRef      `json:"dishTypes"`
	Images       []images.View  `json:"images"`
	MainImageURL *string        `json:"mainImageUrl"`
	Groups       []GroupView    `json:"groups"`
	Offerings    []OfferingView `json:"offerings"`
	// PendingChange is a new price of the item that is waiting for its time.
	PendingChange *PendingView `json:"pendingChange"`
	CreatedAt     httpx.Time   `json:"createdAt"`
	UpdatedAt     httpx.Time   `json:"updatedAt"`
}

// TypeRef is an item's type, or one of its dish types. A withdrawn one stays until the item is edited.
type TypeRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Withdrawn bool   `json:"withdrawn"`
}

// DeclaredView is one declared allergen.
type DeclaredView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Presence string `json:"presence"`
}

// Views renders items in the order of ids, with the offerings at outlets the
// caller covers. An outlet that is not in outlets is left out.
func (e *Env) Views(ctx context.Context, q *sqlc.Queries, ids []string, outlets []Outlet) ([]ItemView, error) {
	items, err := Load(ctx, q, ids)
	if err != nil || len(items) == 0 {
		return []ItemView{}, err
	}
	names := map[string]string{}
	for _, o := range outlets {
		names[o.ID] = o.Name
	}
	photos, err := q.ImagesOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	cuisines, err := q.CuisinesOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	tags, err := q.DietaryTagsOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	dishes, err := q.DishTypesOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	allergens, err := q.AllergensOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	pending, err := q.PendingOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	waiting := map[[2]string]*PendingView{} // by item and outlet, "" for the item's own price
	for _, p := range pending {
		v := PendingOf(p)
		waiting[[2]string{p.MenuItemId.String, p.OutletId.String}] = &v
	}
	by, now := map[string]*ItemView{}, e.Now()
	offerings := []string{}
	for _, i := range items {
		for _, o := range i.Offerings {
			if _, shown := names[o.OutletId]; shown {
				offerings = append(offerings, o.ID)
			}
		}
	}
	placed, err := Placements(ctx, q, offerings)
	if err != nil {
		return nil, err
	}
	served, err := servedAt(ctx, q, outlets, now)
	if err != nil {
		return nil, err
	}
	for _, i := range items {
		r := i.Row
		v := &ItemView{ID: r.ID, Name: r.Name, Description: Str(r.Description), PortionSize: Str(r.PortionSize), Ingredients: Str(r.Ingredients),
			PrepTimeMinutes: Int(r.PrepTimeMinutes), BasePriceMinor: int(r.BasePriceMinor), Position: int(r.Position), Status: string(r.Status),
			AdminStatus: string(r.AdminStatus), ReviewView: ReviewOf(r.ReviewStatus, r.FlagReasons, r.RejectionReason),
			Cuisines: []Ref{}, DietaryTags: []Ref{}, DishTypes: []TypeRef{}, Images: []images.View{}, Groups: []GroupView{}, Offerings: []OfferingView{},
			IsCombo: r.IsCombo, Slots: []SlotView{}, PendingChange: waiting[[2]string{r.ID}],
			CreatedAt: httpx.Time(r.CreatedAt.Time), UpdatedAt: httpx.Time(r.UpdatedAt.Time)}
		if r.TypeId.Valid {
			v.Type = &TypeRef{r.TypeId.String, i.TypeName, !i.TypeActive}
		}
		if r.SectionId.Valid {
			v.Section = &Ref{r.SectionId.String, i.SectionName}
		}
		if r.AllergensDeclaredAt.Valid {
			v.Allergens = []DeclaredView{}
		}
		for _, g := range i.Groups {
			v.Groups = append(v.Groups, g.at(names, now))
		}
		for _, s := range i.Slots {
			x := SlotView{ID: s.Row.ID, Name: s.Row.Name, Required: s.Row.IsRequired, Items: []SlotItem{}}
			for _, p := range s.Picks {
				x.Items = append(x.Items, SlotItem{p.Item.Row.ID, p.Item.Row.Name, string(p.Item.Row.Status), p.UpchargeMinor})
			}
			v.Slots = append(v.Slots, x)
		}
		for _, o := range i.Offerings {
			if name, shown := names[o.OutletId]; shown {
				x := OfferingView{ID: o.ID, OutletID: o.OutletId, OutletName: name, Price: RuleOf(o), ListPriceMinor: RuleOf(o).List(int(r.BasePriceMinor)),
					IsAvailable: Has(o, now), Missing: i.Missing(o.OutletId, now), SectionID: Str(o.SectionId), AdminStatus: string(o.AdminStatus),
					PendingChange: waiting[[2]string{r.ID, o.OutletId}], Blockers: i.Blockers(o, placed[o.ID])}
				if at := served[o.OutletId]; at != nil && len(x.Blockers) == 0 {
					s := at(r.ID)
					x.Serving = &s
				}
				if !x.IsAvailable {
					x.SoldOutUntil = Time(o.SoldOutUntil)
				}
				v.Offerings = append(v.Offerings, x)
			}
		}
		by[r.ID] = v
	}
	for _, p := range photos {
		if v := by[p.MenuItemId]; v != nil {
			v.Images = append(v.Images, e.Images.View(p))
			if v.MainImageURL == nil {
				v.MainImageURL = v.Images[0].URL
			}
		}
	}
	for _, c := range cuisines {
		if v := by[c.MenuItemId]; v != nil {
			v.Cuisines = append(v.Cuisines, Ref{c.ID, c.Name})
		}
	}
	for _, t := range tags {
		if v := by[t.MenuItemId]; v != nil {
			v.DietaryTags = append(v.DietaryTags, Ref{t.ID, t.Name})
		}
	}
	for _, t := range dishes {
		if v := by[t.MenuItemId]; v != nil {
			v.DishTypes = append(v.DishTypes, TypeRef{t.ID, t.Name, t.Withdrawn})
		}
	}
	for _, a := range allergens {
		// Not declared stays null, whatever rows there are: silence is never "none".
		if v := by[a.MenuItemId]; v != nil && v.Allergens != nil {
			v.Allergens = append(v.Allergens, DeclaredView{a.ID, a.Name, a.Presence})
		}
	}
	out := make([]ItemView, 0, len(ids))
	for _, id := range ids {
		if v := by[id]; v != nil {
			out = append(out, *v)
		}
	}
	return out, nil
}

// servedAt is when the menus of each outlet serve an item, for those with a clock.
func servedAt(ctx context.Context, q *sqlc.Queries, outlets []Outlet, now time.Time) (map[string]func(itemID string) serving.Serving, error) {
	ids := make([]string, len(outlets))
	for i, o := range outlets {
		ids[i] = o.ID
	}
	menus, err := serving.Load(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]func(string) serving.Serving{}
	for _, o := range outlets {
		if o.Timezone == nil {
			continue
		}
		if loc, err := schedule.Location(*o.Timezone); err == nil {
			out[o.ID] = serving.Clock{At: now, Loc: loc}.Served(menus[o.ID])
		}
	}
	return out, nil
}

// VisibleOutlets are the merchant's outlets the member covers.
func (e *Env) VisibleOutlets(ctx context.Context, m Member) ([]Outlet, error) {
	all, err := e.Merchants.Outlets(ctx, e.Store.DB(), m.MerchantID)
	if err != nil {
		return nil, err
	}
	out := []Outlet{}
	for _, o := range all {
		if m.Covers(o.ID) {
			out = append(out, o)
		}
	}
	return out, nil
}

// ─── What a merchant declares about allergens ────────────────────────────────

// Declaration is a submitted declaration: null is "not declared", [] is
// "declared: none". Leaving it out is refused, so that a client which forgot it
// can never undo one.
type Declaration struct {
	Given    bool
	Declared bool
	Entries  []Declared
}

// Declared is one allergen: CONTAINS or MAY_CONTAIN.
type Declared struct {
	AllergenID string `json:"allergenId"`
	Presence   string `json:"presence"`
}

// UnmarshalJSON implements json.Unmarshaler.
func (d *Declaration) UnmarshalJSON(b []byte) error {
	*d = Declaration{Given: true}
	if string(b) == "null" {
		return nil
	}
	d.Declared = true
	return json.Unmarshal(b, &d.Entries)
}

// MarshalJSON gives back what was submitted, for the impact key.
func (d Declaration) MarshalJSON() ([]byte, error) {
	if !d.Declared {
		return []byte("null"), nil
	}
	if d.Entries == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(d.Entries)
}

// Check refuses an allergen the country's merchants are not offered, unless it
// is on the thing already: a withdrawn entry must not make a true declaration
// disappear.
func (d Declaration) Check(ctx context.Context, q *sqlc.Queries, countryID string, already []string) error {
	if !d.Given {
		return httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "allergens is required: null while not declared, or the list, empty for none.")
	}
	if len(d.Entries) == 0 {
		return nil
	}
	offered, err := q.AllergensOffered(ctx, countryID)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, a := range offered {
		allowed[a.ID] = true
	}
	for _, id := range already {
		allowed[id] = true
	}
	for _, x := range d.Entries {
		if x.Presence != "CONTAINS" && x.Presence != "MAY_CONTAIN" {
			return httpx.NewError(http.StatusBadRequest, "INVALID_FIELD", "An allergen is either contained or may be contained.")
		}
		if !allowed[x.AllergenID] {
			return httpx.NewError(http.StatusBadRequest, "ALLERGEN_NOT_AVAILABLE", "One of those allergens can't be chosen in your country, or was chosen twice. Reload and try again.")
		}
		allowed[x.AllergenID] = false // once each
	}
	return nil
}
