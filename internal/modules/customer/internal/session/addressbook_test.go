package session

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
)

// Listed markets (MarketplaceAreas), keyed by area id. The slugs are the
// areas' own: a market is never a City.
var listed = map[string]marketInfo{
	"nbo": {slug: "nairobi-central", name: "Nairobi Central", countryID: "ke"},
	"mba": {slug: "mombasa-island", name: "Mombasa Island", countryID: "ke"},
}

func at(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }

func row(area string, isDefault bool, defaultAddress string, selected time.Time) marketRow {
	return marketRow{areaID: area, chosen: true, isDefault: isDefault, defaultAddressID: defaultAddress, lastSelectedAt: selected}
}

func addr(id, area string, created time.Time) addressArea {
	return addressArea{id: id, areaID: area, createdAt: created}
}

func slugs(r resolvedMarkets) []string {
	out := []string{}
	for _, m := range r.markets {
		out = append(out, m.Slug)
	}
	return out
}

func TestMarketsEmpty(t *testing.T) {
	r := resolveMarkets(nil, nil, listed)
	if len(r.markets) != 0 || r.defaultAreaID != "" {
		t.Fatalf("%+v", r)
	}
	if b, _ := json.Marshal(r.markets); string(b) != "[]" {
		t.Fatalf("an empty list is [], never null: %s", b)
	}
}

func TestMarketsHonourAnExplicitDefaultAddress(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "old", at(1))},
		[]addressArea{addr("old", "nbo", at(1)), addr("new", "nbo", at(2))}, listed)
	if r.defaultAddressByArea["nbo"] != "old" {
		t.Fatal(r.defaultAddressByArea)
	}
}

func TestMarketsIgnoreAClaimedDefaultThatMoved(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "moved", at(1))},
		[]addressArea{addr("moved", "mba", at(3)), addr("a", "nbo", at(1)), addr("b", "nbo", at(2))}, listed)
	if r.defaultAddressByArea["nbo"] != "b" || r.defaultAddressByArea["mba"] != "moved" {
		t.Fatal(r.defaultAddressByArea)
	}
}

func TestMarketsKeepDefaultsPerMarket(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", true, "home", at(1)), row("mba", false, "beach", at(2))},
		[]addressArea{addr("home", "nbo", at(1)), addr("work", "nbo", at(5)), addr("beach", "mba", at(2))}, listed)
	if r.defaultAddressByArea["nbo"] != "home" || r.defaultAddressByArea["mba"] != "beach" {
		t.Fatal(r.defaultAddressByArea)
	}
}

func TestMarketsExplicitDefaultMarketBeatsARecentSelection(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", true, "", at(1)), row("mba", false, "", at(9))}, nil, listed)
	if r.defaultAreaID != "nbo" || !reflect.DeepEqual(slugs(r), []string{"nairobi-central", "mombasa-island"}) {
		t.Fatalf("%s %v", r.defaultAreaID, slugs(r))
	}
}

func TestMarketsMostRecentSelectionIsTheDefault(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "", at(1)), row("mba", false, "", at(9))}, nil, listed)
	if r.defaultAreaID != "mba" || r.markets[0].Slug != "mombasa-island" || !r.markets[0].IsDefault {
		t.Fatalf("%+v", r)
	}
}

func TestMarketsNewestAddressMarketWithoutRows(t *testing.T) {
	r := resolveMarkets(nil, []addressArea{addr("a", "nbo", at(1)), addr("b", "mba", at(2))}, listed)
	if r.defaultAreaID != "mba" {
		t.Fatal(r.defaultAreaID)
	}
}

func TestMarketsDropAMarketNoLongerListed(t *testing.T) {
	r := resolveMarkets([]marketRow{row("closed", true, "", at(9)), row("nbo", false, "", at(1))},
		[]addressArea{addr("x", "closed", at(1))}, listed)
	if len(r.markets) != 1 || r.markets[0].MarketplaceAreaID != "nbo" || r.defaultAreaID != "nbo" {
		t.Fatalf("%+v", r)
	}
}

func TestMarketsOnlyLookedAtAreNotTheirs(t *testing.T) {
	looked := marketRow{areaID: "mba", lastSelectedAt: at(9)}
	r := resolveMarkets([]marketRow{looked, row("nbo", false, "", at(1))}, nil, listed)
	if !reflect.DeepEqual(slugs(r), []string{"nairobi-central"}) || r.defaultAreaID != "nbo" {
		t.Fatalf("%v %s", slugs(r), r.defaultAreaID)
	}
	// With an address there it is, and says it was not chosen.
	r = resolveMarkets([]marketRow{looked}, []addressArea{addr("a", "mba", at(1))}, listed)
	if len(r.markets) != 1 || r.markets[0].IsChosen || r.markets[0].AddressCount != 1 {
		t.Fatalf("%+v", r.markets)
	}
}

