// Package geography is Country → City → Zone (Go ADR-0003). Since slice 3 it
// serves the country reads (C1, C3, P7)
// and, since slice 4, the country writes (C4-C10): Geography is the only writer of Country. Since
// slice 11 it is the only writer of City too, a locality (internal/cities); Express
// still writes Zone. Since slice 5 it also manages marketplace areas
// (MarketplaceArea, GeographyRevision; Go only) and, since slice 6, their
// operational zones (OperationalZone; Go only) and, since slice 7, their
// geographic restrictions (GeographicRestriction; Go only). Since slice 8 it
// is the only evaluator of the geography rules (ADR-0003 §3, §5,
// internal/policy): the admin location check, and the internal routes the
// Express backend calls through its thin client (§6). Since slice 9 it serves
// the merchant's geography (cities, coverage, placement; internal/merchantgeo)
// and reports the outlets an area change leaves outside (decision 7: an event
// and a derived admin list), reading outlet points from Merchant Management
// through an interface it declares; it never reads or writes Outlet. Since
// slice 10 it serves the customer's markets and point resolution
// (internal/customergeo: /geo/markets, /geo/markets/{slug}, /geo/locate, and
// the internal list of markets for Express's hero promotions), and the listed
// markets Customer Management keys a customer's markets (ConsumerMarket) by. The City boundary test is gone: a
// customer's market is the MarketplaceArea Geography places a pin in.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/geo (localeCompare),
// internal/store (the reads and the area writes),
// internal/countries (the country routes), internal/areas (the marketplace
// area routes), internal/osm (the boundary preview) and internal/policy (the
// evaluation rules and their routes), internal/merchantgeo (the merchant
// routes) and internal/customergeo (the customer routes).
package geography

