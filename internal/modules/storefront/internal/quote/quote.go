// Package quote says what a selection costs, whether it can be had, and whether
// the price is still the one a customer agreed to.
//
//	POST /api/customer/v1/selection-quotes      the customer app
//	storefront.Module.Quote                    in process: Orders, when there is one
//
// A selection never carries a price: every figure is read. What a customer agreed
// to is carried as the Key of the quote they were shown, and compared:
//
//	NONE                 nothing was agreed yet
//	SAME                 the same selection at the same price
//	PRICE_CHANGED        the same selection now costs something else: ask again
//	DIFFERENT_SELECTION  what they agreed to was another selection
//
// What a quote guarantees: everything in it was true together, at QuotedAt, on the
// connection it was read on. It reserves nothing and holds nothing: an instant
// later a price may change, an item sell out, a menu stop. So whoever takes an
// order quotes the selection again inside its own transaction (REPEATABLE READ),
// refuses unless Orderable and Review is SAME, and stores the quote it got there:
// ids, names, amounts and rates are all in it, so nothing is looked up again.
//
// Limited quantities are not known here. When something may run out by number, its
// owner takes the quantities of the quote's lines inside that same transaction and
// refuses the ones it cannot give; a quote never promises them.
//
// Not here: what DailyBread earns (Finance), and paying.
package quote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/market"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront/internal/till"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Limits of one selection.
const (
	MaxLines    = 50
	MaxQuantity = 50
	MaxChoices  = 100 // of one line
	// maxUnitMinor is a price nobody meant.
	maxUnitMinor = 1_000_000_000
)

// Selection is what somebody wants from one outlet.
type Selection struct {
	OutletID string
	// FulfilAt is when they want it; nil is as soon as it can be made.
	FulfilAt *time.Time
	// To is where it goes; nil when that is not decided, and then not judged.
	To    *delivery.Point
	Lines []Line
	// ReviewedKey is the Key of the quote they agreed to; "" for none.
	ReviewedKey string
}

// Line is an item, with everything chosen on it.
type Line struct {
	OfferingID string
	Quantity   int
	ChoiceIDs  []string // of the item's own groups; the same one twice is one
	Parts      []Part   // of a combo
}

// Part is what was picked for a part of a combo.
type Part struct {
	SlotID, ItemID string
	ChoiceIDs      []string // of the picked item's groups
}

// Why a selection cannot be ordered as it stands. All of them are told at once.
const (
	Empty             = "EMPTY_SELECTION"
	OutletClosed      = "OUTLET_CLOSED"
	DoesNotDeliver    = "OUTLET_DOES_NOT_DELIVER"
	ItemNotSold       = "ITEM_NOT_SOLD_HERE" // or not at all; why is not said
	ItemSoldOut       = "ITEM_SOLD_OUT"
	ItemNotServed     = "ITEM_OUTSIDE_SERVING_HOURS"
	ChoiceNotOnItem   = "CHOICE_NOT_ON_ITEM"
	ChoiceUnavailable = "CHOICE_UNAVAILABLE"
	ChoiceMissing     = "REQUIRED_CHOICE_MISSING"
	TooManyChoices    = "TOO_MANY_CHOICES"
	PartNotOffered    = "PART_NOT_OFFERED"
	PartUnavailable   = "PART_UNAVAILABLE"
	PartMissing       = "REQUIRED_PART_MISSING"
	BelowMinimum      = "BELOW_MINIMUM_ORDER"
)

// Problem is one of them, and where it is.
type Problem struct {
	Code       string  `json:"code"`
	Message    string  `json:"message"`
	LineIndex  *int    `json:"lineIndex"`
	OfferingID *string `json:"offeringId"`
	SlotID     *string `json:"slotId"`
	GroupID    *string `json:"groupId"`
	ChoiceID   *string `json:"choiceId"`
	// NextAt is when it goes away by itself; null when nobody knows.
	NextAt *httpx.Time `json:"nextAt"`
}

// What became of the price a customer agreed to.
const (
	ReviewNone      = "NONE"
	ReviewSame      = "SAME"
	ReviewPrice     = "PRICE_CHANGED"
	ReviewDifferent = "DIFFERENT_SELECTION"
)

