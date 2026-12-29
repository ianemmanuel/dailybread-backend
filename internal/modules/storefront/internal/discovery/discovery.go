// Package discovery is how customers find something: the places and the dishes of
// a market, or those that can reach a point, narrowed, ordered and counted. It is
// the Search & Discovery part of the storefront, and holds only that: which
// outlets there are is package market's, what a dish costs package till's. There
// is no index: every answer is read from what is true now.
//
//	GET /api/customer/v1/discovery/outlets                  places that reach a point
//	GET /api/customer/v1/discovery/cities/{slug}/outlets    a market's places
//	GET /api/customer/v1/discovery/meals                    dishes that reach a point
//	GET /api/customer/v1/discovery/cities/{slug}/meals      a market's dishes
package discovery

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/till"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Handlers serve the routes.
type Handlers struct{ *market.Sources }

type counted struct {
	catalogue.Tag
	Count int `json:"count"`
}

// tally counts how many of what is listed carry each cuisine, or each dish type, over the whole
// result: a filter never offers what would find nothing.
type tally map[string]*counted

func (t tally) add(tags []catalogue.Tag) {
	for _, c := range tags {
		if t[c.ID] == nil {
			t[c.ID] = &counted{Tag: c}
		}
		t[c.ID].Count++
	}
}

func (t tally) list() []counted {
	out := make([]counted, 0, len(t))
	for _, c := range t {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b counted) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), geography.LocaleCompare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

type paging struct {
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Cuisines []counted `json:"availableCuisines"`
	Dishes   []counted `json:"availableDishTypes"`
}

// set is the outlets of one answer, with what is true of them now.
type set struct {
	outlets []market.Outlet
	offers  map[string][]promotions.Offer
	now     time.Time
}

func (h *Handlers) set(ctx context.Context, db market.DB, outlets []market.Outlet, now time.Time) (set, error) {
	offers, err := till.Running(ctx, h.Sources, db, outlets, now)
	return set{outlets, offers, now}, err
}

func contains(text, lower string) bool { return strings.Contains(strings.ToLower(text), lower) }

func hasAny(tags []catalogue.Tag, ids []string) bool {
	return slices.ContainsFunc(tags, func(t catalogue.Tag) bool { return slices.Contains(ids, t.ID) })
}

// ---- places ----------------------------------------------------------------

type outletCard struct {
	OutletID          string           `json:"outletId"`
	MerchantID        string           `json:"merchantId"`
	Name              string           `json:"name"`
	DisplayName       string           `json:"displayName"`
	Tagline           *string          `json:"tagline"`
	LogoURL           *string          `json:"logoUrl"`
	CoverURL          *string          `json:"coverUrl"`
	Cuisines          []catalogue.Tag  `json:"cuisines"`
	Rating            float64          `json:"rating"`
	ReviewCount       int              `json:"reviewCount"`
	IsFeatured        bool             `json:"isFeatured"`
	DistanceMeters    *int             `json:"distanceMeters"`
	Eta               *market.Estimate `json:"eta"`
	IsOpenNow         bool             `json:"isOpenNow"`
	DeliveryFeeMinor  *int             `json:"deliveryFeeMinor"`
	MinimumOrderMinor *int             `json:"minimumOrderMinor"`
	Currency          till.Currency    `json:"currency"`
	Offer             *till.Offer      `json:"offer"`
	PlatformDelivers  *bool            `json:"platformDelivers"`
}

type outletPage struct {
	Outlets []outletCard `json:"outlets"`
	paging
}

