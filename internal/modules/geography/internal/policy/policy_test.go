package policy

import (
	"reflect"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
)

// Pure tests of the rules (ADR-0003 §3, §5): the facts are built by hand.
// The database tests (facts_test.go) prove the facts are read right.

func openCountry() *store.EvalCountry {
	return &store.EvalCountry{ID: "c1", Status: "ACTIVE", ReadyForMerchantOnboarding: true, ReadyForCustomerOperations: true}
}

func area(id string) *store.PlacedArea {
	return &store.PlacedArea{ID: id, CountryID: "c1", OutletRegistrationEnabled: true,
		ExternalPlatformDeliveryEnabled: true, ExternalMerchantDeliveryEnabled: true}
}

func openZone() *store.PlacedZone {
	return &store.PlacedZone{ID: "z1", Active: true, Ordering: true, PlatformDelivery: true, MerchantDelivery: true, Pickup: true, MealPlans: true}
}

// open is a point where everything is effective.
func open() store.Facts {
	return store.Facts{Area: area("a1"), Zone: openZone(), Country: openCountry()}
}

func reasons(d Decision) []ReasonCode { return d.Reasons }

func want(t *testing.T, name string, got Decision, codes ...ReasonCode) {
	t.Helper()
	if codes == nil {
		codes = []ReasonCode{}
	}
	if !reflect.DeepEqual(got.Reasons, codes) || got.Allowed != (len(codes) == 0) {
		t.Errorf("%s: got %v %v, want %v", name, got.Allowed, got.Reasons, codes)
	}
}

func TestEffectiveCapabilities(t *testing.T) {
	f := open()
	for _, c := range Capabilities {
		if s := State(f, c); !s.Effective || !s.Configured || !s.Activated || s.Restricted {
			t.Errorf("open %s: %+v", c, s)
		}
	}
	// Ordering is a precondition: off, and every fulfilment and meal plans go.
	f.Zone.Ordering = false
	for _, c := range []Capability{Ordering, PlatformDelivery, MerchantDelivery, Pickup, MealPlans} {
		if s := State(f, c); s.Effective {
			t.Errorf("ordering off, %s still effective", c)
		}
	}
	if s := State(f, PlatformDelivery); !s.Configured || !s.Activated {
		t.Errorf("configured/activated must stay what they are: %+v", s)
	}
	if !State(f, Registration).Effective {
		t.Error("registration lives on the area; zone ordering must not touch it")
	}

	// blocksOrdering removes meal plans (they have no flag of their own).
	f = open()
	f.Blocks.Ordering = true
	if s := State(f, MealPlans); !s.Restricted || s.Effective {
		t.Errorf("meal plans under blocksOrdering: %+v", s)
	}
	// A pickup block removes pickup only.
	f = open()
	f.Blocks.Pickup = true
	if State(f, Pickup).Effective || !State(f, PlatformDelivery).Effective {
		t.Error("blocksPickup must remove pickup and nothing else")
	}
	// A draft zone: nothing operating is activated.
	f = open()
	f.Zone.Active = false
	if s := State(f, Ordering); s.Activated || s.Effective {
		t.Errorf("draft zone: %+v", s)
	}
	// No zone (level 0): registration only.
	f = open()
	f.Zone = nil
	if State(f, Ordering).Effective || !State(f, Registration).Effective {
		t.Error("no zone: registration only")
	}
	// Country gates: customer readiness for operations, merchant for registration.
	f = open()
	f.Country.ReadyForCustomerOperations = false
	if State(f, Ordering).Effective || !State(f, Registration).Effective {
		t.Error("customer readiness gates operations only")
	}
	f = open()
	f.Country.Status = "INACTIVE"
	for _, c := range Capabilities {
		if State(f, c).Effective {
			t.Errorf("inactive country, %s effective", c)
		}
	}
	// Outside every area: nothing.
	f = store.Facts{}
	for _, c := range Capabilities {
		if s := State(f, c); s.Effective || s.Activated || s.Configured {
			t.Errorf("no area, %s: %+v", c, s)
		}
	}
}

func TestRegistrationEligibility(t *testing.T) {
	want(t, "open", RegistrationEligibility(open()))
	f := open()
	f.Area.OutletRegistrationEnabled = false
	want(t, "closed", RegistrationEligibility(f), RegistrationClosed)
	f = open()
	f.Area = nil
	want(t, "outside", RegistrationEligibility(f), OutsideMarketplaceArea)
	f = open()
	f.Area.CountryID = "other"
	want(t, "another country's area is outside", RegistrationEligibility(f), OutsideMarketplaceArea)
	// Everything wrong: strongest first.
	f = open()
	f.Country.ReadyForMerchantOnboarding = false
	f.Blocks.Registration = true
	f.Area.OutletRegistrationEnabled = false
	want(t, "precedence", RegistrationEligibility(f), CountryNotOpen, LocationRestricted, RegistrationClosed)
	f.Area = nil
	want(t, "precedence outside", RegistrationEligibility(f), CountryNotOpen, LocationRestricted, OutsideMarketplaceArea)
	// Only the registration block counts.
	f = open()
	f.Blocks = store.Blocks{Ordering: true, PlatformDelivery: true, MerchantDelivery: true, Pickup: true}
	want(t, "other blocks", RegistrationEligibility(f))
}

