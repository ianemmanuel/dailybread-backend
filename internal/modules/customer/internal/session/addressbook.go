package session

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// A port of loadAddressBook (customer.address.service.ts) and
// resolveCustomerMarkets (customer.markets.ts). Each address's
// serviceability is Geography's point policy for its pin, read on every
// request and never stored (geography slice 10): Customer Management
// composes it and decides nothing geographic itself.
//
// A market is a listed MarketplaceArea (Go ADR-0003 decision 1), never a
// City. The customer's chosen markets (ConsumerMarket) are keyed by the area
// id; an address belongs to the market Geography places its pin in, when that
// market is listed. Both identities come from Geography: ListedMarkets for
// the id, slug, name and country, PointPolicy for the pin's placement.

// Statuses of an address's serviceability: ELIGIBLE, or the strongest of
// Geography's destination reasons, or OUTSIDE_MARKETPLACE_AREA where no
// authorized area holds the pin (Geography gives no destination decision
// there).
const (
	statusEligible       = "ELIGIBLE"
	statusOutsideMarkets = "OUTSIDE_MARKETPLACE_AREA"
)

// serviceability is @repo/types' Serviceability: the geographic context of a
// pin (Geography's destination eligibility, decision 5), never a delivery or
// order decision. Keys in Express's order.
type serviceability struct {
	Status            string  `json:"status"`
	IsEligible        bool    `json:"isEligible"`
	MarketplaceAreaID *string `json:"marketplaceAreaId"`
	MarketName        *string `json:"marketName"`
	ZoneName          *string `json:"zoneName"`
	CountryID         *string `json:"countryId"`
}

// addressMarket is the listed market (MarketplaceArea) a pin is placed in:
// the market whose default address this address can be. Null when the pin is
// in no listed market.
type addressMarket struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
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
	Market         *addressMarket `json:"market"`
}

// market is @repo/types' CustomerMarket.
type market struct {
	MarketplaceAreaID string      `json:"marketplaceAreaId"`
	Slug              string      `json:"slug"`
	Name              string      `json:"name"`
	CountryID         string      `json:"countryId"`
	IsDefault         bool        `json:"isDefault"`
	DefaultAddressID  *string     `json:"defaultAddressId"`
	AddressCount      int         `json:"addressCount"`
	LastSelectedAt    *httpx.Time `json:"lastSelectedAt"`
}

type addressBook struct {
	addresses         []address
	markets           []market
	defaultMarketSlug *string
	defaultAddressID  *string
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
	listed, err := m.geo.ListedMarkets(ctx)
	if err != nil {
		return addressBook{}, err
	}
	byID := make(map[string]marketInfo, len(listed))
	for _, l := range listed {
		byID[l.ID] = marketInfo{slug: l.Slug, name: l.Name, countryID: l.CountryID}
	}
	var policies []geography.PointResult
	if len(rows) > 0 {
		points := make([]geography.EvalPoint, len(rows))
		for i, r := range rows {
			points[i] = geography.EvalPoint{Latitude: r.Latitude, Longitude: r.Longitude}
		}
		if policies, err = m.geo.PointPolicy(ctx, points, m.now().UTC().Truncate(time.Millisecond)); err != nil {
			return addressBook{}, err
		}
	}

	addresses := make([]address, 0, len(rows))
	inputs := make([]addressArea, 0, len(rows))
	for i, r := range rows {
		var am *addressMarket
		if id := policies[i].Placement.MarketplaceAreaID; id != "" {
			if l, ok := byID[id]; ok {
				am = &addressMarket{ID: id, Slug: l.slug, Name: l.name}
			}
		}
		addresses = append(addresses, address{
			ID: r.ID, Label: text(r.Label), AddressLine1: r.AddressLine1, AddressLine2: text(r.AddressLine2),
			City: r.City, PostalCode: text(r.PostalCode), CountryID: r.CountryId,
			Latitude: r.Latitude, Longitude: r.Longitude,
			CreatedAt: httpx.Time(r.CreatedAt.Time), Serviceability: describe(policies[i]), Market: am,
		})
		areaID := ""
		if am != nil {
			areaID = am.ID
		}
		inputs = append(inputs, addressArea{id: r.ID, areaID: areaID, createdAt: r.CreatedAt.Time})
	}

	markets := make([]marketRow, 0, len(marketRows))
	for _, r := range marketRows {
		markets = append(markets, marketRow{areaID: r.MarketplaceAreaId, isDefault: r.IsDefault,
			defaultAddressID: r.DefaultAddressId.String, lastSelectedAt: r.LastSelectedAt.Time})
	}
	res := resolveMarkets(markets, inputs, byID)

	for i := range addresses {
		areaID := inputs[i].areaID
		addresses[i].IsDefault = areaID != "" && res.defaultAddressByArea[areaID] == addresses[i].ID
	}
	book := addressBook{addresses: addresses, markets: res.markets}
	for _, mk := range res.markets {
		if mk.MarketplaceAreaID == res.defaultAreaID {
			book.defaultMarketSlug = &mk.Slug
			book.defaultAddressID = mk.DefaultAddressID
			break
		}
	}
	return book, nil
}

