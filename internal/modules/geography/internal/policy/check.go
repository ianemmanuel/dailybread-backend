package policy

// GET /api/admin/v1/geography/check — what applies at a point, for the ERP
// (ADR-0003 §10; geography slice 8). It runs point policy, then projects the
// answer for the viewer.
//
// Order: the route's settings:geography:read gate (403, before the point is
// read); anything but a valid GLOBAL, COUNTRY or MARKET scope is 404 for
// every request, before validation; then validation (400); then evaluation.
//
// Scope: GLOBAL sees every placement. A COUNTRY admin sees a point only when
// its placement area (the lowest id on a shared edge, exactly as the
// internal answers) is in their country; a MARKET admin only when that area
// is its own (slice 13 decision 5), and its restrictions section then lists
// only the restrictions on that area and its zones, as the restrictions list
// does (an own-boundary restriction still shapes the outcome, never shown).
// Otherwise the answer is the EMPTY
// result: the same bytes as for ground with no area at all, for the same
// admin and `at`. Nothing in it depends on what lies there, so it reveals no
// other country's area, zone, country, configuration or restriction. The
// point is not echoed. On a shared edge where another country's area has the
// lower id, the admin's own area also covers the point but the empty result
// is returned: the one residual inference (a neighbouring area touches that
// line), the same fact an AREA_OVERLAP refusal already gives (decision 2).
//
// Sections: the base (country gates, area settings, outcome) needs
// settings:geography:read; `zone` also settings:zones:read; `restrictions`
// also settings:restrictions:read. A section the viewer lacks is absent
// whatever the point. The outcome carries only results (allowed, generic
// reason codes, effective): never the zone's configured/activated flags or a
// restriction's effects, ids, category or reason, which only their sections
// carry.

import (
	"net/http"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var errCheckNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Not found")

// checkViewer is the admin's scope and the read permissions that open sections.
type checkViewer struct {
	global        bool
	countries     []string
	areas         []string // a MARKET scope's area (slice 13 decision 5)
	zones, restrs bool
}

// viewerOf is the admin's view; ok is false for anything that is not a valid
// GLOBAL, COUNTRY or MARKET scope (fail closed). A MARKET admin sees a point
// only when it is placed in its own area; anywhere else is the empty result.
func viewerOf(r *http.Request) (checkViewer, bool) {
	a, _ := iam.ActorFrom(r.Context())
	au, ok := iam.AdminAuthorityOf(a)
	if a == nil || !ok || !au.ScopeValid {
		return checkViewer{}, false
	}
	v := checkViewer{zones: au.Permissions.Has(iam.PermSettingsZonesRead),
		restrs: au.Permissions.Has(iam.PermSettingsRestrictionsRead)}
	switch au.Scope.Tier() {
	case iam.TierGlobal:
		v.global = true
	case iam.TierCountry:
		v.countries = au.Scope.CountryIDs()
		if len(v.countries) == 0 {
			return checkViewer{}, false
		}
	case iam.TierMarket:
		v.areas = au.Scope.MarketplaceAreaIDs()
		if len(v.areas) == 0 {
			return checkViewer{}, false
		}
	default:
		return checkViewer{}, false
	}
	return v, true
}

func (v checkViewer) sees(f store.Facts) bool {
	if f.Area == nil {
		return false
	}
	return v.global || slices.Contains(v.countries, f.Area.CountryID) || slices.Contains(v.areas, f.Area.ID)
}

// CheckResult is the admin check's data. Field order is fixed, so two empty
// results for one viewer and instant are byte-identical.
type CheckResult struct {
	At           httpx.Time          `json:"at"`
	Country      *CheckCountry       `json:"country"`
	Area         *CheckArea          `json:"area"`
	Outcome      CheckOutcome        `json:"outcome"`
	Zone         **CheckZone         `json:"zone,omitempty"`         // present with settings:zones:read
	Restrictions *[]CheckRestriction `json:"restrictions,omitempty"` // present with settings:restrictions:read
}

// CheckCountry is the placement country's identity and gates.
type CheckCountry struct {
	ID                         string `json:"id"`
	Name                       string `json:"name"`
	Code                       string `json:"code"`
	Status                     string `json:"status"`
	ReadyForMerchantOnboarding bool   `json:"readyForMerchantOnboarding"`
	ReadyForCustomerOperations bool   `json:"readyForCustomerOperations"`
}

// CheckArea is the placement area and its settings (all visible with
// settings:geography:read on the area pages).
type CheckArea struct {
	ID                              string `json:"id"`
	Name                            string `json:"name"`
	PublicName                      string `json:"publicName"`
	State                           string `json:"state"`
	Timezone                        string `json:"timezone"`
	OutletRegistrationEnabled       bool   `json:"outletRegistrationEnabled"`
	ExternalPlatformDeliveryEnabled bool   `json:"externalPlatformDeliveryEnabled"`
	ExternalMerchantDeliveryEnabled bool   `json:"externalMerchantDeliveryEnabled"`
}

// Effective is one capability's result.
type Effective struct {
	Effective bool `json:"effective"`
}

// CheckOutcome is the results only.
type CheckOutcome struct {
	Registration           Decision  `json:"registration"`
	DestinationEligibility *Decision `json:"destinationEligibility"`
	Capabilities           struct {
		Registration     Effective `json:"registration"`
		Ordering         Effective `json:"ordering"`
		PlatformDelivery Effective `json:"platformDelivery"`
		MerchantDelivery Effective `json:"merchantDelivery"`
		Pickup           Effective `json:"pickup"`
		MealPlans        Effective `json:"mealPlans"`
	} `json:"capabilities"`
}

// CheckZone is the placement zone and its configuration.
type CheckZone struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	PublicName              string `json:"publicName"`
	State                   string `json:"state"`
	OrderingEnabled         bool   `json:"orderingEnabled"`
	PlatformDeliveryEnabled bool   `json:"platformDeliveryEnabled"`
	MerchantDeliveryEnabled bool   `json:"merchantDeliveryEnabled"`
	PickupEnabled           bool   `json:"pickupEnabled"`
	MealPlansEnabled        bool   `json:"mealPlansEnabled"`
}

