// Package policy is the geography rules (Go ADR-0003 §3, §5; geography
// slice 8): the one implementation, in Go only. The store reads what lies at
// each point (store.Facts, one statement per evaluation); the functions here
// are pure and decide. Express calls them through the internal routes and
// never re-implements them (decision 12).
//
// Evaluation country (decision D1): only restrictions of the evaluation
// country apply. It is the supplied country for registration, the placement
// area's country for point policy, and the originating outlet's placement
// country for delivery. Without one, no restriction applies.
//
// Known limitation: countries have no geometry, so a destination outside
// every marketplace area cannot be placed in a country. It is judged by the
// outlet's country's restrictions and the outlet area's external switch.
//
// Only restrictions are judged at the instant `at`; areas, zones, flags and
// country gates are judged as they are now. Nothing is cached.
package policy

import (
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
)

// ReasonCode is a stable refusal code (§5). Restriction categories and
// reasons are never returned with one (decision 16).
type ReasonCode string

// The codes, in precedence order (§5: country gate, another area,
// restrictions, lifecycle, configuration, external policy). A decision lists
// its reasons in this order, each at most once.
const (
	CountryNotOpen           ReasonCode = "COUNTRY_NOT_OPEN"
	OtherMarketplaceArea     ReasonCode = "OTHER_MARKETPLACE_AREA"
	LocationRestricted       ReasonCode = "LOCATION_RESTRICTED"
	OutsideMarketplaceArea   ReasonCode = "OUTSIDE_MARKETPLACE_AREA"
	DestinationNotOpen       ReasonCode = "DESTINATION_NOT_OPEN"
	RegistrationClosed       ReasonCode = "REGISTRATION_CLOSED"
	ArrangementNotAvailable  ReasonCode = "ARRANGEMENT_NOT_AVAILABLE"
	ExternalDeliveryDisabled ReasonCode = "EXTERNAL_DELIVERY_DISABLED"
)

// Precedence is every code, strongest first. REGISTRATION_CLOSED and
// ARRANGEMENT_NOT_AVAILABLE share a rank and never meet in one decision.
var Precedence = []ReasonCode{CountryNotOpen, OtherMarketplaceArea, LocationRestricted,
	OutsideMarketplaceArea, DestinationNotOpen, RegistrationClosed, ArrangementNotAvailable, ExternalDeliveryDisabled}

// Decision is an answer: allowed exactly when Reasons is empty.
type Decision struct {
	Allowed bool         `json:"allowed"`
	Reasons []ReasonCode `json:"reasons"`
}

// decide orders and deduplicates the reasons by Precedence.
func decide(reasons ...ReasonCode) Decision {
	out := []ReasonCode{}
	for _, c := range Precedence {
		if slices.Contains(reasons, c) {
			out = append(out, c)
		}
	}
	return Decision{Allowed: len(out) == 0, Reasons: out}
}

// Capability is one of the six independent capabilities (§3).
type Capability string

// The capabilities, in response order.
const (
	Registration     Capability = "registration"
	Ordering         Capability = "ordering"
	PlatformDelivery Capability = "platformDelivery"
	MerchantDelivery Capability = "merchantDelivery"
	Pickup           Capability = "pickup"
	MealPlans        Capability = "mealPlans"
)

// Capabilities lists them in response order.
var Capabilities = []Capability{Registration, Ordering, PlatformDelivery, MerchantDelivery, Pickup, MealPlans}

// CapabilityState is configured, activated and restricted, and what they
// give (§3). Effective is derived, never stored. Reasons says why it is not
// effective, by the same codes and precedence as a Decision (slice 9: a
// caller such as the outlet go-live status shows the reason without
// re-deriving it from the flags); empty exactly when Effective.
type CapabilityState struct {
	Configured bool         `json:"configured"`
	Activated  bool         `json:"activated"`
	Restricted bool         `json:"restricted"`
	Effective  bool         `json:"effective"`
	Reasons    []ReasonCode `json:"reasons"`
}

// countryOpen is §3's country gate: ACTIVE and ready for merchant onboarding
// (registration) or for customer operations (everything else).
func countryOpen(c *store.EvalCountry, forRegistration bool) bool {
	if c == nil || c.Status != "ACTIVE" {
		return false
	}
	if forRegistration {
		return c.ReadyForMerchantOnboarding
	}
	return c.ReadyForCustomerOperations
}

