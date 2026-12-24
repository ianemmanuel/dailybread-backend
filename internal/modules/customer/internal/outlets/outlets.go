// Package outlets tells the Express backend's customer pages (discovery,
// storefront, meals, cart) which outlets a customer may be offered, and whether
// each takes orders now. Merchant Management decides both; this module asks.
//
// It is an internal route for as long as those pages are Express's and goes when
// customer browsing moves to Go (merchant PLAN 4.9; the one recorded exception
// to "no internal HTTP", Go ADR-0003 §13). It is not a merchant route: nothing
// may ask Merchant Management anything else this way.
package outlets

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// MaxIDs bounds one question about named outlets.
const MaxIDs = 200

// Box is a rectangle of coordinates.
type Box struct {
	MinLatitude  float64 `json:"minLatitude"`
	MaxLatitude  float64 `json:"maxLatitude"`
	MinLongitude float64 `json:"minLongitude"`
	MaxLongitude float64 `json:"maxLongitude"`
}

// MarketRef names a market and its country.
type MarketRef struct {
	ID        string `json:"id"`
	CountryID string `json:"countryId"`
}

// Query asks for outlets by id, in a market, or in a box: exactly one.
type Query struct {
	OutletIDs []string   `json:"outletIds"`
	Market    *MarketRef `json:"market"`
	Box       *Box       `json:"box"`
	// Hours also asks for each outlet's weekly hours.
	Hours bool       `json:"hours"`
	At    *time.Time `json:"at"`
}

// Validate is httpx.Valid.
func (q *Query) Validate() []httpx.FieldError {
	n := 0
	if q.OutletIDs != nil {
		n++
	}
	if q.Market != nil {
		n++
	}
	if q.Box != nil {
		n++
	}
	if n != 1 {
		return []httpx.FieldError{{Field: "outletIds", Message: "send exactly one of outletIds, market and box"}}
	}
	if len(q.OutletIDs) > MaxIDs {
		return []httpx.FieldError{{Field: "outletIds", Message: "at most 200"}}
	}
	if q.Market != nil && (q.Market.ID == "" || q.Market.CountryID == "") {
		return []httpx.FieldError{{Field: "market", Message: "needs an id and a countryId"}}
	}
	if b := q.Box; b != nil && (b.MinLatitude > b.MaxLatitude || b.MinLongitude > b.MaxLongitude) {
		return []httpx.FieldError{{Field: "box", Message: "each minimum must not exceed its maximum"}}
	}
	return nil
}

// Market is where an outlet trades.
type Market struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Timezone  string `json:"timezone"`
	CountryID string `json:"countryId"`
}

// Profile is what the outlet presents to customers.
type Profile struct {
	DisplayName *string  `json:"displayName"`
	Tagline     *string  `json:"tagline"`
	Description *string  `json:"description"`
	PublicEmail *string  `json:"publicEmail"`
	PublicPhone *string  `json:"publicPhone"`
	LogoKey     *string  `json:"logoStorageKey"`
	CoverKey    *string  `json:"coverStorageKey"`
	CategoryIDs []string `json:"businessCategoryIds"`
	CuisineIDs  []string `json:"cuisineIds"`
}

// Day is one day of the weekly hours.
type Day struct {
	DayOfWeek string `json:"dayOfWeek"`
	OpenTime  string `json:"openTime"`
	CloseTime string `json:"closeTime"`
	IsClosed  bool   `json:"isClosed"`
}

// Outlet is one a customer may be offered.
type Outlet struct {
	ID         string `json:"id"`
	MerchantID string `json:"merchantId"`
	Market     Market `json:"market"`
	// AcceptingOrders: it is open. An outlet that may not operate is not here.
	AcceptingOrders bool        `json:"acceptingOrders"`
	OpensAt         *httpx.Time `json:"opensAt"`
	ClosesAt        *httpx.Time `json:"closesAt"`
	Profile         Profile     `json:"profile"`
	Hours           []Day       `json:"hours,omitempty"`
}

// Merchants is Merchant Management, as this module needs it (internal/app
// adapts it). Outlets that may not operate are left out; truncated says a
// market or a box held more than one answer carries.
type Merchants interface {
	CustomerOutlets(ctx context.Context, q Query, at time.Time) (found []Outlet, truncated bool, err error)
}

// Handlers serve the route.
type Handlers struct {
	Merchants Merchants
	Now       func() time.Time
}

var errUnavailable = httpx.NewError(http.StatusServiceUnavailable, "OUTLETS_UNAVAILABLE", "Outlet availability can't be checked right now")

// Trading: POST /internal/v1/customer/outlets/trading
func (h *Handlers) Trading(w http.ResponseWriter, r *http.Request) error {
	var q Query
	if err := httpx.DecodeValid(w, r, &q); err != nil {
		return err
	}
	at := time.Now().UTC()
	if h.Now != nil {
		at = h.Now().UTC()
	}
	if q.At != nil {
		at = q.At.UTC()
	}
	if h.Merchants == nil {
		return errUnavailable
	}
	found, truncated, err := h.Merchants.CustomerOutlets(r.Context(), q, at)
	if err != nil {
		logger.FromContext(r.Context()).Error("customer outlets unavailable", slog.Any("err", err))
		return errUnavailable
	}
	if found == nil {
		found = []Outlet{}
	}
	return httpx.Success(w, http.StatusOK, "Outlets", map[string]any{"outlets": found, "truncated": truncated})
}
