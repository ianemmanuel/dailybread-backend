package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The adapters of what an outlet trades on (merchant PLAN Part 4): each turns
// one owner's contract into what Merchant Management asks, and Merchant's into
// what Customer asks. They translate; no rule is here.

type outletGeography struct{ g *geography.Module }

func codes[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, r := range in {
		out[i] = string(r)
	}
	return out
}

// PlacesAt is Geography's point policy at each point.
func (o outletGeography) PlacesAt(ctx context.Context, db merchant.DB, points []merchant.Point, at time.Time) ([]merchant.Place, error) {
	ask := make([]geography.EvalPoint, len(points))
	for i, p := range points {
		ask[i] = geography.EvalPoint{Latitude: p.Latitude, Longitude: p.Longitude}
	}
	rs, err := o.g.PointPolicyIn(ctx, db, ask, at)
	if err != nil {
		return nil, err
	}
	if len(rs) != len(points) {
		return nil, fmt.Errorf("point policy: %d results for %d points", len(rs), len(points))
	}
	out := make([]merchant.Place, len(rs))
	for i, r := range rs {
		capability := func(c geography.Capability) merchant.PlaceCapability {
			s := r.Capabilities[c]
			return merchant.PlaceCapability{Allowed: s.Effective, Reasons: codes(s.Reasons)}
		}
		p := merchant.Place{CountryID: r.Placement.CountryID, Ordering: capability(geography.CapabilityOrdering), MealPlans: capability(geography.CapabilityMealPlans),
			PlatformDelivery: capability(geography.CapabilityPlatformDelivery).Allowed, MerchantDelivery: capability(geography.CapabilityMerchantDelivery).Allowed,
			Pickup: capability(geography.CapabilityPickup).Allowed}
		if id := r.Placement.MarketplaceAreaID; id != "" {
			p.Area = &merchant.PlaceName{ID: id, PublicName: r.Placement.AreaPublicName}
			p.AreaSlug, p.Timezone = r.Placement.AreaSlug, r.Placement.Timezone
		}
		// A zone that is not active is Geography's business: its name is internal.
		if id := r.Placement.OperationalZoneID; id != "" && r.Placement.ZoneState == "ACTIVE" {
			p.Zone = &merchant.PlaceName{ID: id, PublicName: r.Placement.ZonePublicName}
		}
		out[i] = p
	}
	return out, nil
}

// CountryRules is what a country decides for its outlets.
func (o outletGeography) CountryRules(ctx context.Context, db merchant.DB, countryID string) (merchant.CountryRules, error) {
	c, err := o.g.Country(ctx, db, countryID)
	if errors.Is(err, geography.ErrNoCountry) {
		return merchant.CountryRules{}, merchant.ErrNoCountry
	}
	return merchant.CountryRules{Timezone: c.Timezone, InspectionPolicy: c.InspectionPolicy}, err
}

// CityInCountry reports whether a live city is in the country.
func (o outletGeography) CityInCountry(ctx context.Context, db merchant.DB, cityID, countryID string) (bool, error) {
	return o.g.CityInCountry(ctx, db, cityID, countryID)
}

// RegistrationAt answers merchant.RegistrationGeography from Geography's
// registration eligibility (§5.1), read on the caller's connection.
func (o outletGeography) RegistrationAt(ctx context.Context, db merchant.DB, countryID string, lat, lng float64, at time.Time) (bool, []string, error) {
	res, err := o.g.RegistrationEligibilityIn(ctx, db, countryID, geography.EvalPoint{Latitude: lat, Longitude: lng}, at)
	if err != nil {
		return false, nil, err
	}
	return res.Allowed, codes(res.Reasons), nil
}

type outletCompliance struct{ c *compliance.Module }