// Quote is the answer. Its lines are those that can be had, so Totals is of them
// alone; only an Orderable quote is the price of the whole selection.
type Quote struct {
	OutletID   string        `json:"outletId"`
	MerchantID string        `json:"merchantId"`
	OutletName string        `json:"outletName"`
	Currency   till.Currency `json:"currency"`
	QuotedAt   httpx.Time    `json:"quotedAt"`
	// FulfilAt is the time judged for; null for as soon as possible.
	FulfilAt *httpx.Time `json:"fulfilAt"`
	Lines    []Priced    `json:"lines"`
	Totals   Totals      `json:"totals"`
	Delivery *Delivery   `json:"delivery"`
	Problems []Problem   `json:"problems"`
	// Key names this selection at this price: it is sent back to say it was agreed to.
	Key string `json:"key"`
	// Review compares it with the key that was sent.
	Review string `json:"review"`
	// Orderable: there is no problem. An order also needs Review to be SAME.
	Orderable bool `json:"orderable"`
}

// Priced is a line with its price. Amounts are the outlet's now, in minor units.
type Priced struct {
	LineIndex     int            `json:"lineIndex"`
	OfferingID    string         `json:"offeringId"`
	ItemID        string         `json:"itemId"`
	Name          string         `json:"name"`
	Image         *till.Image    `json:"image"`
	Quantity      int            `json:"quantity"`
	ListMinor     int            `json:"listMinor"` // the item alone
	Choices       []PricedChoice `json:"choices"`
	Parts         []PricedPart   `json:"parts"`
	UnitMinor     int            `json:"unitMinor"` // with everything chosen
	SubtotalMinor int            `json:"subtotalMinor"`
	DiscountMinor int            `json:"discountMinor"`
	Offer         *till.Offer    `json:"offer"`
	TotalMinor    int            `json:"totalMinor"` // what is paid for the line
	TaxMinor      *int           `json:"taxMinor"`   // null: the country has set no rate
	TaxRateBps    *int           `json:"taxRateBps"`
	TaxCategoryID *string        `json:"taxCategoryId"`
}

// PricedChoice is one thing chosen.
type PricedChoice struct {
	GroupID    string  `json:"groupId"`
	GroupName  string  `json:"groupName"`
	ChoiceID   string  `json:"choiceId"`
	AddOnID    *string `json:"addOnId"`
	Name       string  `json:"name"`
	PriceMinor int     `json:"priceMinor"`
}

// PricedPart is one part of a combo.
type PricedPart struct {
	SlotID        string         `json:"slotId"`
	SlotName      string         `json:"slotName"`
	OfferingID    string         `json:"offeringId"`
	ItemID        string         `json:"itemId"`
	Name          string         `json:"name"`
	UpchargeMinor int            `json:"upchargeMinor"`
	Choices       []PricedChoice `json:"choices"`
}

// Totals add up the lines. A minimum order, and an offer on the order, are both
// measured on food alone.
type Totals struct {
	SubtotalMinor     int     `json:"subtotalMinor"`
	DiscountMinor     int     `json:"discountMinor"`
	TaxMinor          *int    `json:"taxMinor"`
	TaxLabel          *string `json:"taxLabel"`
	TaxInclusive      bool    `json:"taxInclusive"`
	FoodMinor         int     `json:"foodMinor"`
	DeliveryFeeMinor  *int    `json:"deliveryFeeMinor"` // null: the outlet has set none
	MinimumOrderMinor *int    `json:"minimumOrderMinor"`
	TotalMinor        int     `json:"totalMinor"`
}

// Delivery is about the point it goes to.
type Delivery struct {
	DeliversHere     bool            `json:"deliversHere"`
	PlatformDelivers bool            `json:"platformDelivers"`
	DistanceMeters   int             `json:"distanceMeters"`
	Eta              market.Estimate `json:"eta"`
}

var (
	errTooLarge = httpx.NewError(http.StatusBadRequest, "SELECTION_TOO_LARGE", "That is too much for one order.")
	errQuantity = httpx.NewError(http.StatusBadRequest, "INVALID_QUANTITY", "Choose a quantity from 1 to 50.")
)

// Quoter quotes.
type Quoter struct{ *market.Sources }

