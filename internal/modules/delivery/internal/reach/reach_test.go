package reach

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// The Express code wrote the cases (docs/storefront.md § Fixtures): the rule moved
// unchanged.
func TestAsExpressMeasured(t *testing.T) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Places []struct {
			From, To               Point
			RadiusKm               *float64
			Prep                   *int
			Meters, Radius         float64
			MinMinutes, MaxMinutes int
			Box                    [4]float64
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Places) < 50 {
		t.Fatalf("%d cases, %v", len(in.Places), err)
	}
	close := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	for n, c := range in.Places {
		prep := 0
		if c.Prep != nil {
			prep = *c.Prep
		}
		m, b := Distance(c.From, c.To), Around(c.From)
		least, most := Estimate(m, prep)
		if !close(m, c.Meters) || !close(Radius(c.RadiusKm), c.Radius) || least != c.MinMinutes || most != c.MaxMinutes {
			t.Errorf("case %d: %v m of %v, %d-%d min; want %v m of %v, %d-%d min", n, m, Radius(c.RadiusKm), least, most, c.Meters, c.Radius, c.MinMinutes, c.MaxMinutes)
		}
		if !close(b.MinLatitude, c.Box[0]) || !close(b.MaxLatitude, c.Box[1]) || !close(b.MinLongitude, c.Box[2]) || !close(b.MaxLongitude, c.Box[3]) {
			t.Errorf("case %d: around %+v, want %v", n, b, c.Box)
		}
	}
}
