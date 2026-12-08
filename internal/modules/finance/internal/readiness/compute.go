// Package readiness is the pure financial-readiness rule: "can DailyBread
// operate financially in this country?". A line-by-line port of the Express
// backend's finance/services/finance.readiness.compute.ts, which stays the
// authority: the two are held together by one fixture file
// (testdata/cases.json, a copy of the Express backend's
// finance.readiness.cases.json, expected values computed by TypeScript).
//
// TEMPORARY (Go ADR-0003 decision 10): remove when the Finance module moves
// to Go; that module then owns this rule, and the Express copy goes.
package readiness

import "slices"

// Account is a resolved snapshot of the provider account behind a routing
// binding (ReadinessAccountSnapshot).
type Account struct {
	Status string `json:"status"`
	// ProviderStatus is PaymentProvider.status; "" is TypeScript's null.
	ProviderStatus        string   `json:"providerStatus"`
	Environment           string   `json:"environment"`
	EnabledCapabilities   []string `json:"enabledCapabilities"`
	AdapterAvailable      bool     `json:"adapterAvailable"`
	CredentialsResolvable bool     `json:"credentialsResolvable"`
}

// Method is an ACTIVE CountryPaymentMethod: its PaymentMethod.type and the
// provider account it is wired to (nil when unwired).
type Method struct {
	Type    string   `json:"type"`
	Account *Account `json:"account"`
}

// Config is the country's CountryFinancialConfig, as readiness sees it.
type Config struct {
	Status string `json:"status"`
	// CurrencyCode is the effective code; nil is null.
	CurrencyCode         *string `json:"currencyCode"`
	CollectionsEnabled   bool    `json:"collectionsEnabled"`
	PayoutsEnabled       bool    `json:"payoutsEnabled"`
	BankVerificationMode string  `json:"bankVerificationMode"` // PROVIDER | MANUAL
}

// Currency is the effective currency row.
type Currency struct {
	Status string `json:"status"`
}

// Inputs are ReadinessInputs.
type Inputs struct {
	Config                  *Config   `json:"config"`
	Currency                *Currency `json:"currency"`
	InboundMethods          []Method  `json:"inboundMethods"`
	OutboundMethods         []Method  `json:"outboundMethods"`
	BankVerificationAccount *Account  `json:"bankVerificationAccount"`
}

// Check is one dimension's answer (ReadinessCheck).
type Check struct {
	Ready   bool     `json:"ready"`
	Reasons []string `json:"reasons"`
}

// Readiness is FinancialReadiness.
type Readiness struct {
	CountryID        string   `json:"countryId"`
	Collection       Check    `json:"collection"`
	Payout           Check    `json:"payout"`
	BankVerification Check    `json:"bankVerification"`
	FinanciallyReady bool     `json:"financiallyReady"`
	Reasons          []string `json:"reasons"`
}

// The capability vocabulary (finance/providers/provider.capabilities.ts).
var (
	collectionCapabilities = []string{"COLLECTION_CARD", "COLLECTION_MOBILE_MONEY", "COLLECTION_BANK_TRANSFER"}
	payoutCapabilities     = []string{"PAYOUT_BANK", "PAYOUT_MOBILE_MONEY"}
)

func collectionCapabilityFor(methodType string) string {
	switch methodType {
	case "CARD", "DIGITAL_WALLET": // wallets settle over card rails
		return "COLLECTION_CARD"
	case "MOBILE_MONEY":
		return "COLLECTION_MOBILE_MONEY"
	case "BANK":
		return "COLLECTION_BANK_TRANSFER"
	}
	return ""
}

func payoutCapabilityFor(methodType string) string {
	switch methodType {
	case "BANK":
		return "PAYOUT_BANK"
	case "MOBILE_MONEY":
		return "PAYOUT_MOBILE_MONEY"
	}
	return ""
}

func check(reasons []string) Check {
	if reasons == nil {
		reasons = []string{}
	}
	return Check{Ready: len(reasons) == 0, Reasons: reasons}
}