// Quote reads everything on db. An outlet a customer may not be offered is
// OUTLET_NOT_FOUND; everything else that is wrong with a selection is in the answer.
func (q Quoter) Quote(ctx context.Context, db market.DB, s Selection, now time.Time) (Quote, error) {
	if len(s.Lines) > MaxLines {
		return Quote{}, errTooLarge
	}
	wanted := []string{}
	for _, l := range s.Lines {
		if l.Quantity < 1 || l.Quantity > MaxQuantity {
			return Quote{}, errQuantity
		}
		n := len(l.ChoiceIDs) + len(l.Parts)
		for _, p := range l.Parts {
			n += len(p.ChoiceIDs)
		}
		if n > MaxChoices {
			return Quote{}, errTooLarge
		}
		wanted = append(wanted, l.OfferingID)
	}
	at, err := market.Had(s.FulfilAt, now)
	if err != nil {
		return Quote{}, err
	}
	o, err := q.One(ctx, db, s.OutletID, wanted, now, at)
	if err != nil {
		return Quote{}, err
	}
	if o == nil {
		return Quote{}, market.ErrNoOutlet
	}
	t, err := till.Open(ctx, q.Sources, db, o.CountryID)
	if err != nil {
		return Quote{}, err
	}
	offers, err := till.Running(ctx, q.Sources, db, []market.Outlet{*o}, now)
	if err != nil {
		return Quote{}, err
	}
	out := Quote{OutletID: o.ID, MerchantID: o.MerchantID, OutletName: o.DisplayName(), Currency: t.Currency, QuotedAt: httpx.Time(now), Lines: []Priced{}, Problems: []Problem{}}
	if s.FulfilAt != nil {
		v := httpx.Time(at)
		out.FulfilAt = &v
	}
	if len(s.Lines) == 0 {
		out.add(Problem{Code: Empty, Message: "Nothing is chosen yet."})
	}
	if !o.AcceptingOrders {
		out.add(Problem{Code: OutletClosed, Message: o.DisplayName() + " is closed at that time.", NextAt: stamp(o.OpensAt)})
	}
	if s.To != nil {
		if err := q.Bring(ctx, db, o, *s.To, at); err != nil {
			return Quote{}, err
		}
		out.Delivery = &Delivery{o.Reach.Delivers, o.Reach.ByPlatform, int(o.Reach.Meters + 0.5), *o.Estimate()}
		if !o.Reach.Delivers {
			out.add(Problem{Code: DoesNotDeliver, Message: o.DisplayName() + " doesn't deliver to this address."})
		}
	}
	for n, l := range s.Lines {
		if p, ok := out.line(n, l, *o); ok {
			if p.UnitMinor > maxUnitMinor {
				return Quote{}, errTooLarge
			}
			out.Lines = append(out.Lines, p)
		}
	}
	out.price(t, *o, offers[o.ID])
	out.Orderable = len(out.Problems) == 0
	out.review(s)
	return out, nil
}

func (q *Quote) add(p Problem) { q.Problems = append(q.Problems, p) }

