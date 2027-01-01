package session

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The address book, put together. Each address's serviceability is Geography's point
// policy for its pin, read on every request and never stored (geography slice 10):
// this module composes it and decides nothing geographic itself.
//
// A market is a listed MarketplaceArea (Go ADR-0003 decision 1), never a
// City. The customer's chosen markets (ConsumerMarket) are keyed by the area
// id; an address belongs to the market Geography places its pin in, when that
// market is listed. Both identities come from Geography.

// Statuses of an address's serviceability: ELIGIBLE, or the strongest of
// Geography's destination reasons, or OUTSIDE_MARKETPLACE_AREA where no
// authorized area holds the pin (Geography gives no destination decision
// there).
const (
	statusEligible       = "ELIGIBLE"
	statusOutsideMarkets = "OUTSIDE_MARKETPLACE_AREA"
)

// Serviceability is @repo/types' Serviceability: the geographic context of a
// pin (Geography's destination eligibility, decision 5), never a delivery or
// order decision.
type Serviceability struct {
	Status            string  `json:"status"`
	IsEligible        bool    `json:"isEligible"`
	MarketplaceAreaID *string `json:"marketplaceAreaId"`
	MarketName        *string `json:"marketName"`
	ZoneName          *string `json:"zoneName"`
	CountryID         *string `json:"countryId"`
}

// AddressMarket is the listed market (MarketplaceArea) a pin is placed in:
// the market whose default address this address can be. Null when the pin is
// in no listed market.
type AddressMarket struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Address is @repo/types' CustomerAddress.
type Address struct {
	ID           string  `json:"id"`
	Label        *string `json:"label"`
	AddressLine1 string  `json:"addressLine1"`
	AddressLine2 *string `json:"addressLine2"`
	City         string  `json:"city"`
	PostalCode   *string `json:"postalCode"`
	// DeliveryInstructions are for whoever delivers.
	DeliveryInstructions *string    `json:"deliveryInstructions"`
	CountryID            string     `json:"countryId"`
	Latitude             float64    `json:"latitude"`
	Longitude            float64    `json:"longitude"`
	IsDefault            bool       `json:"isDefault"`
	CreatedAt            httpx.Time `json:"createdAt"`
	// UpdatedAt is the version an edit sends back.
	UpdatedAt      httpx.Time     `json:"updatedAt"`
	Serviceability Serviceability `json:"serviceability"`
	Market         *AddressMarket `json:"market"`
}

// Market is @repo/types' CustomerMarket.
type Market struct {
	MarketplaceAreaID string `json:"marketplaceAreaId"`
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	CountryID         string `json:"countryId"`
	IsDefault         bool   `json:"isDefault"`
	// IsChosen: they chose it themselves. Otherwise it is here for its addresses.
	IsChosen         bool        `json:"isChosen"`
	DefaultAddressID *string     `json:"defaultAddressId"`
	AddressCount     int         `json:"addressCount"`
	LastSelectedAt   *httpx.Time `json:"lastSelectedAt"`
}

// Kept is what is stored of a customer's addresses and markets.
type Kept struct {
	Addresses []sqlc.AddressRowsRow
	Markets   []sqlc.MarketRowsRow
}

// Read reads them on db.
func Read(ctx context.Context, db DB, customerID string) (k Kept, err error) {
	q := sqlc.New(db)
	if k.Addresses, err = q.AddressRows(ctx, customerID); err != nil {
		return k, err
	}
	k.Markets, err = q.MarketRows(ctx, customerID)
	return k, err
}

// PointOf is where an address is.
func PointOf(a sqlc.AddressRowsRow) geography.EvalPoint {
	return geography.EvalPoint{Latitude: a.Latitude, Longitude: a.Longitude}
}

// Points are where the addresses are.
func (k Kept) Points() []geography.EvalPoint {
	out := make([]geography.EvalPoint, len(k.Addresses))
	for i, a := range k.Addresses {
		out[i] = PointOf(a)
	}
	return out
}

// Places is what Geography says of some points and which markets it lists, asked once:
// a write is decided and answered from the same one.
type Places struct {
	listed map[string]marketInfo
	at     map[geography.EvalPoint]geography.PointResult
}

// Locate asks Geography, on db.
func Locate(ctx context.Context, db DB, geo Geography, points []geography.EvalPoint) (Places, error) {
	markets, err := geo.ListedMarketsIn(ctx, db)
	if err != nil {
		return Places{}, err
	}
	p := Places{make(map[string]marketInfo, len(markets)), make(map[geography.EvalPoint]geography.PointResult, len(points))}
	for _, l := range markets {
		p.listed[l.ID] = marketInfo{slug: l.Slug, name: l.Name, countryID: l.CountryID}
	}
	if len(points) == 0 {
		return p, nil
	}
	found, err := geo.PointPolicyIn(ctx, db, points, time.Now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return Places{}, err
	}
	for i, r := range found {
		p.at[points[i]] = r
	}
	return p, nil
}

// Of is a located point as customers are told it.
func (p Places) Of(at geography.EvalPoint) Serviceability { return Describe(p.at[at]) }

// Area is the market a located point is in, listed or not; "" for none.
func (p Places) Area(at geography.EvalPoint) string { return p.at[at].Placement.MarketplaceAreaID }

