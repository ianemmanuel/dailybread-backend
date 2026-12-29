package offers

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

type won struct {
	ID    string
	Minor int
}

func same(got *Saving, want *won) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return got.Offer.ID == want.ID && got.Minor == want.Minor
}

// The Express code wrote the cases (docs/storefront.md § Fixtures): which offers
// apply, what each is called, which one wins and what it takes off.
func TestAsExpressDecided(t *testing.T) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Offers []struct {
			Now            time.Time
			Zone           string
			Live           bool
			Digits, Amount int
			Offers         []struct {
				ID, Name, Type                                         string
				PercentBps, AmountMinor, MinSubtotalMinor, BudgetMinor *int
				MaxRedemptions                                         *int
				AppliesToAllOutlets, AppliesToAllItems                 bool
				StartsAt                                               time.Time
				EndsAt, SuspendedAt                                    *time.Time
				DaysOfWeek, Outlets, Items                             []string
				StartTime, EndTime                                     *string
				IsPaused, Applies, Covers                              bool
				SpentMinor, RedemptionCount                            int
				State, Label                                           string
			}
			Item, Order *won
		}
		Apportion []struct {
			Lines, Shares []int
			Discount      int
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Offers) < 100 {
		t.Fatalf("%d cases, %v", len(in.Offers), err)
	}
	rate := func(bps int) string {
		return map[int]string{0: "0%", 1: "0.01%", 500: "5%", 1000: "10%", 2550: "25.5%", 5000: "50%"}[bps]
	}
	applied := 0
	for n, c := range in.Offers {
		loc, err := schedule.Location(c.Zone)
		if err != nil {
			t.Fatal(err)
		}
		var on []Offer
		for _, x := range c.Offers {
			o := Offer{ID: x.ID, Name: x.Name, Type: x.Type, PercentBps: x.PercentBps, AmountMinor: x.AmountMinor, MinSubtotalMinor: x.MinSubtotalMinor,
				AllOutlets: x.AppliesToAllOutlets, AllItems: x.AppliesToAllItems, StartsAt: x.StartsAt, EndsAt: x.EndsAt, Days: x.DaysOfWeek, StartTime: x.StartTime,
				EndTime: x.EndTime, Paused: x.IsPaused, SuspendedAt: x.SuspendedAt, BudgetMinor: x.BudgetMinor, SpentMinor: x.SpentMinor,
				MaxRedemptions: x.MaxRedemptions, RedemptionCount: x.RedemptionCount, Outlets: x.Outlets, Items: x.Items}
			applies := o.Applies("here", c.Now, loc, c.Live)
			if applies != x.Applies || o.State(c.Now, c.Live) != x.State || o.Covers("stew") != x.Covers || o.Label(Money{"KSh", c.Digits}, rate) != x.Label {
				t.Errorf("case %d, %s: %v %s %v %q, want %v %s %v %q", n, x.ID, applies, o.State(c.Now, c.Live), o.Covers("stew"), o.Label(Money{"KSh", c.Digits}, rate), x.Applies, x.State, x.Covers, x.Label)
			}
			if applies {
				on = append(on, o)
				applied++
			}
		}
		if got := BestOnItem(on, "stew", c.Amount); !same(got, c.Item) {
			t.Errorf("case %d: %+v wins on the item, want %+v", n, got, c.Item)
		}
		if got := BestOnOrder(on, c.Amount); !same(got, c.Order) {
			t.Errorf("case %d: %+v wins on the order, want %+v", n, got, c.Order)
		}
	}
	if applied < 50 {
		t.Errorf("only %d offers applied: the cases say little", applied)
	}
	for _, c := range in.Apportion {
		if got := Apportion(c.Lines, c.Discount); !slices.Equal(got, c.Shares) {
			t.Errorf("%v less %d: %v, want %v", c.Lines, c.Discount, got, c.Shares)
		}
	}
}

// Amounts whose product does not fit an int.
func TestApportionLarge(t *testing.T) {
	got := Apportion([]int{50_000_000_000, 50_000_000_000}, 2_000_000_001)
	if got[0]+got[1] != 2_000_000_001 || got[0] < 1_000_000_000 || got[1] < 1_000_000_000 {
		t.Errorf("%v", got)
	}
}
