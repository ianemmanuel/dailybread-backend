// Package customergeo is Geography's public, customer-facing window onto the
// marketplace (Go ADR-0003 decision 1, §10; geography slice 10), replacing
// the Express routes GET /geo/markets and GET /geo/cities/:citySlug:
//
//	GET  /api/customer/v1/geo/markets                         every market (listed MarketplaceArea), by country
//	GET  /api/customer/v1/geo/markets/{slug}                  one market: zone names and a map viewport
//	GET  /api/customer/v1/geo/locate?latitude=&longitude=     the geographic context of one point
//	POST /internal/v1/geography/market                        one market by slug, for the Express consumers
//	POST /internal/v1/geography/markets                       every listed market, for Customer Management in Express
//
// Geography answers WHERE: which market and zone hold a point, and the
// geographic destination policy there (§5.2 without an outlet). It does not
// answer whether anything can be delivered or ordered: outlet availability,
// delivery coverage and feasibility, and order eligibility belong to the
// modules that own them, which compose this answer with their own. It
// manages no customer data (addresses, chosen markets, preferences).
//
// "City" stays the customer-facing word for a market (ADR-0003 §6): the
// /city/[slug] segment is a market's slug, and the list keeps the `cities`
// key the customer app reads. A restriction's reason and category are never
// sent (decision 16): a point under one answers LOCATION_RESTRICTED.
package customergeo

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serves the routes.
type Handlers struct {
	Store *store.Markets
	Eval  *policy.Evaluator
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

func (h *Handlers) now() time.Time {
	t := time.Now()
	if h.Now != nil {
		t = h.Now()
	}
	return t.UTC().Truncate(time.Millisecond)
}

// ---- shapes -------------------------------------------------------------------

// MarketCity is one market as the customer app names it (ADR-0003 §6).
type MarketCity struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Timezone string `json:"timezone"`
}

// MarketGroup is a country and its markets.
type MarketGroup struct {
	CountryID   string       `json:"countryId"`
	CountryName string       `json:"countryName"`
	CountrySlug string       `json:"countrySlug"`
	CountryCode string       `json:"countryCode"`
	Cities      []MarketCity `json:"cities"`
}

// CountryRef is a market's country.
type CountryRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	Code string `json:"code"`
}

// LatLng is a map position.
type LatLng struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Bounds is a map box.
type Bounds struct {
	North float64 `json:"north"`
	South float64 `json:"south"`
	East  float64 `json:"east"`
	West  float64 `json:"west"`
}

// Viewport is where to point a map, and never a location.
type Viewport struct {
	Center *LatLng `json:"center"`
	Bounds *Bounds `json:"bounds"`
}

// MarketDetail is one market: its country, the public names of the zones it
// operates in (`areas`, the key the customer app reads) and a map viewport.
type MarketDetail struct {
	City     MarketCity `json:"city"`
	Country  CountryRef `json:"country"`
	Areas    []string   `json:"areas"`
	Viewport Viewport   `json:"viewport"`
}

// LocatedMarket is the market holding a point.
type LocatedMarket struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Timezone  string `json:"timezone"`
	CountryID string `json:"countryId"`
}

// LocatedZone is the active zone holding a point, by its public name.
type LocatedZone struct {
	Name string `json:"name"`
}

// Located is the geographic context of a point. Destination is §5.2's
// geographic eligibility of the point on its own (decision 5, slice 8 D3):
// not an outlet's availability, not delivery feasibility, not order
// eligibility. All three are null where no listed market holds the point.
type Located struct {
	Market      *LocatedMarket   `json:"market"`
	Zone        *LocatedZone     `json:"zone"`
	Destination *policy.Decision `json:"destination"`
}

// ---- reads ---------------------------------------------------------------------