import (
	"context"
	"errors"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/areas"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/cities"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/countries"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/customergeo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/merchantgeo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/osm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// LocaleCompare is JavaScript's String.prototype.localeCompare (ICU, en-US)
// for ASCII; other characters compare by code point.
func LocaleCompare(a, b string) int { return geo.LocaleCompare(a, b) }

// What the country routes read from the modules that own the data: Merchant
// Management (merchant accounts and types), Compliance (document types) and
// Finance (payment methods and its TEMPORARY readiness copy). Geography
// declares them; internal/app wires the owners.
type (
	Merchants     = countries.Merchants
	DocumentTypes = countries.DocumentTypes
	Finance       = countries.Finance
	// Allergens is Catalogue: whether a country's allergen list stands approved.
	Allergens = countries.Allergens
)

// What slice 9 reads from Merchant Management, which owns merchants and
// outlets: a merchant's registration country (the merchant geography routes)
// and outlet points (the outlets left outside, decision 7). Geography
// declares them; the Merchant module implements them; internal/app wires it.
type (
	MerchantCountries = merchantgeo.Merchants
	OutletLocations   = areas.OutletLocations
)

// What slice 11 reads for a city: Merchant Management's outlet counts and
// Compliance's document type count. Geography shows them beside a city and
// never reads "Outlet" or "DocumentTypeConfig".
type (
	CityOutlets       = cities.Outlets
	CityDocumentTypes = cities.DocumentTypes
)

// Deps are the other modules Geography reads through.
type Deps struct {
	Merchants     Merchants
	DocumentTypes DocumentTypes
	Finance       Finance
	// MerchantCountries and OutletLocations are Merchant Management (slice 9).
	// A nil OutletLocations turns the left-outside detection off (tests).
	MerchantCountries MerchantCountries
	OutletLocations   OutletLocations
	// CityOutlets (Merchant Management) and CityDocumentTypes (Compliance)
	// are the counts the city routes show (slice 11).
	CityOutlets       CityOutlets
	CityDocumentTypes CityDocumentTypes
	// Outbox carries geography.country.changed and
	// geography.marketplace_area.changed (ADR-0003 §9); Geography registers an
	// acknowledging handler for each. nil: enqueued only (tests).
	Outbox *outbox.Outbox
	// OSMUserAgent identifies the boundary preview to Nominatim (its usage
	// policy requires one).
	OSMUserAgent string
}

// TopicCountryChanged is the country event (ADR-0003 §9): activated,
// deactivated, readiness_changed.
const TopicCountryChanged = countries.TopicCountryChanged

// CountryChanged is its payload.
type CountryChanged = countries.CountryChanged

// TopicAreaChanged is the marketplace area event (ADR-0003 §9): authorized,
// boundary_changed, policy_changed, retired.
const TopicAreaChanged = areas.TopicAreaChanged

// AreaChanged is its payload.
type AreaChanged = areas.AreaChanged

// TopicZoneChanged is the operational zone event (ADR-0003 §9): activated,
// deactivated, capabilities_changed, boundary_changed, retired.
const TopicZoneChanged = areas.TopicZoneChanged

// ZoneChanged is its payload.
type ZoneChanged = areas.ZoneChanged

// TopicOutletsLeftOutside is the left-outside event (ADR-0003 §9, decision
// 7): the outlets an area's boundary change or retirement left outside every
// authorized area, enqueued in that write's transaction only when there are
// some.
const TopicOutletsLeftOutside = areas.TopicOutletsLeftOutside

// OutletsLeftOutside is its payload.
type OutletsLeftOutside = areas.OutletsLeftOutside

// TopicRestrictionChanged is the geographic restriction event (ADR-0003 §9):
// created, modified, lifted.
const TopicRestrictionChanged = areas.TopicRestrictionChanged

// RestrictionChanged is its payload.
type RestrictionChanged = areas.RestrictionChanged

// The evaluation contract (ADR-0003 §5, §8; slice 8), documented in
// internal/policy. Names refine §8's: point policy is LocateMany +
// CapabilitiesAt + destination eligibility in one answer.
type (
	EvalPoint          = policy.Point
	Placement          = policy.Placement
	ReasonCode         = policy.ReasonCode
	Decision           = policy.Decision
	Capability         = policy.Capability
	CapabilityState    = policy.CapabilityState
	PointResult        = policy.PointResult
	RegistrationResult = policy.RegistrationResult
	OutletQuery        = policy.OutletQuery
	DeliveryResult     = policy.DeliveryResult
)

// Tx is a caller's transaction, DB its connection of either kind.
type (
	Tx = store.PgTx
	DB = store.DB
)

// CountryFacts are the facts of a country other modules' rules depend on.
type CountryFacts = store.CountryFacts

// ErrNoCountry: no such country.
var ErrNoCountry = store.ErrNoCountry

// The facts other modules ask for by id, each read on the caller's connection.

// Country is one country's facts; ErrNoCountry when there is none.
func (*Module) Country(ctx context.Context, db DB, id string) (CountryFacts, error) {
	return store.CountryFactsOf(ctx, db, id)
}

// CountryIDBySlug resolves a slug; ErrNoCountry when there is none.
func (*Module) CountryIDBySlug(ctx context.Context, db DB, slug string) (string, error) {
	return store.CountryIDBySlug(ctx, db, slug)
}

// CountryNames names countries; an unknown one is absent.
func (*Module) CountryNames(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	return store.CountryNames(ctx, db, ids)
}

// CustomerCountries are the countries customers can order in: active, and ready
// for customers.
func (*Module) CustomerCountries(ctx context.Context, db DB) ([]string, error) {
	return store.CustomerCountries(ctx, db)
}

// CityNames names cities; an unknown one is absent.
func (*Module) CityNames(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	return store.CityNames(ctx, db, ids)
}

// CityInCountry reports whether the city is one of the country's.
func (*Module) CityInCountry(ctx context.Context, db DB, cityID, countryID string) (bool, error) {
	return store.CityInCountry(ctx, db, cityID, countryID)
}

// The capabilities' keys in a PointResult.
const (
	CapabilityOrdering         = policy.Ordering
	CapabilityPlatformDelivery = policy.PlatformDelivery
	CapabilityMerchantDelivery = policy.MerchantDelivery
	CapabilityPickup           = policy.Pickup
	CapabilityMealPlans        = policy.MealPlans
)

// RegistrationEligibility is §5.1 for one country and point at at.
func (m *Module) RegistrationEligibility(ctx context.Context, countryID string, p EvalPoint, at time.Time) (RegistrationResult, error) {
	return m.eval.RegistrationEligibility(ctx, countryID, p, at)
}

// RegistrationEligibilityIn is RegistrationEligibility read on the caller's
// connection: one that holds a transaction must not wait for a second.
func (*Module) RegistrationEligibilityIn(ctx context.Context, db DB, countryID string, p EvalPoint, at time.Time) (RegistrationResult, error) {
	return (&policy.Evaluator{Store: store.NewPolicy(db)}).RegistrationEligibility(ctx, countryID, p, at)
}

// OpenForMerchantOnboarding is §3's country gate on its own: whether the
// country takes new merchants now. An unknown country does not.
func (m *Module) OpenForMerchantOnboarding(ctx context.Context, countryID string) (bool, error) {
	return m.eval.Store.TakesMerchants(ctx, countryID)
}

// PointPolicy is placement, capability states and destination eligibility
// for each point, in order.
func (m *Module) PointPolicy(ctx context.Context, ps []EvalPoint, at time.Time) ([]PointResult, error) {
	return m.eval.PointPolicy(ctx, ps, at)
}

// PointPolicyIn is PointPolicy read on the caller's transaction, for one that
// holds locks: it must not wait for a second connection.
func (*Module) PointPolicyIn(ctx context.Context, tx DB, ps []EvalPoint, at time.Time) ([]PointResult, error) {
	return (&policy.Evaluator{Store: store.NewPolicy(tx)}).PointPolicy(ctx, ps, at)
}

// DeliveryPolicy judges one destination against each outlet, in order.
func (m *Module) DeliveryPolicy(ctx context.Context, destination EvalPoint, outlets []OutletQuery, at time.Time) ([]DeliveryResult, error) {
	return m.eval.DeliveryPolicy(ctx, destination, outlets, at)
}

// UseAllergens wires Catalogue (it is built with this module's answers). Without
// it no country is opened to customers.
func (m *Module) UseAllergens(a Allergens) { m.countries.Allergens = a }

// DeliveryPolicyIn is DeliveryPolicy read on the caller's connection.
func (*Module) DeliveryPolicyIn(ctx context.Context, db DB, destination EvalPoint, outlets []OutletQuery, at time.Time) ([]DeliveryResult, error) {
	return (&policy.Evaluator{Store: store.NewPolicy(db)}).DeliveryPolicy(ctx, destination, outlets, at)
}

// Market is one that customers browse, as it is named to them.
type Market struct{ ID, Name, Slug, Timezone, CountryID string }

// ErrNoMarket: no market with that name is open to customers.
var ErrNoMarket = errors.New("geography: no such market")

// MarketBySlug is a market customers browse; ErrNoMarket when it is not one of
// them (unknown, retired, or in a country that is not open). Read on db.
func (*Module) MarketBySlug(ctx context.Context, db DB, slug string) (Market, error) {
	m, found, err := store.MarketBySlug(ctx, db, slug)
	if err != nil {
		return Market{}, err
	}
	if !found {
		return Market{}, ErrNoMarket
	}
	return Market{ID: m.ID, Name: m.PublicName, Slug: m.Slug, Timezone: m.Timezone, CountryID: m.Country.ID}, nil
}

// Module is Geography as the app sees it.
type Module struct {
	countries *countries.Handlers
	cities    *cities.Handlers
	areas     *areas.Handlers
	zones     *areas.ZoneHandlers
	restrict  *areas.RestrictionHandlers
	eval      *policy.Evaluator
	checks    *policy.Handlers
	merchants *merchantgeo.Handlers
	customers *customergeo.Handlers
	outside   *areas.OutsideHandlers
	names     *store.Areas
}

// New returns the module over db (a pool, or a transaction in tests). The
// country writes need db to open transactions (a pool or a transaction).
func New(db store.DB, d Deps) *Module {
	if d.Outbox != nil {
		// Until a consumer exists (ADR-0003 §9: an unhandled topic is dead-lettered).
		d.Outbox.Handle(countries.TopicCountryChanged, countries.AcknowledgeCountryChanged)
		d.Outbox.Handle(areas.TopicAreaChanged, areas.AcknowledgeAreaChanged)
		d.Outbox.Handle(areas.TopicZoneChanged, areas.AcknowledgeZoneChanged)
		d.Outbox.Handle(areas.TopicRestrictionChanged, areas.AcknowledgeRestrictionChanged)
		d.Outbox.Handle(areas.TopicOutletsLeftOutside, areas.AcknowledgeOutletsLeftOutside)
	}
	eval := &policy.Evaluator{Store: store.NewPolicy(db)}
	geo := store.NewMerchantGeo(db)
	return &Module{
		eval:      eval,
		checks:    &policy.Handlers{Eval: eval},
		merchants: &merchantgeo.Handlers{Store: geo, Eval: eval, Merchants: d.MerchantCountries},
		customers: &customergeo.Handlers{Store: store.NewMarkets(db), Eval: eval},
		outside:   &areas.OutsideHandlers{Store: geo, Outlets: d.OutletLocations},
		cities:    &cities.Handlers{Store: store.NewCities(db), Outlets: d.CityOutlets, DocumentTypes: d.CityDocumentTypes},
		countries: &countries.Handlers{Store: store.NewCountries(db),
			Merchants: d.Merchants, DocumentTypes: d.DocumentTypes, Finance: d.Finance, Outbox: d.Outbox},
		areas: &areas.Handlers{Store: store.NewAreas(db), OSM: osm.New(d.OSMUserAgent), Outbox: d.Outbox,
			Outlets: d.OutletLocations},
		zones:    &areas.ZoneHandlers{Store: store.NewZones(db), Outbox: d.Outbox},
		restrict: &areas.RestrictionHandlers{Store: store.NewRestrictions(db), Outbox: d.Outbox},
		names:    store.NewAreas(db),
	}
}

// Name implements app.Module.
func (*Module) Name() string { return "geography" }

// RegisterRoutes implements app.Module: the country reads (slice 3) and
// writes (slice 4). The other routes under /countries (cities, merchants,
// insights, merchant types) stay in Express; the gateway sends Go only these.
// A trailing slash is the same route, as in Express.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsGeographyRead)
	h := m.countries
	r.Admin.Handle("GET /api/admin/v1/countries", read, h.List)
	r.Admin.Handle("GET /api/admin/v1/countries/{$}", read, h.List)
	r.Admin.Handle("GET /api/admin/v1/countries/{countryRef}", read, h.Get)
	r.Admin.Handle("GET /api/admin/v1/countries/{countryRef}/{$}", read, h.Get)
	write := iam.Permission(iam.PermSettingsGeographyWrite)
	for action, hf := range map[string]httpx.HandlerFunc{
		"activate":                h.Activate,
		"deactivate":              h.Deactivate,
		"ready-for-merchants":     h.MerchantOnboarding(true),
		"not-ready-for-merchants": h.MerchantOnboarding(false),
		"ready-for-customers":     h.CustomerOperations(true),
		"not-ready-for-customers": h.CustomerOperations(false),
		"inspection-policy":       h.InspectionPolicy,
	} {
		p := "PATCH /api/admin/v1/countries/{countryRef}/" + action
		r.Admin.Handle(p, write, hf)
		r.Admin.Handle(p+"/{$}", write, hf)
	}
	m.registerCityRoutes(r)
	m.registerAreaRoutes(r)
	m.registerZoneRoutes(r)
	m.registerRestrictionRoutes(r)
	m.registerPolicyRoutes(r)
	m.registerMerchantRoutes(r)
	m.registerCustomerRoutes(r)
	// Any signed-in merchant user, as Express's merchantAuthChain (no state gate).
	r.Merchant.Handle("GET /api/meta/v1/countries", auth.Required, h.Onboarding)
	r.Merchant.Handle("GET /api/meta/v1/countries/{$}", auth.Required, h.Onboarding)
}