// matches is what can be said of a place without knowing where the customer is. A
// dish it sells answers for it: "pizza" finds the place that sells pizza. A
// dietary tag is a claim about a dish and a dish type is what a dish is, so only a
// dish can answer them.
func (q query) matches(o market.Outlet) bool {
	sells := func(is func(catalogue.ShelfItem) bool) bool { return slices.ContainsFunc(o.Shelf.Items, is) }
	if q.search != "" && !contains(o.Name, q.search) && !contains(o.DisplayName(), q.search) &&
		!sells(func(i catalogue.ShelfItem) bool { return contains(i.Name, q.search) }) {
		return false
	}
	if len(q.cuisines) > 0 && !slices.ContainsFunc(o.Profile.CuisineIDs, func(id string) bool { return slices.Contains(q.cuisines, id) }) &&
		!sells(func(i catalogue.ShelfItem) bool { return hasAny(i.Cuisines, q.cuisines) }) {
		return false
	}
	if len(q.dietary) > 0 && !sells(func(i catalogue.ShelfItem) bool { return hasAny(i.DietaryTags, q.dietary) }) {
		return false
	}
	if len(q.dishTypes) > 0 && !sells(func(i catalogue.ShelfItem) bool { return hasAny(i.DishTypes, q.dishTypes) }) {
		return false
	}
	// A fee nobody set is no promise that there is none.
	if q.freeDelivery && (o.Page.DeliveryFeeMinor == nil || *o.Page.DeliveryFeeMinor != 0) {
		return false
	}
	return true
}

func (h *Handlers) places(ctx context.Context, db market.DB, s set, q query) (outletPage, error) {
	all := []ranked{}
	for _, o := range s.outlets {
		if !q.matches(o) || q.openNow && !o.AcceptingOrders || q.hasOffer && len(s.offers[o.ID]) == 0 || q.minRating != nil && o.Page.Rating < *q.minRating {
			continue
		}
		r := ranked{Outlet: o, offer: len(s.offers[o.ID]) > 0}
		if e := o.Estimate(); e != nil {
			if q.maxMinutes != nil && float64(e.MaxMinutes) > *q.maxMinutes {
				continue
			}
			r.eta = *e
		}
		all = append(all, r)
	}
	if len(all) > 0 && all[0].Reach != nil {
		near(all, q.sort)
	} else {
		about(all, false)
	}
	named, err := h.Catalogue.Cuisines(ctx, db, claimed(all))
	if err != nil {
		return outletPage{}, err
	}
	kitchens, dishes := tally{}, tally{}
	for _, o := range all {
		kitchens.add(cooks(o.Outlet, named))
		dishes.add(makes(o.Outlet))
	}
	page := cut(all, q)
	out := outletPage{Outlets: []outletCard{}, paging: paging{len(all), q.page, q.size, kitchens.list(), dishes.list()}}
	outlets := make([]market.Outlet, len(page))
	for i, o := range page {
		outlets[i] = o.Outlet
	}
	tills, err := till.OpenAll(ctx, h.Sources, db, outlets)
	if err != nil {
		return outletPage{}, err
	}
	for _, o := range page {
		t := tills[o.CountryID]
		card := outletCard{OutletID: o.ID, MerchantID: o.MerchantID, Name: o.Name, DisplayName: o.DisplayName(), Tagline: o.Profile.Tagline,
			LogoURL: h.Picture(ctx, o.Profile.LogoKey), CoverURL: h.Picture(ctx, o.Profile.CoverKey), Cuisines: cooks(o.Outlet, named),
			Rating: o.Page.Rating, ReviewCount: o.Page.Reviews, IsFeatured: o.Page.Featured, IsOpenNow: o.AcceptingOrders,
			DeliveryFeeMinor: o.Page.DeliveryFeeMinor, MinimumOrderMinor: o.Page.MinimumOrderMinor, Currency: t.Currency}
		if running := s.offers[o.ID]; len(running) > 0 {
			v := t.Offer(running[0])
			card.Offer = &v
		}
		if o.Reach != nil {
			m := meters(o.Reach.Meters)
			card.DistanceMeters, card.Eta, card.PlatformDelivers = &m, &o.eta, &o.Reach.ByPlatform
		}
		out.Outlets = append(out.Outlets, card)
	}
	return out, nil
}

