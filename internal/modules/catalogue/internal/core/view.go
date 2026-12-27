package core

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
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
	GroupPriceMinor *int       `json:"groupPriceMinor"`
	IsAvailable     bool       `json:"isAvailable"`
	AddOn           *AddOnPart `json:"addOn"`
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
func (g Group) View() GroupView {
	r := g.Row
	out := GroupView{ID: r.ID, Name: r.Name, Description: Str(r.Description), Kind: string(r.Kind), MinSelect: int(r.MinSelect), MaxSelect: int(r.MaxSelect),
		Required: r.MinSelect > 0, ReviewView: ReviewOf(r.ReviewStatus, r.FlagReasons, r.RejectionReason), Choices: []ChoiceView{},
		CreatedAt: httpx.Time(r.CreatedAt.Time), UpdatedAt: httpx.Time(r.UpdatedAt.Time)}
	for _, c := range g.Choices {
		v := ChoiceView{ID: c.ID, Name: c.Name, PriceMinor: int(c.PriceMinor), IsAvailable: c.IsAvailable && c.AddOnAvailable}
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
	// PriceMinorOverride is the outlet's own price; nil: the item's.
	PriceMinorOverride *int   `json:"priceMinorOverride"`
	ListPriceMinor     int    `json:"listPriceMinor"`
	IsAvailable        bool   `json:"isAvailable"`
	AdminStatus        string `json:"adminStatus"`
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
	Type         *TypeRef       `json:"type"`
	Section      *Ref           `json:"section"`
	Allergens    []DeclaredView `json:"allergens"` // null: not declared; []: declared none
	Cuisines     []Ref          `json:"cuisines"`
	DietaryTags  []Ref          `json:"dietaryTags"`
	Images       []images.View  `json:"images"`
	MainImageURL *string        `json:"mainImageUrl"`
	Groups       []GroupView    `json:"groups"`
	Offerings    []OfferingView `json:"offerings"`
	CreatedAt    httpx.Time     `json:"createdAt"`
	UpdatedAt    httpx.Time     `json:"updatedAt"`
}

// TypeRef is an item's type. A withdrawn one stays until the item is edited.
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
	allergens, err := q.AllergensOfItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	by := map[string]*ItemView{}
	for _, i := range items {
		r := i.Row
		v := &ItemView{ID: r.ID, Name: r.Name, Description: Str(r.Description), PortionSize: Str(r.PortionSize), Ingredients: Str(r.Ingredients),
			PrepTimeMinutes: Int(r.PrepTimeMinutes), BasePriceMinor: int(r.BasePriceMinor), Position: int(r.Position), Status: string(r.Status),
			AdminStatus: string(r.AdminStatus), ReviewView: ReviewOf(r.ReviewStatus, r.FlagReasons, r.RejectionReason),
			Cuisines: []Ref{}, DietaryTags: []Ref{}, Images: []images.View{}, Groups: []GroupView{}, Offerings: []OfferingView{},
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
			v.Groups = append(v.Groups, g.View())
		}
		for _, o := range i.Offerings {
			if name, shown := names[o.OutletId]; shown {
				v.Offerings = append(v.Offerings, OfferingView{ID: o.ID, OutletID: o.OutletId, OutletName: name, PriceMinorOverride: Int(o.PriceMinorOverride),
					ListPriceMinor: rules.ListPrice(int(r.BasePriceMinor), Int(o.PriceMinorOverride)), IsAvailable: o.IsAvailable, AdminStatus: string(o.AdminStatus)})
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
