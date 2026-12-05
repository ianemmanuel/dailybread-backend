package identity

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// JavaScript semantics the Express responses depend on, reproduced exactly:
// String.prototype.localeCompare's order for permission keys and modules,
// parseInt for paging parameters, and how a JS number (NaN included) becomes
// JSON. Each is a port hazard listed in the 8F plan (§8 #4, #16).

// localeCompare is Node's String.prototype.localeCompare (ICU, en-US, the
// default "non-ignorable" punctuation) for the strings the catalog uses:
// lowercase ASCII letters, digits, '_', '-', ':' and ' '. For those ICU
// compares character by character on primary weight, a shorter prefix first:
// ' ' < '_' < '-' < ':' < digits < letters (byte order would put ':' before
// '_'). A string outside that alphabet falls back to byte order for the
// unknown characters; TestCatalogFitsCollation pins the live catalog to the
// alphabet.
func localeCompare(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if wa, wb := collationWeight(a[i]), collationWeight(b[i]); wa != wb {
			if wa < wb {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// collationWeight orders one byte as ICU's root collation orders the
// characters the catalog uses; any other byte sorts after them, by value.
func collationWeight(c byte) int {
	switch {
	case c == ' ':
		return 1
	case c == '_':
		return 2
	case c == '-':
		return 3
	case c == ':':
		return 4
	case c >= '0' && c <= '9':
		return 10 + int(c-'0')
	case c >= 'a' && c <= 'z':
		return 100 + int(c-'a')
	}
	return 1000 + int(c)
}

// collatable reports whether s is inside localeCompare's exact alphabet.
func collatable(s string) bool {
	for i := 0; i < len(s); i++ {
		if collationWeight(s[i]) >= 1000 {
			return false
		}
	}
	return true
}

// jsNumber is a JavaScript number as JSON: NaN and ±Infinity become null
// (JSON.stringify), anything else the shortest round-trip form, which Go's
// encoder and V8 agree on for integers below 1e21.
type jsNumber float64

func (n jsNumber) MarshalJSON() ([]byte, error) {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	if f == 0 { // JSON.stringify(-0) is "0"
		return []byte("0"), nil
	}
	return json.Marshal(f)
}

// parseInt is JavaScript's parseInt(s, radix) for radix 10, and for radix 0
// (omitted), where a "0x" prefix selects 16. NaN when no digit leads.
func parseInt(s string, radix int) float64 {
	s = strings.TrimLeftFunc(s, isJSSpace)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	if radix == 0 {
		radix = 10
		if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
			radix, s = 16, s[2:]
		}
	}
	end := 0
	for end < len(s) && digitValue(s[end]) < radix {
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	digits := s[:end]
	if radix == 10 {
		f, _ := strconv.ParseFloat(digits, 64) // correctly rounded, as V8
		return sign * f
	}
	n, _ := new(big.Int).SetString(digits, radix)
	f, _ := new(big.Float).SetInt(n).Float64()
	return sign * f
}

func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 99
}

// isJSSpace is the WhiteSpace and LineTerminator set String.prototype.trim
// and parseInt skip.
func isJSSpace(r rune) bool {
	return r == '\uFEFF' || unicode.Is(unicode.Zs, r) || strings.ContainsRune("\t\n\v\f\r\u2028\u2029", r)
}

// jsMax / jsMin are Math.max / Math.min of two numbers: NaN wins.
func jsMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Max(a, b)
}

func jsMin(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Min(a, b)
}

// jsSlice returns the [start, end) bounds Array.prototype.slice uses for a
// list of n items: NaN is 0, negatives count from the end, and both clamp.
func jsSlice(n int, start, end float64) (int, int) {
	clamp := func(f float64) int {
		if math.IsNaN(f) {
			f = 0
		}
		f = math.Trunc(f)
		if f < 0 {
			f = math.Max(0, float64(n)+f)
		}
		return int(math.Min(f, float64(n)))
	}
	s, e := clamp(start), clamp(end)
	if e < s {
		e = s
	}
	return s, e
}

// jsTruthyNumber is `x || fallback` for a number: 0 and NaN are falsy.
func jsTruthyNumber(x, fallback float64) float64 {
	if x == 0 || math.IsNaN(x) {
		return fallback
	}
	return x
}
