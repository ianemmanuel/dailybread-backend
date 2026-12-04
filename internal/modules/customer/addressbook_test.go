package customer

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
)

// Ported from the Express backend's customer.markets.test.ts, plus the order
// guarantees the byte-equal session depends on.

var cities = map[string]cityInfo{
	"nbo": {slug: "nairobi-ke", name: "Nairobi", countryID: "ke"},
	"mba": {slug: "mombasa-ke", name: "Mombasa", countryID: "ke"},
}

func at(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }

func row(city string, isDefault bool, defaultAddress string, selected time.Time) marketRow {
	return marketRow{cityID: city, isDefault: isDefault, defaultAddressID: defaultAddress, lastSelectedAt: selected}
}

func addr(id, city string, created time.Time) addressCity {
	return addressCity{id: id, cityID: city, createdAt: created}
}

func slugs(r resolvedMarkets) []string {
	out := []string{}
	for _, m := range r.markets {
		out = append(out, m.CitySlug)
	}
	return out
}

func TestMarketsEmpty(t *testing.T) {
	r := resolveMarkets(nil, nil, cities)
	if len(r.markets) != 0 || r.defaultCityID != "" {
		t.Fatalf("%+v", r)
	}
	if b, _ := json.Marshal(r.markets); string(b) != "[]" {
		t.Fatalf("an empty list is [], never null: %s", b)
	}
}

func TestMarketsHonourAnExplicitDefaultAddress(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "old", at(1))},
		[]addressCity{addr("old", "nbo", at(1)), addr("new", "nbo", at(2))}, cities)
	if r.defaultAddressByCity["nbo"] != "old" {
		t.Fatal(r.defaultAddressByCity)
	}
}

func TestMarketsIgnoreAClaimedDefaultThatMoved(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "moved", at(1))},
		[]addressCity{addr("moved", "mba", at(3)), addr("a", "nbo", at(1)), addr("b", "nbo", at(2))}, cities)
	if r.defaultAddressByCity["nbo"] != "b" || r.defaultAddressByCity["mba"] != "moved" {
		t.Fatal(r.defaultAddressByCity)
	}
}

func TestMarketsKeepDefaultsPerCity(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", true, "home", at(1)), row("mba", false, "beach", at(2))},
		[]addressCity{addr("home", "nbo", at(1)), addr("work", "nbo", at(5)), addr("beach", "mba", at(2))}, cities)
	if r.defaultAddressByCity["nbo"] != "home" || r.defaultAddressByCity["mba"] != "beach" {
		t.Fatal(r.defaultAddressByCity)
	}
}

func TestMarketsExplicitDefaultCityBeatsARecentSelection(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", true, "", at(1)), row("mba", false, "", at(9))}, nil, cities)
	if r.defaultCityID != "nbo" || !reflect.DeepEqual(slugs(r), []string{"nairobi-ke", "mombasa-ke"}) {
		t.Fatalf("%s %v", r.defaultCityID, slugs(r))
	}
}

func TestMarketsMostRecentSelectionIsTheDefault(t *testing.T) {
	r := resolveMarkets([]marketRow{row("nbo", false, "", at(1)), row("mba", false, "", at(9))}, nil, cities)
	if r.defaultCityID != "mba" || r.markets[0].CitySlug != "mombasa-ke" || !r.markets[0].IsDefault {
		t.Fatalf("%+v", r)
	}
}

func TestMarketsNewestAddressCityWithoutRows(t *testing.T) {
	r := resolveMarkets(nil, []addressCity{addr("a", "nbo", at(1)), addr("b", "mba", at(2))}, cities)
	if r.defaultCityID != "mba" {
		t.Fatal(r.defaultCityID)
	}
}

func TestMarketsDropACityThatStoppedOperating(t *testing.T) {
	r := resolveMarkets([]marketRow{row("closed", true, "", at(9)), row("nbo", false, "", at(1))},
		[]addressCity{addr("x", "closed", at(1))}, cities)
	if len(r.markets) != 1 || r.markets[0].CityID != "nbo" || r.defaultCityID != "nbo" {
		t.Fatalf("%+v", r)
	}
}

