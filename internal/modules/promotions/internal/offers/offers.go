// Package offers decides which of a merchant's offers prices something, at an
// outlet, at a moment, and what it takes off. Pure. It is a port of the Express
// backend's lib/pricing/discount.ts and modules/meals/lib/pricing/offers.ts, held
// to them by testdata/cases.json, which that code wrote.
//
// Offers never stack: one wins, by a fixed order, so that it is the same one
// wherever the question is asked.
package offers

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/schedule"
)

// The kinds of offer.
const (
	Percentage     = "PERCENTAGE_OFF_ITEMS"
	AmountOffOrder = "AMOUNT_OFF_ORDER"
)

// MaxBps is the most a percentage takes off, applied on every read: a ceiling
// that only holds on the way in is none.
const MaxBps = 5_000

const whole = 10_000

// Where an offer is in its life.
const (
	Suspended      = "SUSPENDED"
	Paused         = "PAUSED"
	Expired        = "EXPIRED"
	Exhausted      = "EXHAUSTED"
	Scheduled      = "SCHEDULED"
	AwaitingGoLive = "AWAITING_GO_LIVE"
	Running        = "RUNNING"
)

// Offer is one as it is stored.
type Offer struct {
	ID, MerchantID, Name, Type                string
	PercentBps, AmountMinor, MinSubtotalMinor *int
	AllOutlets, AllItems                      bool
	StartsAt                                  time.Time
	EndsAt                                    *time.Time
	Days                                      []string // none: every day
	StartTime, EndTime                        *string  // "HH:mm"; nil: all day
	Paused                                    bool
	SuspendedAt                               *time.Time
	BudgetMinor, MaxRedemptions               *int
	SpentMinor, RedemptionCount               int
	Outlets, Items                            []string
}

// State is where the offer is in its life; live is whether its merchant sells
// anywhere at all. What a merchant cannot undo comes first.
func (o Offer) State(now time.Time, live bool) string {
	switch {
	case o.SuspendedAt != nil:
		return Suspended
	case o.Paused:
		return Paused
	case o.EndsAt != nil && !o.EndsAt.After(now):
		return Expired
	case (o.BudgetMinor != nil && o.SpentMinor >= *o.BudgetMinor) || (o.MaxRedemptions != nil && o.RedemptionCount >= *o.MaxRedemptions):
		return Exhausted
	case o.StartsAt.After(now):
		return Scheduled
	case !live:
		return AwaitingGoLive
	}
	return Running
}

// Within reports whether the offer's days and hours hold at now, on the outlet's
// clock. Hours that pass midnight belong to the day they began.
func (o Offer) Within(now time.Time, loc *time.Location) bool {
	local := now.In(loc)
	minute, today := local.Hour()*60+local.Minute(), local.Weekday()
	on := func(d time.Weekday) bool {
		return len(o.Days) == 0 || slices.ContainsFunc(o.Days, func(s string) bool { w, ok := schedule.Weekday(s); return ok && w == d })
	}
	from, okFrom := minutes(o.StartTime)
	to, okTo := minutes(o.EndTime)
	switch {
	case !okFrom || !okTo:
		return on(today)
	case from < to:
		return on(today) && minute >= from && minute < to
	case minute < to:
		return on((today + 6) % 7)
	}
	return on(today) && minute >= from
}

func minutes(s *string) (int, bool) {
	if s == nil {
		return 0, false
	}
	return schedule.Minutes(*s)
}

// Applies reports whether the offer takes money off at an outlet now.
func (o Offer) Applies(outletID string, now time.Time, loc *time.Location, live bool) bool {
	return o.State(now, live) == Running && o.Within(now, loc) && (o.AllOutlets || slices.Contains(o.Outlets, outletID))
}

// Covers reports whether it is a percentage off this item. An amount off the
// order covers no item: it is a rule of the basket.
func (o Offer) Covers(itemID string) bool {
	return o.Type == Percentage && (o.AllItems || slices.Contains(o.Items, itemID))
}

// Bps is what a percentage can take: what is stored, under the ceiling.
func (o Offer) Bps() int {
	if o.PercentBps == nil {
		return 0
	}
	return min(max(*o.PercentBps, 0), MaxBps)
}

