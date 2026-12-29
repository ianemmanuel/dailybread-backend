package merchant

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/availability"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/profiles"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/trading"
)

// What Merchant Management asks the other modules about an outlet (merchant
// PLAN Part 4); internal/app adapts each owner to it. Every question is read on
// the connection it is given.
type (
	Geography       = ports.Geography
	Compliance      = ports.Compliance
	Finance         = ports.Finance
	Catalogue       = ports.Catalogue
	FoodTags        = ports.FoodTags
	FoodTag         = ports.FoodTag
	Storefront      = ports.Storefront
	Point           = ports.Point
	Place           = ports.Place
	PlaceName       = ports.Named
	PlaceCapability = ports.Capability
	CountryRules    = ports.Country
	Clearance       = ports.Clearance
	Document        = ports.Document
	Inspection      = ports.Inspection
	Prerequisites   = ports.Prerequisites
)

// ErrNoCountry is Geography.CountryRules' answer for an unknown country.
var ErrNoCountry = ports.ErrNoCountry

// Sources are the owners of the facts an outlet trades on.
type Sources struct {
	Geography  Geography
	Compliance Compliance
	Finance    Finance
	Catalogue  Catalogue
	FoodTags   FoodTags
	Storefront Storefront
}

// UseSources sets them (they are built after this module). Without one, what
// needs it refuses: nothing is guessed.
func (m *Module) UseSources(s Sources) {
	m.trading.Geography, m.trading.Catalogue = s.Geography, s.Catalogue
	m.readiness.Compliance, m.readiness.Finance = s.Compliance, s.Finance
	m.policies.Geography = s.Geography
	m.sessions.Finance = s.Finance
	m.lifecycle.Storefront = s.Storefront
	m.profile.Tags, m.profiles.Tags, m.views.Tags = s.FoodTags, s.FoodTags, s.FoodTags
}

// ProfileTags is how many merchants of the countries (nil: of every one) have a
// profile, and how many of them chose each cuisine or dietary tag, by its id. Read
// on db.
func (*Module) ProfileTags(ctx context.Context, db DB, countryIDs []string) (profiled int, chosen map[string]int, err error) {
	return profiles.TagCounts(ctx, db, countryIDs)
}

// What other modules ask about outlets (merchant PLAN 4.9).
type (
	// OutletTrading is whether one may operate and takes orders, and why not.
	OutletTrading = trading.Outlet
	// SellableWhere is a market with its country, or a box of coordinates.
	SellableWhere = trading.Where
	SellableBox   = trading.Box
	// OutletProfile is what an outlet presents to customers.
	OutletProfile = profiles.PublicView
	OutletDay     = availability.Day
	// OutletPage is what customers read about one beside its profile.
	OutletPage = trading.Page
)

// OutletPages are what customers read about outlets beside their profiles, by
// outlet id. Read on db.
func (*Module) OutletPages(ctx context.Context, db DB, ids []string) (map[string]OutletPage, error) {
	return trading.Pages(ctx, db, ids)
}

// OutletTrading answers for outlets by id at an instant; one that does not exist
// is absent. Whoever is about to take an order asks this, inside its own
// transaction.
func (m *Module) OutletTrading(ctx context.Context, db DB, ids []string, at time.Time) ([]OutletTrading, error) {
	return m.trading.Outlets(ctx, db, ids, at)
}

// OutletClocks are the time zones of a merchant's outlets, by outlet id: the
// clock its hours, and what its menus do at a time, are read on. An outlet whose
// zone nobody has set is absent.
func (m *Module) OutletClocks(ctx context.Context, db DB, merchantID string, at time.Time) (map[string]string, error) {
	return m.trading.Clocks(ctx, db, merchantID, at)
}

// SellableOutlets are the outlets that may operate there, open or not.
// truncated: the area holds more than one answer weighs.
func (m *Module) SellableOutlets(ctx context.Context, db DB, w SellableWhere, at time.Time) (found []OutletTrading, truncated bool, err error) {
	return m.trading.Sellable(ctx, db, w, at)
}

// OutletProfiles are the effective public profiles of outlets, by outlet id.
func (*Module) OutletProfiles(ctx context.Context, db DB, outlets []OutletTrading) (map[string]OutletProfile, error) {
	of := make(map[string]string, len(outlets))
	for _, o := range outlets {
		of[o.ID] = o.MerchantID
	}
	all, err := profiles.EffectiveOf(ctx, db, of)
	if err != nil {
		return nil, err
	}
	out := make(map[string]OutletProfile, len(all))
	for id, e := range all {
		out[id] = profiles.Public(e)
	}
	return out, nil
}