func (o outletCompliance) Clearance(ctx context.Context, db merchant.DB, outletID string, at time.Time) (merchant.Clearance, error) {
	v, err := o.c.OutletClearance(ctx, db, outletID, at)
	if err != nil {
		return merchant.Clearance{}, err
	}
	out := merchant.Clearance{Cleared: v.Status == "CLEARED", Documents: []merchant.Document{},
		Inspection: merchant.Inspection{Valid: v.Inspection.Valid, Status: v.Inspection.Status, ValidUntil: v.Inspection.ValidUntil, Blocker: v.Inspection.Blocker}}
	for _, d := range v.Documents {
		out.Documents = append(out.Documents, merchant.Document{DocumentTypeID: d.DocumentTypeID, Name: d.Name, Status: d.Status})
	}
	return out, nil
}

type outletFinance struct{ f *finance.Module }

func (o outletFinance) Prerequisites(ctx context.Context, db merchant.DB, merchantIDs []string) (map[string]merchant.Prerequisites, error) {
	found, err := o.f.FinancialPrerequisites(ctx, db, merchantIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]merchant.Prerequisites, len(found))
	for id, p := range found {
		out[id] = merchant.Prerequisites{Met: p.Met, AccountState: p.AccountState}
	}
	return out, nil
}

type outletCatalogue struct{ m *catalogue.Module }

func (o outletCatalogue) SellableListings(ctx context.Context, db merchant.DB, outletIDs []string) (map[string]int, error) {
	return o.m.SellableListings(ctx, db, outletIDs)
}

func (o outletCatalogue) Cuisines(ctx context.Context, db merchant.DB, outletIDs []string) (map[string][]string, error) {
	return o.m.OutletCuisines(ctx, db, outletIDs)
}

// customerOutlets answers customer.Merchants from Merchant Management. Only
// what a customer may see passes: no reason, no lifecycle, no zone.
type customerOutlets struct {
	m  *merchant.Module
	db merchant.DB
}

func (o customerOutlets) CustomerOutlets(ctx context.Context, q customer.OutletQuery, at time.Time) ([]customer.Outlet, bool, error) {
	var (
		found     []merchant.OutletTrading
		truncated bool
		err       error
	)
	switch {
	case q.Market != nil:
		found, truncated, err = o.m.SellableOutlets(ctx, o.db, merchant.SellableWhere{CountryID: q.Market.CountryID, MarketID: q.Market.ID}, at)
	case q.Box != nil:
		found, truncated, err = o.m.SellableOutlets(ctx, o.db, merchant.SellableWhere{Box: &merchant.SellableBox{MinLatitude: q.Box.MinLatitude,
			MaxLatitude: q.Box.MaxLatitude, MinLongitude: q.Box.MinLongitude, MaxLongitude: q.Box.MaxLongitude}}, at)
	default:
		found, err = o.m.OutletTrading(ctx, o.db, q.OutletIDs, at)
	}
	if err != nil {
		return nil, false, err
	}
	shown := found[:0:0]
	for _, x := range found {
		if x.Operational() && x.Place.Area != nil {
			shown = append(shown, x)
		}
	}
	profiles, err := o.m.OutletProfiles(ctx, o.db, shown)
	if err != nil {
		return nil, false, err
	}
	out := make([]customer.Outlet, len(shown))
	for i, x := range shown {
		out[i] = customer.Outlet{ID: x.ID, MerchantID: x.MerchantID, AcceptingOrders: x.AcceptingOrders, OpensAt: when(x.OpensAt), ClosesAt: when(x.ClosesAt),
			Market:  customer.OutletMarket{ID: x.Place.Area.ID, Name: x.Place.Area.PublicName, Slug: x.Place.AreaSlug, Timezone: x.Timezone, CountryID: x.CountryID},
			Profile: customer.OutletProfile(profiles[x.ID])}
		if q.Hours {
			for _, d := range x.Schedule.Days() {
				out[i].Hours = append(out[i].Hours, customer.OutletDay(d))
			}
		}
	}
	return out, truncated, nil
}

func when(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}