// State is one capability at a point whose evaluation country is f.Country.
//
//	effective = configured AND activated AND country open AND not restricted
//	            (AND ordering effective, for the four after ordering)
//
// Registration lives on the area (activated = the point is in an authorized
// area); the rest on the zone (activated = a zone that is ACTIVE, in an
// authorized area). Meal plans have no restriction flag: blocksOrdering
// removes them, as ordering is their precondition.
func State(f store.Facts, c Capability) CapabilityState {
	s := state(f, c)
	s.Reasons = stateReasons(f, c, s)
	return s
}

// stateReasons is why s (capability c at f) is not effective. Outside every
// authorized area there is no evaluation country and no capability (decision
// 7): OUTSIDE_MARKETPLACE_AREA alone. Otherwise the country gate, then a
// restriction, then configuration or activation; for the four after ordering,
// ordering's own restriction and availability count too (its precondition).
func stateReasons(f store.Facts, c Capability, s CapabilityState) []ReasonCode {
	if f.Area == nil {
		return decide(OutsideMarketplaceArea).Reasons
	}
	if c == Registration {
		var r []ReasonCode
		if !countryOpen(f.Country, true) {
			r = append(r, CountryNotOpen)
		}
		if s.Restricted {
			r = append(r, LocationRestricted)
		}
		if !s.Configured {
			r = append(r, RegistrationClosed)
		}
		return decide(r...).Reasons
	}
	var r []ReasonCode
	if !countryOpen(f.Country, false) {
		r = append(r, CountryNotOpen)
	}
	restricted, avail := s.Restricted, available(s)
	if c != Ordering {
		ord := state(f, Ordering)
		restricted, avail = restricted || ord.Restricted, avail && available(ord)
	}
	if restricted {
		r = append(r, LocationRestricted)
	}
	if !avail {
		r = append(r, ArrangementNotAvailable)
	}
	return decide(r...).Reasons
}

// state is State without its reasons.
func state(f store.Facts, c Capability) CapabilityState {
	if c == Registration {
		s := CapabilityState{
			Configured: f.Area != nil && f.Area.OutletRegistrationEnabled,
			Activated:  f.Area != nil,
			Restricted: f.Blocks.Registration,
		}
		s.Effective = s.Configured && s.Activated && !s.Restricted && countryOpen(f.Country, true)
		return s
	}
	z := f.Zone
	s := CapabilityState{Activated: f.Area != nil && z != nil && z.Active}
	switch c {
	case Ordering:
		s.Configured, s.Restricted = z != nil && z.Ordering, f.Blocks.Ordering
	case PlatformDelivery:
		s.Configured, s.Restricted = z != nil && z.PlatformDelivery, f.Blocks.PlatformDelivery
	case MerchantDelivery:
		s.Configured, s.Restricted = z != nil && z.MerchantDelivery, f.Blocks.MerchantDelivery
	case Pickup:
		s.Configured, s.Restricted = z != nil && z.Pickup, f.Blocks.Pickup
	case MealPlans:
		s.Configured, s.Restricted = z != nil && z.MealPlans, f.Blocks.Ordering
	}
	s.Effective = s.Configured && s.Activated && !s.Restricted && countryOpen(f.Country, false)
	if c != Ordering && s.Effective {
		s.Effective = state(f, Ordering).Effective
	}
	return s
}

// States is every capability at a point.
func States(f store.Facts) map[Capability]CapabilityState {
	out := make(map[Capability]CapabilityState, len(Capabilities))
	for _, c := range Capabilities {
		out[c] = State(f, c)
	}
	return out
}

// RegistrationEligibility is §5.1 for a point whose evaluation country is the
// supplied one (f.Country). The point belongs to its placement area (the
// lowest id on a shared edge); an area of another country is outside.
func RegistrationEligibility(f store.Facts) Decision {
	var r []ReasonCode
	if !countryOpen(f.Country, true) {
		r = append(r, CountryNotOpen)
	}
	if f.Blocks.Registration {
		r = append(r, LocationRestricted)
	}
	switch {
	case f.Area == nil || f.Country == nil || f.Area.CountryID != f.Country.ID:
		r = append(r, OutsideMarketplaceArea)
	case !f.Area.OutletRegistrationEnabled:
		r = append(r, RegistrationClosed)
	}
	return decide(r...)
}

