package config

import (
	"strings"
	"unicode"
)

// FinanceProviderSecretPrefix starts the name of every payment-provider
// credential variable, the Express backend's convention
// (finance/secrets/provider-secrets.resolver.ts):
//
//	FINANCE_PROVIDER_SECRET__<ALIAS_UPPER>__<KEY_UPPER>=<value>
//
// TEMPORARY (Go ADR-0003 decision 10): Go reads these only to tell whether a
// provider account's alias has credentials, for the read-only finance
// readiness copy. It never reads a value. Removed when the Finance module
// moves to Go, which then owns provider credentials.
const FinanceProviderSecretPrefix = "FINANCE_PROVIDER_SECRET__"

// providerSecretNames returns the names of the provider credential variables
// in environ ("KEY=value" pairs) whose value is not blank, as the Express
// resolver's has() counts them. Values are dropped here and never kept.
func providerSecretNames(environ []string) []string {
	var names []string
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, FinanceProviderSecretPrefix) {
			continue
		}
		if strings.TrimFunc(v, isJSSpace) == "" { // JavaScript's value.trim() === ""
			continue
		}
		names = append(names, k)
	}
	return names
}

// isJSSpace is the set String.prototype.trim removes: Unicode Zs, the ASCII
// controls below, BOM, LINE SEPARATOR and PARAGRAPH SEPARATOR.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}
