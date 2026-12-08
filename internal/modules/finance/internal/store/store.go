// Package store loads the inputs of the read-only finance readiness copy, as
// loadReadinessInputs (finance.readiness.service.ts) does, and the checklist's
// payment-method counts.
//
// TEMPORARY (Go ADR-0003 decision 10): removed when the Finance module moves
// to Go.
package store

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/readiness"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance/internal/store/sqlc"
)

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// Environment is what readiness needs from the deployment.
type Environment struct {
	// Production is NODE_ENV === "production" in Express (APP_ENV here):
	// only LIVE provider accounts are activatable there, TEST elsewhere.
	Production bool
	// SecretNames are the names of the set FINANCE_PROVIDER_SECRET__*
	// variables (config.FinanceProviderSecretNames). Never their values.
	SecretNames []string
	// SecretPrefix is config.FinanceProviderSecretPrefix.
	SecretPrefix string
}

// registeredAdapters is the Express backend's provider registry as booted
// (finance/providers/register-adapters.ts): the providers with an adapter.
// Keep in step with that file until Finance moves to Go.
var registeredAdapters = map[string]bool{"FLUTTERWAVE": true, "DLOCAL": true}

// Store reads readiness inputs.
type Store struct {
	q   *sqlc.Queries
	env Environment
}

// New reads through db.
func New(db DB, env Environment) *Store { return &Store{q: sqlc.New(db), env: env} }

// PaymentMethodCounts are a country's ACTIVE CountryPaymentMethods per direction.
type PaymentMethodCounts struct{ Inbound, Outbound int }

// ActivePaymentMethodCounts counts a country's ACTIVE payment methods.
func (s *Store) ActivePaymentMethodCounts(ctx context.Context, countryID string) (PaymentMethodCounts, error) {
	rows, err := s.q.ActivePaymentMethodCounts(ctx, countryID)
	if err != nil {
		return PaymentMethodCounts{}, err
	}
	var c PaymentMethodCounts
	for _, r := range rows {
		switch r.Direction {
		case "INBOUND":
			c.Inbound = int(r.Count)
		case "OUTBOUND":
			c.Outbound = int(r.Count)
		}
	}
	return c, nil
}

// Readiness is getFinancialReadiness.
func (s *Store) Readiness(ctx context.Context, countryID string) (readiness.Readiness, error) {
	in, err := s.inputs(ctx, countryID)
	if err != nil {
		return readiness.Readiness{}, err
	}
	return readiness.Compute(countryID, in, s.env.Production), nil
}

func (s *Store) inputs(ctx context.Context, countryID string) (readiness.Inputs, error) {
	var in readiness.Inputs

	countryCode, err := s.q.CountryCurrencyCode(ctx, countryID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return in, err
	}
	cfg, err := s.q.FinancialConfig(ctx, countryID)
	hasConfig := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return in, err
	}
	methods, err := s.q.ActiveCountryPaymentMethods(ctx, countryID)
	if err != nil {
		return in, err
	}

	// Every account any binding names, and every method's type, in one read each.
	var accountIDs, methodIDs []string
	for _, m := range methods {
		methodIDs = append(methodIDs, m.PaymentMethodId)
		if m.CountryProviderAccountId.Valid {
			accountIDs = append(accountIDs, m.CountryProviderAccountId.String)
		}
	}
	if hasConfig && cfg.BankVerificationProviderAccountId.Valid {
		accountIDs = append(accountIDs, cfg.BankVerificationProviderAccountId.String)
	}
	types := map[string]string{}
	if len(methodIDs) > 0 {
		rows, err := s.q.PaymentMethodTypes(ctx, methodIDs)
		if err != nil {
			return in, err
		}
		for _, r := range rows {
			types[r.ID] = r.Type
		}
	}
	accounts := map[string]*readiness.Account{}
	if len(accountIDs) > 0 {
		rows, err := s.q.ProviderAccounts(ctx, accountIDs)
		if err != nil {
			return in, err
		}
		for _, r := range rows {
			accounts[r.ID] = &readiness.Account{
				Status:                r.Status,
				ProviderStatus:        r.ProviderStatus,
				Environment:           r.Environment,
				EnabledCapabilities:   r.EnabledCapabilities,
				AdapterAvailable:      registeredAdapters[strings.ToUpper(r.ProviderCode)],
				CredentialsResolvable: s.credentialsResolvable(r.SecretAlias),
			}
		}
	}
	account := func(id string, valid bool) *readiness.Account {
		if !valid {
			return nil
		}
		return accounts[id]
	}

	in.InboundMethods, in.OutboundMethods = []readiness.Method{}, []readiness.Method{}
	for _, m := range methods {
		rm := readiness.Method{Type: types[m.PaymentMethodId],
			Account: account(m.CountryProviderAccountId.String, m.CountryProviderAccountId.Valid)}
		switch m.Direction {
		case "INBOUND":
			in.InboundMethods = append(in.InboundMethods, rm)
		case "OUTBOUND":
			in.OutboundMethods = append(in.OutboundMethods, rm)
		}
	}

	// The currency: the config's own when it names one, else the country's
	// (config?.currency ?? country?.currencyRef).
	currencyCode := countryCode
	if hasConfig && cfg.CurrencyCode.Valid {
		currencyCode = cfg.CurrencyCode
	}
	if currencyCode.Valid {
		st, err := s.q.CurrencyStatus(ctx, currencyCode.String)
		switch {
		case err == nil:
			in.Currency = &readiness.Currency{Status: st}
		case !errors.Is(err, pgx.ErrNoRows):
			return in, err
		}
	}

	if hasConfig {
		var code *string
		if currencyCode.Valid {
			c := currencyCode.String
			code = &c
		}
		in.Config = &readiness.Config{
			Status:               cfg.Status,
			CurrencyCode:         code,
			CollectionsEnabled:   cfg.CollectionsEnabled,
			PayoutsEnabled:       cfg.PayoutsEnabled,
			BankVerificationMode: cfg.BankVerificationMode,
		}
		in.BankVerificationAccount = account(cfg.BankVerificationProviderAccountId.String, cfg.BankVerificationProviderAccountId.Valid)
	}
	return in, nil
}

// credentialsResolvable is EnvProviderSecretsResolver.has(alias): some set
// variable is named FINANCE_PROVIDER_SECRET__<ALIAS_TOKEN>__<KEY>.
func (s *Store) credentialsResolvable(alias string) bool {
	needle := s.env.SecretPrefix + aliasToken(alias) + "__"
	for _, n := range s.env.SecretNames {
		if strings.HasPrefix(n, needle) {
			return true
		}
	}
	return false
}

// aliasToken is alias.trim().toUpperCase().replace(/[^A-Z0-9]+/g, "_").
func aliasToken(alias string) string {
	up := strings.ToUpper(strings.TrimFunc(alias, isJSSpace))
	var b strings.Builder
	inRun := false
	for _, r := range up {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			inRun = false
			continue
		}
		if !inRun {
			b.WriteByte('_')
			inRun = true
		}
	}
	return b.String()
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}
