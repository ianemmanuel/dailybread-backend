package discovery

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
)

// The Express code wrote the cases (docs/storefront.md § Fixtures).
func TestAsExpressRanked(t *testing.T) {
	raw, err := os.ReadFile("testdata/ranking.json")
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Outlets []struct {
			ID                              string
			DistanceMeters, Rating          float64
			ReviewCount, EtaMaxMinutes      int
			IsOpenNow, HasOffer, IsFeatured bool
		}
		Orders []struct {
			Sort string
			IDs  []string
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Outlets) == 0 || len(in.Orders) != 4 {
		t.Fatalf("%d outlets, %v", len(in.Outlets), err)
	}
	for _, o := range in.Orders {
		all := make([]ranked, len(in.Outlets))
		for i, x := range in.Outlets {
			r := &all[i]
			r.ID, r.Reach, r.Page.Rating, r.Page.Reviews, r.Page.Featured = x.ID, &delivery.Reach{Meters: x.DistanceMeters}, x.Rating, x.ReviewCount, x.IsFeatured
			r.eta.MaxMinutes, r.AcceptingOrders, r.offer = x.EtaMaxMinutes, x.IsOpenNow, x.HasOffer
		}
		near(all, o.Sort)
		got := make([]string, len(all))
		for i, r := range all {
			got[i] = r.ID
		}
		if !slices.Equal(got, o.IDs) {
			t.Errorf("%s: %v\nwant %v", o.Sort, got, o.IDs)
		}
	}
}

// What cannot be read is not asked: a link somebody edited still opens.
func TestParse(t *testing.T) {
	q, _ := url.ParseQuery("search=%20Pilau%20&cuisineId=a,b&cuisineId=c,&openNow=true&hasOffer=1&minRating=abc&maxDeliveryMinutes=30&page=-4&pageSize=9000&sort=PRICE")
	got := parse(q)
	if got.search != "pilau" || strings.Join(got.cuisines, "") != "abc" || !got.openNow || got.hasOffer || got.minRating != nil || *got.maxMinutes != 30 ||
		got.page != 1 || got.size != mostSize || got.sort != Relevance {
		t.Errorf("%+v", got)
	}
	if got := parse(nil); got.page != 1 || got.size != defaultSize || got.sort != Relevance {
		t.Errorf("nothing asked: %+v", got)
	}
	if got := cut([]int{1, 2, 3}, query{page: 2, size: 2}); !slices.Equal(got, []int{3}) {
		t.Errorf("page 2: %v", got)
	}
	if got := cut([]int{1, 2, 3}, query{page: 9, size: 2}); len(got) != 0 {
		t.Errorf("past the end: %v", got)
	}
}
