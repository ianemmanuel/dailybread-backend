// Package preview is what a merchant is shown of its prices: the tax in them, the
// offers on them, and what a customer at each outlet pays now. The figures are the
// ones customers are quoted.
//
//	GET /api/merchant/v1/menu-pricing?menuItemIds=
package preview

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/till"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// MaxItems bounds one question.
const MaxItems = 200

// Handlers serve the route.
type Handlers struct{ *market.Sources }

type category struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	RateBps     int     `json:"rateBps"`
	RateLabel   string  `json:"rateLabel"`
	IsStandard  bool    `json:"isStandard"`
}

type settings struct {
	PricesIncludeTax bool       `json:"pricesIncludeTax"`
	Label            string     `json:"label"`
	StandardRateBps  *int       `json:"standardRateBps"`
	Categories       []category `json:"categories"`
}

type itemTax struct {
	GrossMinor int    `json:"grossMinor"`
	NetMinor   int    `json:"netMinor"`
	TaxMinor   int    `json:"taxMinor"`
	RateBps    int    `json:"rateBps"`
	RateLabel  string `json:"rateLabel"`
	Label      string `json:"label"`
	Inclusive  bool   `json:"inclusive"`
}

type discount struct {
	ID         string `json:"id"`
	Name       string `json:"name"` // the merchant's own
	Label      string `json:"label"`
	PercentBps int    `json:"percentBps"`
	State      string `json:"state"`
	AppliesNow bool   `json:"appliesNow"` // at any outlet that sells it
}

type pricing struct {
	ListPriceMinor int         `json:"listPriceMinor"`
	PriceMinor     int         `json:"priceMinor"`
	WasPriceMinor  *int        `json:"wasPriceMinor"`
	Offer          *till.Offer `json:"offer"`
}

type outletPrice struct {
	OfferingID string  `json:"offeringId"`
	OutletID   string  `json:"outletId"`
	Pricing    pricing `json:"pricing"`
}

type item struct {
	ID        string        `json:"id"`
	Tax       *itemTax      `json:"tax"`
	Discounts []discount    `json:"discounts"`
	Outlets   []outletPrice `json:"outlets"`
}

type answer struct {
	Tax   settings `json:"tax"`
	Items []item   `json:"items"`
}

// Get serves the route.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ids := []string{}
	for _, v := range r.URL.Query()["menuItemIds"] {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) > MaxItems {
		return httpx.NewError(http.StatusBadRequest, "TOO_MANY_ITEMS", "Ask about up to 200 items at a time.")
	}
	ctx, now, merchantID := r.Context(), h.Clock(), h.Merchants.MemberOf(r).MerchantID
	countryID, err := h.Merchants.MerchantCountry(ctx, merchantID)
	if err != nil {
		return err
	}
	out := answer{Items: []item{}}
	err = h.Read(ctx, func(db market.DB) error {
		profile, err := h.Tax.Profile(ctx, db, countryID)
		if err != nil {
			return err
		}
		out.Tax = settings{profile.PricesIncludeTax, profile.Label(), profile.Standard(), []category{}}
		for _, c := range profile.Rates {
			if !c.Offered {
				continue
			}
			v := category{c.CategoryID, c.Name, nil, c.Bps, tax.RateLabel(c.Bps), c.Standard}
			if c.Description != "" {
				v.Description = &c.Description
			}
			out.Tax.Categories = append(out.Tax.Categories, v)
		}
		if len(ids) == 0 {
			return nil
		}
		t, err := till.Open(ctx, h.Sources, db, countryID)
		if err != nil {
			return err
		}
		priced, err := h.Catalogue.PricedItems(ctx, db, merchantID, ids)
		if err != nil {
			return err
		}
		all, err := h.Promotions.Offers(ctx, db, []string{merchantID})
		if err != nil {
			return err
		}
		offers := all[merchantID]
		zones, err := h.Merchants.OutletClocks(ctx, db, merchantID, now)
		if err != nil {
			return err
		}
		clocks := map[string]*time.Location{}
		for id, name := range zones {
			if loc, err := schedule.Location(name); err == nil {
				clocks[id] = loc
			}
		}
		selling, err := h.selling(ctx, db, []string{merchantID}, now)
		if err != nil {
			return err
		}
		live := selling[merchantID]
		for _, p := range priced {
			x := item{ID: p.ID, Discounts: []discount{}, Outlets: []outletPrice{}}
			if rate := profile.Resolve(p.TaxCategoryID); rate != nil {
				b := tax.Compute(p.PriceMinor, *rate, profile.PricesIncludeTax)
				x.Tax = &itemTax{b.GrossMinor, b.NetMinor, b.TaxMinor, b.RateBps, tax.RateLabel(*rate), profile.Label(), profile.PricesIncludeTax}
			}
			// Without a clock an outlet has no offer, rather than a guessed one.
			applying := func(outletID string) []promotions.Offer {
				var on []promotions.Offer
				if loc := clocks[outletID]; loc != nil {
					for _, o := range offers {
						if o.Applies(outletID, now, loc, live) {
							on = append(on, o)
						}
					}
				}
				return on
			}
			running := map[string]bool{}
			for _, o := range p.Offerings {
				on := applying(o.OutletID)
				for _, a := range on {
					running[a.ID] = true
				}
				v := t.Price(p.ID, o.PriceMinor, on)
				x.Outlets = append(x.Outlets, outletPrice{o.ID, o.OutletID, pricing{v.ListMinor, v.Minor, v.WasMinor, v.Offer}})
			}
			for _, o := range offers {
				if o.Covers(p.ID) {
					x.Discounts = append(x.Discounts, discount{o.ID, o.Name, t.Label(o), o.Bps(), o.State(now, live), running[o.ID]})
				}
			}
			out.Items = append(out.Items, x)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}