// registerCityRoutes adds the city routes (slice 11; inside the gateway's
// /api/admin/v1/geography prefix, so no Caddy change). Reads need
// settings:geography:read; every write settings:geography:write, and the
// handlers refuse a MARKET admin's write (decision D1, slice 13).
func (m *Module) registerCityRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsGeographyRead)
	write := iam.Permission(iam.PermSettingsGeographyWrite)
	h := m.cities
	const p = "/api/admin/v1/geography/cities"
	r.Admin.Handle("GET "+p, read, h.List)
	r.Admin.Handle("POST "+p, write, h.Create)
	r.Admin.Handle("GET "+p+"/leaderboard", read, h.Leaderboard)
	r.Admin.Handle("GET "+p+"/{id}", read, h.Get)
	r.Admin.Handle("PATCH "+p+"/{id}", write, h.Update)
	r.Admin.Handle("GET "+p+"/{id}/snapshot", read, h.Snapshot)
	r.Admin.Handle("POST "+p+"/{id}/activate", write, h.Activate)
	r.Admin.Handle("POST "+p+"/{id}/deactivate", write, h.Deactivate)
}

// registerAreaRoutes adds the marketplace area routes (slice 5; the gateway
// sends Go all of /api/admin/v1/geography). Reads need
// settings:geography:read, everything that writes or prepares a write
// (including the OSM preview) settings:geography:write (ADR-0003 §7).
func (m *Module) registerAreaRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsGeographyRead)
	write := iam.Permission(iam.PermSettingsGeographyWrite)
	h := m.areas
	const p = "/api/admin/v1/geography/marketplace-areas"
	r.Admin.Handle("GET "+p, read, h.List)
	r.Admin.Handle("POST "+p, write, h.Create)
	r.Admin.Handle("GET "+p+"/osm-preview", write, h.OSMPreview)
	r.Admin.Handle("GET "+p+"/{id}", read, h.Get)
	r.Admin.Handle("PATCH "+p+"/{id}", write, h.Update)
	r.Admin.Handle("DELETE "+p+"/{id}", write, h.Delete)
	r.Admin.Handle("PUT "+p+"/{id}/boundary", write, h.Boundary)
	r.Admin.Handle("PATCH "+p+"/{id}/policy", write, h.Policy)
	r.Admin.Handle("POST "+p+"/{id}/authorize", write, h.Authorize)
	r.Admin.Handle("POST "+p+"/{id}/retire", write, h.Retire)
	r.Admin.Handle("GET "+p+"/{id}/history", read, h.History)
}

