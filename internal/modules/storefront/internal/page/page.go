// Package page is one outlet with everything it sells, and one item of it, as a
// customer opens them:
//
//	GET /api/customer/v1/outlets/{outletId}
//	GET /api/customer/v1/meals/{mealId}
//
// Both show an item the same way. What cannot be had at the moment is shown and
// says why, and when it is served next where a menu says so; what a customer may
// not see is not here at all. With ?fulfilAt= they answer for a later time.
package page

import (
	"context"
	"math"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/till"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the routes.
type Handlers struct{ *market.Sources }

// Allergen is one that was declared. A list that is null was not declared: that is
// never the same as none.
type Allergen struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Presence string `json:"presence"` // CONTAINS or MAY_CONTAIN
}

func allergens(in []catalogue.ShelfAllergen) []Allergen {
	if in == nil {
		return nil
	}
	out := make([]Allergen, len(in))
	for i, a := range in {
		out[i] = Allergen(a)
	}
	return out
}

type option struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	PriceDeltaMinor int         `json:"priceDeltaMinor"`
	IsAvailable     bool        `json:"isAvailable"`
	SoldOutUntil    *httpx.Time `json:"soldOutUntil"`
	// IsAddOn: it is something of its own, and declares its own allergens.
	IsAddOn   bool       `json:"isAddOn"`
	Allergens []Allergen `json:"allergens"`
}

type group struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	MinSelect   int      `json:"minSelect"`
	MaxSelect   int      `json:"maxSelect"`
	IsRequired  bool     `json:"isRequired"`
	Options     []option `json:"options"`
}

func groups(in []catalogue.ShelfGroup) []group {
	out := make([]group, len(in))
	for i, g := range in {
		out[i] = group{ID: g.ID, Name: g.Name, Description: g.Description, MinSelect: g.Min, MaxSelect: g.Max, IsRequired: g.Min > 0, Options: make([]option, len(g.Choices))}
		for n, c := range g.Choices {
			out[i].Options[n] = option{c.ID, c.Name, c.PriceMinor, c.Available, stamp(c.BackAt), c.Declares, allergens(c.Allergens)}
		}
	}
	return out
}

// part is one pick of a combo.
type part struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	IsRequired bool       `json:"isRequired"`
	Items      []partItem `json:"items"`
}

type partItem struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Description    *string     `json:"description"`
	Image          *till.Image `json:"image"`
	UpchargeMinor  int         `json:"upchargeMinor"`
	IsAvailable    bool        `json:"isAvailable"`
	SoldOutUntil   *httpx.Time `json:"soldOutUntil"`
	Allergens      []Allergen  `json:"allergens"`
	ModifierGroups []group     `json:"modifierGroups"`
}

// item is an item at an outlet, without its ids: the two pages name those
// differently.
type item struct {
	Name              string          `json:"name"`
	Description       *string         `json:"description"`
	PortionSize       *string         `json:"portionSize"`
	Ingredients       *string         `json:"ingredients"`
	Image             *till.Image     `json:"image"`
	Images            []till.Image    `json:"images"`
	PrepTimeMinutes   *int            `json:"prepTimeMinutes"`
	Cuisines          []catalogue.Tag `json:"cuisines"`
	DietaryTags       []catalogue.Tag `json:"dietaryTags"`
	DishTypes         []catalogue.Tag `json:"dishTypes"`
	Allergens         []Allergen      `json:"allergens"`
	PriceMinor        int             `json:"priceMinor"`
	WasPriceMinor     *int            `json:"wasPriceMinor"`
	Offer             *till.Offer     `json:"offer"`
	Price             till.Breakdown  `json:"price"`
	IsAvailable       bool            `json:"isAvailable"`
	UnavailableReason *string         `json:"unavailableReason"`
	// SoldOutUntil is when it is back by itself; null when nobody said.
	SoldOutUntil *httpx.Time `json:"soldOutUntil"`
	// ServedUntil is when its menus stop serving it, NextServedAt when they start
	// again; null when they do not, or it cannot be told.
	ServedUntil    *httpx.Time `json:"servedUntil"`
	NextServedAt   *httpx.Time `json:"nextServedAt"`
	MenuIDs        []string    `json:"menuIds"`
	ModifierGroups []group     `json:"modifierGroups"`
	IsCombo        bool        `json:"isCombo"`
	Parts          []part      `json:"parts"`
}