func TestDestinationEligibility(t *testing.T) {
	if DestinationEligibility(store.Facts{}) != nil {
		t.Fatal("outside every area: must be null (no evaluation country)")
	}
	want(t, "open", *DestinationEligibility(open()))
	f := open()
	f.Zone.Active = false
	want(t, "draft zone", *DestinationEligibility(f), DestinationNotOpen)
	f = open()
	f.Zone.Ordering = false
	want(t, "ordering off", *DestinationEligibility(f), DestinationNotOpen)
	f = open()
	f.Zone = nil
	want(t, "in area, no zone: restrictions only", *DestinationEligibility(f))
	f.Blocks.Ordering = true
	want(t, "in area, no zone, restricted", *DestinationEligibility(f), LocationRestricted)
	f = open()
	f.Blocks.Pickup = true
	want(t, "a pickup block is no ordering block", *DestinationEligibility(f))
	f = open()
	f.Country.ReadyForCustomerOperations = false
	f.Blocks.Ordering = true
	f.Zone.Active = false
	want(t, "precedence", *DestinationEligibility(f), CountryNotOpen, LocationRestricted, DestinationNotOpen)
}

func TestDeliveryPolicy(t *testing.T) {
	o := open()
	// Destination in the outlet's own active zone: everything allowed.
	got := DeliveryPolicy(o, open())
	for name, d := range map[string]Decision{"destination": got.Destination, "platform": got.PlatformDelivery, "merchant": got.MerchantDelivery, "pickup": got.Pickup} {
		want(t, "same zone "+name, d)
	}

	// Destination in a draft zone of the outlet's area.
	d := open()
	d.Zone = &store.PlacedZone{ID: "z2"}
	got = DeliveryPolicy(o, d)
	want(t, "draft dest", got.Destination, DestinationNotOpen)
	want(t, "draft dest platform", got.PlatformDelivery, DestinationNotOpen)
	want(t, "draft dest: pickup has no destination", got.Pickup)

	// In the area, in no zone: restrictions only; the external switch does not apply.
	d = open()
	d.Zone = nil
	o2 := open()
	o2.Area.ExternalPlatformDeliveryEnabled = false
	want(t, "unzoned in-area", DeliveryPolicy(o2, d).PlatformDelivery)

	// Another authorized area.
	d = open()
	d.Area = area("a2")
	got = DeliveryPolicy(o, d)
	want(t, "other area", got.Destination, OtherMarketplaceArea)
	want(t, "other area merchant", got.MerchantDelivery, OtherMarketplaceArea)

	// Outside every area: the outlet area's external switch, per arrangement.
	d = store.Facts{}
	o2 = open()
	o2.Area.ExternalMerchantDeliveryEnabled = false
	got = DeliveryPolicy(o2, d)
	want(t, "external dest", got.Destination)
	want(t, "external platform on", got.PlatformDelivery)
	want(t, "external merchant off", got.MerchantDelivery, ExternalDeliveryDisabled)

	// Destination restrictions: ordering blocks everything delivered there;
	// an arrangement block only that arrangement.
	d = open()
	d.Blocks.Ordering = true
	got = DeliveryPolicy(o, d)
	want(t, "dest ordering block", got.Destination, LocationRestricted)
	want(t, "dest ordering block platform", got.PlatformDelivery, LocationRestricted)
	want(t, "dest ordering block pickup", got.Pickup)
	d = open()
	d.Blocks.PlatformDelivery = true
	got = DeliveryPolicy(o, d)
	want(t, "dest platform block dest", got.Destination)
	want(t, "dest platform block", got.PlatformDelivery, LocationRestricted)
	want(t, "dest platform block merchant", got.MerchantDelivery)

	// Outlet side: its zone decides the arrangement (decision 5).
	o2 = open()
	o2.Zone.MerchantDelivery = false
	got = DeliveryPolicy(o2, open())
	want(t, "outlet merchant off", got.MerchantDelivery, ArrangementNotAvailable)
	want(t, "outlet merchant off platform", got.PlatformDelivery)
	o2 = open()
	o2.Zone = nil
	got = DeliveryPolicy(o2, open())
	want(t, "outlet level 0 platform", got.PlatformDelivery, ArrangementNotAvailable)
	want(t, "outlet level 0 pickup", got.Pickup, ArrangementNotAvailable)
	want(t, "outlet level 0 destination", got.Destination)
	o2 = open()
	o2.Blocks.Pickup = true
	want(t, "outlet pickup restricted", DeliveryPolicy(o2, open()).Pickup, LocationRestricted)
	o2 = open()
	o2.Blocks.Ordering = true
	o2.Zone.Active = false
	want(t, "outlet restricted and draft", DeliveryPolicy(o2, open()).PlatformDelivery, LocationRestricted, ArrangementNotAvailable)

	// The outlet's country gate.
	o2 = open()
	o2.Country.ReadyForCustomerOperations = false
	got = DeliveryPolicy(o2, open())
	want(t, "country closed dest", got.Destination, CountryNotOpen)
	want(t, "country closed pickup", got.Pickup, CountryNotOpen)

	// An outlet outside every area has no capability (decision 7).
	got = DeliveryPolicy(store.Facts{}, open())
	for name, x := range map[string]Decision{"destination": got.Destination, "platform": got.PlatformDelivery, "merchant": got.MerchantDelivery, "pickup": got.Pickup} {
		want(t, "outlet outside "+name, x, OutsideMarketplaceArea)
	}

	// Full precedence on one arrangement.
	o2 = open()
	o2.Country.ReadyForCustomerOperations = false
	o2.Area.ExternalPlatformDeliveryEnabled = false
	o2.Zone.PlatformDelivery = false
	o2.Blocks.Ordering = true
	want(t, "precedence external", DeliveryPolicy(o2, store.Facts{}).PlatformDelivery,
		CountryNotOpen, LocationRestricted, ArrangementNotAvailable, ExternalDeliveryDisabled)
	d = open()
	d.Area = area("a2")
	d.Blocks.Ordering = true
	want(t, "precedence other area", DeliveryPolicy(o2, d).PlatformDelivery,
		CountryNotOpen, OtherMarketplaceArea, LocationRestricted, ArrangementNotAvailable)
}

