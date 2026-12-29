package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
)

// The adapters of what an outlet trades on (merchant PLAN Part 4): each turns
// one owner's contract into what Merchant Management asks. They translate; no rule
// is here.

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

// merchantFoodTags answers Merchant about the cuisines and dietary tags Catalogue
// owns.
type merchantFoodTags struct{ m *catalogue.Module }

func foodTags(in []catalogue.DescribedTag) []merchant.FoodTag {
	out := make([]merchant.FoodTag, len(in))
	for i, t := range in {
		out[i] = merchant.FoodTag(t)
	}
	return out
}

func (f merchantFoodTags) TagsOffered(ctx context.Context, db merchant.DB, countryID string) (cuisines, dietary []merchant.FoodTag, err error) {
	cs, ds, err := f.m.TagsOffered(ctx, db, countryID)
	return foodTags(cs), foodTags(ds), err
}

func (f merchantFoodTags) TagsByID(ctx context.Context, db merchant.DB, ids []string) ([]merchant.FoodTag, error) {
	ts, err := f.m.TagsByID(ctx, db, ids)
	return foodTags(ts), err
}

// merchantStorefront passes on what customers may no longer be shown.
type merchantStorefront struct{ m *catalogue.Module }

func (s merchantStorefront) PurgeStorefront(ctx context.Context, tx merchant.DB, merchantID string) error {
	return s.m.PurgeStorefront(ctx, tx, merchantID)
}
