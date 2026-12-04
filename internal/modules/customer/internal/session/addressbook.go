package session

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// A port of loadAddressBook (customer.address.service.ts), describeServiceability
// (customer.serviceability.ts), withCity (customer.geo.service.ts) and
// resolveCustomerMarkets (customer.markets.ts). Serviceability is resolved on
// every read, never stored: coverage changes when an admin edits a zone.

// serviceability is CustomerServiceability, keys in Express's order (withCity
// spreads the pure answer, then overwrites zoneName in place and appends the
// city).
type serviceability struct {
	Status                 string  `json:"status"`
	IsServiceable          bool    `json:"isServiceable"`
	ZoneID                 *string `json:"zoneId"`
	ZoneName               *string `json:"zoneName"`
	PlatformDelivers       bool    `json:"platformDelivers"`
	MerchantMaySelfDeliver bool    `json:"merchantMaySelfDeliver"`
	CityID                 *string `json:"cityId"`
	CityName               *string `json:"cityName"`
	CitySlug               *string `json:"citySlug"`
	CountryID              *string `json:"countryId"`
}

// address is @repo/types' CustomerAddress.
type address struct {
	ID             string         `json:"id"`
	Label          *string        `json:"label"`
	AddressLine1   string         `json:"addressLine1"`
	AddressLine2   *string        `json:"addressLine2"`
	City           string         `json:"city"`
	PostalCode     *string        `json:"postalCode"`
	CountryID      string         `json:"countryId"`
	Latitude       float64        `json:"latitude"`
	Longitude      float64        `json:"longitude"`
	IsDefault      bool           `json:"isDefault"`
	CreatedAt      httpx.Time     `json:"createdAt"`
	Serviceability serviceability `json:"serviceability"`
}

// market is @repo/types' CustomerMarket.
type market struct {
	CityID           string      `json:"cityId"`
	CitySlug         string      `json:"citySlug"`
	CityName         string      `json:"cityName"`
	CountryID        string      `json:"countryId"`
	IsDefault        bool        `json:"isDefault"`
	DefaultAddressID *string     `json:"defaultAddressId"`
	AddressCount     int         `json:"addressCount"`
	LastSelectedAt   *httpx.Time `json:"lastSelectedAt"`
}

type addressBook struct {
	addresses        []address
	markets          []market
	defaultCitySlug  *string
	defaultAddressID *string
}

func (m *Contributor) addressBook(ctx context.Context, customerID string) (addressBook, error) {
	rows, err := m.q.AddressRows(ctx, customerID)
	if err != nil {
		return addressBook{}, err
	}
	marketRows, err := m.q.MarketRows(ctx, customerID)
	if err != nil {
		return addressBook{}, err
	}
	cities, err := m.cities.OperatingCities(ctx)
	if err != nil {
		return addressBook{}, err
	}

	addresses := make([]address, 0, len(rows))
	inputs := make([]addressCity, 0, len(rows))
	for _, r := range rows {
		s, err := resolveServiceability(cities, geography.Point{Latitude: r.Latitude, Longitude: r.Longitude})
		if err != nil {
			return addressBook{}, err
		}
		addresses = append(addresses, address{
			ID: r.ID, Label: text(r.Label), AddressLine1: r.AddressLine1, AddressLine2: text(r.AddressLine2),
			City: r.City, PostalCode: text(r.PostalCode), CountryID: r.CountryId,
			Latitude: r.Latitude, Longitude: r.Longitude,
			CreatedAt: httpx.Time(r.CreatedAt.Time), Serviceability: s,
		})
		inputs = append(inputs, addressCity{id: r.ID, cityID: deref(s.CityID), createdAt: r.CreatedAt.Time})
	}

	byID := make(map[string]cityInfo, len(cities))
	for _, c := range cities {
		byID[c.ID] = cityInfo{slug: c.Slug, name: c.Name, countryID: c.CountryID}
	}
	markets := make([]marketRow, 0, len(marketRows))
	for _, r := range marketRows {
		markets = append(markets, marketRow{cityID: r.CityId, isDefault: r.IsDefault,
			defaultAddressID: r.DefaultAddressId.String, lastSelectedAt: r.LastSelectedAt.Time})
	}
	res := resolveMarkets(markets, inputs, byID)

	for i := range addresses {
		cityID := deref(addresses[i].Serviceability.CityID)
		addresses[i].IsDefault = cityID != "" && res.defaultAddressByCity[cityID] == addresses[i].ID
	}
	book := addressBook{addresses: addresses, markets: res.markets}
	for _, mk := range res.markets {
		if mk.CityID == res.defaultCityID {
			book.defaultCitySlug = &mk.CitySlug
			book.defaultAddressID = mk.DefaultAddressID
			break
		}
	}
	return book, nil
}