func present(o market.Outlet, i catalogue.ShelfItem, t till.Till, running []promotions.Offer) item {
	price := t.Price(i.ItemID, i.PriceMinor, running)
	out := item{Name: i.Name, Description: i.Description, PortionSize: i.PortionSize, Ingredients: i.Ingredients, Images: make([]till.Image, len(i.Images)),
		PrepTimeMinutes: i.PrepTimeMinutes, Cuisines: i.Cuisines, DietaryTags: i.DietaryTags, DishTypes: i.DishTypes, Allergens: allergens(i.Allergens),
		PriceMinor: price.Minor, WasPriceMinor: price.WasMinor, Offer: price.Offer, Price: t.Breakdown(price.Minor, i.TaxCategoryID),
		IsAvailable: true, SoldOutUntil: stamp(i.BackAt), ServedUntil: stamp(i.Serving.Until), NextServedAt: stamp(i.Serving.NextAt),
		MenuIDs: i.MenuIDs, ModifierGroups: groups(i.Groups), IsCombo: i.IsCombo, Parts: make([]part, len(i.Slots))}
	for n, x := range i.Images {
		out.Images[n] = till.ImageOf(x)
	}
	if len(out.Images) > 0 {
		out.Image = &out.Images[0]
	}
	if why := till.Unavailable(o, i); why != "" {
		out.IsAvailable, out.UnavailableReason = false, &why
	}
	for n, s := range i.Slots {
		p := part{ID: s.ID, Name: s.Name, IsRequired: s.Required, Items: make([]partItem, len(s.Picks))}
		for m, k := range s.Picks {
			p.Items[m] = partItem{ID: k.ItemID, Name: k.Name, Description: k.Description, UpchargeMinor: k.UpchargeMinor, IsAvailable: k.Available,
				SoldOutUntil: stamp(k.BackAt), Allergens: allergens(k.Allergens), ModifierGroups: groups(k.Groups)}
			if k.Image != nil {
				v := till.ImageOf(*k.Image)
				p.Items[m].Image = &v
			}
		}
		out.Parts[n] = p
	}
	return out
}

func stamp(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

// ---- an outlet ---------------------------------------------------------------

type outletItem struct {
	ID     string `json:"id"`
	MealID string `json:"mealId"`
	item
}

type section struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Items []outletItem `json:"items"`
}

// menu is a published menu, and when it serves. Items name the menus they are on.
type menu struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Description  *string     `json:"description"`
	Image        *till.Image `json:"image"`
	IsServing    bool        `json:"isServing"`
	ServedUntil  *httpx.Time `json:"servedUntil"`
	NextServedAt *httpx.Time `json:"nextServedAt"`
}

type day struct {
	DayOfWeek string `json:"dayOfWeek"`
	OpenTime  string `json:"openTime"`
	CloseTime string `json:"closeTime"`
	IsClosed  bool   `json:"isClosed"`
}

type toDoor struct {
	Serviceability customer.Serviceability `json:"serviceability"`
	DeliversHere   bool                    `json:"deliversHere"`
}

type storefront struct {
	OutletID          string           `json:"outletId"`
	MerchantID        string           `json:"merchantId"`
	Name              string           `json:"name"`
	DisplayName       string           `json:"displayName"`
	Tagline           *string          `json:"tagline"`
	Description       *string          `json:"description"`
	LogoURL           *string          `json:"logoUrl"`
	CoverURL          *string          `json:"coverUrl"`
	AddressLine1      string           `json:"addressLine1"`
	Neighborhood      *string          `json:"neighborhood"`
	Latitude          float64          `json:"latitude"`
	Longitude         float64          `json:"longitude"`
	Phone             *string          `json:"phone"`
	Rating            float64          `json:"rating"`
	ReviewCount       int              `json:"reviewCount"`
	Cuisines          []catalogue.Tag  `json:"cuisines"`
	DietaryTags       []catalogue.Tag  `json:"dietaryTags"`
	Currency          till.Currency    `json:"currency"`
	DeliveryFeeMinor  *int             `json:"deliveryFeeMinor"`
	MinimumOrderMinor *int             `json:"minimumOrderMinor"`
	FulfilAt          *httpx.Time      `json:"fulfilAt"`
	IsOpenNow         bool             `json:"isOpenNow"`
	IsAcceptingOrders bool             `json:"isAcceptingOrders"`
	OpensAt           *httpx.Time      `json:"opensAt"`
	ClosesAt          *httpx.Time      `json:"closesAt"`
	Hours             []day            `json:"hours"`
	Offers            []till.Offer     `json:"offers"`
	DistanceMeters    *int             `json:"distanceMeters"`
	Eta               *market.Estimate `json:"eta"`
	City              market.City      `json:"city"`
	Delivery          *toDoor          `json:"delivery"`
	Menus             []menu           `json:"menus"`
	Sections          []section        `json:"sections"`
}

