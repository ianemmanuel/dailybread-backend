package domain

import "context"

// Session contracts. Session endpoints (Go ADR-0002 §3.1, slice 8D). IAM owns them and assembles
// each response from read-only CONTRIBUTORS that the owning modules implement:
// IAM decides who is asking and what they may see; the merchant, meals and
// customer modules answer questions about their own data.
//
// Every response is byte-equal to the Express backend's (proved by the diff
// harness, cmd/sessiondiff), so field order follows Express's object literals.

// MerchantNavFlags answers the admin sidebar's merchant dots (Merchant
// Management): admin.merchant.compliance/appeal and admin.merchantProfile.
type MerchantNavFlags interface {
	HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error)
	HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error)
	HasFlaggedProfiles(ctx context.Context, countryIDs []string) (bool, error)
}

// MealNavFlags answers the admin sidebar's flagged-dish dot (Meals).
type MealNavFlags interface {
	HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error)
}

// MerchantLifecycle is Merchant Management's part of the merchant session.
// Application, Account and GoLiveStatus are the module's own JSON shapes; nil
// is JSON null.
type MerchantLifecycle struct {
	State        string
	Application  any
	Account      any
	GoLiveStatus any
}

// MerchantSessions answers the lifecycle of a merchant principal that is not
// banned (a banned one is answered by IAM without loading anything, as
// Express's loadMerchantContext does).
type MerchantSessions interface {
	MerchantLifecycle(ctx context.Context, merchantUserID string) (MerchantLifecycle, error)
}

// CustomerSessions answers the whole customer session payload: the account's
// profile, its address book and its markets are all Customer-module data.
type CustomerSessions interface {
	CustomerSession(ctx context.Context, customerID string) (any, error)
}

// SessionContributors are the modules the session endpoints read from.
type SessionContributors struct {
	MerchantNav MerchantNavFlags
	MealNav     MealNavFlags
	Merchant    MerchantSessions
	Customer    CustomerSessions
}
