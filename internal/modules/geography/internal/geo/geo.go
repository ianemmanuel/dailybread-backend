// Package geo is JavaScript's localeCompare for the orders Express
// produces. The rest of the @repo/geo port is gone: the zone capability
// ladder in geography slice 10, and the City boundary test (operating cities
// and FindCityForPoint) when Customer Management re-keyed ConsumerMarket to
// the MarketplaceArea. Every geography rule is internal/policy's.
package geo

import "unicode"

// ─── localeCompare ───────────────────────────────────────────────────────────

// LocaleCompare approximates JavaScript's String.prototype.localeCompare
// (ICU, root collation) closely enough for the names it orders here, which
// only break ties: whitespace, then punctuation and symbols, then digits, then
// letters with case ignored; equal at that level, lowercase sorts before
// uppercase. Runes outside ASCII compare by code point after every letter, a
// known gap for accented names (a new dependency would be needed to close it).
func LocaleCompare(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if d := primary(ra[i]) - primary(rb[i]); d != 0 {
			return sign(d)
		}
	}
	if d := len(ra) - len(rb); d != 0 {
		return sign(d)
	}
	for i := range ra {
		if d := tertiary(ra[i]) - tertiary(rb[i]); d != 0 {
			return sign(d)
		}
	}
	return 0
}

const punctuationOrder = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

func primary(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return int(r)
	case r < 128 && indexRune(punctuationOrder, r) >= 0:
		return 100 + indexRune(punctuationOrder, r)
	case r >= '0' && r <= '9':
		return 200 + int(r-'0')
	case r >= 'a' && r <= 'z':
		return 300 + int(r-'a')
	case r >= 'A' && r <= 'Z':
		return 300 + int(r-'A')
	}
	return 1000 + int(r)
}

func tertiary(r rune) int {
	if r >= 'A' && r <= 'Z' {
		return 1
	}
	return 0
}

func indexRune(s string, r rune) int {
	for i, c := range s {
		if c == r {
			return i
		}
	}
	return -1
}

func sign(d int) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}