// DestinationEligibility is the geographic half of §5.2 for a point on its
// own (point policy, decision D3): with A the point's own placement area,
// rules 1, 3 and 4 (rule 2 cannot apply; rule 5: no zone = restrictions
// only). It says nothing about any outlet or whether an order could be
// fulfilled. nil outside every authorized area: there is no evaluation
// country, and only delivery policy, given an outlet, can judge that point.
func DestinationEligibility(f store.Facts) *Decision {
	if f.Area == nil {
		return nil
	}
	var r []ReasonCode
	if !countryOpen(f.Country, false) {
		r = append(r, CountryNotOpen)
	}
	if f.Blocks.Ordering {
		r = append(r, LocationRestricted)
	}
	if f.Zone != nil && !takesOrders(f.Zone) {
		r = append(r, DestinationNotOpen)
	}
	d := decide(r...)
	return &d
}

// takesOrders is §5.2 rule 4's test of the destination's zone.
func takesOrders(z *store.PlacedZone) bool { return z.Active && z.Ordering }

// available is a capability configured and activated, whatever restricts it.
func available(s CapabilityState) bool { return s.Configured && s.Activated }

// Delivery is one outlet against one destination (delivery policy).
type Delivery struct {
	Destination      Decision `json:"destination"`
	PlatformDelivery Decision `json:"platformDelivery"`
	MerchantDelivery Decision `json:"merchantDelivery"`
	Pickup           Decision `json:"pickup"`
}

// DeliveryPolicy judges a destination d for an outlet o (§5.2, §5.3). o's
// evaluation country is its placement area's; d's facts must have been read
// with o's country as theirs (store.FactsQuery.CountryFrom). The destination
// decision is §5.2 alone; each delivery arrangement is the outlet's side
// (§5.3 rule 1) plus §5.2 plus the destination's restrictions on that
// arrangement plus the external switch; pickup is the outlet's point only.
// An outlet in no authorized area has no capability (decision 7): every
// decision is OUTSIDE_MARKETPLACE_AREA.
func DeliveryPolicy(o, d store.Facts) Delivery {
	if o.Area == nil {
		out := decide(OutsideMarketplaceArea)
		return Delivery{Destination: out, PlatformDelivery: out, MerchantDelivery: out, Pickup: out}
	}
	var dest []ReasonCode
	if !countryOpen(o.Country, false) {
		dest = append(dest, CountryNotOpen)
	}
	sameArea := d.Area != nil && d.Area.ID == o.Area.ID
	if d.Area != nil && !sameArea {
		dest = append(dest, OtherMarketplaceArea)
	}
	if d.Blocks.Ordering {
		dest = append(dest, LocationRestricted)
	}
	if sameArea && d.Zone != nil && !takesOrders(d.Zone) {
		dest = append(dest, DestinationNotOpen)
	}

	arrangement := func(c Capability, destBlocks, external bool) Decision {
		r := append(outletSide(o, c), dest...)
		if destBlocks {
			r = append(r, LocationRestricted)
		}
		if d.Area == nil && !external {
			r = append(r, ExternalDeliveryDisabled)
		}
		return decide(r...)
	}
	return Delivery{
		Destination:      decide(dest...),
		PlatformDelivery: arrangement(PlatformDelivery, d.Blocks.PlatformDelivery, o.Area.ExternalPlatformDeliveryEnabled),
		MerchantDelivery: arrangement(MerchantDelivery, d.Blocks.MerchantDelivery, o.Area.ExternalMerchantDeliveryEnabled),
		Pickup:           decide(outletSide(o, Pickup)...),
	}
}

// outletSide is §5.3 rule 1: ordering and arrangement c effective at the
// outlet's point, as reasons. A restriction is named before lifecycle or
// configuration (precedence), which ARRANGEMENT_NOT_AVAILABLE covers.
func outletSide(o store.Facts, c Capability) []ReasonCode {
	var r []ReasonCode
	ord, arr := state(o, Ordering), state(o, c)
	if !countryOpen(o.Country, false) {
		r = append(r, CountryNotOpen)
	}
	if ord.Restricted || arr.Restricted {
		r = append(r, LocationRestricted)
	}
	if !available(ord) || !available(arr) {
		r = append(r, ArrangementNotAvailable)
	}
	return r
}