func stamp(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

func ref(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// line resolves one against what the outlet shows: the rules a page is shown by
// are the ones it is judged by. false when it cannot be had; the problems say why.
func (q *Quote) line(n int, l Line, o market.Outlet) (Priced, bool) {
	before := len(q.Problems)
	add := func(p Problem) {
		p.LineIndex, p.OfferingID = &n, &l.OfferingID
		q.add(p)
	}
	at := slices.IndexFunc(o.Shelf.Items, func(i catalogue.ShelfItem) bool { return i.OfferingID == l.OfferingID })
	if at < 0 {
		add(Problem{Code: ItemNotSold, Message: "One of your items is no longer on the menu here."})
		return Priced{}, false
	}
	i := o.Shelf.Items[at]
	switch {
	case i.SoldOut:
		add(Problem{Code: ItemSoldOut, Message: i.Name + " is sold out.", NextAt: stamp(i.BackAt)})
	case len(i.Short) > 0:
		add(Problem{Code: ItemSoldOut, Message: i.Name + " can't be made at the moment."})
	}
	if !i.Serving.Now {
		add(Problem{Code: ItemNotServed, Message: i.Name + " isn't served at that time.", NextAt: stamp(i.Serving.NextAt)})
	}
	if len(q.Problems) > before {
		return Priced{}, false // what was chosen on it does not matter
	}
	out := Priced{LineIndex: n, OfferingID: i.OfferingID, ItemID: i.ItemID, Name: i.Name, Quantity: l.Quantity, ListMinor: i.PriceMinor, TaxCategoryID: ref(i.TaxCategoryID)}
	if len(i.Images) > 0 {
		v := till.ImageOf(i.Images[0])
		out.Image = &v
	}
	unit := i.PriceMinor
	out.Choices, unit = choose(i.Name, i.Groups, l.ChoiceIDs, unit, add)
	out.Parts, unit = compose(i, l.Parts, unit, add)
	out.UnitMinor = max(0, unit)
	return out, len(q.Problems) == before
}

// choose resolves what was chosen on an item, in the menu's order. The menu says
// which group a choice is in; the selection is never asked.
func choose(name string, groups []catalogue.ShelfGroup, ids []string, unit int, add func(Problem)) ([]PricedChoice, int) {
	out, found := []PricedChoice{}, map[string]bool{}
	for _, g := range groups {
		count := 0
		for _, c := range g.Choices {
			if !slices.Contains(ids, c.ID) {
				continue
			}
			found[c.ID] = true
			count++
			if !c.Available {
				add(Problem{Code: ChoiceUnavailable, Message: c.Name + " is sold out.", GroupID: &g.ID, ChoiceID: &c.ID, NextAt: stamp(c.BackAt)})
				continue
			}
			out = append(out, PricedChoice{g.ID, g.Name, c.ID, ref(c.AddOnID), c.Name, c.PriceMinor})
			unit += c.PriceMinor
		}
		switch {
		case count < g.Min:
			add(Problem{Code: ChoiceMissing, Message: "Choose more for " + g.Name + " on " + name + ".", GroupID: &g.ID})
		case count > g.Max:
			add(Problem{Code: TooManyChoices, Message: "Choose fewer for " + g.Name + " on " + name + ".", GroupID: &g.ID})
		}
	}
	told := map[string]bool{}
	for _, id := range ids {
		if !found[id] && !told[id] {
			told[id] = true
			add(Problem{Code: ChoiceNotOnItem, Message: "A choice on " + name + " is no longer offered.", ChoiceID: &id})
		}
	}
	return out, unit
}

// compose resolves what was picked for a combo's parts, one item each.
func compose(i catalogue.ShelfItem, parts []Part, unit int, add func(Problem)) ([]PricedPart, int) {
	out, used := []PricedPart{}, make([]bool, len(parts))
	for _, s := range i.Slots {
		here := func(p Problem) { p.SlotID = &s.ID; add(p) }
		at := slices.IndexFunc(parts, func(p Part) bool { return p.SlotID == s.ID })
		if at < 0 {
			if s.Required {
				here(Problem{Code: PartMissing, Message: "Choose your " + s.Name + " for " + i.Name + "."})
			}
			continue
		}
		used[at] = true
		pick := slices.IndexFunc(s.Picks, func(k catalogue.ShelfPick) bool { return k.ItemID == parts[at].ItemID })
		if pick < 0 {
			here(Problem{Code: PartNotOffered, Message: "Your " + s.Name + " is no longer part of " + i.Name + "."})
			continue
		}
		k := s.Picks[pick]
		if !k.Available {
			here(Problem{Code: PartUnavailable, Message: k.Name + " is sold out.", NextAt: stamp(k.BackAt)})
			continue
		}
		p := PricedPart{SlotID: s.ID, SlotName: s.Name, OfferingID: k.OfferingID, ItemID: k.ItemID, Name: k.Name, UpchargeMinor: k.UpchargeMinor}
		p.Choices, unit = choose(k.Name, k.Groups, parts[at].ChoiceIDs, unit+k.UpchargeMinor, here)
		out = append(out, p)
	}
	for n, p := range parts {
		if !used[n] { // of no part of this item, or a second pick for one
			add(Problem{Code: PartNotOffered, Message: "Part of your " + i.Name + " is no longer offered.", SlotID: &p.SlotID})
		}
	}
	return out, unit
}

// price adds offers and tax, in the one order: what was chosen, less the offer,
// and the tax of what is left. Offers never stack: each line takes its best, or
// the whole order takes the one on orders when that is worth more.
func (q *Quote) price(t till.Till, o market.Outlet, running []promotions.Offer) {
	subtotals, off := make([]int, len(q.Lines)), 0
	for n := range q.Lines {
		l := &q.Lines[n]
		l.SubtotalMinor = l.UnitMinor * l.Quantity
		subtotals[n] = l.SubtotalMinor
		q.Totals.SubtotalMinor += l.SubtotalMinor
		if best := promotions.BestOnItem(running, l.ItemID, l.SubtotalMinor); best != nil {
			v := t.Offer(best.Offer)
			l.DiscountMinor, l.Offer = best.Minor, &v
			off += best.Minor
		}
	}
	if best := promotions.BestOnOrder(running, q.Totals.SubtotalMinor); best != nil && best.Minor > off {
		v := t.Offer(best.Offer)
		for n, share := range promotions.Apportion(subtotals, best.Minor) {
			q.Lines[n].DiscountMinor, q.Lines[n].Offer = share, nil
			if share > 0 {
				q.Lines[n].Offer = &v
			}
		}
	}
	q.Totals.TaxInclusive = t.Tax.PricesIncludeTax
	for n := range q.Lines {
		l := &q.Lines[n]
		category := ""
		if l.TaxCategoryID != nil {
			category = *l.TaxCategoryID
		}
		b := t.Breakdown(l.SubtotalMinor-l.DiscountMinor, category)
		l.TotalMinor, l.TaxMinor, l.TaxRateBps = b.GrossMinor, b.TaxMinor, b.RateBps
		q.Totals.DiscountMinor += l.DiscountMinor
		q.Totals.FoodMinor += l.TotalMinor
		if b.TaxMinor != nil {
			sum := *b.TaxMinor
			if q.Totals.TaxMinor != nil {
				sum += *q.Totals.TaxMinor
			}
			q.Totals.TaxMinor, q.Totals.TaxLabel = &sum, b.TaxLabel
		}
	}
	q.Totals.DeliveryFeeMinor, q.Totals.MinimumOrderMinor = o.Page.DeliveryFeeMinor, o.Page.MinimumOrderMinor
	q.Totals.TotalMinor = q.Totals.FoodMinor
	if fee := o.Page.DeliveryFeeMinor; fee != nil {
		q.Totals.TotalMinor += *fee
	}
	if least := o.Page.MinimumOrderMinor; least != nil && len(q.Lines) > 0 && q.Totals.FoodMinor < *least {
		q.add(Problem{Code: BelowMinimum, Message: "Your order is below this restaurant's minimum."})
	}
}

// review sets the key, and compares it with the one sent. Its two halves are what
// was selected and what that costs, so that a changed basket is not mistaken for a
// changed price. It is a comparison, never a price: one that was made up only
// makes the customer be asked again.
func (q *Quote) review(s Selection) {
	selected, priced := selected(s), q.Totals
	priced.MinimumOrderMinor, priced.TaxLabel = nil, nil // no part of what is paid
	q.Key = selected + "." + digest(struct {
		Currency string
		Lines    []Priced
		Totals   Totals
	}{q.Currency.Code, stripped(q.Lines), priced})
	sent, _, _ := strings.Cut(s.ReviewedKey, ".")
	switch {
	case s.ReviewedKey == "":
		q.Review = ReviewNone
	case s.ReviewedKey == q.Key:
		q.Review = ReviewSame
	case sent == selected:
		q.Review = ReviewPrice
	default:
		q.Review = ReviewDifferent
	}
}

// selected names a selection, however its choices were listed.
func selected(s Selection) string {
	tidy := func(ids []string) []string {
		out := slices.Clone(ids)
		slices.Sort(out)
		return slices.Compact(out)
	}
	lines := make([]Line, len(s.Lines))
	for i, l := range s.Lines {
		l.ChoiceIDs = tidy(l.ChoiceIDs)
		l.Parts = slices.Clone(l.Parts)
		for n := range l.Parts {
			l.Parts[n].ChoiceIDs = tidy(l.Parts[n].ChoiceIDs)
		}
		slices.SortStableFunc(l.Parts, func(a, b Part) int { return strings.Compare(a.SlotID, b.SlotID) })
		lines[i] = l
	}
	return digest(struct {
		Outlet string
		Lines  []Line
	}{s.OutletID, lines})
}

// stripped keeps amounts and what they are for: a renamed dish, or a new photo of
// it, is not a new price.
func stripped(lines []Priced) []Priced {
	out := slices.Clone(lines)
	for i := range out {
		out[i].Name, out[i].Image, out[i].Offer = "", nil, nil
		out[i].Choices = plain(out[i].Choices)
		out[i].Parts = slices.Clone(out[i].Parts)
		for n := range out[i].Parts {
			p := &out[i].Parts[n]
			p.Name, p.SlotName, p.Choices = "", "", plain(p.Choices)
		}
	}
	return out
}

func plain(in []PricedChoice) []PricedChoice {
	out := slices.Clone(in)
	for i := range out {
		out[i].Name, out[i].GroupName = "", ""
	}
	slices.SortFunc(out, func(a, b PricedChoice) int { return strings.Compare(a.ChoiceID, b.ChoiceID) })
	return out
}

func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // structs of strings and numbers
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}
