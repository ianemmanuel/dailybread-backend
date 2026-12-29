// Package core is what the units of Catalogue share: what they need from other
// modules, the one authoring transaction, an item as it is loaded and shown, and
// what a shared change does (impact).
package core

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Member is the merchant's person making a request, as Merchant Management's
// policy admitted them.
type Member struct {
	UserID, MerchantID string
	// AllOutlets, or only Outlets.
	AllOutlets bool
	Outlets    []string
	// What they may do; the routes' policies decide, this only tells the client.
	Author, SoldOut bool
}

// Covers reports whether the member may see and act at an outlet.
func (m Member) Covers(outletID string) bool {
	return m.AllOutlets || slices.Contains(m.Outlets, outletID)
}

// Outlet is one of a merchant's outlets.
type Outlet struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Status  string `json:"status"`
	// Timezone is the clock what is timed here is read on; null: nobody has set it.
	Timezone *string `json:"timezone"`
}

// Decommissioned is the status of an outlet that is closed for good.
const Decommissioned = "DECOMMISSIONED"

// Merchants answers about merchants (Merchant Management).
type Merchants interface {
	Member(r *http.Request) Member
	Outlets(ctx context.Context, db store.DB, merchantID string) ([]Outlet, error)
	// Clocks are the time zones of the merchant's outlets, by outlet id; one that
	// has none is absent.
	Clocks(ctx context.Context, db store.DB, merchantID string, at time.Time) (map[string]string, error)
	Country(ctx context.Context, merchantID string) (string, error)
	// Active is whether the merchant may trade: its scheduled changes happen.
	Active(ctx context.Context, db store.DB, merchantID string) (bool, error)
	// Trading is whether customers can be offered the outlet, and order from it now.
	Trading(ctx context.Context, db store.DB, outletID string, at time.Time) (trading, open bool, err error)
	// ProfileTags is how many merchants of the countries have a profile, and how many
	// of them chose each cuisine or dietary tag, by its id; nil: every country.
	ProfileTags(ctx context.Context, db store.DB, countryIDs []string) (profiles int, chosen map[string]int, err error)
	// UserNames names the merchant's people; an unknown one is absent.
	UserNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
}

// Currency is how a country writes money.
type Currency struct {
	Code            string `json:"code"`
	Symbol          string `json:"symbol"`
	MinorUnitDigits int    `json:"minorUnitDigits"`
}

// Country is what Catalogue reads of a country. Its Currency has no Code while
// none is configured.
type Country struct {
	ID, Name string
	Currency Currency
}

// ErrNoCountry: no such country.
var ErrNoCountry = errors.New("catalogue: no such country")

// Geography answers about countries and markets.
type Geography interface {
	// Country is a country's name and currency; ErrNoCountry when there is none.
	Country(ctx context.Context, db store.DB, id string) (Country, error)
	// CustomerCountries are the countries customers can order in now.
	CustomerCountries(ctx context.Context, db store.DB) ([]string, error)
	// CountryNames names countries, by id.
	CountryNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
	// OutletsInMarkets are the outlets of a country placed in any of the areas now.
	OutletsInMarkets(ctx context.Context, db store.DB, countryID string, areaIDs []string) ([]string, error)
}

// AdminRef is an admin, by name.
type AdminRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Admins answers about admins (IAM).
type Admins interface {
	// CountryModerators are the country's own admins who may moderate its catalogue.
	CountryModerators(ctx context.Context, db store.DB, countryID string) ([]AdminRef, error)
	Names(ctx context.Context, ids []string) (map[string]string, error)
}

// Reasons is the one rule of what an admin may give for an action (the reasons
// module).
type Reasons interface {
	Resolve(ctx context.Context, db reasons.DB, c reasons.Choice) (reasons.Reason, error)
}

// Env is what every handler of the module works with.
type Env struct {
	Store     *store.Store
	Merchants Merchants
	Geography Geography
	Admins    Admins
	Reasons   Reasons
	Images    *images.Service
	Clock     func() time.Time
}

// Now is the time of a write, to the millisecond the columns keep.
func (e *Env) Now() time.Time {
	if e.Clock != nil {
		return e.Clock().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// Refusals more than one unit gives.
var (
	ErrItemNotFound    = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Menu item not found")
	ErrGroupNotFound   = httpx.NewError(http.StatusNotFound, "GROUP_NOT_FOUND", "That group doesn't exist")
	ErrChoiceNotFound  = httpx.NewError(http.StatusNotFound, "OPTION_NOT_FOUND", "That choice doesn't exist")
	ErrAddOnNotFound   = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "That add-on doesn't exist")
	ErrOutletNotFound  = httpx.NewError(http.StatusNotFound, "OUTLET_NOT_FOUND", "That outlet doesn't exist")
	ErrSectionNotFound = httpx.NewError(http.StatusNotFound, "SECTION_NOT_FOUND", "That section doesn't exist")
	ErrChanged         = httpx.NewError(http.StatusConflict, "CATALOGUE_CHANGED", "This changed since you opened it. Reload and make your change again.")
	ErrNoVersion       = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "expectedUpdatedAt is required: the version you were looking at.")
)

// Same refuses a write on another version than the one the person saw.
func Same(expected *httpx.Time, current time.Time) error {
	if expected == nil {
		return ErrNoVersion
	}
	if !time.Time(*expected).Equal(current) {
		return ErrChanged
	}
	return nil
}