// dedupe keeps each reason's first occurrence, as [...new Set(arr)].
func dedupe(in []string) []string {
	out := []string{}
	for _, r := range in {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// environmentActivatable is lib/environment.ts: production runs LIVE
// accounts only, every other deployment TEST only.
func environmentActivatable(environment string, production bool) bool {
	if production {
		return environment == "LIVE"
	}
	return environment == "TEST"
}

func accountUnusableReasons(a *Account, production bool) []string {
	var reasons []string
	if a.Status != "ACTIVE" {
		reasons = append(reasons, "PROVIDER_ACCOUNT_NOT_ACTIVE")
	}
	if a.ProviderStatus != "" && a.ProviderStatus != "ACTIVE" {
		reasons = append(reasons, "PROVIDER_INACTIVE")
	}
	if !environmentActivatable(a.Environment, production) {
		reasons = append(reasons, "PROVIDER_ENVIRONMENT_MISMATCH")
	}
	if !a.AdapterAvailable {
		reasons = append(reasons, "PROVIDER_ADAPTER_UNAVAILABLE")
	}
	if !a.CredentialsResolvable {
		reasons = append(reasons, "PROVIDER_CREDENTIALS_UNRESOLVED")
	}
	return reasons
}

func baseReasons(in Inputs) []string {
	if in.Config == nil {
		return []string{"FINANCIAL_CONFIG_MISSING"} // nothing else is meaningful
	}
	var reasons []string
	if in.Config.Status != "ACTIVE" {
		reasons = append(reasons, "FINANCIAL_CONFIG_NOT_ACTIVE")
	}
	switch {
	case in.Config.CurrencyCode == nil || *in.Config.CurrencyCode == "":
		reasons = append(reasons, "CURRENCY_NOT_CONFIGURED")
	case in.Currency == nil:
		reasons = append(reasons, "CURRENCY_NOT_CONFIGURED")
	case in.Currency.Status != "ACTIVE":
		reasons = append(reasons, "CURRENCY_INACTIVE")
	}
	return reasons
}

// evaluateMethodRouting decides whether at least one method of a direction is
// wired to a usable account that enables the capability its type needs,
// emitting the most specific reason when not.
func evaluateMethodRouting(methods []Method, kindCapabilities []string, capabilityFor func(string) string,
	noValidMethod, notWired, noCapability string, production bool) []string {
	var reasons []string
	var serviceable, wired, wiredMethods, capMatched, usable []Method
	for _, m := range methods {
		if capabilityFor(m.Type) != "" {
			serviceable = append(serviceable, m)
			if m.Account != nil {
				wired = append(wired, m)
			}
		}
		if m.Account != nil {
			wiredMethods = append(wiredMethods, m)
		}
	}
	anyKindCapability := false
	for _, m := range wiredMethods {
		for _, c := range kindCapabilities {
			if slices.Contains(m.Account.EnabledCapabilities, c) {
				anyKindCapability = true
			}
		}
	}
	if len(wiredMethods) > 0 && !anyKindCapability {
		reasons = append(reasons, noCapability)
	}
	for _, m := range wired {
		if slices.Contains(m.Account.EnabledCapabilities, capabilityFor(m.Type)) {
			capMatched = append(capMatched, m)
		}
	}
	for _, m := range capMatched {
		if len(accountUnusableReasons(m.Account, production)) == 0 {
			usable = append(usable, m)
		}
	}
	if len(usable) == 0 {
		switch {
		case len(capMatched) > 0:
			// Wired to a capability-matched account that is unhealthy: say why.
			reasons = append(reasons, accountUnusableReasons(capMatched[0].Account, production)...)
		case len(serviceable) > 0 && len(wired) == 0:
			reasons = append(reasons, notWired)
		default:
			reasons = append(reasons, noValidMethod)
		}
	}
	return reasons
}

// bankVerificationReasons: MANUAL mode is ready once config and currency
// hold; PROVIDER mode needs a usable account with BANK_ACCOUNT_RESOLUTION.
func bankVerificationReasons(in Inputs, production bool) []string {
	reasons := slices.Clone(baseReasons(in))
	if in.Config != nil && in.Config.BankVerificationMode == "MANUAL" {
		return dedupe(reasons)
	}
	a := in.BankVerificationAccount
	if a == nil {
		return dedupe(append(reasons, "PROVIDER_ACCOUNT_NOT_CONFIGURED"))
	}
	if !slices.Contains(a.EnabledCapabilities, "BANK_ACCOUNT_RESOLUTION") {
		reasons = append(reasons, "NO_BANK_VERIFICATION_CAPABILITY")
	}
	return dedupe(append(reasons, accountUnusableReasons(a, production)...))
}

// Compute is computeFinancialReadiness. production is the Express backend's
// NODE_ENV === "production" (Go: APP_ENV=production).
func Compute(countryID string, in Inputs, production bool) Readiness {
	base := baseReasons(in)

	collection := slices.Clone(base)
	if in.Config != nil && !in.Config.CollectionsEnabled {
		collection = append(collection, "COLLECTIONS_DISABLED")
	}
	collection = append(collection, evaluateMethodRouting(in.InboundMethods, collectionCapabilities, collectionCapabilityFor,
		"NO_VALID_INBOUND_PAYMENT_METHOD", "NO_INBOUND_METHOD_WIRED_TO_PROVIDER", "NO_COLLECTION_CAPABILITY", production)...)

	payout := slices.Clone(base)
	if in.Config != nil && !in.Config.PayoutsEnabled {
		payout = append(payout, "PAYOUTS_DISABLED")
	}
	payout = append(payout, evaluateMethodRouting(in.OutboundMethods, payoutCapabilities, payoutCapabilityFor,
		"NO_VALID_OUTBOUND_PAYOUT_METHOD", "NO_OUTBOUND_METHOD_WIRED_TO_PROVIDER", "NO_PAYOUT_CAPABILITY", production)...)
	// A BANK payout method also needs bank-account verification to be routable.
	if slices.ContainsFunc(in.OutboundMethods, func(m Method) bool { return m.Type == "BANK" }) &&
		len(bankVerificationReasons(in, production)) > 0 {
		payout = append(payout, "NO_BANK_VERIFICATION_CAPABILITY")
	}

	bank := check(dedupe(bankVerificationReasons(in, production)))
	c, p := check(dedupe(collection)), check(dedupe(payout))
	all := append(append(slices.Clone(c.Reasons), p.Reasons...), bank.Reasons...)
	return Readiness{
		CountryID:        countryID,
		Collection:       c,
		Payout:           p,
		BankVerification: bank,
		FinanciallyReady: c.Ready && p.Ready,
		Reasons:          dedupe(all),
	}
}