func TestDecideOrdersAndDeduplicates(t *testing.T) {
	got := decide(ExternalDeliveryDisabled, LocationRestricted, CountryNotOpen, LocationRestricted)
	if !reflect.DeepEqual(reasons(got), []ReasonCode{CountryNotOpen, LocationRestricted, ExternalDeliveryDisabled}) || got.Allowed {
		t.Fatalf("%+v", got)
	}
	if d := decide(); !d.Allowed || d.Reasons == nil {
		t.Fatalf("no reasons must be allowed with an empty list (JSON []), got %+v", d)
	}
}

// Slice 9: every capability state carries its reasons, decided here, and is
// effective exactly when it has none, over every combination of the facts
// the rules read.
func TestCapabilityReasonsAgreeWithEffective(t *testing.T) {
	bools := []bool{false, true}
	n := 0
	for _, hasArea := range bools {
		for _, regFlag := range bools {
			for _, hasZone := range bools {
				for _, zoneActive := range bools {
					for _, ordering := range bools {
						for _, other := range bools {
							for _, countryOK := range bools {
								for _, blockOrd := range bools {
									for _, blockOther := range bools {
										f := store.Facts{Country: openCountry()}
										if !countryOK {
											f.Country.Status = "INACTIVE"
										}
										if hasArea {
											f.Area = area("a1")
											f.Area.OutletRegistrationEnabled = regFlag
										} else {
											f.Country = nil
										}
										if hasArea && hasZone {
											f.Zone = &store.PlacedZone{ID: "z1", Active: zoneActive, Ordering: ordering,
												PlatformDelivery: other, MerchantDelivery: other, Pickup: other, MealPlans: other}
										}
										if hasArea {
											f.Blocks = store.Blocks{Registration: blockOther, Ordering: blockOrd,
												PlatformDelivery: blockOther, MerchantDelivery: blockOther, Pickup: blockOther}
										}
										for c, s := range States(f) {
											n++
											if s.Reasons == nil || s.Effective != (len(s.Reasons) == 0) {
												t.Fatalf("%s at %+v: effective %v with reasons %v", c, f, s.Effective, s.Reasons)
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no combination checked")
	}
}

func TestCapabilityReasons(t *testing.T) {
	codes := func(s CapabilityState) Decision { return Decision{Allowed: s.Effective, Reasons: s.Reasons} }

	want(t, "open ordering", codes(State(open(), Ordering)))
	want(t, "outside every area", codes(State(store.Facts{}, MealPlans)), OutsideMarketplaceArea)
	want(t, "outside every area, registration", codes(State(store.Facts{}, Registration)), OutsideMarketplaceArea)

	f := open()
	f.Zone.Active = false
	want(t, "draft zone", codes(State(f, Ordering)), ArrangementNotAvailable)

	f = open()
	f.Zone = nil
	want(t, "no zone", codes(State(f, Pickup)), ArrangementNotAvailable)
	want(t, "no zone, registration", codes(State(f, Registration)))

	f = open()
	f.Zone.Ordering = false
	want(t, "meal plans need ordering", codes(State(f, MealPlans)), ArrangementNotAvailable)

	f = open()
	f.Blocks.Ordering = true
	want(t, "ordering restricted removes pickup", codes(State(f, Pickup)), LocationRestricted)

	f = open()
	f.Country.ReadyForCustomerOperations = false
	f.Blocks.Ordering = true
	f.Zone.Active = false
	want(t, "precedence", codes(State(f, Ordering)), CountryNotOpen, LocationRestricted, ArrangementNotAvailable)
	want(t, "registration has its own gate", codes(State(f, Registration)))

	f = open()
	f.Area.OutletRegistrationEnabled = false
	f.Blocks.Registration = true
	want(t, "registration closed and restricted", codes(State(f, Registration)), LocationRestricted, RegistrationClosed)
}