// registerZoneRoutes adds the operational zone routes (slice 6; inside the
// gateway's /api/admin/v1/geography prefix). Reads need settings:zones:read;
// create, edit, boundary, retire and delete settings:zones:write; the
// capability flags, activation and deactivation settings:zones:set_capabilities
// (ADR-0003 §7).
func (m *Module) registerZoneRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsZonesRead)
	write := iam.Permission(iam.PermSettingsZonesWrite)
	launch := iam.Permission(iam.PermSettingsZonesSetCapabilities)
	h := m.zones
	const p = "/api/admin/v1/geography/operational-zones"
	r.Admin.Handle("GET "+p, read, h.ListZones)
	r.Admin.Handle("POST "+p, write, h.CreateZone)
	r.Admin.Handle("GET "+p+"/{id}", read, h.GetZone)
	r.Admin.Handle("PATCH "+p+"/{id}", write, h.UpdateZone)
	r.Admin.Handle("DELETE "+p+"/{id}", write, h.DeleteZone)
	r.Admin.Handle("PUT "+p+"/{id}/boundary", write, h.ZoneBoundary)
	r.Admin.Handle("PATCH "+p+"/{id}/capabilities", launch, h.ZoneCapabilities)
	r.Admin.Handle("POST "+p+"/{id}/activate", launch, h.ActivateZone)
	r.Admin.Handle("POST "+p+"/{id}/deactivate", launch, h.DeactivateZone)
	r.Admin.Handle("POST "+p+"/{id}/retire", write, h.RetireZone)
	r.Admin.Handle("GET "+p+"/{id}/history", read, h.ZoneHistory)
}

