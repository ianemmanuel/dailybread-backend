// Package geography is Country → City → Zone (Go ADR-0003). It holds what
// the customer session needs (8D, Go ADR-0002 §3.1): the operating cities
// with their geometry, and the pure point/zone rules of @repo/geo; and, since
// geography slice 3, the country reads (C1, C3, P7) and, since slice 4, the
// country writes (C4-C10): Geography is the only writer of Country. Express
// still writes City and Zone. Since slice 5 it also manages marketplace areas
// (MarketplaceArea, GeographyRevision; Go only) and, since slice 6, their
// operational zones (OperationalZone; Go only) and, since slice 7, their
// geographic restrictions (GeographicRestriction; Go only). Since slice 8 it
// is the only evaluator of the geography rules (ADR-0003 §3, §5,
// internal/policy): the admin location check, and the internal routes the
// Express backend calls through its thin client (§6; nothing calls them yet).
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/geo (model and rules),
// internal/store (loading, with Express's 60 s cache and the area writes),
// internal/countries (the country routes), internal/areas (the marketplace
// area routes), internal/osm (the boundary preview) and internal/policy (the
// evaluation rules and their routes).
package geography

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/areas"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/countries"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/geo"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/osm"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/policy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// The model, documented in internal/geo.
type (
	City         = geo.City
	Zone         = geo.Zone
	Point        = geo.Point
	Boundary     = geo.Boundary
	BoundingBox  = geo.BoundingBox
	Capabilities = geo.Capabilities
	Flags        = geo.Flags
)

// NewCity builds a city from its stored columns (geometry as GeoJSON).
func NewCity(id, name, slug, countryID, status string, boundary, boundingBox []byte) City {
	return geo.NewCity(id, name, slug, countryID, status, boundary, boundingBox)
}

// NewZone builds a zone from its stored columns.
func NewZone(id, name, publicName, level, operationalStatus, status string, boundaries []byte) Zone {
	return geo.NewZone(id, name, publicName, level, operationalStatus, status, boundaries)
}

// FindCityForPoint is the first city whose boundary holds p, or nil.
func FindCityForPoint(cities []City, p Point) *City { return geo.FindCityForPoint(cities, p) }

// ResolveAtPoint is what city holds at p: boundary, zone and capabilities.
func ResolveAtPoint(p Point, city City) (Capabilities, error) { return geo.ResolveAtPoint(p, city) }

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
)

// Deps are the other modules Geography reads through.
type Deps struct {
	Merchants     Merchants
	DocumentTypes DocumentTypes
	Finance       Finance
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

// RegistrationEligibility is §5.1 for one country and point at at.
func (m *Module) RegistrationEligibility(ctx context.Context, countryID string, p EvalPoint, at time.Time) (RegistrationResult, error) {
	return m.eval.RegistrationEligibility(ctx, countryID, p, at)
}

// PointPolicy is placement, capability states and destination eligibility
// for each point, in order.
func (m *Module) PointPolicy(ctx context.Context, ps []EvalPoint, at time.Time) ([]PointResult, error) {
	return m.eval.PointPolicy(ctx, ps, at)
}

// DeliveryPolicy judges one destination against each outlet, in order.
func (m *Module) DeliveryPolicy(ctx context.Context, destination EvalPoint, outlets []OutletQuery, at time.Time) ([]DeliveryResult, error) {
	return m.eval.DeliveryPolicy(ctx, destination, outlets, at)
}

// Module is Geography as the app sees it.
type Module struct {
	cities    *store.Cities
	countries *countries.Handlers
	areas     *areas.Handlers
	zones     *areas.ZoneHandlers
	restrict  *areas.RestrictionHandlers
	eval      *policy.Evaluator
	checks    *policy.Handlers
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
	}
	eval := &policy.Evaluator{Store: store.NewPolicy(db)}
	return &Module{
		eval:   eval,
		checks: &policy.Handlers{Eval: eval},
		cities: store.NewCities(db),
		countries: &countries.Handlers{Store: store.NewCountries(db),
			Merchants: d.Merchants, DocumentTypes: d.DocumentTypes, Finance: d.Finance, Outbox: d.Outbox},
		areas:    &areas.Handlers{Store: store.NewAreas(db), OSM: osm.New(d.OSMUserAgent), Outbox: d.Outbox},
		zones:    &areas.ZoneHandlers{Store: store.NewZones(db), Outbox: d.Outbox},
		restrict: &areas.RestrictionHandlers{Store: store.NewRestrictions(db), Outbox: d.Outbox},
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
	m.registerAreaRoutes(r)
	m.registerZoneRoutes(r)
	m.registerRestrictionRoutes(r)
	m.registerPolicyRoutes(r)
	// Any signed-in merchant user, as Express's merchantAuthChain (no state gate).
	r.Merchant.Handle("GET /api/meta/v1/countries", auth.Required, h.Onboarding)
	r.Merchant.Handle("GET /api/meta/v1/countries/{$}", auth.Required, h.Onboarding)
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
	r.Internal.Handle("POST "+p+"/delivery-policy", auth.Required, h.DeliveryPolicy)
}

// OperatingCities is getOperatingCities: every ACTIVE city of a country open
// to customers, with its ACTIVE zones, cached for 60 s as Express caches it.
func (m *Module) OperatingCities(ctx context.Context) ([]City, error) {
	return m.cities.OperatingCities(ctx)
}