// resolveServiceability is resolveCustomerLocation's serviceability: which
// operating city holds the point, then what its zone permits there.
func resolveServiceability(cities []geography.City, p geography.Point) (serviceability, error) {
	city := geography.FindCityForPoint(cities, p)
	if city == nil {
		return describe(nil), nil
	}
	caps, err := geography.ResolveAtPoint(p, *city)
	if err != nil {
		return serviceability{}, err
	}
	s := describe(&caps)
	// withCity: the customer-facing zone label is the zone's publicName, and
	// the country comes from the resolved city, never from the caller.
	if caps.Zone != nil && s.ZoneID != nil {
		s.ZoneName = &caps.Zone.PublicName
	}
	s.CityID, s.CityName, s.CitySlug, s.CountryID = &city.ID, &city.Name, &city.Slug, &city.CountryID
	return s, nil
}

// describe is describeServiceability: the most specific true statement wins.
func describe(c *geography.Capabilities) serviceability {
	if c == nil {
		return base("OUTSIDE_COVERAGE", nil, false, false)
	}
	switch {
	case !c.BoundaryConfigured:
		return base("AREA_NOT_CONFIGURED", c.Zone, false, false)
	case !c.WithinCityBoundary:
		return base("OUTSIDE_COVERAGE", nil, false, false)
	case !c.CityActive:
		return base("CITY_INACTIVE", c.Zone, false, false)
	case !c.CanListOnDemand:
		return base("AREA_NOT_LAUNCHED", c.Zone, false, false)
	case !c.IsOperational:
		return base("AREA_PAUSED", c.Zone, false, false)
	}
	return base("SERVICEABLE", c.Zone, c.CanPlatformDeliverOnDemand, c.CanSelfDeliverOnDemand)
}

// base: zoneName here is the operational name, as Express's pure rule returns
// it; withCity replaces it with the public one.
func base(status string, z *geography.Zone, platform, self bool) serviceability {
	s := serviceability{Status: status, IsServiceable: status == "SERVICEABLE",
		PlatformDelivers: platform, MerchantMaySelfDeliver: self}
	if z != nil {
		s.ZoneID, s.ZoneName = &z.ID, &z.Name
	}
	return s
}

// ─── resolveCustomerMarkets ──────────────────────────────────────────────────

type marketRow struct {
	cityID, defaultAddressID string // "" for null
	isDefault                bool
	lastSelectedAt           time.Time
}

type addressCity struct {
	id, cityID string // cityID "" outside every operating city
	createdAt  time.Time
}

type cityInfo struct{ slug, name, countryID string }

type resolvedMarkets struct {
	markets              []market
	defaultCityID        string // "" for none
	defaultAddressByCity map[string]string
}