// describe composes Geography's point policy for a pin into the address's
// serviceability: Geography's own strongest reason, never one derived here.
// The zone is named only when it is active (a draft zone's name is
// internal); the country is the placement area's.
func describe(r geography.PointResult) serviceability {
	d := r.DestinationEligibility
	if d == nil || r.Placement.MarketplaceAreaID == "" {
		return serviceability{Status: statusOutsideMarkets}
	}
	p := r.Placement
	s := serviceability{Status: statusEligible, IsEligible: d.Allowed,
		MarketplaceAreaID: &p.MarketplaceAreaID, MarketName: &p.AreaPublicName, CountryID: &p.CountryID}
	if !d.Allowed {
		s.Status = string(d.Reasons[0])
	}
	if p.OperationalZoneID != "" && p.ZoneState == "ACTIVE" {
		s.ZoneName = &p.ZonePublicName
	}
	return s
}

// ─── resolveCustomerMarkets ──────────────────────────────────────────────────

type marketRow struct {
	areaID, defaultAddressID string // "" for null
	isDefault                bool
	lastSelectedAt           time.Time
}

type addressArea struct {
	id, areaID string // areaID "" outside every listed market
	createdAt  time.Time
}

type marketInfo struct{ slug, name, countryID string }

type resolvedMarkets struct {
	markets              []market
	defaultAreaID        string // "" for none
	defaultAddressByArea map[string]string
}

// resolveMarkets is resolveCustomerMarkets, step for step. Every sort is
// stable, as JavaScript's Array.prototype.sort is, so ties keep the order the
// rows were loaded in.
func resolveMarkets(rows []marketRow, addresses []addressArea, listed map[string]marketInfo) resolvedMarkets {
	// rowByArea, in row order (a JS Map keeps insertion order; a later row for
	// the same market replaces the value but keeps the first position).
	rowByArea := map[string]marketRow{}
	var rowOrder []string
	for _, r := range rows {
		if _, ok := listed[r.areaID]; !ok {
			continue
		}
		if _, seen := rowByArea[r.areaID]; !seen {
			rowOrder = append(rowOrder, r.areaID)
		}
		rowByArea[r.areaID] = r
	}

	newestFirst := append([]addressArea(nil), addresses...)
	sort.SliceStable(newestFirst, func(i, j int) bool { return newestFirst[i].createdAt.After(newestFirst[j].createdAt) })
	addressesByArea := map[string][]addressArea{}
	var addressOrder []string
	for _, a := range newestFirst {
		if _, ok := listed[a.areaID]; a.areaID == "" || !ok {
			continue
		}
		if _, seen := addressesByArea[a.areaID]; !seen {
			addressOrder = append(addressOrder, a.areaID)
		}
		addressesByArea[a.areaID] = append(addressesByArea[a.areaID], a)
	}

	// areaIDs: a Set of the row markets, then the address markets.
	var areaIDs []string
	inSet := map[string]bool{}
	for _, id := range append(append([]string(nil), rowOrder...), addressOrder...) {
		if !inSet[id] {
			inSet[id] = true
			areaIDs = append(areaIDs, id)
		}
	}

	defaultAddressByArea := map[string]string{}
	for _, areaID := range areaIDs {
		here := addressesByArea[areaID]
		claimed := rowByArea[areaID].defaultAddressID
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
			defaultAddressByArea[areaID] = chosen
		}
	}

	defaultAreaID := ""
	for _, id := range rowOrder {
		if rowByArea[id].isDefault {
			defaultAreaID = id
			break
		}
	}
	if defaultAreaID == "" && len(rowOrder) > 0 {
		bySelected := append([]string(nil), rowOrder...)
		sort.SliceStable(bySelected, func(i, j int) bool {
			return rowByArea[bySelected[i]].lastSelectedAt.After(rowByArea[bySelected[j]].lastSelectedAt)
		})
		defaultAreaID = bySelected[0]
	}
	if defaultAreaID == "" {
		for _, a := range newestFirst {
			if _, ok := listed[a.areaID]; a.areaID != "" && ok {
				defaultAreaID = a.areaID
				break
			}
		}
	}

	markets := make([]market, 0, len(areaIDs))
	for _, areaID := range areaIDs {
		c := listed[areaID]
		mk := market{
			MarketplaceAreaID: areaID, Slug: c.slug, Name: c.name, CountryID: c.countryID,
			IsDefault: areaID == defaultAreaID, AddressCount: len(addressesByArea[areaID]),
		}
		if id, ok := defaultAddressByArea[areaID]; ok {
			mk.DefaultAddressID = &id
		}
		if r, ok := rowByArea[areaID]; ok {
			t := httpx.Time(r.lastSelectedAt)
			mk.LastSelectedAt = &t
		}
		markets = append(markets, mk)
	}
	sort.SliceStable(markets, func(i, j int) bool { return marketLess(markets[i], markets[j]) })
	return resolvedMarkets{markets: markets, defaultAreaID: defaultAreaID, defaultAddressByArea: defaultAddressByArea}
}

// marketLess: the default first, then the most recently selected (ISO strings
// compared, as Express compares them; a never-selected market's "" sorts last),
// then the market name.
func marketLess(a, b market) bool {
	if a.IsDefault != b.IsDefault {
		return a.IsDefault
	}
	as, bs := isoOrEmpty(a.LastSelectedAt), isoOrEmpty(b.LastSelectedAt)
	if as != bs {
		return geography.LocaleCompare(bs, as) < 0 // descending
	}
	return geography.LocaleCompare(a.Name, b.Name) < 0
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
