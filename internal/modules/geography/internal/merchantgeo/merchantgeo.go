// Package merchantgeo is the merchant's read-only window onto the geography
// (Go ADR-0003 §5.1, §10; geography slice 9), replacing the Express routes
// P3-P5:
//
//	GET /api/merchant/v1/geography/cities                        the ACTIVE cities of the merchant's country (outlet locality)
//	GET /api/merchant/v1/geography/coverage                      the country's authorized areas, for the map
//	GET /api/merchant/v1/geography/placement?latitude=&longitude= what registering an outlet at a point would meet
//
// The merchant is the one the request acts for (iam.ActingMerchant), never a
// client-supplied id; its country comes from Merchant Management through
// Merchants, which Geography declares. Placement is §5.1, the same rule the
// outlet create path asks for through the internal route, so the preview and
// the create agree. Geography answers where; whether the merchant may create
// an outlet at all (account state, documents, approval) stays with Merchant
// Management. Restriction reasons and categories are never sent (decision
// 16), and nothing of another country is: an area across the border is
// simply "outside".
package merchantgeo

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Merchants is what these routes read from Merchant Management.
type Merchants interface {
	// MerchantCountry is the merchant's registration country;
	// database.ErrNotFound when it has no account.
	MerchantCountry(ctx context.Context, merchantID string) (string, error)
}

// Handlers serves the routes.
type Handlers struct {
	Store     *store.MerchantGeo
	Eval      *policy.Evaluator
	Merchants Merchants
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

// errNoAccount is Express's answer for a merchant user with no account yet.
var errNoAccount = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Merchant account not found")

// errCoordinates is Express P5's refusal, kept for the merchant app.
func errCoordinates(msg string) error {
	return httpx.NewError(http.StatusBadRequest, "INVALID_COORDINATES", msg)
}

func (h *Handlers) country(r *http.Request) (string, error) {
	acting, err := iam.ActingMerchant(r)
	if err != nil {
		return "", err
	}
	id, err := h.Merchants.MerchantCountry(r.Context(), acting.MerchantID)
	if errors.Is(err, database.ErrNotFound) {
		return "", errNoAccount
	}
	return id, err
}

// cityJSON is one ACTIVE city of the merchant's country (the outlet address
// locality): id and name. The legacy city code was dropped in slice 12.
type cityJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Cities serves GET …/geography/cities.
func (h *Handlers) Cities(w http.ResponseWriter, r *http.Request) error {
	countryID, err := h.country(r)
	if err != nil {
		return err
	}
	cs, err := h.Store.Cities(r.Context(), countryID)
	if err != nil {
		return err
	}
	out := make([]cityJSON, len(cs))
	for i, c := range cs {
		out[i] = cityJSON{ID: c.ID, Name: c.Name}
	}
	return httpx.Success(w, http.StatusOK, "Cities fetched", out)
}

type areaJSON struct {
	ID                        string          `json:"id"`
	PublicName                string          `json:"publicName"`
	Boundaries                json.RawMessage `json:"boundaries"`
	OutletRegistrationEnabled bool            `json:"outletRegistrationEnabled"`
}

// Coverage serves GET …/geography/coverage: the merchant's country's
// authorized, non-retired areas with their boundaries and whether outlets may
// register there. No zones and no restrictions: the placement preview is the
// answer for a point.
func (h *Handlers) Coverage(w http.ResponseWriter, r *http.Request) error {
	countryID, err := h.country(r)
	if err != nil {
		return err
	}
	as, err := h.Store.CoverageAreas(r.Context(), countryID)
	if err != nil {
		return err
	}
	out := make([]areaJSON, len(as))
	for i, a := range as {
		out[i] = areaJSON{ID: a.ID, PublicName: a.PublicName, Boundaries: a.Boundaries,
			OutletRegistrationEnabled: a.OutletRegistrationEnabled}
	}
	return httpx.Success(w, http.StatusOK, "Coverage fetched", struct {
		Areas []areaJSON `json:"areas"`
	}{out})
}

type placementAreaJSON struct {
	ID         string `json:"id"`
	PublicName string `json:"publicName"`
}

// PlacementResult is the preview: §5.1's decision for the merchant's country
// at the point, and the area of that country holding it (null otherwise).
type PlacementResult struct {
	Allowed bool                `json:"allowed"`
	Reasons []policy.ReasonCode `json:"reasons"`
	Area    *placementAreaJSON  `json:"area"`
}

// Placement serves GET …/geography/placement?latitude=&longitude=.
func (h *Handlers) Placement(w http.ResponseWriter, r *http.Request) error {
	p, err := pointQuery(r)
	if err != nil {
		return err
	}
	countryID, err := h.country(r)
	if err != nil {
		return err
	}
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	res, err := h.Eval.RegistrationEligibility(r.Context(), countryID, p, now.UTC().Truncate(time.Millisecond))
	if err != nil {
		return err
	}
	out := PlacementResult{Allowed: res.Allowed, Reasons: res.Reasons}
	if res.Placement.MarketplaceAreaID != "" && res.Placement.CountryID == countryID {
		out.Area = &placementAreaJSON{ID: res.Placement.MarketplaceAreaID, PublicName: res.Placement.AreaPublicName}
	}
	return httpx.Success(w, http.StatusOK, "Placement resolved", out)
}

// pointQuery reads ?latitude=&longitude= with Express P5's codes.
func pointQuery(r *http.Request) (policy.Point, error) {
	q := r.URL.Query()
	lat, latErr := strconv.ParseFloat(q.Get("latitude"), 64)
	if latErr != nil || math.IsNaN(lat) || lat < -90 || lat > 90 {
		return policy.Point{}, errCoordinates("latitude must be between -90 and 90")
	}
	lng, lngErr := strconv.ParseFloat(q.Get("longitude"), 64)
	if lngErr != nil || math.IsNaN(lng) || lng < -180 || lng > 180 {
		return policy.Point{}, errCoordinates("longitude must be between -180 and 180")
	}
	return policy.Point{Latitude: lat, Longitude: lng}, nil
}
