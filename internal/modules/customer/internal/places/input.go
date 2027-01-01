package places

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The longest of each, in characters.
const (
	longestLabel, longestLine, longestCity         = 40, 200, 100
	longestPostalCode, longestInstructions         = 20, 300
	longestCountryID                               = 64
	codeRequired, codeInvalid, codeTooLong         = "FIELD_REQUIRED", "FIELD_INVALID", "FIELD_TOO_LONG"
	maxLatitude, maxLongitude              float64 = 90, 180
)

var (
	errHalfPin  = httpx.NewError(http.StatusBadRequest, "INCOMPLETE_LOCATION", "A map location needs both a latitude and a longitude.")
	errNoPin    = httpx.NewError(http.StatusBadRequest, "LOCATION_REQUIRED", "Pick this address on the map so we know exactly where to deliver.")
	errMismatch = httpx.NewError(http.StatusBadRequest, "COUNTRY_MISMATCH", "That map location is not in the country you chose.")
)

// body is what an address may be sent as. Each is read on its own, for the code it is
// refused with. Nothing else sent counts.
type body struct {
	Label                json.RawMessage `json:"label"`
	AddressLine1         json.RawMessage `json:"addressLine1"`
	AddressLine2         json.RawMessage `json:"addressLine2"`
	City                 json.RawMessage `json:"city"`
	PostalCode           json.RawMessage `json:"postalCode"`
	DeliveryInstructions json.RawMessage `json:"deliveryInstructions"`
	CountryID            json.RawMessage `json:"countryId"`
	Latitude             json.RawMessage `json:"latitude"`
	Longitude            json.RawMessage `json:"longitude"`
	IsDefault            json.RawMessage `json:"isDefault"`
	ExpectedUpdatedAt    *httpx.Time     `json:"expectedUpdatedAt"`
}

// written is everything of an address its owner wrote. Two addresses at one point with
// the same of it are the same address; a label or an instruction apart, they are not.
type written struct{ label, line1, line2, city, postalCode, instructions string }

func writtenOn(a sqlc.AddressRowsRow) written {
	return written{a.Label.String, a.AddressLine1, a.AddressLine2.String, a.City, a.PostalCode.String, a.DeliveryInstructions.String}
}

// changes names the fields that differ, never what they say.
func (w written) changes(to written) []string {
	out := []string{}
	for _, f := range []struct{ name, from, to string }{
		{"label", w.label, to.label}, {"addressLine1", w.line1, to.line1}, {"addressLine2", w.line2, to.line2},
		{"city", w.city, to.city}, {"postalCode", w.postalCode, to.postalCode}, {"deliveryInstructions", w.instructions, to.instructions},
	} {
		if f.from != f.to {
			out = append(out, f.name)
		}
	}
	return out
}

// draft is an address as it was sent, checked but for where it is.
type draft struct {
	written
	at geography.EvalPoint
	// country is the one the customer thinks it is in, "" for unsaid. It is only ever
	// compared with the pin's.
	country   string
	isDefault bool
}

func (b body) draft() (d draft, err error) {
	d.isDefault = isTrue(b.IsDefault)
	for _, f := range []struct {
		into     *string
		raw      json.RawMessage
		name     string
		longest  int
		required bool
		lines    bool // may have more than one
	}{
		{&d.line1, b.AddressLine1, "Address line 1", longestLine, true, false},
		{&d.city, b.City, "City", longestCity, true, false},
		{&d.label, b.Label, "Label", longestLabel, false, false},
		{&d.line2, b.AddressLine2, "Address line 2", longestLine, false, false},
		{&d.postalCode, b.PostalCode, "Postal code", longestPostalCode, false, false},
		{&d.instructions, b.DeliveryInstructions, "Delivery instructions", longestInstructions, false, true},
		{&d.country, b.CountryID, "Country", longestCountryID, false, false},
	} {
		if *f.into, err = text(f.raw, f.name, f.longest, f.required, f.lines); err != nil {
			return d, err
		}
	}
	lat, err := coordinate(b.Latitude, maxLatitude, "latitude")
	if err != nil {
		return d, err
	}
	lng, err := coordinate(b.Longitude, maxLongitude, "longitude")
	switch {
	case err != nil:
		return d, err
	case lat == nil && lng == nil:
		return d, errNoPin
	case lat == nil || lng == nil:
		return d, errHalfPin
	}
	d.at = geography.EvalPoint{Latitude: *lat, Longitude: *lng}
	return d, nil
}

func absent(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

func isTrue(raw json.RawMessage) bool { return string(raw) == "true" }

func text(raw json.RawMessage, name string, longest int, required, lines bool) (string, error) {
	refuse := func(code, how string) (string, error) {
		return "", httpx.NewError(http.StatusBadRequest, code, name+" "+how)
	}
	s := ""
	if !absent(raw) {
		if err := json.Unmarshal(raw, &s); err != nil {
			return refuse(codeInvalid, "is not valid.")
		}
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	switch {
	case s == "" && required:
		return refuse(codeRequired, "is required.")
	case utf8.RuneCountInString(s) > longest:
		return refuse(codeTooLong, "is too long.")
	case strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && (!lines || r != '\n') }):
		return refuse(codeInvalid, "has characters that cannot be used.")
	}
	return s, nil
}

func coordinate(raw json.RawMessage, most float64, name string) (*float64, error) {
	if absent(raw) {
		return nil, nil //nolint:nilnil // not sent is not a mistake yet
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || math.Abs(v) > most {
		return nil, httpx.NewError(http.StatusBadRequest, "INVALID_LOCATION", "That "+name+" is not valid.")
	}
	return &v, nil
}
