package policy

// The routes (geography slice 8):
//
//	POST /internal/v1/geography/registration-eligibility   §5.1 for one country and point
//	POST /internal/v1/geography/point-policy               placement, capabilities, destination eligibility (1..200 points)
//	POST /internal/v1/geography/delivery-policy            one destination against 1..200 outlets
//	GET  /api/admin/v1/geography/check                     what applies at a point (the ERP's "Check a location")
//
// The internal routes are the Express backend's only (INTERNAL_API_SECRET,
// never routed by the gateway; Go ADR-0003 §6). Bodies are strict: unknown
// fields are refused. `at` is optional (RFC 3339; default now).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// MaxBatch is the most points (point policy) or outlets (delivery policy)
// one request may carry.
const MaxBatch = 200

// Handlers serves the evaluation routes.
type Handlers struct {
	Eval *Evaluator
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

func (h *Handlers) at(t *time.Time) time.Time {
	if t != nil {
		return t.UTC().Truncate(time.Millisecond)
	}
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// ---- request bodies -----------------------------------------------------------

type pointIn struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (p *pointIn) problems(field string) []httpx.FieldError {
	if p == nil {
		return []httpx.FieldError{{Field: field, Message: "Required"}}
	}
	var out []httpx.FieldError
	if p.Latitude == nil {
		out = append(out, httpx.FieldError{Field: field + ".latitude", Message: "Required"})
	} else if !validCoord(*p.Latitude, 90) {
		out = append(out, httpx.FieldError{Field: field + ".latitude", Message: "Must be a number from -90 to 90"})
	}
	if p.Longitude == nil {
		out = append(out, httpx.FieldError{Field: field + ".longitude", Message: "Required"})
	} else if !validCoord(*p.Longitude, 180) {
		out = append(out, httpx.FieldError{Field: field + ".longitude", Message: "Must be a number from -180 to 180"})
	}
	return out
}

func (p *pointIn) point() Point { return Point{Latitude: *p.Latitude, Longitude: *p.Longitude} }

func validCoord(v, limit float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= -limit && v <= limit
}

// atField is the optional `at`: an RFC 3339 time (default now).
type atField struct {
	At     *string `json:"at"`
	parsed *time.Time
}

func (a *atField) problems() []httpx.FieldError {
	if a.At == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *a.At)
	if err != nil {
		return []httpx.FieldError{{Field: "at", Message: "Must be an RFC 3339 time"}}
	}
	a.parsed = &t
	return nil
}

type registrationBody struct {
	CountryID string   `json:"countryId"`
	Point     *pointIn `json:"point"`
	atField
}

func (b *registrationBody) Validate() []httpx.FieldError {
	var out []httpx.FieldError
	if strings.TrimSpace(b.CountryID) == "" {
		out = append(out, httpx.FieldError{Field: "countryId", Message: "Required"})
	}
	out = append(out, b.Point.problems("point")...)
	return append(out, b.problems()...)
}

type pointPolicyBody struct {
	Points []*pointIn `json:"points"`
	atField
}

func (b *pointPolicyBody) Validate() []httpx.FieldError {
	out := b.problems()
	if len(b.Points) == 0 || len(b.Points) > MaxBatch {
		return append(out, httpx.FieldError{Field: "points", Message: fmt.Sprintf("Send from 1 to %d points", MaxBatch)})
	}
	for i, p := range b.Points {
		out = append(out, p.problems(fmt.Sprintf("points.%d", i))...)
	}
	return out
}

type outletIn struct {
	Ref   *string  `json:"ref"`
	Point *pointIn `json:"point"`
}

type deliveryBody struct {
	Destination *pointIn    `json:"destination"`
	Outlets     []*outletIn `json:"outlets"`
	atField
}

func (b *deliveryBody) Validate() []httpx.FieldError {
	out := append(b.problems(), b.Destination.problems("destination")...)
	if len(b.Outlets) == 0 || len(b.Outlets) > MaxBatch {
		return append(out, httpx.FieldError{Field: "outlets", Message: fmt.Sprintf("Send from 1 to %d outlets", MaxBatch)})
	}
	for i, o := range b.Outlets {
		f := fmt.Sprintf("outlets.%d", i)
		if o == nil {
			out = append(out, httpx.FieldError{Field: f, Message: "Required"})
			continue
		}
		if o.Ref == nil || *o.Ref == "" || len(*o.Ref) > 200 {
			out = append(out, httpx.FieldError{Field: f + ".ref", Message: "Required: 1 to 200 characters"})
		}
		out = append(out, o.Point.problems(f+".point")...)
	}
	return out
}

// DecodeStrict is httpx.DecodeValid that also refuses unknown fields: an
// internal caller that sends a field Go does not read has the contract wrong.
func DecodeStrict(w http.ResponseWriter, r *http.Request, dst httpx.Validator) error {
	var raw json.RawMessage
	if err := httpx.Decode(w, r, &raw); err != nil {
		return err
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var typeErr *json.UnmarshalTypeError
		switch {
		case errors.As(err, &typeErr):
			return httpx.Validation(httpx.FieldError{Field: typeErr.Field, Message: "Invalid type"})
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			name := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return httpx.Validation(httpx.FieldError{Field: name, Message: "Unrecognized key"})
		default:
			return httpx.Validation(httpx.FieldError{Field: "", Message: err.Error()})
		}
	}
	if p := dst.Validate(); len(p) > 0 {
		return httpx.Validation(p...)
	}
	return nil
}

// ---- response shapes --------------------------------------------------------

type placementJSON struct {
	CountryID         *string `json:"countryId"`
	MarketplaceAreaID *string `json:"marketplaceAreaId"`
	AreaPublicName    *string `json:"areaPublicName"`
	AreaSlug          *string `json:"areaSlug"`
	Timezone          *string `json:"timezone"`
	OperationalZoneID *string `json:"operationalZoneId"`
	ZonePublicName    *string `json:"zonePublicName"`
	ZoneState         *string `json:"zoneState"`
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func placementOut(p Placement) placementJSON {
	return placementJSON{CountryID: orNull(p.CountryID), MarketplaceAreaID: orNull(p.MarketplaceAreaID),
		AreaPublicName: orNull(p.AreaPublicName), AreaSlug: orNull(p.AreaSlug), Timezone: orNull(p.Timezone),
		OperationalZoneID: orNull(p.OperationalZoneID), ZonePublicName: orNull(p.ZonePublicName), ZoneState: orNull(p.ZoneState)}
}

type capabilitiesJSON struct {
	Registration     CapabilityState `json:"registration"`
	Ordering         CapabilityState `json:"ordering"`
	PlatformDelivery CapabilityState `json:"platformDelivery"`
	MerchantDelivery CapabilityState `json:"merchantDelivery"`
	Pickup           CapabilityState `json:"pickup"`
	MealPlans        CapabilityState `json:"mealPlans"`
}

func capabilitiesOut(m map[Capability]CapabilityState) capabilitiesJSON {
	return capabilitiesJSON{Registration: m[Registration], Ordering: m[Ordering], PlatformDelivery: m[PlatformDelivery],
		MerchantDelivery: m[MerchantDelivery], Pickup: m[Pickup], MealPlans: m[MealPlans]}
}

// ---- internal routes ---------------------------------------------------------

// RegistrationEligibility answers §5.1. An unknown countryId is a caller
// error (400); the answer is never "allowed" for it.
func (h *Handlers) RegistrationEligibility(w http.ResponseWriter, r *http.Request) error {
	var b registrationBody
	if err := DecodeStrict(w, r, &b); err != nil {
		return err
	}
	res, err := h.Eval.RegistrationEligibility(r.Context(), strings.TrimSpace(b.CountryID), b.Point.point(), h.at(b.parsed))
	if errors.Is(err, ErrUnknownCountry) {
		return httpx.Validation(httpx.FieldError{Field: "countryId", Message: "Unknown country"})
	}
	if err != nil {
		return err
	}
	return httpx.OK(w, struct {
		Allowed   bool          `json:"allowed"`
		Reasons   []ReasonCode  `json:"reasons"`
		Placement placementJSON `json:"placement"`
	}{res.Allowed, res.Reasons, placementOut(res.Placement)})
}

// PointPolicy answers point policy for a batch, in input order.
func (h *Handlers) PointPolicy(w http.ResponseWriter, r *http.Request) error {
	var b pointPolicyBody
	if err := DecodeStrict(w, r, &b); err != nil {
		return err
	}
	ps := make([]Point, len(b.Points))
	for i, p := range b.Points {
		ps[i] = p.point()
	}
	res, err := h.Eval.PointPolicy(r.Context(), ps, h.at(b.parsed))
	if err != nil {
		return err
	}
	type resultJSON struct {
		Placement              placementJSON    `json:"placement"`
		Capabilities           capabilitiesJSON `json:"capabilities"`
		DestinationEligibility *Decision        `json:"destinationEligibility"`
	}
	out := make([]resultJSON, len(res))
	for i, x := range res {
		out[i] = resultJSON{placementOut(x.Placement), capabilitiesOut(x.Capabilities), x.DestinationEligibility}
	}
	return httpx.OK(w, struct {
		Results []resultJSON `json:"results"`
	}{out})
}

// DeliveryPolicy answers one destination against a batch of outlets.
func (h *Handlers) DeliveryPolicy(w http.ResponseWriter, r *http.Request) error {
	var b deliveryBody
	if err := DecodeStrict(w, r, &b); err != nil {
		return err
	}
	outlets := make([]OutletQuery, len(b.Outlets))
	for i, o := range b.Outlets {
		outlets[i] = OutletQuery{Ref: *o.Ref, Point: o.Point.point()}
	}
	res, err := h.Eval.DeliveryPolicy(r.Context(), b.Destination.point(), outlets, h.at(b.parsed))
	if err != nil {
		return err
	}
	return httpx.OK(w, struct {
		Results []DeliveryResult `json:"results"`
	}{res})
}

// ---- admin check query --------------------------------------------------------

// checkQuery parses ?latitude=&longitude=&at= and refuses anything else.
func checkQuery(r *http.Request) (Point, *time.Time, error) {
	q := r.URL.Query()
	var fields []httpx.FieldError
	for k := range q {
		if k != "latitude" && k != "longitude" && k != "at" {
			fields = append(fields, httpx.FieldError{Field: k, Message: "Unrecognized key"})
		}
	}
	coord := func(name string, limit float64) float64 {
		vs := q[name]
		if len(vs) != 1 || vs[0] == "" {
			fields = append(fields, httpx.FieldError{Field: name, Message: "Required"})
			return 0
		}
		v, err := strconv.ParseFloat(vs[0], 64)
		if err != nil || !validCoord(v, limit) {
			fields = append(fields, httpx.FieldError{Field: name, Message: fmt.Sprintf("Must be a number from -%g to %g", limit, limit)})
		}
		return v
	}
	p := Point{Latitude: coord("latitude", 90), Longitude: coord("longitude", 180)}
	var at *time.Time
	if vs, ok := q["at"]; ok {
		var t time.Time
		var err error
		if len(vs) == 1 {
			t, err = time.Parse(time.RFC3339Nano, vs[0])
		}
		if len(vs) != 1 || err != nil {
			fields = append(fields, httpx.FieldError{Field: "at", Message: "Must be an RFC 3339 time"})
		} else {
			at = &t
		}
	}
	if len(fields) > 0 {
		sortFields(fields)
		return Point{}, nil, httpx.Validation(fields...)
	}
	return p, at, nil
}

func sortFields(f []httpx.FieldError) {
	for i := 1; i < len(f); i++ {
		for j := i; j > 0 && f[j].Field < f[j-1].Field; j-- {
			f[j], f[j-1] = f[j-1], f[j]
		}
	}
}
