package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
)

// MaxBodyBytes is the request body limit, Express's express.json({limit:"1mb"}).
const MaxBodyBytes = 1 << 20

var (
	errInvalidJSON  = NewError(http.StatusBadRequest, "INVALID_JSON", "Malformed JSON body.")
	errBodyTooLarge = NewError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body is too large.")
)

// Validator is implemented by request types. Validate returns every problem
// (empty when valid), with Zod-style dotted field paths.
type Validator interface {
	Validate() []FieldError
}

// Decode reads the JSON body into dst. Unknown fields are ignored, as Zod
// strips them by default; an empty body leaves dst at its zero value (Express
// parses it as {}), so validation reports the missing fields.
func Decode(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // empty body
		}
		return decodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return decodeError(err)
		}
		return errInvalidJSON // a second value after the first
	}
	return nil
}

// DecodeValid decodes and validates dst, returning 400 VALIDATION_ERROR with
// every problem.
func DecodeValid(w http.ResponseWriter, r *http.Request, dst Validator) error {
	if err := Decode(w, r, dst); err != nil {
		return err
	}
	if problems := dst.Validate(); len(problems) > 0 {
		return Validation(problems...)
	}
	return nil
}

func decodeError(err error) error {
	var tooLarge *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		return errBodyTooLarge
	case errors.As(err, &typeErr):
		// Zod's wording: "Expected string, received number".
		return Validation(FieldError{
			Field:   typeErr.Field,
			Message: "Expected " + jsonKind(typeErr.Type) + ", received " + typeErr.Value,
		})
	default:
		return errInvalidJSON
	}
}

func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		return "array"
	default:
		return "object"
	}
}
