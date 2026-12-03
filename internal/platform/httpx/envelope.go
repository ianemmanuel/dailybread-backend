// Package httpx is the HTTP plumbing shared by every module: router groups
// per audience, middleware, the Express-compatible response envelope, error
// mapping and JSON decoding (Go ADR-0001 rules 3 and 4).
package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

// The envelope, byte-compatible with the Express backend's sendSuccess /
// sendError (helpers/api-response/response.ts). Field order matches.
type successBody struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data"`
}

type errorBody struct {
	Status  string       `json:"status"`
	Message string       `json:"message"`
	Code    string       `json:"code,omitempty"`
	Errors  []FieldError `json:"errors,omitempty"`
}

// OK writes 200 {"status":"success","data":…}.
func OK(w http.ResponseWriter, data any) error { return Success(w, http.StatusOK, "", data) }

// Created writes 201 {"status":"success","data":…}.
func Created(w http.ResponseWriter, data any) error {
	return Success(w, http.StatusCreated, "", data)
}

// Success writes the success envelope; an empty message is omitted, as in Express.
func Success(w http.ResponseWriter, status int, message string, data any) error {
	return WriteJSON(w, status, successBody{Status: "success", Message: message, Data: data})
}

// WriteJSON writes v as JSON the way Express's res.json does: charset in the
// Content-Type, and <, >, & left unescaped (JSON.stringify does not escape them).
// Use it directly only for non-envelope bodies (/health, webhooks).
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, err := w.Write(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return err
}

// Time is a time.Time that marshals as JavaScript's Date.toJSON():
// UTC, exactly three fraction digits, "Z" (2026-03-04T10:05:06.789Z). Plain
// time.Time emits a variable number of digits and the zone offset.
type Time time.Time

const jsTimeLayout = "2006-01-02T15:04:05.000Z"

// MarshalJSON implements json.Marshaler.
func (t Time) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).UTC().Format(jsTimeLayout) + `"`), nil
}

// UnmarshalJSON accepts any RFC 3339 time, as clients send.
func (t *Time) UnmarshalJSON(b []byte) error {
	var parsed time.Time
	if err := parsed.UnmarshalJSON(b); err != nil {
		return err
	}
	*t = Time(parsed.UTC())
	return nil
}

// String formats t as MarshalJSON does, without quotes.
func (t Time) String() string { return time.Time(t).UTC().Format(jsTimeLayout) }
