// Package ports is what Merchant Management asks of the modules that own the
// other facts an outlet trades on (merchant PLAN Part 4): Geography where it
// sits, Compliance its clearance, Finance the merchant's prerequisites, Meals
// what it sells. internal/app answers each with its owner. Every question is
// read on the caller's connection: who holds one never waits for another.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
)

// Point is an outlet's own location.
type Point struct{ Latitude, Longitude float64 }

// Named is a place by its public name.
type Named struct {
	ID         string `json:"id"`
	PublicName string `json:"publicName"`
}

// Capability is what Geography permits at a point; Reasons are its codes, in
// its order, empty exactly when Allowed.
type Capability struct {
	Allowed bool
	Reasons []string
}

// Place is where a point sits and what is permitted there. Area is nil outside
// every authorized marketplace area, Zone nil unless an ACTIVE one covers it.
type Place struct {
	Area      *Named
	AreaSlug  string
	CountryID string
	// Timezone is the area's clock; "" outside every area.
	Timezone                                   string
	Zone                                       *Named
	Ordering, MealPlans                        Capability
	PlatformDelivery, MerchantDelivery, Pickup bool
}

// Country is what a country decides for its outlets.
type Country struct {
	// Timezone is the clock of an outlet no marketplace area covers.
	Timezone string
	// InspectionPolicy is NONE, MEAL_PLAN_ONLY or ALL.
	InspectionPolicy string
}

// Geography answers for points, in order, and for countries.
type Geography interface {
	PlacesAt(ctx context.Context, db store.DB, points []Point, at time.Time) ([]Place, error)
	CountryRules(ctx context.Context, db store.DB, countryID string) (Country, error)
	// CityInCountry reports whether a live city is in the country.
	CityInCountry(ctx context.Context, db store.DB, cityID, countryID string) (bool, error)
}

// Document is one that decides an outlet's clearance, and where it stands.
type Document struct {
	DocumentTypeID string `json:"documentTypeId"`
	Name           string `json:"name"`
	Status         string `json:"status"`
}

// Inspection is an outlet's premises inspection. Blocker says why a missing
// one is missing; nil when it is valid or the country asks for none.
type Inspection struct {
	Valid      bool
	Status     *string
	ValidUntil *time.Time
	Blocker    *string
}

// Clearance is Compliance's live verdict on an outlet, never the stored one.
type Clearance struct {
	Cleared    bool
	Documents  []Document
	Inspection Inspection
}

// Compliance answers for one outlet. An error is never clearance.
type Compliance interface {
	Clearance(ctx context.Context, db store.DB, outletID string, at time.Time) (Clearance, error)
}

// Prerequisites is Finance's confirmation of a merchant's financial onboarding.
// AccountState is its current payout account's (NONE without one). A held or
// ineligible payout is a separate decision and is not in here.
type Prerequisites struct {
	Met          bool
	AccountState string
}

// Finance answers for merchants, by id; every one asked about is present.
type Finance interface {
	Prerequisites(ctx context.Context, db store.DB, merchantIDs []string) (map[string]Prerequisites, error)
}

// Catalogue counts the listings a customer could be shown at each outlet, by
// id; one with none is absent. A dish sold out for today still counts.
type Catalogue interface {
	SellableListings(ctx context.Context, db store.DB, outletIDs []string) (map[string]int, error)
	// Cuisines are the ids of the cuisines of the dishes each outlet lists.
	Cuisines(ctx context.Context, db store.DB, outletIDs []string) (map[string][]string, error)
}

// FoodTag is a cuisine or a dietary tag of the platform's lists.
type FoodTag struct {
	ID, Slug, Name string
	Description    *string
}

// FoodTags answers about the platform's cuisines and dietary tags (Catalogue owns
// them).
type FoodTags interface {
	// TagsOffered are what the country offers its merchants of each list, by name.
	TagsOffered(ctx context.Context, db store.DB, countryID string) (cuisines, dietary []FoodTag, err error)
	// TagsByID are entries of either list, by name, withdrawn ones too.
	TagsByID(ctx context.Context, db store.DB, ids []string) ([]FoodTag, error)
}

// Storefront is told when a merchant, or one of its outlets, may be shown to
// customers or may no longer be.
type Storefront interface {
	PurgeStorefront(ctx context.Context, tx store.DB, merchantID string) error
}

// ErrNoCountry is CountryRules' answer for a country that does not exist.
var ErrNoCountry = errors.New("no such country")