// registerRestrictionRoutes adds the geographic restriction routes (slice 7;
// inside the gateway's /api/admin/v1/geography prefix). Reads need
// settings:restrictions:read; create, modify and lift
// settings:restrictions:write (ADR-0003 §7, decision 14). There is no
// delete route: restrictions are never deleted.
func (m *Module) registerRestrictionRoutes(r httpx.Routes) {
	read := iam.Permission(iam.PermSettingsRestrictionsRead)
	write := iam.Permission(iam.PermSettingsRestrictionsWrite)
	h := m.restrict
	const p = "/api/admin/v1/geography/restrictions"
	r.Admin.Handle("GET "+p, read, h.ListRestrictions)
	r.Admin.Handle("POST "+p, write, h.CreateRestriction)
	r.Admin.Handle("GET "+p+"/{id}", read, h.GetRestriction)
	r.Admin.Handle("PATCH "+p+"/{id}", write, h.ModifyRestriction)
	r.Admin.Handle("POST "+p+"/{id}/lift", write, h.LiftRestriction)
	r.Admin.Handle("GET "+p+"/{id}/history", read, h.RestrictionHistory)
}

// registerPolicyRoutes adds the evaluation routes (slice 8). The admin check
// needs settings:geography:read; its zone and restriction sections also need
// settings:zones:read and settings:restrictions:read (checked in the
// handler). The internal routes are the Express backend's (INTERNAL_API_SECRET,
// ADR-0003 §6): Required on the internal group, never routed by the gateway.
func (m *Module) registerPolicyRoutes(r httpx.Routes) {
	h := m.checks
	r.Admin.Handle("GET /api/admin/v1/geography/check", iam.Permission(iam.PermSettingsGeographyRead), h.Check)
	const p = "/internal/v1/geography"
	r.Internal.Handle("POST "+p+"/registration-eligibility", auth.Required, h.RegistrationEligibility)
	r.Internal.Handle("POST "+p+"/point-policy", auth.Required, h.PointPolicy)
	// The outlets left outside every authorized area (decision 7), derived.
	r.Admin.Handle("GET /api/admin/v1/geography/outlets-outside", iam.Permission(iam.PermSettingsGeographyRead),
		m.outside.OutletsOutside)
}