// Markets lists every listed market grouped by country (country name, then
// market public name).
func (h *Handlers) markets(ctx context.Context) ([]MarketGroup, error) {
	ms, err := h.Store.Listed(ctx)
	if err != nil {
		return nil, err
	}
	out := []MarketGroup{}
	for _, m := range ms {
		if n := len(out); n == 0 || out[n-1].CountryID != m.Country.ID {
			out = append(out, MarketGroup{CountryID: m.Country.ID, CountryName: m.Country.Name,
				CountrySlug: m.Country.Slug, CountryCode: m.Country.Code, Cities: []MarketCity{}})
		}
		g := &out[len(out)-1]
		g.Cities = append(g.Cities, MarketCity{ID: m.ID, Name: m.PublicName, Slug: m.Slug, Timezone: m.Timezone})
	}
	for i := range out {
		c := out[i].Cities
		sort.SliceStable(c, func(a, b int) bool { return geo.LocaleCompare(c[a].Name, c[b].Name) < 0 })
	}
	return out, nil
}

// ListedMarket is one listed market as Customer Management keys a customer's
// chosen markets (ConsumerMarket) by it: the area id, its slug (the
// /city/[slug] segment) and public name, and its country.
type ListedMarket struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	CountryID string `json:"countryId"`
}

// ListedMarkets is every listed market, in the list's order (country name,
// then id). Never cached.
func (h *Handlers) ListedMarkets(ctx context.Context) ([]ListedMarket, error) {
	ms, err := h.Store.Listed(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ListedMarket, len(ms))
	for i, m := range ms {
		out[i] = ListedMarket{ID: m.ID, Slug: m.Slug, Name: m.PublicName, CountryID: m.Country.ID}
	}
	return out, nil
}

// market is one listed market; database.ErrNotFound when there is none.
func (h *Handlers) market(ctx context.Context, slug string) (MarketDetail, error) {
	d, err := h.Store.BySlug(ctx, slug)
	if err != nil {
		return MarketDetail{}, err
	}
	names := append([]string{}, d.ZoneNames...)
	sort.SliceStable(names, func(a, b int) bool { return geo.LocaleCompare(names[a], names[b]) < 0 })
	v := d.Viewport
	return MarketDetail{
		City:    MarketCity{ID: d.ID, Name: d.PublicName, Slug: d.Slug, Timezone: d.Timezone},
		Country: CountryRef{ID: d.Country.ID, Name: d.Country.Name, Slug: d.Country.Slug, Code: d.Country.Code},
		Areas:   names,
		Viewport: Viewport{
			Center: &LatLng{Latitude: v.CenterLatitude, Longitude: v.CenterLongitude},
			Bounds: &Bounds{North: v.North, South: v.South, East: v.East, West: v.West},
		},
	}, nil
}

// locate is the geographic context of p now. A point in an area whose
// country is not open to customers is answered like a point in no market:
// the market list does not offer it, so neither does this.
func (h *Handlers) locate(ctx context.Context, p policy.Point) (Located, error) {
	res, err := h.Eval.PointPolicy(ctx, []policy.Point{p}, h.now())
	if err != nil {
		return Located{}, err
	}
	r := res[0]
	pl := r.Placement
	if pl.MarketplaceAreaID == "" || r.DestinationEligibility == nil ||
		slices.Contains(r.DestinationEligibility.Reasons, policy.CountryNotOpen) {
		return Located{}, nil
	}
	out := Located{
		Market: &LocatedMarket{ID: pl.MarketplaceAreaID, Name: pl.AreaPublicName, Slug: pl.AreaSlug,
			Timezone: pl.Timezone, CountryID: pl.CountryID},
		Destination: r.DestinationEligibility,
	}
	// A draft zone's name is internal until it is activated.
	if pl.OperationalZoneID != "" && pl.ZoneState == "ACTIVE" {
		out.Zone = &LocatedZone{Name: pl.ZonePublicName}
	}
	return out, nil
}

// ---- public routes -------------------------------------------------------------

var errMarketNotFound = httpx.NewError(http.StatusNotFound, "MARKET_NOT_FOUND", "We do not have a page for that city.")

