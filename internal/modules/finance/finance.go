// Package finance is the Finance module (product ADR-0005). In Go it holds,
// so far, only reads: a copy of the Express backend's financial readiness,
// which Geography's country launch checklist shows, the checklist's
// payment-method counts, a merchant's financial prerequisites, which
// Merchant Management asks before an outlet is activated, and how many payout
// proofs a document type has, which Compliance asks before changing the type.
//
// TEMPORARY: remove when the Finance module moves to Go (Go ADR-0003
// decision 10; docs/table-ownership.md). Until then the Express backend's
// finance.readiness.* is the authority and this copy must stay equal to it:
// one fixture file holds them together (internal/readiness/testdata), and
// the adapter list mirrors register-adapters.ts.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/readiness (the pure rule) and
// internal/store (loading).
package finance

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Readiness is a country's financial readiness (FinancialReadiness).
type Readiness = readiness.Readiness

// PaymentMethodCounts are a country's ACTIVE payment methods per direction.
type PaymentMethodCounts = store.PaymentMethodCounts

// Environment is what readiness needs from the deployment.
type Environment = store.Environment

// Module is Finance as the app sees it.
type Module struct{ store *store.Store }

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB, env Environment) *Module { return &Module{store: store.New(db, env)} }

// Name implements app.Module.
func (*Module) Name() string { return "finance" }

// RegisterRoutes implements app.Module. No routes: Express serves Finance.
func (*Module) RegisterRoutes(httpx.Routes) {}

// FinancialReadiness is getFinancialReadiness(countryID).
func (m *Module) FinancialReadiness(ctx context.Context, countryID string) (Readiness, error) {
	return m.store.Readiness(ctx, countryID)
}

// The connection a caller lends, and a merchant's financial onboarding.
type (
	DB            = store.DB
	Prerequisites = store.Prerequisites
)

// FinancialPrerequisites confirms merchants' financial onboarding (merchant
// PLAN 4.2; architecture §6): whether each has a verified payout account. It is
// not payout eligibility: holding or refusing a payout is a separate decision,
// changes nothing here and never makes an outlet inactive. Read on db.
func (*Module) FinancialPrerequisites(ctx context.Context, db DB, merchantIDs []string) (map[string]Prerequisites, error) {
	return store.PrerequisitesOf(ctx, db, merchantIDs)
}

// PayoutProofsOfTypes counts the payout proofs of each document type, in every
// state; a type without any is absent. Read on db.
func (*Module) PayoutProofsOfTypes(ctx context.Context, db DB, documentTypeIDs []string) (map[string]int, error) {
	return store.PayoutProofsOfTypes(ctx, db, documentTypeIDs)
}

// DescribeReasons is describeFinancialReadinessReasons: the admin-displayable
// label of each readiness reason, in order (the country writes' refusals).
func DescribeReasons(reasons []string) []string { return readiness.Describe(reasons) }

// ActivePaymentMethodCounts counts a country's ACTIVE payment methods by direction.
func (m *Module) ActivePaymentMethodCounts(ctx context.Context, countryID string) (PaymentMethodCounts, error) {
	return m.store.ActivePaymentMethodCounts(ctx, countryID)
}