// registerMerchantRoutes adds the merchant's geography (slice 9, replacing
// Express P3-P5): any merchant principal whose login is not banned, as the
// Express routes they replace; the merchant is the acting one.
func (m *Module) registerMerchantRoutes(r httpx.Routes) {
	gate := iam.MerchantNotBanned()
	const p = "/api/merchant/v1/geography"
	r.Merchant.Handle("GET "+p+"/cities", gate, m.merchants.Cities)
	r.Merchant.Handle("GET "+p+"/coverage", gate, m.merchants.Coverage)
	r.Merchant.Handle("GET "+p+"/placement", gate, m.merchants.Placement)
}

// registerCustomerRoutes adds the customer's geography (slice 10, replacing
// Express GET /geo/markets and /geo/cities/:citySlug; /geo/locate replaces
// the geographic half of Express's /discovery/serviceability). Public, as the
// Express routes were: the answer is the same for every visitor. The internal
// read (INTERNAL_API_SECRET) is every listed market, for the customer markets and
// hero promotions Express still keeps.
func (m *Module) registerCustomerRoutes(r httpx.Routes) {
	h := m.customers
	const p = "/api/customer/v1/geo"
	r.Customer.Handle("GET "+p+"/markets", auth.Public, h.Markets)
	r.Customer.Handle("GET "+p+"/markets/{slug}", auth.Public, h.Market)
	r.Customer.Handle("GET "+p+"/locate", auth.Public, h.Locate)
	r.Internal.Handle("POST /internal/v1/geography/markets", auth.Required, h.InternalMarkets)
}

// ListedMarket is one market customers browse (a listed MarketplaceArea:
// authorized, not retired, with a boundary, in a country open to customers),
// by its public name: the identity Customer Management keys a customer's
// chosen markets by (ConsumerMarket).
type ListedMarket = customergeo.ListedMarket

// ListedMarkets is every listed market, read on every call (never cached: a
// market switched off disappears when it is).
func (m *Module) ListedMarkets(ctx context.Context) ([]ListedMarket, error) {
	return m.customers.ListedMarkets(ctx)
}

// ListedMarketsIn is ListedMarkets read on the caller's connection: one that holds a
// transaction must not wait for a second.
func (*Module) ListedMarketsIn(ctx context.Context, db DB) ([]ListedMarket, error) {
	return (&customergeo.Handlers{Store: store.NewMarkets(db)}).ListedMarkets(ctx)
}

// MarketNames answers the admin session's MARKET label (iam.MarketNames):
// each area's operations name, by id. Read-only.
func (m *Module) MarketNames(ctx context.Context, ids []string) (map[string]string, error) {
	return m.names.AreaNames(ctx, ids)
}

// MarketIDs are every area of the countries, drafts and retired ones too: whose
// country a record keyed by an area is in. Read-only.
func (m *Module) MarketIDs(ctx context.Context, countryIDs []string) ([]string, error) {
	return m.names.IDsOfCountries(ctx, countryIDs)
}

var _ iam.MarketNames = (*Module)(nil)