func meters(v float64) int { return int(math.Floor(v + 0.5)) }

func claimed(all []ranked) []string {
	out := []string{}
	for _, o := range all {
		out = append(out, o.Profile.CuisineIDs...)
	}
	return out
}

// cooks is what a place presents itself with and what the dishes it sells are,
// each once, by name.
func cooks(o market.Outlet, named map[string]catalogue.Tag) []catalogue.Tag {
	out, seen := []catalogue.Tag{}, map[string]bool{}
	add := func(t catalogue.Tag) {
		if t.ID != "" && !seen[t.ID] {
			seen[t.ID], out = true, append(out, t)
		}
	}
	for _, id := range o.Profile.CuisineIDs {
		add(named[id])
	}
	for _, i := range o.Shelf.Items {
		for _, c := range i.Cuisines {
			add(c)
		}
	}
	slices.SortStableFunc(out, func(a, b catalogue.Tag) int { return geography.LocaleCompare(a.Name, b.Name) })
	return out
}

// makes is what the dishes a place sells are, each once.
func makes(o market.Outlet) []catalogue.Tag {
	out, seen := []catalogue.Tag{}, map[string]bool{}
	for _, i := range o.Shelf.Items {
		for _, t := range i.DishTypes {
			if !seen[t.ID] {
				seen[t.ID], out = true, append(out, t)
			}
		}
	}
	return out
}

// ---- dishes ----------------------------------------------------------------

type mealOutlet struct {
	OutletID    string  `json:"outletId"`
	Name        string  `json:"name"`
	DisplayName string  `json:"displayName"`
	LogoURL     *string `json:"logoUrl"`
}

type mealDelivery struct {
	DistanceMeters   int             `json:"distanceMeters"`
	Eta              market.Estimate `json:"eta"`
	DeliveryFeeMinor *int            `json:"deliveryFeeMinor"`
}

type mealCard struct {
	MealID            string          `json:"mealId"`
	MenuItemID        string          `json:"menuItemId"`
	OutletID          string          `json:"outletId"`
	Name              string          `json:"name"`
	Description       *string         `json:"description"`
	Image             *till.Image     `json:"image"`
	Cuisines          []catalogue.Tag `json:"cuisines"`
	DietaryTags       []catalogue.Tag `json:"dietaryTags"`
	DishTypes         []catalogue.Tag `json:"dishTypes"`
	IsCombo           bool            `json:"isCombo"`
	PriceMinor        int             `json:"priceMinor"`
	WasPriceMinor     *int            `json:"wasPriceMinor"`
	Offer             *till.Offer     `json:"offer"`
	Currency          till.Currency   `json:"currency"`
	Outlet            mealOutlet      `json:"outlet"`
	IsAvailable       bool            `json:"isAvailable"`
	UnavailableReason *string         `json:"unavailableReason"`
	Delivery          *mealDelivery   `json:"delivery"`
}

type mealPage struct {
	Meals []mealCard `json:"meals"`
	paging
}

// mostMeals bounds what one answer weighs.
const mostMeals = 5000

type dish struct {
	item  catalogue.ShelfItem
	at    int // its outlet's place in the ranking
	nth   int // of its outlet
	price till.Price
}