func TestMarketsCountAddressesPerCity(t *testing.T) {
	r := resolveMarkets([]marketRow{row("mba", false, "", at(1))},
		[]addressCity{addr("a", "nbo", at(1)), addr("b", "nbo", at(2))}, cities)
	by := map[string]market{}
	for _, m := range r.markets {
		by[m.CityID] = m
	}
	if n := by["nbo"]; n.AddressCount != 2 || n.DefaultAddressID == nil || *n.DefaultAddressID != "b" || n.LastSelectedAt != nil {
		t.Fatalf("nbo %+v", n)
	}
	if m := by["mba"]; m.AddressCount != 0 || m.DefaultAddressID != nil {
		t.Fatalf("mba %+v", m)
	}
}

func TestMarketsTiesKeepLoadedOrderThenName(t *testing.T) {
	// Two cities reached only through addresses: no default flag, no
	// selection time; the name decides (localeCompare).
	r := resolveMarkets(nil, []addressCity{addr("a", "nbo", at(2)), addr("b", "mba", at(1))}, cities)
	if !reflect.DeepEqual(slugs(r), []string{"nairobi-ke", "mombasa-ke"}) {
		// nbo is the default (newest address), so it leads; mba follows.
		t.Fatalf("%v", slugs(r))
	}
}

// ─── Serviceability (customer.serviceability.test.ts, through the geometry) ──

const westlands = `{"type":"Polygon","coordinates":[[[36.79,-1.28],[36.82,-1.28],[36.82,-1.25],[36.79,-1.25],[36.79,-1.28]]]}`
const nairobiBoundary = `{"type":"Polygon","coordinates":[[[36.6,-1.45],[37.1,-1.45],[37.1,-1.15],[36.6,-1.15],[36.6,-1.45]]]}`

func TestServiceabilityStatuses(t *testing.T) {
	inWestlands := geography.Point{Latitude: -1.265, Longitude: 36.805}
	inNairobiNoZone := geography.Point{Latitude: -1.40, Longitude: 37.0}
	outside := geography.Point{Latitude: 0.3, Longitude: 32.5}
	for _, c := range []struct {
		name     string
		city     geography.City
		p        geography.Point
		status   string
		zoneName string
		platform bool
		self     bool
		withCity bool
	}{
		{"launched and operational", testCity("ACTIVE", "PLATFORM_DELIVERY", "ACTIVE"), inWestlands, "SERVICEABLE", "Westlands", true, true, true},
		{"marketplace only: merchant delivers", testCity("ACTIVE", "MARKETPLACE", "ACTIVE"), inWestlands, "SERVICEABLE", "Westlands", false, true, true},
		{"registration only", testCity("ACTIVE", "REGISTRATION_ONLY", "ACTIVE"), inWestlands, "AREA_NOT_LAUNCHED", "Westlands", false, false, true},
		{"paused zone", testCity("ACTIVE", "PLATFORM_DELIVERY", "SUSPENDED"), inWestlands, "AREA_PAUSED", "Westlands", false, false, true},
		{"inside the city, no zone", testCity("ACTIVE", "PLATFORM_DELIVERY", "ACTIVE"), inNairobiNoZone, "AREA_NOT_LAUNCHED", "", false, false, true},
		{"outside every city", testCity("ACTIVE", "PLATFORM_DELIVERY", "ACTIVE"), outside, "OUTSIDE_COVERAGE", "", false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := resolveServiceability([]geography.City{c.city}, c.p)
			if err != nil {
				t.Fatal(err)
			}
			if s.Status != c.status || deref(s.ZoneName) != c.zoneName || s.PlatformDelivers != c.platform ||
				s.MerchantMaySelfDeliver != c.self || s.IsServiceable != (c.status == "SERVICEABLE") || (s.CityID != nil) != c.withCity {
				t.Fatalf("%+v", s)
			}
		})
	}
}

func TestServiceabilityKeyOrderIsExpress(t *testing.T) {
	s, _ := resolveServiceability(nil, geography.Point{})
	b, _ := json.Marshal(s)
	want := `{"status":"OUTSIDE_COVERAGE","isServiceable":false,"zoneId":null,"zoneName":null,"platformDelivers":false,"merchantMaySelfDeliver":false,"cityId":null,"cityName":null,"citySlug":null,"countryId":null}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func testCity(cityStatus, level, operational string) geography.City {
	c := geography.NewCity("nbo", "Nairobi", "nairobi-ke", "ke", cityStatus, []byte(nairobiBoundary), nil)
	c.Zones = []geography.Zone{geography.NewZone("z1", "Westlands-Ops", "Westlands", level, operational, "ACTIVE", []byte(westlands))}
	return c
}
