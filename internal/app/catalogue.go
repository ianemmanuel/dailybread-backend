package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// The adapters of what Catalogue asks of other modules. They translate; no rule
// is here.

type catalogueMerchants struct{ m *merchant.Module }

func (c catalogueMerchants) Member(r *http.Request) catalogue.Member {
	m := c.m.MemberOf(r)
	out := catalogue.Member{UserID: m.MerchantUserID, MerchantID: m.MerchantID, AllOutlets: m.Outlets.All, Outlets: m.Outlets.IDs}
	out.Author, out.SoldOut = c.m.CatalogueRights(m)
	return out
}

func (c catalogueMerchants) Outlets(ctx context.Context, db catalogue.DB, merchantID string) ([]catalogue.Outlet, error) {
	rows, err := c.m.OutletsOf(ctx, db, merchantID)
	out := make([]catalogue.Outlet, len(rows))
	for i, o := range rows {
		out[i] = catalogue.Outlet{ID: o.ID, Name: o.Name, Address: o.Address, Status: o.Status}
	}
	return out, err
}

func (c catalogueMerchants) Clocks(ctx context.Context, db catalogue.DB, merchantID string, at time.Time) (map[string]string, error) {
	return c.m.OutletClocks(ctx, db, merchantID, at)
}

func (c catalogueMerchants) Active(ctx context.Context, db catalogue.DB, merchantID string) (bool, error) {
	return c.m.MerchantActive(ctx, db, merchantID, time.Now())
}

func (c catalogueMerchants) Country(ctx context.Context, merchantID string) (string, error) {
	return c.m.MerchantCountry(ctx, merchantID)
}

func (c catalogueMerchants) Trading(ctx context.Context, db catalogue.DB, outletID string, at time.Time) (trading, open bool, err error) {
	found, err := c.m.OutletTrading(ctx, db, []string{outletID}, at)
	if err != nil || len(found) == 0 {
		return false, false, err
	}
	return found[0].Operational(), found[0].Operational() && found[0].AcceptingOrders, nil
}

func (c catalogueMerchants) ProfileTags(ctx context.Context, db catalogue.DB, countryIDs []string) (profiles int, chosen map[string]int, err error) {
	return c.m.ProfileTags(ctx, db, countryIDs)
}

func (c catalogueMerchants) UserNames(ctx context.Context, db catalogue.DB, ids []string) (map[string]string, error) {
	return c.m.UserEmails(ctx, db, ids)
}

type catalogueGeography struct {
	g *geography.Module
	m *merchant.Module
}

func (c catalogueGeography) Country(ctx context.Context, db catalogue.DB, id string) (catalogue.Country, error) {
	f, err := c.g.Country(ctx, db, id)
	if errors.Is(err, geography.ErrNoCountry) {
		return catalogue.Country{}, catalogue.ErrNoCountry
	}
	return catalogue.Country{ID: f.ID, Name: f.Name, Currency: catalogue.Currency{Code: f.Currency.Code, Symbol: f.Currency.Symbol, MinorUnitDigits: f.Currency.MinorUnitDigits}}, err
}

func (c catalogueGeography) CustomerCountries(ctx context.Context, db catalogue.DB) ([]string, error) {
	return c.g.CustomerCountries(ctx, db)
}

func (c catalogueGeography) CountryNames(ctx context.Context, db catalogue.DB, ids []string) (map[string]string, error) {
	return c.g.CountryNames(ctx, db, ids)
}

// OutletsInMarkets places the country's outlets now: a market is never stored on
// an outlet.
func (c catalogueGeography) OutletsInMarkets(ctx context.Context, db catalogue.DB, countryID string, areaIDs []string) ([]string, error) {
	outlets, err := c.m.OutletLocations(ctx, []string{countryID})
	if err != nil || len(outlets) == 0 {
		return nil, err
	}
	points, wanted := make([]geography.EvalPoint, len(outlets)), map[string]bool{}
	for i, o := range outlets {
		points[i] = geography.EvalPoint{Latitude: o.Latitude, Longitude: o.Longitude}
	}
	for _, id := range areaIDs {
		wanted[id] = true
	}
	placed, err := c.g.PointPolicyIn(ctx, db, points, time.Now())
	if err != nil {
		return nil, err
	}
	out := []string{}
	for i, p := range placed {
		if id := p.Placement.MarketplaceAreaID; id != "" && wanted[id] {
			out = append(out, outlets[i].ID)
		}
	}
	return out, nil
}

type catalogueAdmins struct{ m *iam.Module }

func (c catalogueAdmins) CountryModerators(ctx context.Context, db catalogue.DB, countryID string) ([]catalogue.AdminRef, error) {
	found, err := c.m.CountryAdminsHoldingIn(ctx, db, iam.PermMerchantsMealsModerate, countryID)
	out := make([]catalogue.AdminRef, len(found))
	for i, a := range found {
		out[i] = catalogue.AdminRef{ID: a.ID, Name: strings.TrimSpace(a.FirstName + " " + a.LastName)}
	}
	return out, err
}

func (c catalogueAdmins) Names(ctx context.Context, ids []string) (map[string]string, error) {
	return c.m.AdminNames(ctx, ids)
}

// ScreenLabels runs Catalogue's one-off screening of menu and section names with
// the modules wired as the server wires them (cmd/screenlabels).
func ScreenLabels(ctx context.Context, cfg config.Config, log *slog.Logger) (screened, held int, err error) {
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return 0, 0, err
	}
	defer pool.Close()
	return newModules(Deps{Config: cfg, Log: log, DB: pool}).catalogue.ScreenLabels(ctx)
}

// countryAllergens answers Geography whether a country's allergen list stands
// approved.
type countryAllergens struct{ c *catalogue.Module }

func (a countryAllergens) AllergensApproved(ctx context.Context, db geography.DB, countryID string) (bool, error) {
	return a.c.AllergensApproved(ctx, db, countryID)
}

func (a countryAllergens) HoldAllergenApproval(ctx context.Context, tx geography.DB, countryID string) (bool, error) {
	return a.c.HoldAllergenApproval(ctx, tx, countryID)
}
