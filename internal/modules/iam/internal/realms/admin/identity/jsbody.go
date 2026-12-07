package identity

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The 8F-2 writes read request bodies the way the Express handlers do: an
// untyped JSON object whose fields are tested with JavaScript's rules
// (truthiness, typeof, String.prototype.trim/toLowerCase, string length in
// UTF-16 units, new Date). Each rule here reproduces what the Express
// backend's controllers and services do with req.body, because a refusal's
// code and the stored value depend on it (8F plan §1.1, "port exactly").

// jsBody is req.body after express.json() (body-parser 2): absent unless the
// request is application/json with a body; an empty JSON body is {}.
type jsBody struct {
	present bool
	fields  map[string]any // nil for a JSON array (destructuring finds nothing)
}

// Body refusals. Express answered each of these with a 500 (a TypeError on an
// absent req.body, or its parser's error); Go answers a client error
// (8F plan §8 #3, fixed by recon 05 PR A).
var (
	errBodyUndefined = httpx.NewError(http.StatusBadRequest, "MISSING_BODY", "A JSON request body is required.")
	errBodyMalformed = httpx.NewError(http.StatusBadRequest, "INVALID_JSON", "Malformed JSON body.")
	errBodyTooLarge  = httpx.NewError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body is too large.")
)

// readBody parses r's body as express.json({limit: "1mb"}) would. A body
// Express's parser refuses (malformed JSON, a top-level scalar) is a 400.
func readBody(r *http.Request) (jsBody, error) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	hasBody := r.ContentLength > 0 || r.Header.Get("Content-Length") != "" || len(r.TransferEncoding) > 0
	if mt != "application/json" || !hasBody {
		return jsBody{}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		return jsBody{}, err
	}
	if len(raw) > 1<<20 {
		return jsBody{}, errBodyTooLarge
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return jsBody{present: true, fields: map[string]any{}}, nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&v); err != nil {
		return jsBody{}, errBodyMalformed
	}
	switch x := v.(type) {
	case map[string]any:
		return jsBody{present: true, fields: x}, nil
	case []any:
		return jsBody{present: true}, nil
	}
	return jsBody{}, errBodyMalformed // a top-level scalar (body-parser strict mode)
}

// get is body.key: (value, true), or (nil, false) for undefined. A JSON null
// is (nil, true).
func (b jsBody) get(key string) (any, bool) {
	if b.fields == nil {
		return nil, false
	}
	v, ok := b.fields[key]
	return v, ok
}

// refuseFields is the controllers' refuseFields: any listed field that is not
// undefined is refused, named in list order.
func (b jsBody) refuseFields(fields ...string) error {
	var present []string
	for _, f := range fields {
		if _, ok := b.get(f); ok {
			present = append(present, f)
		}
	}
	if len(present) > 0 {
		return badRequest("UNSUPPORTED_FIELD", "This request does not accept: "+strings.Join(present, ", "))
	}
	return nil
}

func badRequest(code, message string) error {
	return httpx.NewError(http.StatusBadRequest, code, message)
}

// truthy is JavaScript's ToBoolean for a decoded JSON value (undefined is
// passed as present=false).
func truthy(v any, present bool) bool {
	if !present {
		return false
	}
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true // objects and arrays, even empty ones
}

// jsWhitespace is what String.prototype.trim removes: WhiteSpace and
// LineTerminator (ECMA-262), which includes U+FEFF and excludes U+0085.
func jsWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string { return strings.TrimFunc(s, jsWhitespace) }

// jsLower is String.prototype.toLowerCase (Unicode default case mapping):
// Go's ToLower plus the two context rules JavaScript applies that Go does
// not — U+0130 → "i\u0307" and a final capital sigma → ς.
func jsLower(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case r == 0x0130:
			b.WriteString("i\u0307")
		case r == 'Σ' && finalSigma(rs, i):
			b.WriteRune('ς')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// finalSigma is Unicode's Final_Sigma condition: a cased letter before
// (skipping case-ignorable), none after.
func finalSigma(rs []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if caseIgnorable(rs[j]) {
			continue
		}
		before = cased(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if caseIgnorable(rs[j]) {
			continue
		}
		return !cased(rs[j])
	}
	return true
}

func cased(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }

func caseIgnorable(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) ||
		r == '\'' || r == '.' || r == ':' || r == 0x00B7 || r == 0x2019
}

