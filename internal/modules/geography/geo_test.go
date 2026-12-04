package geography

import (
	"testing"
)

const square = `{"type":"Polygon","coordinates":[[[0,0],[10,0],[10,10],[0,10],[0,0]]]}`

func TestBoundaryContains(t *testing.T) {
	b := parseBoundary([]byte(square))
	multi := parseBoundary([]byte(`{"type":"MultiPolygon","coordinates":[[[[20,20],[30,20],[30,30],[20,30],[20,20]]],` +
		`[[[0,0],[10,0],[10,10],[0,10],[0,0]]]]}`))
	for _, c := range []struct {
		b    *Boundary
		p    Point
		want bool
	}{
		{b, Point{Latitude: 5, Longitude: 5}, true},
		{b, Point{Latitude: 15, Longitude: 5}, false},
		{b, Point{Latitude: 5, Longitude: -1}, false},
		{multi, Point{Latitude: 25, Longitude: 25}, true},
		{multi, Point{Latitude: 5, Longitude: 5}, true},
		{multi, Point{Latitude: 15, Longitude: 15}, false},
	} {
		if got := c.b.Contains(c.p); got != c.want {
			t.Errorf("%+v: %v", c.p, got)
		}
	}
}

func TestBoundaryNormalisation(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", `{"type":"Point","coordinates":[1,2]}`,
		`{"type":"Polygon","coordinates":[]}`, `{"type":"Polygon"}`} {
		if parseBoundary([]byte(raw)) != nil {
			t.Errorf("%q must read as unset", raw)
		}
	}
	if parseBox([]byte(`{"north":1,"south":0,"east":1}`)) != nil || parseBox([]byte(`{"north":1,"south":0,"east":1,"west":"x"}`)) != nil {
		t.Error("a box without four numbers is unset")
	}
}

func zone(id, name, level, operational, status, boundary string) Zone {
	return NewZone(id, name, name, level, operational, status, []byte(boundary))
}

func TestResolveAtPoint(t *testing.T) {
	city := NewCity("c", "C", "c", "ke", "ACTIVE", []byte(square), nil)
	in := Point{Latitude: 5, Longitude: 5}
	city.Zones = []Zone{
		zone("full", "Beta", "FULL_OPERATIONS", "ACTIVE", "ACTIVE", square),
		zone("mkt-b", "beta", "MARKETPLACE", "ACTIVE", "ACTIVE", square),
		zone("mkt-a", "Alpha", "MARKETPLACE", "ACTIVE", "ACTIVE", square),
		zone("off", "Aardvark", "REGISTRATION_ONLY", "ACTIVE", "INACTIVE", square),
	}
	c, err := ResolveAtPoint(in, city)
	if err != nil || c.Zone == nil || c.Zone.ID != "mkt-a" {
		t.Fatalf("lowest level, then name; inactive zones ignored: %+v %v", c.Zone, err)
	}
	if !c.CanListOnDemand || c.CanPlatformDeliverOnDemand || !c.IsOperational {
		t.Fatalf("%+v", c)
	}

	city.Zones = nil
	if c, _ := ResolveAtPoint(in, city); c.Zone != nil || c.CanListOnDemand || !c.CanRegisterOutlet || !c.IsOperational {
		t.Fatalf("no zone is registration only: %+v", c)
	}
	city.Status = "INACTIVE"
	if c, _ := ResolveAtPoint(in, city); c.CityActive || c.IsOperational {
		t.Fatalf("inactive city: %+v", c)
	}
	if c, _ := ResolveAtPoint(Point{Latitude: 50, Longitude: 50}, city); c.WithinCityBoundary || c.Zone != nil {
		t.Fatalf("outside: %+v", c)
	}
}

func TestAMalformedZoneIsAnErrorNotAGuess(t *testing.T) {
	city := NewCity("c", "C", "c", "ke", "ACTIVE", []byte(square), nil)
	city.Zones = []Zone{zone("bad", "Bad", "MARKETPLACE", "ACTIVE", "ACTIVE", `{}`)}
	if _, err := ResolveAtPoint(Point{Latitude: 5, Longitude: 5}, city); err == nil {
		t.Fatal("Express throws on a zone it cannot read; Go must not answer as if it had none")
	}
}

func TestFindCityForPoint(t *testing.T) {
	noBoundary := NewCity("none", "None", "none", "ke", "ACTIVE", nil, nil)
	boxed := NewCity("boxed", "Boxed", "boxed", "ke", "ACTIVE", []byte(square), []byte(`{"north":4,"south":0,"east":4,"west":0}`))
	plain := NewCity("plain", "Plain", "plain", "ke", "ACTIVE", []byte(square), nil)
	if c := FindCityForPoint([]City{noBoundary, boxed, plain}, Point{Latitude: 5, Longitude: 5}); c == nil || c.ID != "plain" {
		t.Fatalf("the box rejects first; a city without a boundary never matches: %v", c)
	}
	if c := FindCityForPoint([]City{boxed, plain}, Point{Latitude: 2, Longitude: 2}); c == nil || c.ID != "boxed" {
		t.Fatalf("the first match in loaded order wins: %v", c)
	}
}

// TestLocaleCompare: every expected value was printed by Node 22's
// String.prototype.localeCompare (ICU, en-US), the runtime Express uses.
func TestLocaleCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"a", "b", -1}, {"B", "a", 1}, {"a", "A", -1}, {"A", "a", 1}, {"a", "a", 0},
		{"Mombasa", "Nairobi", -1}, {"nairobi", "Nakuru", -1}, {"ab", "aB", -1}, {"a", "ab", -1},
		{"1", "a", -1}, {"-", "1", -1}, {" ", "-", -1}, {"Zone 2", "Zone-2", -1},
		{"2026-01-02T00:00:00.000Z", "2026-01-10T00:00:00.000Z", -1}, {"", "2026", -1},
		{"Karen-Langata", "Karen Langata", 1}, {"_a", "-a", -1}, {"a-b", "ab", -1}, {"ab", "a-c", 1},
		{"co-op", "coop", -1}, {"Zone10", "Zone9", -1}, {"x(y)", "x y", 1}, {"$5", "5", -1}, {"a~", "a|", 1},
	} {
		if got := LocaleCompare(c.a, c.b); got != c.want {
			t.Errorf("LocaleCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