// CheckRestriction is one restriction that applies at the point at `at`.
type CheckRestriction struct {
	ID         string  `json:"id"`
	TargetKind string  `json:"targetKind"`
	TargetID   *string `json:"targetId"`
	Category   string  `json:"category"`
	Reason     string  `json:"reason"`
	Effects    struct {
		BlocksRegistration     bool `json:"blocksRegistration"`
		BlocksOrdering         bool `json:"blocksOrdering"`
		BlocksPlatformDelivery bool `json:"blocksPlatformDelivery"`
		BlocksMerchantDelivery bool `json:"blocksMerchantDelivery"`
		BlocksPickup           bool `json:"blocksPickup"`
	} `json:"effects"`
	StartsAt httpx.Time  `json:"startsAt"`
	EndsAt   *httpx.Time `json:"endsAt"`
}

// Check serves the admin check.
func (h *Handlers) Check(w http.ResponseWriter, r *http.Request) error {
	v, ok := viewerOf(r)
	if !ok {
		return errCheckNotFound
	}
	p, atIn, err := checkQuery(r)
	if err != nil {
		return err
	}
	at := h.at(atIn)
	fs, err := h.Eval.Facts(r.Context(), []Point{p}, at)
	if err != nil {
		return err
	}
	return httpx.OK(w, project(v, fs[0], at))
}

// project is the viewer's answer for one point's facts.
func project(v checkViewer, f store.Facts, at time.Time) CheckResult {
	res := CheckResult{At: httpx.Time(at), Outcome: CheckOutcome{Registration: Decision{Reasons: []ReasonCode{}}}}
	visible := v.sees(f)
	if v.zones {
		var z *CheckZone
		if visible && f.Zone != nil {
			st := "DRAFT"
			if f.Zone.Active {
				st = "ACTIVE"
			}
			z = &CheckZone{ID: f.Zone.ID, Name: f.Zone.Name, PublicName: f.Zone.PublicName, State: st,
				OrderingEnabled: f.Zone.Ordering, PlatformDeliveryEnabled: f.Zone.PlatformDelivery,
				MerchantDeliveryEnabled: f.Zone.MerchantDelivery, PickupEnabled: f.Zone.Pickup, MealPlansEnabled: f.Zone.MealPlans}
		}
		res.Zone = &z
	}
	if v.restrs {
		rs := []CheckRestriction{}
		if visible {
			for _, x := range f.Restrictions {
				if v.areas != nil && x.TargetKind == "BOUNDARY" {
					continue
				}
				c := CheckRestriction{ID: x.ID, TargetKind: x.TargetKind, TargetID: orNull(x.TargetID),
					Category: x.Category, Reason: x.Reason, StartsAt: httpx.Time(x.StartsAt)}
				c.Effects.BlocksRegistration, c.Effects.BlocksOrdering = x.BlocksRegistration, x.BlocksOrdering
				c.Effects.BlocksPlatformDelivery, c.Effects.BlocksMerchantDelivery = x.BlocksPlatformDelivery, x.BlocksMerchantDelivery
				c.Effects.BlocksPickup = x.BlocksPickup
				if x.EndsAt != nil {
					e := httpx.Time(*x.EndsAt)
					c.EndsAt = &e
				}
				rs = append(rs, c)
			}
		}
		res.Restrictions = &rs
	}
	if !visible {
		return res
	}
	if f.Country != nil {
		res.Country = &CheckCountry{ID: f.Country.ID, Name: f.Country.Name, Code: f.Country.Code, Status: f.Country.Status,
			ReadyForMerchantOnboarding: f.Country.ReadyForMerchantOnboarding, ReadyForCustomerOperations: f.Country.ReadyForCustomerOperations}
	}
	res.Area = &CheckArea{ID: f.Area.ID, Name: f.Area.Name, PublicName: f.Area.PublicName, State: "AUTHORIZED",
		Timezone: f.Area.Timezone, OutletRegistrationEnabled: f.Area.OutletRegistrationEnabled,
		ExternalPlatformDeliveryEnabled: f.Area.ExternalPlatformDeliveryEnabled,
		ExternalMerchantDeliveryEnabled: f.Area.ExternalMerchantDeliveryEnabled}
	res.Outcome.Registration = RegistrationEligibility(f)
	res.Outcome.DestinationEligibility = DestinationEligibility(f)
	s := States(f)
	c := &res.Outcome.Capabilities
	c.Registration.Effective, c.Ordering.Effective = s[Registration].Effective, s[Ordering].Effective
	c.PlatformDelivery.Effective, c.MerchantDelivery.Effective = s[PlatformDelivery].Effective, s[MerchantDelivery].Effective
	c.Pickup.Effective, c.MealPlans.Effective = s[Pickup].Effective, s[MealPlans].Effective
	return res
}