// jsLength is String.prototype.length: UTF-16 code units (a decoded JSON
// string is valid UTF-8, so every rune has a length).
func jsLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// ---- new Date(value) / Date.parse(string) ------------------------------------

// maxTime is ECMAScript's time value range, ±8.64e15 ms.
const maxTime = 8.64e15

// isoDate is the subset of V8's date parser the ERP and the harness use: the
// ECMAScript date-time string format, with V8's leniencies (a space or a
// lowercase t between date and time, a lowercase z, any number of fraction
// digits, day-of-month overflow up to 31). Other strings V8's legacy parser
// accepts ("Dec 5 2026", "2026/12/05") are answered as invalid here.
var isoDate = regexp.MustCompile(`^([+-]\d{6}|\d{4})(?:-(\d{2})(?:-(\d{2}))?)?(?:[Tt ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?)?([Zz]|[+-]\d{2}:\d{2})?$`)

// jsDateParse is Date.parse(s): the time, or false for NaN.
func jsDateParse(s string) (time.Time, bool) {
	m := isoDate.FindStringSubmatch(s)
	if m == nil || m[1] == "-000000" {
		return time.Time{}, false
	}
	num := func(x string, def int) int {
		if x == "" {
			return def
		}
		n, _ := strconv.Atoi(x)
		return n
	}
	year, month, day := num(m[1], 0), num(m[2], 1), num(m[3], 1)
	hasTime := m[4] != ""
	hour, minute, sec := num(m[4], 0), num(m[5], 0), num(m[6], 0)
	if month < 1 || month > 12 || day < 1 || day > 31 || minute > 59 || sec > 59 {
		return time.Time{}, false
	}
	if hour > 24 || (hour == 24 && (minute != 0 || sec != 0 || strings.Trim(m[7], "0") != "")) {
		return time.Time{}, false
	}
	if !hasTime && m[8] != "" { // a date-only form takes no offset
		return time.Time{}, false
	}
	ms := 0
	if f := m[7]; f != "" {
		f = (f + "00")[:3]
		ms = num(f, 0)
	}
	loc := time.UTC
	switch off := m[8]; {
	case off == "" && hasTime:
		loc = time.Local // a date-time without an offset is local time
	case off != "" && off != "Z" && off != "z":
		h, mm := num(off[1:3], 0), num(off[4:6], 0)
		if h > 23 || mm > 59 {
			return time.Time{}, false
		}
		secs := h*3600 + mm*60
		if off[0] == '-' {
			secs = -secs
		}
		loc = time.FixedZone("", secs)
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, ms*int(time.Millisecond), loc)
	if math.Abs(float64(t.UnixMilli())) > maxTime {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// jsNewDate is new Date(v) for a decoded JSON value: the time, or false for
// an Invalid Date.
func jsNewDate(v any) (time.Time, bool) {
	switch x := v.(type) {
	case nil:
		return time.UnixMilli(0).UTC(), true
	case bool:
		if x {
			return time.UnixMilli(1).UTC(), true
		}
		return time.UnixMilli(0).UTC(), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > maxTime {
			return time.Time{}, false
		}
		return time.UnixMilli(int64(math.Trunc(x))).UTC(), true
	case string:
		return jsDateParse(x)
	case []any: // ToPrimitive: Array.prototype.join(",")
		parts := make([]string, len(x))
		for i, e := range x {
			switch ev := e.(type) {
			case nil:
			case string:
				parts[i] = ev
			case float64:
				parts[i] = strconv.FormatFloat(ev, 'f', -1, 64)
			case bool:
				parts[i] = strconv.FormatBool(ev)
			default:
				return time.Time{}, false
			}
		}
		return jsDateParse(strings.Join(parts, ","))
	}
	return time.Time{}, false // an object: "[object Object]"
}
