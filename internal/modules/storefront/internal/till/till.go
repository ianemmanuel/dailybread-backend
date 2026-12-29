// Package till is what customers are told things cost: an outlet's list price, the
// one offer that applies there now, and the tax in it or on it. The figures are
// Catalogue's, Promotions' and Tax's; this puts them together, for the feeds, the
// pages, the quote and the merchant's own preview alike.
package till

import (
	"context"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// Currency is a country's money. Digits is never assumed to be two.
type Currency struct {
	Code   string `json:"code"`
	Symbol string `json:"symbol"`
	Digits int    `json:"minorUnitDigits"`
}

// Till is what a country's prices are read with.
type Till struct {
	Currency Currency
	Tax      tax.Profile
}

var errCurrency = httpx.NewError(http.StatusInternalServerError, "CURRENCY_NOT_CONFIGURED", "This market's currency is not configured.")

// Open reads a country's. A country without a currency has no prices: nothing is
// guessed.
func Open(ctx context.Context, s *market.Sources, db market.DB, countryID string) (Till, error) {
	c, err := s.Geography.Country(ctx, db, countryID)
	if err != nil {
		return Till{}, err
	}
	if c.Currency.Code == "" {
		return Till{}, errCurrency
	}
	p, err := s.Tax.Profile(ctx, db, countryID)
	return Till{Currency: Currency{c.Currency.Code, c.Currency.Symbol, c.Currency.MinorUnitDigits}, Tax: p}, err
}

// OpenAll is Open for the countries of a page, normally one.
func OpenAll(ctx context.Context, s *market.Sources, db market.DB, outlets []market.Outlet) (map[string]Till, error) {
	out := map[string]Till{}
	for _, o := range outlets {
		if _, done := out[o.CountryID]; done {
			continue
		}
		t, err := Open(ctx, s, db, o.CountryID)
		if err != nil {
			return nil, err
		}
		out[o.CountryID] = t
	}
	return out, nil
}

// Offer is an offer as customers see one. Its label says what it takes off; the
// merchant's own name for it is not theirs to read.
type Offer struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	PercentBps *int   `json:"percentBps"`
}

// Offer presents one.
func (t Till) Offer(o promotions.Offer) Offer {
	out := Offer{ID: o.ID, Label: t.Label(o)}
	if o.Type == promotions.Percentage {
		bps := o.Bps()
		out.PercentBps = &bps
	}
	return out
}

// Label is what customers are told an offer is.
func (t Till) Label(o promotions.Offer) string {
	return o.Label(promotions.Money{Symbol: t.Currency.Symbol, Digits: t.Currency.Digits}, tax.RateLabel)
}

// Running are the offers that apply at each outlet now, on its own clock, the
// earliest first. A price is quoted for now, whenever it is had: so is an offer.
func Running(ctx context.Context, s *market.Sources, db market.DB, outlets []market.Outlet, now time.Time) (map[string][]promotions.Offer, error) {
	merchants, seen := []string{}, map[string]bool{}
	for _, o := range outlets {
		if !seen[o.MerchantID] {
			seen[o.MerchantID], merchants = true, append(merchants, o.MerchantID)
		}
	}
	all, err := s.Promotions.Offers(ctx, db, merchants)
	if err != nil {
		return nil, err
	}
	out := map[string][]promotions.Offer{}
	for _, o := range outlets {
		loc, err := schedule.Location(o.Timezone)
		if err != nil {
			continue // no offer on a clock nobody set
		}
		for _, x := range all[o.MerchantID] {
			if x.Applies(o.ID, now, loc, true) {
				out[o.ID] = append(out[o.ID], x)
			}
		}
	}
	return out, nil
}

// Price is what an item costs at an outlet now, before choices.
type Price struct {
	ListMinor int
	Minor     int
	WasMinor  *int // only while an offer applies
	Offer     *Offer
}

// Price takes the best applying offer off a list price.
func (t Till) Price(itemID string, listMinor int, applying []promotions.Offer) Price {
	out := Price{ListMinor: listMinor, Minor: listMinor}
	if best := promotions.BestOnItem(applying, itemID, listMinor); best != nil {
		o := t.Offer(best.Offer)
		out.Minor, out.WasMinor, out.Offer = listMinor-best.Minor, &listMinor, &o
	}
	return out
}

// Breakdown is a price and the tax of it. Without a rate the tax is not known,
// which is told as null and never as zero.
type Breakdown struct {
	GrossMinor int     `json:"grossMinor"`
	TaxMinor   *int    `json:"taxMinor"`
	NetMinor   *int    `json:"netMinor"`
	TaxLabel   *string `json:"taxLabel"`
	TaxRate    *string `json:"taxRate"`
	Inclusive  bool    `json:"taxInclusive"`
	RateBps    *int    `json:"-"`
}

// Breakdown reads an amount as the country lists prices.
func (t Till) Breakdown(amountMinor int, categoryID string) Breakdown {
	out := Breakdown{GrossMinor: amountMinor, Inclusive: t.Tax.PricesIncludeTax}
	rate := t.Tax.Resolve(categoryID)
	if rate == nil {
		return out
	}
	b := tax.Compute(amountMinor, *rate, t.Tax.PricesIncludeTax)
	name, label := t.Tax.Label(), tax.RateLabel(*rate)
	out.GrossMinor, out.TaxMinor, out.NetMinor, out.TaxLabel, out.TaxRate, out.RateBps = b.GrossMinor, &b.TaxMinor, &b.NetMinor, &name, &label, rate
	return out
}
