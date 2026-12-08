// Package jsnum reproduces the JavaScript number semantics Express responses
// depend on: parseInt for query parameters, and how a number (NaN and
// Infinity included) becomes JSON.
package jsnum

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// Number is a JavaScript number as JSON: NaN and ±Infinity become null
// (JSON.stringify), anything else the shortest round-trip form, which Go's
// encoder and V8 agree on for integers below 1e21.
type Number float64

// MarshalJSON implements json.Marshaler.
func (n Number) MarshalJSON() ([]byte, error) {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	if f == 0 { // JSON.stringify(-0) is "0"
		return []byte("0"), nil
	}
	return json.Marshal(f)
}

// ParseInt is JavaScript's parseInt(s, radix) for radix 10, and for radix 0
// (omitted), where a "0x" prefix selects 16. NaN when no digit leads.
func ParseInt(s string, radix int) float64 {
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