// Markets serves GET /api/customer/v1/geo/markets.
func (h *Handlers) Markets(w http.ResponseWriter, r *http.Request) error {
	ms, err := h.markets(r.Context())
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Markets fetched", struct {
		Markets []MarketGroup `json:"markets"`
	}{ms})
}

// Market serves GET /api/customer/v1/geo/markets/{slug}.
func (h *Handlers) Market(w http.ResponseWriter, r *http.Request) error {
	d, err := h.market(r.Context(), r.PathValue("slug"))
	if errors.Is(err, database.ErrNotFound) {
		return errMarketNotFound
	}
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Market fetched", d)
}

// Locate serves GET /api/customer/v1/geo/locate?latitude=&longitude=.
func (h *Handlers) Locate(w http.ResponseWriter, r *http.Request) error {
	p, err := pointQuery(r)
	if err != nil {
		return err
	}
	out, err := h.locate(r.Context(), p)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Location resolved", out)
}

// pointQuery reads ?latitude=&longitude= with the codes the Express
// serviceability check answered.
func pointQuery(r *http.Request) (policy.Point, error) {
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("latitude")) == "" || strings.TrimSpace(q.Get("longitude")) == "" {
		return policy.Point{}, httpx.NewError(http.StatusBadRequest, "LOCATION_REQUIRED",
			"Tell us where you are before we can show what is available.")
	}
	lat, latErr := strconv.ParseFloat(strings.TrimSpace(q.Get("latitude")), 64)
	lng, lngErr := strconv.ParseFloat(strings.TrimSpace(q.Get("longitude")), 64)
	if latErr != nil || lngErr != nil || math.IsNaN(lat) || math.IsNaN(lng) || math.IsInf(lat, 0) || math.IsInf(lng, 0) ||
		math.Abs(lat) > 90 || math.Abs(lng) > 180 {
		return policy.Point{}, httpx.NewError(http.StatusBadRequest, "INVALID_LOCATION", "That is not a valid location.")
	}
	return policy.Point{Latitude: lat, Longitude: lng}, nil
}

// ---- internal route ------------------------------------------------------------

type marketBody struct {
	Slug *string `json:"slug"`
}

func (b *marketBody) Validate() []httpx.FieldError {
	if b.Slug == nil || strings.TrimSpace(*b.Slug) == "" || len(*b.Slug) > 200 {
		return []httpx.FieldError{{Field: "slug", Message: "Required: 1 to 200 characters"}}
	}
	return nil
}

// InternalMarket serves POST /internal/v1/geography/market {slug}: the listed
// market with that slug, or null. The Express consumers (city-wide discovery)
// read a market through this, never through Geography's tables.
func (h *Handlers) InternalMarket(w http.ResponseWriter, r *http.Request) error {
	var b marketBody
	if err := policy.DecodeStrict(w, r, &b); err != nil {
		return err
	}
	d, err := h.market(r.Context(), *b.Slug)
	if errors.Is(err, database.ErrNotFound) {
		return httpx.OK(w, struct {
			Market *MarketDetail `json:"market"`
		}{nil})
	}
	if err != nil {
		return err
	}
	return httpx.OK(w, struct {
		Market *MarketDetail `json:"market"`
	}{&d})
}

// noBody is a request that carries no fields: {} or nothing.
type noBody struct{}

func (*noBody) Validate() []httpx.FieldError { return nil }

// InternalMarkets serves POST /internal/v1/geography/markets {}: every listed
// market. Customer Management in Express resolves a customer's chosen markets
// and an address's market through this, never through Geography's tables.
func (h *Handlers) InternalMarkets(w http.ResponseWriter, r *http.Request) error {
	var b noBody
	if err := policy.DecodeStrict(w, r, &b); err != nil {
		return err
	}
	ms, err := h.ListedMarkets(r.Context())
	if err != nil {
		return err
	}
	return httpx.OK(w, struct {
		Markets []ListedMarket `json:"markets"`
	}{ms})
}