// Listed is the market a located point is in, when customers can browse it.
func (p Places) Listed(at geography.EvalPoint) *AddressMarket {
	id := p.Area(at)
	if l, ok := p.listed[id]; ok && id != "" {
		return &AddressMarket{ID: id, Slug: l.slug, Name: l.name}
	}
	return nil
}

// BySlug is the id of the listed market with the slug; "" for none.
func (p Places) BySlug(slug string) string {
	for id, l := range p.listed {
		if l.slug == slug {
			return id
		}
	}
	return ""
}

// Book is a customer's address book with its markets and defaults.
type Book struct {
	Addresses         []Address
	Markets           []Market
	DefaultMarketSlug *string
	DefaultAddressID  *string
}

// Compose puts the book together. Every answer about it is made here, so a write never
// answers with another default than the next read.
func Compose(k Kept, places Places) Book {
	addresses := make([]Address, 0, len(k.Addresses))
	inputs := make([]addressArea, 0, len(k.Addresses))
	for _, r := range k.Addresses {
		at, areaID := PointOf(r), ""
		am := places.Listed(at)
		if am != nil {
			areaID = am.ID
		}
		addresses = append(addresses, Address{
			ID: r.ID, Label: text(r.Label), AddressLine1: r.AddressLine1, AddressLine2: text(r.AddressLine2),
			City: r.City, PostalCode: text(r.PostalCode), DeliveryInstructions: text(r.DeliveryInstructions), CountryID: r.CountryId,
			Latitude: r.Latitude, Longitude: r.Longitude,
			CreatedAt: httpx.Time(r.CreatedAt.Time), UpdatedAt: httpx.Time(r.UpdatedAt.Time), Serviceability: places.Of(at), Market: am,
		})
		inputs = append(inputs, addressArea{id: r.ID, areaID: areaID, createdAt: r.CreatedAt.Time})
	}

	markets := make([]marketRow, 0, len(k.Markets))
	for _, r := range k.Markets {
		markets = append(markets, marketRow{areaID: r.MarketplaceAreaId, isDefault: r.IsDefault, chosen: r.ChosenAt.Valid,
			defaultAddressID: r.DefaultAddressId.String, lastSelectedAt: r.LastSelectedAt.Time})
	}
	res := resolveMarkets(markets, inputs, places.listed)

	for i := range addresses {
		areaID := inputs[i].areaID
		addresses[i].IsDefault = areaID != "" && res.defaultAddressByArea[areaID] == addresses[i].ID
	}
	book := Book{Addresses: addresses, Markets: res.markets}
	for _, mk := range res.markets {
		if mk.MarketplaceAreaID == res.defaultAreaID {
			book.DefaultMarketSlug = &mk.Slug
			book.DefaultAddressID = mk.DefaultAddressID
			break
		}
	}
	return book
}

// Describe composes Geography's point policy for a pin into the address's
// serviceability: Geography's own strongest reason, never one derived here.
// The zone is named only when it is active (a draft zone's name is
// internal); the country is the placement area's.
func Describe(r geography.PointResult) Serviceability {
	d := r.DestinationEligibility
	if d == nil || r.Placement.MarketplaceAreaID == "" {
		return Serviceability{Status: statusOutsideMarkets}
	}
	p := r.Placement
	s := Serviceability{Status: statusEligible, IsEligible: d.Allowed,
		MarketplaceAreaID: &p.MarketplaceAreaID, MarketName: &p.AreaPublicName, CountryID: &p.CountryID}
	if !d.Allowed {
		s.Status = string(d.Reasons[0])
	}
	if p.OperationalZoneID != "" && p.ZoneState == "ACTIVE" {
		s.ZoneName = &p.ZonePublicName
	}
	return s
}

// ─── Their markets ──────────────────────────────────────────────────

type marketRow struct {
	areaID, defaultAddressID string // "" for null
	isDefault, chosen        bool
	lastSelectedAt           time.Time
}

type addressArea struct {
	id, areaID string // areaID "" outside every listed market
	createdAt  time.Time
}

type marketInfo struct{ slug, name, countryID string }

type resolvedMarkets struct {
	markets              []Market
	defaultAreaID        string // "" for none
	defaultAddressByArea map[string]string
}

// resolveMarkets says which markets are the customer's and what is the default:
//
//   - a market's address: the one they set, else their newest there;
//   - their market: the one they set, else the one they last chose or saved an address
//     in, else that of their newest address. It is where signing in lands.
//
// A market customers can no longer browse is left out, and so is one that was never
// chosen and has no address. Every sort is stable, so ties keep the order the rows
// were loaded in.
func resolveMarkets(rows []marketRow, addresses []addressArea, listed map[string]marketInfo) resolvedMarkets {
	inUse := map[string]bool{}
	for _, a := range addresses {
		inUse[a.areaID] = true
	}
	rowByArea := map[string]marketRow{}
	var rowOrder []string
	for _, r := range rows {
		if _, ok := listed[r.areaID]; !ok || !r.chosen && !inUse[r.areaID] {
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

	markets := make([]Market, 0, len(areaIDs))
	for _, areaID := range areaIDs {
		c := listed[areaID]
		mk := Market{
			MarketplaceAreaID: areaID, Slug: c.slug, Name: c.name, CountryID: c.countryID,
			IsDefault: areaID == defaultAreaID, IsChosen: rowByArea[areaID].chosen, AddressCount: len(addressesByArea[areaID]),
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

// marketLess: the default first, then the most recently selected (a market never
// selected last), then the market name.
func marketLess(a, b Market) bool {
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
