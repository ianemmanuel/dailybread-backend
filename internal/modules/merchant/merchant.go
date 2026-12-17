// Package merchant is Merchant Management (ADR-0005). In 8C/8D it is a
// skeleton holding reads other modules need: IAM's TenantResolver, the
// merchant lifecycle for the merchant session, and the admin sidebar's
// merchant dots. Merchant memberships are designed later, behind
// TenantResolver (Go ADR-0002 §2.6).
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/store and internal/session.
package merchant

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Module is Merchant Management as the app sees it.
type Module struct {
	tenants   *store.Tenants
	sessions  *session.Contributor
	countries *store.Countries
	outlets   *store.Outlets
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB) *Module {
	return &Module{tenants: store.NewTenants(db), sessions: session.New(db), countries: store.NewCountries(db), outlets: store.NewOutlets(db)}
}

// Name implements app.Module.
func (*Module) Name() string { return "merchant" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

// MerchantsFor implements iam.TenantResolver.
func (m *Module) MerchantsFor(ctx context.Context, merchantUserID string) ([]iam.MerchantAccess, error) {
	return m.tenants.MerchantsFor(ctx, merchantUserID)
}

// MerchantLifecycle implements iam.MerchantSessions.
func (m *Module) MerchantLifecycle(ctx context.Context, merchantUserID string) (iam.MerchantLifecycle, error) {
	return m.sessions.MerchantLifecycle(ctx, merchantUserID)
}

// HasOpenComplianceIssues implements iam.MerchantNavFlags.
func (m *Module) HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasOpenComplianceIssues(ctx, countryIDs)
}

// HasOpenAppealIssues implements iam.MerchantNavFlags.
func (m *Module) HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasOpenAppealIssues(ctx, countryIDs)
}

// HasFlaggedProfiles implements iam.MerchantNavFlags.
func (m *Module) HasFlaggedProfiles(ctx context.Context, countryIDs []string) (bool, error) {
	return m.sessions.HasFlaggedProfiles(ctx, countryIDs)
}

// OpenApplicationCounts implements iam.ReviewerCaseload.
func (m *Module) OpenApplicationCounts(ctx context.Context, reviewerIDs []string) (map[string]int, error) {
	return m.sessions.OpenApplicationCounts(ctx, reviewerIDs)
}

// MerchantTypeLinkCounts are a country's merchant-type links: all, and ACTIVE.
type MerchantTypeLinkCounts = store.TypeLinkCounts

// MerchantAccountCounts counts every MerchantAccount row (deleted ones
// included) per country; a country with none is absent from the map.
func (m *Module) MerchantAccountCounts(ctx context.Context, countryIDs []string) (map[string]int, error) {
	return m.countries.AccountCounts(ctx, countryIDs)
}

// ActiveMerchantAccountCount counts a country's ACTIVE, undeleted merchant
// accounts (what a country's deactivation reports).
func (m *Module) ActiveMerchantAccountCount(ctx context.Context, countryID string) (int, error) {
	return m.countries.ActiveAccountCount(ctx, countryID)
}

// MerchantTypeLinkCounts counts each country's MerchantTypeCountry links.
func (m *Module) MerchantTypeLinkCounts(ctx context.Context, countryIDs []string) (map[string]MerchantTypeLinkCounts, error) {
	return m.countries.TypeLinkCounts(ctx, countryIDs)
}

// CountriesOfferingMerchantTypes lists the countries a merchant can apply
// under: at least one ACTIVE link to an ACTIVE, undeleted merchant type.
func (m *Module) CountriesOfferingMerchantTypes(ctx context.Context) ([]string, error) {
	return m.countries.OfferingMerchantTypes(ctx)
}

// OutletLocation is an outlet that is not deleted, with its point (geography
// slice 9).
type OutletLocation = store.OutletLocation

// MerchantCountry is the merchant's registration country; database.ErrNotFound
// when the merchant has no account. Geography reads it to answer a merchant
// about its own country's geography.
func (m *Module) MerchantCountry(ctx context.Context, merchantID string) (string, error) {
	return m.outlets.MerchantCountry(ctx, merchantID)
}

// OutletLocations lists the outlets of merchants registered in the countries.
// Geography reads them to find outlets a marketplace area change leaves
// outside (Go ADR-0003 decision 7); it never reads Outlet itself.
func (m *Module) OutletLocations(ctx context.Context, countryIDs []string) ([]OutletLocation, error) {
	return m.outlets.Locations(ctx, countryIDs)
}

// OutletCountsByCity counts the non-deleted outlets of each city (geography
// slice 11: Geography shows them beside a city and ranks cities by them; the
// outlets stay Merchant Management's).
func (m *Module) OutletCountsByCity(ctx context.Context, cityIDs []string) (map[string]int, error) {
	return m.outlets.OutletCountsByCity(ctx, cityIDs)
}

// OutletStatusCountsForCity counts a city's non-deleted outlets by admin
// status (geography slice 11: the city snapshot).
func (m *Module) OutletStatusCountsForCity(ctx context.Context, cityID string) (map[string]int, error) {
	return m.outlets.OutletStatusCountsForCity(ctx, cityID)
}

var (
	_ iam.ReviewerCaseload = (*Module)(nil)
	_ iam.TenantResolver   = (*Module)(nil)
	_ iam.MerchantSessions = (*Module)(nil)
	_ iam.MerchantNavFlags = (*Module)(nil)
)