// dishes lists what can be ordered now: a dish that is sold out, or not served at
// this hour, is on its place's own page and not in a feed. A dish of a place that
// is closed is here, and says so.
func (h *Handlers) dishes(ctx context.Context, db market.DB, s set, q query) (mealPage, error) {
	all := make([]ranked, len(s.outlets))
	for i, o := range s.outlets {
		all[i] = ranked{Outlet: o}
		if e := o.Estimate(); e != nil {
			all[i].eta = *e
		}
	}
	// An offer of a place may not touch the dish on the card, so it moves nothing.
	if len(all) > 0 && all[0].Reach != nil {
		near(all, q.sort)
	} else {
		about(all, true)
	}
	outlets := make([]market.Outlet, len(all))
	for i, o := range all {
		outlets[i] = o.Outlet
	}
	tills, err := till.OpenAll(ctx, h.Sources, db, outlets)
	if err != nil {
		return mealPage{}, err
	}
	found, kitchens, kinds := []dish{}, tally{}, tally{}
	weighed := 0
scan:
	for at, o := range all {
		items := slices.Clone(o.Shelf.Items)
		// The merchant's order, whatever the outlet's sections.
		slices.SortStableFunc(items, func(a, b catalogue.ShelfItem) int {
			return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.Name, b.Name), cmp.Compare(a.OfferingID, b.OfferingID))
		})
		nth := 0
		named := q.search != "" && (contains(o.Name, q.search) || contains(o.DisplayName(), q.search))
		for _, i := range items {
			if !i.Orderable() || q.search != "" && !named && !contains(i.Name, q.search) ||
				len(q.cuisines) > 0 && !hasAny(i.Cuisines, q.cuisines) || len(q.dietary) > 0 && !hasAny(i.DietaryTags, q.dietary) ||
				len(q.dishTypes) > 0 && !hasAny(i.DishTypes, q.dishTypes) {
				continue
			}
			if weighed++; weighed > mostMeals {
				logger.FromContext(ctx).Warn("storefront: more dishes than one feed weighs; the rest were left out", "most", mostMeals)
				break scan
			}
			d := dish{item: i, at: at, nth: nth, price: tills[o.CountryID].Price(i.ItemID, i.PriceMinor, s.offers[o.ID])}
			if q.hasOffer && d.price.Offer == nil {
				continue
			}
			nth++
			found = append(found, d)
			kitchens.add(i.Cuisines)
			kinds.add(i.DishTypes)
		}
	}
	// Open places first, then each place's first dish, then each one's second: one
	// kitchen's whole menu does not fill a page.
	slices.SortStableFunc(found, func(a, b dish) int {
		return cmp.Or(first(all[a.at].AcceptingOrders, all[b.at].AcceptingOrders), cmp.Compare(a.nth, b.nth), cmp.Compare(a.at, b.at))
	})
	page := cut(found, q)
	photos, err := h.photos(ctx, db, all, page, s.now)
	if err != nil {
		return mealPage{}, err
	}
	out := mealPage{Meals: []mealCard{}, paging: paging{len(found), q.page, q.size, kitchens.list(), kinds.list()}}
	for _, d := range page {
		o, i := all[d.at], d.item
		card := mealCard{MealID: i.OfferingID, MenuItemID: i.ItemID, OutletID: o.ID, Name: i.Name, Description: i.Description, Image: photos[i.OfferingID],
			Cuisines: i.Cuisines, DietaryTags: i.DietaryTags, DishTypes: i.DishTypes, IsCombo: i.IsCombo, PriceMinor: d.price.Minor, WasPriceMinor: d.price.WasMinor, Offer: d.price.Offer,
			Currency: tills[o.CountryID].Currency, IsAvailable: o.AcceptingOrders,
			Outlet: mealOutlet{o.ID, o.Name, o.DisplayName(), h.Picture(ctx, o.Profile.LogoKey)}}
		if !o.AcceptingOrders {
			closed := till.OutletClosed
			card.UnavailableReason = &closed
		}
		if o.Reach != nil {
			card.Delivery = &mealDelivery{meters(o.Reach.Meters), o.eta, o.Page.DeliveryFeeMinor}
		}
		out.Meals = append(out.Meals, card)
	}
	return out, nil
}

