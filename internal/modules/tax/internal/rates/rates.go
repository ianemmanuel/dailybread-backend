// Package rates is consumption tax arithmetic. Pure. It is a port of the Express
// backend's lib/pricing/tax.ts, held to it by testdata/cases.json, which that
// code wrote before it lost its customer half.
//
// Two rules hold everywhere: net + tax is exactly gross (the tax is rounded, the
// other side is what remains), and a rate is a whole number of basis points.
package rates

import "strings"

const whole = 10_000

// Breakdown is an amount with its tax.
type Breakdown struct {
	GrossMinor int // what the customer pays
	NetMinor   int
	TaxMinor   int
	RateBps    int
}

// half is n/d rounded half up, away from zero; d is positive.
func half(n, d int) int {
	if n < 0 {
		return -half(-n, d)
	}
	return (2*n + d) / (2 * d)
}

// Compute reads a listed amount: one that contains the tax, or that it is added to.
func Compute(amountMinor, rateBps int, included bool) Breakdown {
	out := Breakdown{RateBps: rateBps}
	if included {
		out.GrossMinor, out.TaxMinor = amountMinor, half(amountMinor*rateBps, whole+rateBps)
		out.NetMinor = out.GrossMinor - out.TaxMinor
		return out
	}
	out.NetMinor, out.TaxMinor = amountMinor, half(amountMinor*rateBps, whole)
	out.GrossMinor = out.NetMinor + out.TaxMinor
	return out
}

// Label writes a rate: "16%" for 1600, "7.5%" for 750.
func Label(rateBps int) string {
	digits := []byte{byte('0' + rateBps/10%10), byte('0' + rateBps%10)}
	s := strings.TrimRight(string(digits), "0")
	if s != "" {
		s = "." + s
	}
	return itoa(rateBps/100) + s + "%"
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
