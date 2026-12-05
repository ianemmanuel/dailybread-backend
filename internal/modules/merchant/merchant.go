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
	tenants  *store.Tenants
	sessions *session.Contributor
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB) *Module {
	return &Module{tenants: store.NewTenants(db), sessions: session.New(db)}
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

var (
	_ iam.ReviewerCaseload = (*Module)(nil)
	_ iam.TenantResolver   = (*Module)(nil)
	_ iam.MerchantSessions = (*Module)(nil)
	_ iam.MerchantNavFlags = (*Module)(nil)
)
