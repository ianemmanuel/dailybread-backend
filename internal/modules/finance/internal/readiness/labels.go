package readiness

// Labels is FINANCIAL_READINESS_REASON_LABELS (@repo/types enums/finance.ts):
// the phrase the country writes put in their refusal messages. Held equal to
// the TypeScript table by TestLabelsMatchRepoTypes.
var Labels = map[string]string{
	"FINANCIAL_CONFIG_MISSING":             "financial configuration not created",
	"FINANCIAL_CONFIG_NOT_ACTIVE":          "financial configuration not activated",
	"CURRENCY_NOT_CONFIGURED":              "currency not configured",
	"CURRENCY_INACTIVE":                    "configured currency is inactive",
	"PROVIDER_ACCOUNT_NOT_CONFIGURED":      "no active payment-provider account",
	"PROVIDER_ACCOUNT_NOT_ACTIVE":          "payment-provider account not activated",
	"PROVIDER_INACTIVE":                    "payment provider is inactive",
	"PROVIDER_ENVIRONMENT_MISMATCH":        "provider account environment does not match this deployment",
	"COLLECTIONS_DISABLED":                 "customer collections disabled",
	"NO_COLLECTION_CAPABILITY":             "no collection capability enabled",
	"NO_VALID_INBOUND_PAYMENT_METHOD":      "no usable customer payment method",
	"PAYOUTS_DISABLED":                     "merchant payouts disabled",
	"NO_PAYOUT_CAPABILITY":                 "no payout capability enabled",
	"NO_VALID_OUTBOUND_PAYOUT_METHOD":      "no usable merchant payout method",
	"NO_BANK_VERIFICATION_CAPABILITY":      "bank-account verification not available",
	"PROVIDER_ADAPTER_UNAVAILABLE":         "no integration is available for the configured provider",
	"PROVIDER_CREDENTIALS_UNRESOLVED":      "payment-provider credentials are not configured",
	"NO_INBOUND_METHOD_WIRED_TO_PROVIDER":  "no customer payment method is wired to the provider account",
	"NO_OUTBOUND_METHOD_WIRED_TO_PROVIDER": "no merchant payout method is wired to the provider account",
}

// Describe is describeFinancialReadinessReasons: each reason's label, in order.
// An unknown reason is JavaScript's undefined, which Array.join renders as "".
func Describe(reasons []string) []string {
	out := make([]string, len(reasons))
	for i, r := range reasons {
		out[i] = Labels[r]
	}
	return out
}
