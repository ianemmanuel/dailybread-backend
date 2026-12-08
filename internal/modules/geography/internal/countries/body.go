package countries

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The Express backend parses every request body before routing:
// express.json({limit: "1mb"}) then express.urlencoded({extended: true,
// limit: "1mb"}) (body-parser 2). A body either parser refuses (malformed or
// non-object JSON, too large, a charset other than UTF-8) reaches Express's
// error handler as an unrecognised error: 500 INTERNAL_SERVER_ERROR. The
// country writes keep that answer for parity (geography slice 4); Express
// gives it before authentication, Go after, so only an authorised caller
// sees it in both.
var errExpressInternal = httpx.NewError(http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error.")

const bodyLimit = 1 << 20

// jsValue is a JavaScript value from a parsed body, as the controllers see
// it: nil (undefined or null), bool, float64, string, []any or map[string]any.
type jsValue = any

// expressBody is req.body: present=false is undefined (no body, or a content
// type neither parser reads). fields is nil for a JSON array.
type expressBody struct {
	present bool
	fields  map[string]jsValue
}

// readExpressBody parses r's body as the Express backend's two parsers would.
func readExpressBody(r *http.Request) (expressBody, error) {
	// typeis.hasBody: a Transfer-Encoding, or any Content-Length (even 0).
	hasBody := len(r.TransferEncoding) > 0 || r.Header.Get("Transfer-Encoding") != "" ||
		r.Header.Get("Content-Length") != "" || r.ContentLength > 0
	if !hasBody {
		return expressBody{}, nil
	}
	mt, params, perr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if perr != nil {
		mt = "" // an unparseable type: neither parser reads it, req.body stays undefined
	}
	if mt != "application/json" && mt != "application/x-www-form-urlencoded" {
		return expressBody{}, nil
	}
	if cs, ok := params["charset"]; ok && !strings.EqualFold(cs, "utf-8") {
		return expressBody{}, errExpressInternal // 415 unsupported charset
	}
	if enc := r.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return expressBody{}, errExpressInternal // compressed bodies: not a path the ERP uses
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	if err != nil {
		return expressBody{}, errExpressInternal
	}
	if len(raw) > bodyLimit {
		return expressBody{}, errExpressInternal // 413
	}
	if mt == "application/x-www-form-urlencoded" {
		return expressBody{present: true, fields: urlencodedFields(string(raw))}, nil
	}
	if len(raw) == 0 {
		return expressBody{present: true, fields: map[string]jsValue{}}, nil
	}
	// strict: the first non-whitespace character must open an object or array.
	trimmed := bytes.TrimLeft(raw, " \t\n\r")
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return expressBody{}, errExpressInternal
	}
	var v jsValue
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&v); err != nil {
		return expressBody{}, errExpressInternal
	}
	if _, err := dec.Token(); err != io.EOF { // trailing data: JSON.parse fails
		return expressBody{}, errExpressInternal
	}
	if m, ok := v.(map[string]jsValue); ok {
		return expressBody{present: true, fields: m}, nil
	}
	return expressBody{present: true}, nil // an array: destructuring finds nothing
}

// nonString stands for a value qs builds from bracketed keys or repeated
// keys (an array or an object): truthy, and never a string.
type nonString struct{}

// urlencodedFields is qs.parse (extended) as far as a controller reading
// top-level fields can tell: one plain key=value is a string; a repeated key
// or a bracketed key (k[]=, k[x]=) makes k an array or object.
func urlencodedFields(raw string) map[string]jsValue {
	out := map[string]jsValue{}
	seen := map[string]int{}
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, v = qsDecode(k), qsDecode(v)
		if k == "" {
			continue
		}
		if i := strings.Index(k, "["); i > 0 && strings.Contains(k[i:], "]") {
			out[k[:i]] = nonString{}
			continue
		}
		seen[k]++
		if seen[k] > 1 {
			out[k] = nonString{}
			continue
		}
		if _, set := out[k]; !set {
			out[k] = v
		}
	}
	return out
}

func qsDecode(s string) string {
	d, err := url.QueryUnescape(s) // '+' is a space, as in qs
	if err != nil {
		return strings.ReplaceAll(s, "+", " ")
	}
	return d
}

// truthy is JavaScript's ToBoolean for a body value.
func truthy(v jsValue) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 // JSON has no NaN
	case string:
		return x != ""
	default:
		return true
	}
}