func TestMarketsCountAddressesPerMarket(t *testing.T) {
	r := resolveMarkets([]marketRow{row("mba", false, "", at(1))},
		[]addressArea{addr("a", "nbo", at(1)), addr("b", "nbo", at(2))}, listed)
	by := map[string]Market{}
	for _, m := range r.markets {
		by[m.MarketplaceAreaID] = m
	}
	if n := by["nbo"]; n.AddressCount != 2 || n.DefaultAddressID == nil || *n.DefaultAddressID != "b" || n.LastSelectedAt != nil {
		t.Fatalf("nbo %+v", n)
	}
	if m := by["mba"]; m.AddressCount != 0 || m.DefaultAddressID != nil {
		t.Fatalf("mba %+v", m)
	}
}

func TestMarketsTiesKeepLoadedOrderThenName(t *testing.T) {
	// Two markets reached only through addresses: no default flag, no
	// selection time; the name decides (localeCompare).
	r := resolveMarkets(nil, []addressArea{addr("a", "nbo", at(2)), addr("b", "mba", at(1))}, listed)
	if !reflect.DeepEqual(slugs(r), []string{"nairobi-central", "mombasa-island"}) {
		// nbo is the default (newest address), so it leads; mba follows.
		t.Fatalf("%v", slugs(r))
	}
}

// The wire shapes the customer app reads (the ConsumerMarket migration): a
// market is named by its area id and slug, and an address carries the market
// it is placed in, after its serviceability, as Express emits them.
func TestMarketKeyOrderIsExpress(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", true, "", at(1))}, nil, listed)
	b, _ := json.Marshal(r.markets[0])
	want := `{"marketplaceAreaId":"nbo","slug":"nairobi-central","name":"Nairobi Central","countryId":"ke",` +
		`"isDefault":true,"isChosen":true,"defaultAddressId":null,"addressCount":0,"lastSelectedAt":"2026-01-01T00:00:00.000Z"}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	a, _ := json.Marshal(Address{Market: &AddressMarket{ID: "nbo", Slug: "nairobi-central", Name: "Nairobi Central"}})
	if want := `"serviceability":{"status":"","isEligible":false,"marketplaceAreaId":null,"marketName":null,"zoneName":null,"countryId":null},` +
		`"market":{"id":"nbo","slug":"nairobi-central","name":"Nairobi Central"}}`; !strings.HasSuffix(string(a), want) {
		t.Fatalf("address ends %s", a)
	}
	var s map[string]any
	_ = json.Unmarshal(mustJSON(t, session{}), &s)
	if _, ok := s["defaultMarketSlug"]; !ok {
		t.Fatalf("the session names the default market: %v", s)
	}
	if _, ok := s["defaultCitySlug"]; ok {
		t.Fatalf("no City-keyed default left: %v", s)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ─── Serviceability: Geography's point policy, composed (geography slice 10) ─

func placed(zoneState string) geography.Placement {
	p := geography.Placement{CountryID: "ke", MarketplaceAreaID: "area-nbo", AreaPublicName: "Nairobi",
		AreaSlug: "nairobi-central", Timezone: "Africa/Nairobi"}
	if zoneState != "" {
		p.OperationalZoneID, p.ZonePublicName, p.ZoneState = "z1", "Westlands", zoneState
	}
	return p
}

func decision(reasons ...geography.ReasonCode) *geography.Decision {
	return &geography.Decision{Allowed: len(reasons) == 0, Reasons: reasons}
}

func TestServiceabilityCopiesGeographysAnswer(t *testing.T) {
	for _, c := range []struct {
		name     string
		in       geography.PointResult
		status   string
		eligible bool
		area     bool
		zone     string
	}{
		{"eligible in an active zone", geography.PointResult{Placement: placed("ACTIVE"), DestinationEligibility: decision()},
			"ELIGIBLE", true, true, "Westlands"},
		{"in the area, no zone: restrictions only", geography.PointResult{Placement: placed(""), DestinationEligibility: decision()},
			"ELIGIBLE", true, true, ""},
		{"draft zone: not open, its name withheld", geography.PointResult{Placement: placed("DRAFT"),
			DestinationEligibility: decision("DESTINATION_NOT_OPEN")}, "DESTINATION_NOT_OPEN", false, true, ""},
		{"strongest reason first, generic restriction code (decision 16)", geography.PointResult{Placement: placed("ACTIVE"),
			DestinationEligibility: decision("LOCATION_RESTRICTED", "DESTINATION_NOT_OPEN")}, "LOCATION_RESTRICTED", false, true, "Westlands"},
		{"country not open", geography.PointResult{Placement: placed("ACTIVE"),
			DestinationEligibility: decision("COUNTRY_NOT_OPEN")}, "COUNTRY_NOT_OPEN", false, true, "Westlands"},
		{"outside every area", geography.PointResult{}, "OUTSIDE_MARKETPLACE_AREA", false, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := Describe(c.in)
			if s.Status != c.status || s.IsEligible != c.eligible || (s.MarketplaceAreaID != nil) != c.area ||
				deref(s.ZoneName) != c.zone || (s.CountryID != nil) != c.area {
				t.Fatalf("%+v", s)
			}
		})
	}
}

func TestServiceabilityKeyOrderIsExpress(t *testing.T) {
	b, _ := json.Marshal(Describe(geography.PointResult{}))
	want := `{"status":"OUTSIDE_MARKETPLACE_AREA","isEligible":false,"marketplaceAreaId":null,"marketName":null,"zoneName":null,"countryId":null}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}