// OffLine is what a percentage takes off an amount, never more than it.
func OffLine(amountMinor, bps int) int {
	return min((2*amountMinor*bps+whole)/(2*whole), amountMinor)
}

// OffOrder is what an amount takes off a basket, once the basket is large enough
// before any offer.
func (o Offer) OffOrder(subtotalMinor int) int {
	if o.Type != AmountOffOrder || o.AmountMinor == nil || *o.AmountMinor <= 0 || (o.MinSubtotalMinor != nil && subtotalMinor < *o.MinSubtotalMinor) {
		return 0
	}
	return min(*o.AmountMinor, subtotalMinor)
}

// Saving is an offer and what it takes off.
type Saving struct {
	Offer Offer
	Minor int
}

// first is the order offers win in: the larger saving, the earlier start, the
// lower id.
func first(a, b Saving) int {
	return cmp.Or(cmp.Compare(b.Minor, a.Minor), a.Offer.StartsAt.Compare(b.Offer.StartsAt), cmp.Compare(a.Offer.ID, b.Offer.ID))
}

func best(all []Offer, off func(Offer) int) *Saving {
	var out *Saving
	for _, o := range all {
		if s := (Saving{o, off(o)}); s.Minor > 0 && (out == nil || first(s, *out) < 0) {
			out = &s
		}
	}
	return out
}

// BestOnItem is the percentage that takes most off an amount of an item, among
// offers that apply; nil when none does.
func BestOnItem(applying []Offer, itemID string, amountMinor int) *Saving {
	return best(applying, func(o Offer) int {
		if !o.Covers(itemID) {
			return 0
		}
		return OffLine(amountMinor, o.Bps())
	})
}

// BestOnOrder is the amount that takes most off a basket.
func BestOnOrder(applying []Offer, subtotalMinor int) *Saving {
	return best(applying, func(o Offer) int { return o.OffOrder(subtotalMinor) })
}

// Apportion spreads a basket's offer over its lines, by their share: tax is per
// line, and lines may be taxed differently. The parts always add up to the whole.
func Apportion(lines []int, discountMinor int) []int {
	out, total := make([]int, len(lines)), 0
	for _, v := range lines {
		total += v
	}
	if total <= 0 || discountMinor <= 0 {
		return out
	}
	left, largest := discountMinor, 0
	for i, v := range lines {
		out[i] = min(v, share(v, discountMinor, total))
		left -= out[i]
		if v > lines[largest] {
			largest = i
		}
	}
	// What rounding left over is the largest line's, within what it can take.
	out[largest] += max(-out[largest], min(left, lines[largest]-out[largest]))
	return out
}

// share is v × discount ÷ total rounded half up. The product is wider than an int:
// a basket and an offer may both be large.
func share(v, discountMinor, total int) int {
	n := new(big.Int).Mul(big.NewInt(2*int64(v)), big.NewInt(int64(discountMinor)))
	n.Add(n, big.NewInt(int64(total)))
	return int(n.Quo(n, big.NewInt(2*int64(total))).Int64())
}

// Money is how a country writes an amount.
type Money struct {
	Symbol string
	Digits int
}

func (m Money) write(minor int) string {
	s := strconv.Itoa(minor)
	if m.Digits > 0 {
		if len(s) <= m.Digits {
			s = strings.Repeat("0", m.Digits-len(s)+1) + s
		}
		s = s[:len(s)-m.Digits] + "." + s[len(s)-m.Digits:]
	}
	return m.Symbol + " " + s
}

// Label is what a customer is told the offer is: what it can really take off,
// never the merchant's own name for it.
func (o Offer) Label(m Money, rate func(bps int) string) string {
	if o.Type == Percentage {
		return rate(o.Bps()) + " off"
	}
	amount := 0
	if o.AmountMinor != nil {
		amount = *o.AmountMinor
	}
	if o.MinSubtotalMinor != nil && *o.MinSubtotalMinor != 0 {
		return m.write(amount) + " off over " + m.write(*o.MinSubtotalMinor)
	}
	return m.write(amount) + " off"
}
