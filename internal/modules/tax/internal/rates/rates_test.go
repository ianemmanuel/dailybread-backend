package rates

import (
	"encoding/json"
	"os"
	"testing"
)

// The Express code wrote the cases (docs/storefront.md § Fixtures).
func TestAsExpressComputed(t *testing.T) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Compute []struct {
			Amount, Bps, Gross, Net, Tax int
			Included                     bool
		}
		Labels []struct {
			Bps   int
			Label string
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Compute) < 100 || len(in.Labels) == 0 {
		t.Fatalf("%d cases, %v", len(in.Compute), err)
	}
	for _, c := range in.Compute {
		if got := Compute(c.Amount, c.Bps, c.Included); got != (Breakdown{c.Gross, c.Net, c.Tax, c.Bps}) {
			t.Errorf("%+v: %+v", c, got)
		}
	}
	for _, c := range in.Labels {
		if got := Label(c.Bps); got != c.Label {
			t.Errorf("%d: %q, want %q", c.Bps, got, c.Label)
		}
	}
}
