package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Error is an expected failure with an HTTP status and a machine-readable
// code, the Go twin of the Express backend's ApiError. Codes are API contract:
// the frontends branch on them.
type Error struct {
	Status  int
	Code    string
	Message string
	Fields  []FieldError
	Err     error // cause, logged and never sent
}

// FieldError is one validation problem. Field is a dotted path ("items.0.qty"),
// omitted for form-level problems, as Zod paths are rendered by Express.
type FieldError struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%d %s: %s: %v", e.Status, e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// NewError builds an Error. An empty code becomes "API_ERROR", Express's default.
func NewError(status int, code, message string) *Error {
	if code == "" {
		code = "API_ERROR"
	}
	return &Error{Status: status, Code: code, Message: message}
}

// Errors the platform itself raises, with the Express backend's exact codes and messages.
var (
	// The two 401s every Express verify-token middleware sends: no (or a
	// malformed) bearer token, and a token that does not verify.
	ErrMissingToken  = NewError(http.StatusUnauthorized, "MISSING_TOKEN", "Missing or malformed token")
	ErrUnauthorized  = NewError(http.StatusUnauthorized, "INVALID_TOKEN", "Unauthorized")
	ErrRouteNotFound = NewError(http.StatusNotFound, "NOT_FOUND", "Route not found.")
	errRecordMissing = NewError(http.StatusNotFound, "NOT_FOUND", "Record not found.")
	errBadReference  = NewError(http.StatusBadRequest, "INVALID_REFERENCE", "Referenced record does not exist.")
	errUnavailable   = NewError(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "We're having trouble connecting right now. Please try again shortly.")
	errInternal      = NewError(http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error.")
)

// Validation builds 400 VALIDATION_ERROR with Express's message: the distinct
// field names in order ("Validation failed for: a, b."), or "Validation failed.".
func Validation(fields ...FieldError) *Error {
	seen := map[string]bool{}
	var names []string
	for _, f := range fields {
		if f.Field != "" && !seen[f.Field] {
			seen[f.Field] = true
			names = append(names, f.Field)
		}
	}
	msg := "Validation failed."
	if len(names) > 0 {
		msg = "Validation failed for: " + strings.Join(names, ", ") + "."
	}
	return &Error{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: msg, Fields: fields}
}

// toAPIError classifies any error. known=false means it is not an expected
// failure (a bug, or an unmapped database error): it is logged as one.
func toAPIError(err error) (apiErr *Error, known bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	if errors.Is(err, database.ErrNotFound) {
		return errRecordMissing, true
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "23505":
			fields := uniqueViolationFields(pgErr)
			return NewError(http.StatusConflict, "DUPLICATE_RECORD",
				"A record with this "+fields+" already exists."), true
		case pgErr.Code == "23503":
			return errBadReference, true
		case strings.HasPrefix(pgErr.Code, "08"), // connection exception
			pgErr.Code == "57P01", pgErr.Code == "57P02", pgErr.Code == "57P03": // shutdown / cannot connect now
			return errUnavailable, true
		}
		return errInternal, false
	}

	var connErr *pgconn.ConnectError
	var netErr net.Error
	if errors.As(err, &connErr) || errors.As(err, &netErr) {
		return errUnavailable, true
	}
	return errInternal, false
}

// uniqueViolationFields names the columns of a unique violation, as the
// Express message does ("countryId, code"). It reads the error detail
// (`Key ("countryId", code)=(…) already exists.`), which also covers partial
// unique indexes; the values in the detail are never used.
func uniqueViolationFields(e *pgconn.PgError) string {
	d := e.Detail
	start := strings.Index(d, "Key (")
	end := strings.Index(d, ")=(")
	if start < 0 || end < start {
		return "unknown field"
	}
	cols := strings.Split(d[start+len("Key ("):end], ",")
	for i, c := range cols {
		cols[i] = strings.Trim(strings.TrimSpace(c), `"`)
	}
	return strings.Join(cols, ", ")
}

// WriteError maps err to the error envelope and writes it, logging it as the
// Express error handler does: unknown errors and 5xx at error, others at warn.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	apiErr, known := toAPIError(err)
	log := logger.FromContext(r.Context())
	switch {
	case !known:
		log.Error("unhandled error", slog.Any("err", err))
	case apiErr.Status >= 500:
		log.Error(apiErr.Message, slog.String("code", apiErr.Code), slog.Any("err", err))
	default:
		log.Warn(apiErr.Message, slog.Int("statusCode", apiErr.Status), slog.String("code", apiErr.Code))
	}
	_ = WriteJSON(w, apiErr.Status, errorBody{
		Status: "error", Message: apiErr.Message, Code: apiErr.Code, Errors: apiErr.Fields,
	})
}