// resolveMarkets is resolveCustomerMarkets, step for step. Every sort is
// stable, as JavaScript's Array.prototype.sort is, so ties keep the order the
// rows were loaded in.
func resolveMarkets(rows []marketRow, addresses []addressCity, cities map[string]cityInfo) resolvedMarkets {
	// rowByCity, in row order (a JS Map keeps insertion order; a later row for
	// the same city replaces the value but keeps the first position).
	rowByCity := map[string]marketRow{}
	var rowOrder []string
	for _, r := range rows {
		if _, ok := cities[r.cityID]; !ok {
			continue
		}
		if _, seen := rowByCity[r.cityID]; !seen {
			rowOrder = append(rowOrder, r.cityID)
		}
		rowByCity[r.cityID] = r
	}

	newestFirst := append([]addressCity(nil), addresses...)
	sort.SliceStable(newestFirst, func(i, j int) bool { return newestFirst[i].createdAt.After(newestFirst[j].createdAt) })
	addressesByCity := map[string][]addressCity{}
	var addressOrder []string
	for _, a := range newestFirst {
		if _, ok := cities[a.cityID]; a.cityID == "" || !ok {
			continue
		}
		if _, seen := addressesByCity[a.cityID]; !seen {
			addressOrder = append(addressOrder, a.cityID)
		}
		addressesByCity[a.cityID] = append(addressesByCity[a.cityID], a)
	}

	// cityIds: a Set of the row cities, then the address cities.
	var cityIDs []string
	inSet := map[string]bool{}
	for _, id := range append(append([]string(nil), rowOrder...), addressOrder...) {
		if !inSet[id] {
			inSet[id] = true
			cityIDs = append(cityIDs, id)
		}
	}

	defaultAddressByCity := map[string]string{}
	for _, cityID := range cityIDs {
		here := addressesByCity[cityID]
		claimed := rowByCity[cityID].defaultAddressID
		chosen := ""
		for _, a := range here {
			if claimed != "" && a.id == claimed {
				chosen = a.id
				break
			}
		}
		if chosen == "" && len(here) > 0 {
			chosen = here[0].id
		}
		if chosen != "" {
			defaultAddressByCity[cityID] = chosen
		}
	}

	defaultCityID := ""
	for _, id := range rowOrder {
		if rowByCity[id].isDefault {
			defaultCityID = id
			break
		}
	}
	if defaultCityID == "" && len(rowOrder) > 0 {
		bySelected := append([]string(nil), rowOrder...)
		sort.SliceStable(bySelected, func(i, j int) bool {
			return rowByCity[bySelected[i]].lastSelectedAt.After(rowByCity[bySelected[j]].lastSelectedAt)
		})
		defaultCityID = bySelected[0]
	}
	if defaultCityID == "" {
		for _, a := range newestFirst {
			if _, ok := cities[a.cityID]; a.cityID != "" && ok {
				defaultCityID = a.cityID
				break
			}
		}
	}

	markets := make([]market, 0, len(cityIDs))
	for _, cityID := range cityIDs {
		c := cities[cityID]
		mk := market{
			CityID: cityID, CitySlug: c.slug, CityName: c.name, CountryID: c.countryID,
			IsDefault: cityID == defaultCityID, AddressCount: len(addressesByCity[cityID]),
		}
		if id, ok := defaultAddressByCity[cityID]; ok {
			mk.DefaultAddressID = &id
		}
		if r, ok := rowByCity[cityID]; ok {
			t := httpx.Time(r.lastSelectedAt)
			mk.LastSelectedAt = &t
		}
		markets = append(markets, mk)
	}
	sort.SliceStable(markets, func(i, j int) bool { return marketLess(markets[i], markets[j]) })
	return resolvedMarkets{markets: markets, defaultCityID: defaultCityID, defaultAddressByCity: defaultAddressByCity}
}

// marketLess: the default first, then the most recently selected (ISO strings
// compared, as Express compares them; a never-selected city's "" sorts last),
// then the city name.
func marketLess(a, b market) bool {
	if a.IsDefault != b.IsDefault {
		return a.IsDefault
	}
	as, bs := isoOrEmpty(a.LastSelectedAt), isoOrEmpty(b.LastSelectedAt)
	if as != bs {
		return geography.LocaleCompare(bs, as) < 0 // descending
	}
	return geography.LocaleCompare(a.CityName, b.CityName) < 0
}

func isoOrEmpty(t *httpx.Time) string {
	if t == nil {
		return ""
	}
	return t.String()
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