// photos are read for one page only.
func (h *Handlers) photos(ctx context.Context, db market.DB, all []ranked, page []dish, now time.Time) (map[string]*till.Image, error) {
	ask := catalogue.ShelfAsk{At: now, Offerings: []string{}}
	seen := map[int]bool{}
	for _, d := range page {
		ask.Offerings = append(ask.Offerings, d.item.OfferingID)
		if !seen[d.at] {
			seen[d.at] = true
			ask.Places = append(ask.Places, catalogue.ShelfPlace{ID: all[d.at].ID, Timezone: all[d.at].Timezone})
		}
	}
	out := map[string]*till.Image{}
	if len(page) == 0 {
		return out, nil
	}
	shelves, err := h.Catalogue.Shelves(ctx, db, ask)
	for _, s := range shelves {
		for _, i := range s.Items {
			if len(i.Images) > 0 {
				v := till.ImageOf(i.Images[0])
				out[i.OfferingID] = &v
			}
		}
	}
	return out, err
}

// ---- routes ----------------------------------------------------------------

// Outlets: GET /api/customer/v1/discovery/outlets
func (h *Handlers) Outlets(w http.ResponseWriter, r *http.Request) error {
	var out struct {
		Serviceability customer.Serviceability `json:"serviceability"`
		outletPage
	}
	err := h.near(r, func(db market.DB, at market.Spot, s set) (err error) {
		out.Serviceability = at.Serviceability
		out.outletPage, err = h.places(r.Context(), db, s, parse(r.URL.Query()))
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Restaurants fetched", out)
}

// CityOutlets: GET /api/customer/v1/discovery/cities/{slug}/outlets
func (h *Handlers) CityOutlets(w http.ResponseWriter, r *http.Request) error {
	var out struct {
		City market.City `json:"city"`
		outletPage
	}
	err := h.about(r, func(db market.DB, c market.City, s set) (err error) {
		out.City = c
		out.outletPage, err = h.places(r.Context(), db, s, parse(r.URL.Query()))
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "City inventory fetched", out)
}

// Meals: GET /api/customer/v1/discovery/meals
func (h *Handlers) Meals(w http.ResponseWriter, r *http.Request) error {
	var out struct {
		Serviceability customer.Serviceability `json:"serviceability"`
		mealPage
	}
	err := h.near(r, func(db market.DB, at market.Spot, s set) (err error) {
		out.Serviceability = at.Serviceability
		out.mealPage, err = h.dishes(r.Context(), db, s, parse(r.URL.Query()))
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Meals fetched", out)
}

// CityMeals: GET /api/customer/v1/discovery/cities/{slug}/meals
func (h *Handlers) CityMeals(w http.ResponseWriter, r *http.Request) error {
	var out struct {
		City market.City `json:"city"`
		mealPage
	}
	err := h.about(r, func(db market.DB, c market.City, s set) (err error) {
		out.City = c
		out.mealPage, err = h.dishes(r.Context(), db, s, parse(r.URL.Query()))
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "City meals fetched", out)
}

func (h *Handlers) near(r *http.Request, fn func(market.DB, market.Spot, set) error) error {
	ctx, now := r.Context(), h.Clock()
	return h.Read(ctx, func(db market.DB) error {
		at, err := h.Locate(ctx, db, market.WhereOf(r.URL.Query()), now)
		if err != nil {
			return err
		}
		outlets, err := h.Reaching(ctx, db, at.Point, now)
		if err != nil {
			return err
		}
		s, err := h.set(ctx, db, outlets, now)
		if err != nil {
			return err
		}
		return fn(db, at, s)
	})
}

func (h *Handlers) about(r *http.Request, fn func(market.DB, market.City, set) error) error {
	ctx, now := r.Context(), h.Clock()
	return h.Read(ctx, func(db market.DB) error {
		m, err := h.Market(ctx, db, r.PathValue("slug"))
		if err != nil {
			return err
		}
		outlets, err := h.In(ctx, db, m, now)
		if err != nil {
			return err
		}
		s, err := h.set(ctx, db, outlets, now)
		if err != nil {
			return err
		}
		return fn(db, market.City{ID: m.ID, Name: m.Name, Slug: m.Slug, Timezone: m.Timezone}, s)
	})
}