// Outlet: GET /api/customer/v1/outlets/{outletId}
func (h *Handlers) Outlet(w http.ResponseWriter, r *http.Request) error {
	ctx, now, query := r.Context(), h.Clock(), r.URL.Query()
	at, asked, err := market.HadQuery(query, now)
	if err != nil {
		return err
	}
	var out storefront
	err = h.Read(ctx, func(db market.DB) error {
		var spot *market.Spot
		// The place first: a link to one that is gone says so, whoever opens it.
		o, err := h.One(ctx, db, r.PathValue("outletId"), nil, now, at)
		if err != nil {
			return err
		}
		if o == nil {
			return market.ErrNoOutlet
		}
		if where := market.WhereOf(query); where.Given() {
			s, err := h.Locate(ctx, db, where, now)
			if err != nil {
				return err
			}
			spot = &s
			if err := h.Bring(ctx, db, o, s.Point, at); err != nil {
				return err
			}
		}
		out, err = h.storefront(ctx, db, *o, spot, now)
		out.FulfilAt = asked
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Storefront fetched", out)
}

func (h *Handlers) storefront(ctx context.Context, db market.DB, o market.Outlet, spot *market.Spot, now time.Time) (storefront, error) {
	t, err := till.Open(ctx, h.Sources, db, o.CountryID)
	if err != nil {
		return storefront{}, err
	}
	offers, err := till.Running(ctx, h.Sources, db, []market.Outlet{o}, now)
	if err != nil {
		return storefront{}, err
	}
	cuisines, err := h.Catalogue.Cuisines(ctx, db, o.Profile.CuisineIDs)
	if err != nil {
		return storefront{}, err
	}
	dietary, err := h.Catalogue.DietaryTags(ctx, db, o.Page.DietaryTagIDs)
	if err != nil {
		return storefront{}, err
	}
	running := offers[o.ID]
	out := storefront{OutletID: o.ID, MerchantID: o.MerchantID, Name: o.Name, DisplayName: o.DisplayName(), Tagline: o.Profile.Tagline, Description: o.Profile.Description,
		LogoURL: h.Picture(ctx, o.Profile.LogoKey), CoverURL: h.Picture(ctx, o.Profile.CoverKey), AddressLine1: o.Page.AddressLine1, Neighborhood: o.Page.Neighborhood,
		Latitude: o.Latitude, Longitude: o.Longitude, Phone: o.Page.Phone, Rating: o.Page.Rating, ReviewCount: o.Page.Reviews,
		Cuisines: named(o.Profile.CuisineIDs, cuisines), DietaryTags: named(o.Page.DietaryTagIDs, dietary), Currency: t.Currency,
		DeliveryFeeMinor: o.Page.DeliveryFeeMinor, MinimumOrderMinor: o.Page.MinimumOrderMinor,
		IsOpenNow: o.AcceptingOrders, IsAcceptingOrders: o.AcceptingOrders, OpensAt: stamp(o.OpensAt), ClosesAt: stamp(o.ClosesAt),
		Hours: []day{}, Offers: []till.Offer{}, City: o.City(), Menus: []menu{}, Sections: []section{}}
	for _, d := range o.Schedule.Days() {
		out.Hours = append(out.Hours, day(d))
	}
	for _, x := range running {
		out.Offers = append(out.Offers, t.Offer(x))
	}
	if spot != nil {
		m := int(math.Floor(o.Reach.Meters + 0.5))
		out.DistanceMeters, out.Eta, out.Delivery = &m, o.Estimate(), &toDoor{spot.Serviceability, o.Reach.Delivers}
	}
	for _, m := range o.Shelf.Menus {
		v := menu{ID: m.ID, Name: m.Name, Description: m.Description, IsServing: m.Serving.Now, ServedUntil: stamp(m.Serving.Until), NextServedAt: stamp(m.Serving.NextAt)}
		if m.Image != nil {
			x := till.ImageOf(*m.Image)
			v.Image = &x
		}
		out.Menus = append(out.Menus, v)
	}
	at := map[string]int{}
	for i, s := range o.Shelf.Sections {
		at[s.ID] = i
		out.Sections = append(out.Sections, section{s.ID, s.Name, []outletItem{}})
	}
	rest := section{"unsectioned", catalogue.Unsectioned, []outletItem{}}
	for _, i := range o.Shelf.Items {
		v := outletItem{i.ItemID, i.OfferingID, present(o, i, t, running)}
		if n, in := at[i.SectionID]; in {
			out.Sections[n].Items = append(out.Sections[n].Items, v)
			continue
		}
		rest.Items = append(rest.Items, v)
	}
	if len(rest.Items) > 0 {
		out.Sections = append(out.Sections, rest)
	}
	return out, nil
}

func named(ids []string, tags map[string]catalogue.Tag) []catalogue.Tag {
	out := []catalogue.Tag{}
	for _, id := range ids {
		if t, known := tags[id]; known {
			out = append(out, t)
		}
	}
	return out
}

// ---- an item -----------------------------------------------------------------

type mealOutlet struct {
	OutletID     string      `json:"outletId"`
	Name         string      `json:"name"`
	DisplayName  string      `json:"displayName"`
	LogoURL      *string     `json:"logoUrl"`
	Neighborhood *string     `json:"neighborhood"`
	OpensAt      *httpx.Time `json:"opensAt"`
}

type sectionRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type meal struct {
	MealID     string `json:"mealId"`
	MenuItemID string `json:"menuItemId"`
	OutletID   string `json:"outletId"`
	item
	FulfilAt *httpx.Time   `json:"fulfilAt"`
	Section  *sectionRef   `json:"section"`
	Currency till.Currency `json:"currency"`
	Outlet   mealOutlet    `json:"outlet"`
	City     market.City   `json:"city"`
}

var errNoMeal = httpx.NewError(http.StatusNotFound, "MEAL_NOT_FOUND", "Meal not found.")

// Meal: GET /api/customer/v1/meals/{mealId}
func (h *Handlers) Meal(w http.ResponseWriter, r *http.Request) error {
	ctx, now, id := r.Context(), h.Clock(), r.PathValue("mealId")
	at, asked, err := market.HadQuery(r.URL.Query(), now)
	if err != nil {
		return err
	}
	var out meal
	err = h.Read(ctx, func(db market.DB) error {
		outletID, err := h.Catalogue.OutletOfOffering(ctx, db, id)
		if err != nil {
			return err
		}
		if outletID == "" {
			return errNoMeal
		}
		o, err := h.One(ctx, db, outletID, []string{id}, now, at)
		if err != nil {
			return err
		}
		if o == nil || len(o.Shelf.Items) == 0 {
			return errNoMeal
		}
		t, err := till.Open(ctx, h.Sources, db, o.CountryID)
		if err != nil {
			return err
		}
		offers, err := till.Running(ctx, h.Sources, db, []market.Outlet{*o}, now)
		if err != nil {
			return err
		}
		i := o.Shelf.Items[0]
		out = meal{MealID: i.OfferingID, MenuItemID: i.ItemID, OutletID: o.ID, item: present(*o, i, t, offers[o.ID]), FulfilAt: asked, Currency: t.Currency, City: o.City(),
			Outlet: mealOutlet{o.ID, o.Name, o.DisplayName(), h.Picture(ctx, o.Profile.LogoKey), o.Page.Neighborhood, stamp(o.OpensAt)}}
		for _, s := range o.Shelf.Sections {
			out.Section = &sectionRef{s.ID, s.Name}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Meal fetched", out)
}
