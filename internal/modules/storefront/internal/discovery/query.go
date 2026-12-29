package discovery

import (
	"math"
	"net/url"
	"strconv"
	"strings"
)

// How results are ordered.
const (
	Relevance    = "RELEVANCE"
	Distance     = "DISTANCE"
	Rating       = "RATING"
	DeliveryTime = "DELIVERY_TIME"
)

// Pages of a result.
const (
	defaultSize = 20
	mostSize    = 50
)

// query is what a customer narrows a feed by. What cannot be read is not there: a
// link somebody edited still opens.
type query struct {
	search            string // lower case
	cuisines, dietary []string
	dishTypes         []string
	openNow, hasOffer bool
	freeDelivery      bool
	maxMinutes        *float64
	minRating         *float64
	sort              string
	page, size        int
}

func parse(q url.Values) query {
	number := func(key string) *float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(q.Get(key)), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return &v
	}
	// ?cuisineId=a,b, or the key repeated.
	ids := func(key string) []string {
		var out []string
		for _, v := range q[key] {
			for _, id := range strings.Split(v, ",") {
				if id = strings.TrimSpace(id); id != "" {
					out = append(out, id)
				}
			}
		}
		return out
	}
	whole := func(key string, or, low, high int) int {
		v := number(key)
		if v == nil {
			return or
		}
		return int(math.Min(math.Max(math.Trunc(*v), float64(low)), float64(high)))
	}
	out := query{search: strings.ToLower(strings.TrimSpace(q.Get("search"))), cuisines: ids("cuisineId"), dietary: ids("dietaryTagId"), dishTypes: ids("dishTypeId"),
		openNow: q.Get("openNow") == "true", hasOffer: q.Get("hasOffer") == "true", freeDelivery: q.Get("freeDelivery") == "true",
		maxMinutes: number("maxDeliveryMinutes"), minRating: number("minRating"), sort: Relevance,
		page: whole("page", 1, 1, 1_000_000), size: whole("pageSize", defaultSize, 1, mostSize)}
	if s := q.Get("sort"); s == Distance || s == Rating || s == DeliveryTime {
		out.sort = s
	}
	return out
}

func cut[T any](all []T, q query) []T {
	from := min((q.page-1)*q.size, len(all))
	return all[from:min(from+q.size, len(all))]
}
