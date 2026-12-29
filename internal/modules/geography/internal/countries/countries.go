// Package countries serves Geography's country reads (Go ADR-0003, slice 3),
// each a port of its Express original with the same response bytes:
//
//	C1 GET /api/admin/v1/countries            getCountriesByStatus (admin.country.service.ts)
//	C3 GET /api/admin/v1/countries/{ref}      getCountry
//	P7 GET /api/meta/v1/countries             getOnboardingCountries (meta/controllers/countries)
//
// Two differences from Express, both deliberate:
//   - a country outside the admin's scope is 404 NOT_FOUND "Country not
//     found", the same bytes as an unknown one, where Express answered 403
//     SCOPE_FORBIDDEN (G-5);
//   - a MARKET-scoped admin sees its area's country's fields and that
//     country's ACTIVE cities only: no `_count` in C1, no `checklist` in C3
//     (slice 13 decision 5, as decision 9 was for CITY). Express has no MARKET
//     counterpart. The ERP's country page already reads a missing checklist
//     as an empty one.
//
// Counts and the launch checklist's inputs come from their owners'
// contracts (Merchant Management, Compliance, Finance), declared below and
// wired in internal/app.
package countries

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/jsnum"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Merchants is what the country routes read from Merchant Management.
type Merchants interface {
	MerchantAccountCounts(ctx context.Context, countryIDs []string) (map[string]int, error)
	MerchantTypeLinkCounts(ctx context.Context, countryIDs []string) (map[string]merchant.MerchantTypeLinkCounts, error)
	CountriesOfferingMerchantTypes(ctx context.Context) ([]string, error)
	ActiveMerchantAccountCount(ctx context.Context, countryID string) (int, error)
}

// DocumentTypes is what the country routes read from Compliance.
type DocumentTypes interface {
	DocumentTypeCounts(ctx context.Context, countryIDs []string) (map[string]compliance.DocumentTypeCounts, error)
}

// Finance is what the launch checklist reads from Finance (its TEMPORARY
// read-only readiness copy, decision 10).
type Finance interface {
	ActivePaymentMethodCounts(ctx context.Context, countryID string) (finance.PaymentMethodCounts, error)
	FinancialReadiness(ctx context.Context, countryID string) (finance.Readiness, error)
}

// Allergens is what the country routes read from Catalogue: whether a country's
// allergen list stands approved, without which it is not opened to customers.
type Allergens interface {
	AllergensApproved(ctx context.Context, db store.DB, countryID string) (bool, error)
	// HoldAllergenApproval is the same, and keeps the answer true until tx ends.
	HoldAllergenApproval(ctx context.Context, tx store.DB, countryID string) (bool, error)
}

// Handlers serves the routes.
type Handlers struct {
	// Allergens is Catalogue; without it no country is opened to customers.
	Allergens     Allergens
	Store         *store.Countries
	Merchants     Merchants
	DocumentTypes DocumentTypes
	Finance       Finance
	// Outbox delivers geography.country.changed right after a write commits;
	// nil (tests): enqueued only, the worker delivers.
	Outbox *outbox.Outbox
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

var (
	errCountryNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Country not found")
	errInvalidStatus   = httpx.NewError(http.StatusBadRequest, "INVALID_STATUS", "status must be 'ACTIVE' or 'INACTIVE'")
	// What Express's error handler makes of the Prisma errors bad paging
	// causes: a NaN skip/take or an array search is a PrismaClientValidationError
	// (400); a negative skip is an unmapped engine error (500).
	errPrismaValidation = httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "Invalid data provided.")
	errPrismaUnknown    = httpx.NewError(http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error.")

	uuidRE = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// authority is the calling admin's scope; the policy has already required
// settings:geography:read, so the scope is valid.
func authority(r *http.Request) (iam.Scope, store.Scope) {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	s := au.Scope
	args := s.Args()
	ss := store.Scope{Global: args.Global, CountryIDs: args.CountryIDs}
	if s.Tier() == iam.TierMarket {
		ss.MarketCountryIDs = []string{s.MarketCountryID()}
	}
	return s, ss
}

// countriesWide reports whether the scope sees country-wide data: counts and
// the launch checklist. Only GLOBAL and COUNTRY do; a MARKET scope reads its
// area's country's identity fields only (slice 13 decision 5, as decision 9
// was for CITY). An allowlist, so no other tier is ever country-wide.
func countriesWide(s iam.Scope) bool { return s.IsCountryWide() }

// ---- C1 ---------------------------------------------------------------------

type countryCounts struct {
	Cities        int `json:"cities"`
	Merchants     int `json:"merchants"`
	MerchantTypes int `json:"merchantTypes"`
	DocumentTypes int `json:"documentTypes"`
}

type countrySummary struct {
	ID                         string         `json:"id"`
	Name                       string         `json:"name"`
	Slug                       string         `json:"slug"`
	Code                       string         `json:"code"`
	Currency                   string         `json:"currency"`
	PhoneCode                  string         `json:"phoneCode"`
	Timezones                  []string       `json:"timezones"`
	Status                     string         `json:"status"`
	CreatedAt                  httpx.Time     `json:"createdAt"`
	ReadyForMerchantOnboarding bool           `json:"readyForMerchantOnboarding"`
	ReadyForCustomerOperations bool           `json:"readyForCustomerOperations"`
	Count                      *countryCounts `json:"_count,omitempty"`
}

type countryList struct {
	Countries  []countrySummary `json:"countries"`
	Total      int              `json:"total"`
	Page       jsnum.Number     `json:"page"`
	PageSize   jsnum.Number     `json:"pageSize"`
	TotalPages jsnum.Number     `json:"totalPages"`
}

// queryValue is req.query[key] under Express 5's simple parser: absent,
// a string, or (repeated) an array, which the controllers see as String(arr).
func queryValue(r *http.Request, key string) (v string, isArray, ok bool) {
	vs, ok := r.URL.Query()[key]
	if !ok || len(vs) == 0 {
		return "", false, false
	}
	return strings.Join(vs, ","), len(vs) > 1, true
}

// pagingParam is the controller's `v ? parseInt(v) : undefined`: an empty
// string is undefined; anything else, an array included, is parsed.
func pagingParam(r *http.Request, key string, def float64) float64 {
	v, isArray, ok := queryValue(r, key)
	if !ok || (v == "" && !isArray) {
		return def
	}
	return jsnum.ParseInt(v, 0)
}

// List serves C1.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	status, statusArray, hasStatus := queryValue(r, "status")
	if hasStatus && (statusArray || (status != "" && status != "ACTIVE" && status != "INACTIVE")) {
		return errInvalidStatus
	}
	page := pagingParam(r, "page", 1)
	pageSize := pagingParam(r, "pageSize", 10)
	search, searchArray, hasSearch := queryValue(r, "search")

	skip, take := (page-1)*pageSize, pageSize
	// Prisma validates the whole query first: a NaN, a value outside i64
	// (|x| >= 2^63, measured) or an array search is a validation error; only
	// then does the engine refuse a negative skip.
	const i64 = 1 << 63
	switch {
	case math.IsNaN(skip) || math.IsNaN(take) || math.Abs(skip) >= i64 || math.Abs(take) >= i64 || searchArray:
		return errPrismaValidation
	case skip < 0:
		return errPrismaUnknown
	}

	scope, sargs := authority(r)
	q := store.PageQuery{Scope: sargs, Skip: int64(skip), Take: int64(take)}
	if hasStatus && status != "" {
		q.Status = &status
	}
	if hasSearch && search != "" {
		q.Search = &search
	}
	rows, total, err := h.Store.Page(r.Context(), q)
	if err != nil {
		return err
	}

	out := countryList{Countries: make([]countrySummary, 0, len(rows)), Total: total,
		Page: jsnum.Number(page), PageSize: jsnum.Number(pageSize),
		TotalPages: jsnum.Number(math.Ceil(float64(total) / pageSize))}
	ids := make([]string, 0, len(rows))
	for _, c := range rows {
		ids = append(ids, c.ID)
		out.Countries = append(out.Countries, countrySummary{
			ID: c.ID, Name: c.Name, Slug: c.Slug, Code: c.Code, Currency: c.Currency, PhoneCode: c.PhoneCode,
			Timezones: timezones(c.Timezones), Status: c.Status, CreatedAt: httpx.Time(c.CreatedAt.Time),
			ReadyForMerchantOnboarding: c.ReadyForMerchantOnboarding, ReadyForCustomerOperations: c.ReadyForCustomerOperations,
		})
	}
	if countriesWide(scope) && len(ids) > 0 {
		ctx := r.Context()
		cities, err := h.Store.CityCounts(ctx, ids)
		if err != nil {
			return err
		}
		accounts, err := h.Merchants.MerchantAccountCounts(ctx, ids)
		if err != nil {
			return err
		}
		types, err := h.Merchants.MerchantTypeLinkCounts(ctx, ids)
		if err != nil {
			return err
		}
		docs, err := h.DocumentTypes.DocumentTypeCounts(ctx, ids)
		if err != nil {
			return err
		}
		for i := range out.Countries {
			id := out.Countries[i].ID
			out.Countries[i].Count = &countryCounts{Cities: cities[id].Total, Merchants: accounts[id],
				MerchantTypes: types[id].Total, DocumentTypes: docs[id].Total}
		}
	}
	return httpx.Success(w, http.StatusOK, "Countries fetched", out)
}

// ---- C3 ---------------------------------------------------------------------

// city is a City as a locality (Go ADR-0003 §2.3): the name, the map centre
// and whether it is offered. Slug, code, timezone and boundary are legacy
// columns Go no longer serves (geography slice 11; slice 12 drops them).
type city struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type checklist struct {
	MerchantTypeCount          int `json:"merchantTypeCount"`
	DocumentTypeCount          int `json:"documentTypeCount"`
	OutboundPaymentMethodCount int `json:"outboundPaymentMethodCount"`
	InboundPaymentMethodCount  int `json:"inboundPaymentMethodCount"`
	// AuthorizedAreaCount is the country's authorized, non-retired marketplace
	// areas: the launch checklist's market gate (decision 11; it replaced the
	// city count, a city being a locality and not a market).
	AuthorizedAreaCount       int      `json:"authorizedAreaCount"`
	FinanciallyReady          bool     `json:"financiallyReady"`
	FinancialReadinessReasons []string `json:"financialReadinessReasons"`
	ReadyToActivate           bool     `json:"readyToActivate"`
	// AllergensApproved: a review of the country's allergen list stands (menu
	// architecture §5.3). Merchants are onboarded without one; customers are not
	// let in, so it is no part of ReadyToActivate.
	AllergensApproved bool `json:"allergensApproved"`
}

// countryDetail is every Country column in schema order (Prisma's findUnique
// with include), then the cities and the checklist.
type countryDetail struct {
	ID                          string      `json:"id"`
	Name                        string      `json:"name"`
	Code                        string      `json:"code"`
	Slug                        string      `json:"slug"`
	Currency                    string      `json:"currency"`
	CurrencySymbol              *string     `json:"currencySymbol"`
	CurrencyCode                *string     `json:"currencyCode"`
	PhoneCode                   string      `json:"phoneCode"`
	Timezones                   []string    `json:"timezones"`
	Status                      string      `json:"status"`
	CreatedByAdminID            *string     `json:"createdByAdminId"`
	CreatedAt                   httpx.Time  `json:"createdAt"`
	UpdatedAt                   httpx.Time  `json:"updatedAt"`
	ReadyForMerchantOnboarding  bool        `json:"readyForMerchantOnboarding"`
	MerchantOnboardingReadyAt   *httpx.Time `json:"merchantOnboardingReadyAt"`
	MerchantOnboardingReadyByID *string     `json:"merchantOnboardingReadyById"`
	ReadyForCustomerOperations  bool        `json:"readyForCustomerOperations"`
	CustomerOperationsReadyAt   *httpx.Time `json:"customerOperationsReadyAt"`
	CustomerOperationsReadyByID *string     `json:"customerOperationsReadyById"`
	OutletInspectionPolicy      string      `json:"outletInspectionPolicy"`
	Cities                      []city      `json:"cities"`
	Checklist                   *checklist  `json:"checklist,omitempty"`
}

// Get serves C3.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	ref := r.PathValue("countryRef")
	scope, sargs := authority(r)
	c, err := h.Store.ByRef(ctx, ref, uuidRE.MatchString(ref), sargs)
	if errors.Is(err, database.ErrNotFound) {
		return errCountryNotFound
	}
	if err != nil {
		return err
	}
	cityRows, err := h.Store.Cities(ctx, c.ID, !countriesWide(scope))
	if err != nil {
		return err
	}
	out := countryDetail{
		ID: c.ID, Name: c.Name, Code: c.Code, Slug: c.Slug, Currency: c.Currency,
		CurrencySymbol: textPtr(c.CurrencySymbol), CurrencyCode: textPtr(c.CurrencyCode), PhoneCode: c.PhoneCode,
		Timezones: timezones(c.Timezones), Status: c.Status, CreatedByAdminID: textPtr(c.CreatedByAdminId),
		CreatedAt: httpx.Time(c.CreatedAt.Time), UpdatedAt: httpx.Time(c.UpdatedAt.Time),
		ReadyForMerchantOnboarding: c.ReadyForMerchantOnboarding, MerchantOnboardingReadyAt: timePtr(c.MerchantOnboardingReadyAt),
		MerchantOnboardingReadyByID: textPtr(c.MerchantOnboardingReadyById), ReadyForCustomerOperations: c.ReadyForCustomerOperations,
		CustomerOperationsReadyAt: timePtr(c.CustomerOperationsReadyAt), CustomerOperationsReadyByID: textPtr(c.CustomerOperationsReadyById),
		OutletInspectionPolicy: c.OutletInspectionPolicy, Cities: make([]city, 0, len(cityRows)),
	}
	for _, ci := range cityRows {
		out.Cities = append(out.Cities, city{
			ID: ci.ID, Name: ci.Name, Status: ci.Status, Latitude: floatPtr(ci.Latitude), Longitude: floatPtr(ci.Longitude),
		})
	}
	if countriesWide(scope) {
		if out.Checklist, err = h.checklist(ctx, c.ID); err != nil {
			return err
		}
	}
	return httpx.Success(w, http.StatusOK, "Country fetched", out)
}

// checklist is getCountryChecklistCounts.
func (h *Handlers) checklist(ctx context.Context, countryID string) (*checklist, error) {
	ids := []string{countryID}
	types, err := h.Merchants.MerchantTypeLinkCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	docs, err := h.DocumentTypes.DocumentTypeCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	methods, err := h.Finance.ActivePaymentMethodCounts(ctx, countryID)
	if err != nil {
		return nil, err
	}
	areas, err := h.Store.AuthorizedAreaCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	readiness, err := h.Finance.FinancialReadiness(ctx, countryID)
	if err != nil {
		return nil, err
	}
	c := &checklist{
		MerchantTypeCount:          types[countryID].Active,
		DocumentTypeCount:          docs[countryID].Active,
		OutboundPaymentMethodCount: methods.Outbound,
		InboundPaymentMethodCount:  methods.Inbound,
		AuthorizedAreaCount:        areas[countryID],
		FinanciallyReady:           readiness.FinanciallyReady,
		FinancialReadinessReasons:  readiness.Reasons,
	}
	if h.Allergens != nil {
		if c.AllergensApproved, err = h.Allergens.AllergensApproved(ctx, h.Store.DB(), countryID); err != nil {
			return nil, err
		}
	}
	c.ReadyToActivate = c.MerchantTypeCount > 0 && c.DocumentTypeCount > 0 && c.OutboundPaymentMethodCount > 0 &&
		c.AuthorizedAreaCount > 0 && c.FinanciallyReady
	return c, nil
}

// ---- P7 ---------------------------------------------------------------------

type onboardingCountry struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Code           string  `json:"code"`
	Currency       string  `json:"currency"`
	PhoneCode      string  `json:"phoneCode"`
	CurrencySymbol *string `json:"currencySymbol"`
}

// Onboarding serves P7: the countries a merchant can apply in (ACTIVE, with
// at least one merchant type on offer), for any signed-in merchant user.
func (h *Handlers) Onboarding(w http.ResponseWriter, r *http.Request) error {
	ids, err := h.Merchants.CountriesOfferingMerchantTypes(r.Context())
	if err != nil {
		return err
	}
	rows, err := h.Store.Onboarding(r.Context(), ids)
	if err != nil {
		return err
	}
	out := make([]onboardingCountry, 0, len(rows))
	for _, c := range rows {
		out = append(out, onboardingCountry{ID: c.ID, Name: c.Name, Code: c.Code, Currency: c.Currency,
			PhoneCode: c.PhoneCode, CurrencySymbol: textPtr(c.CurrencySymbol)})
	}
	return httpx.OK(w, struct {
		Countries []onboardingCountry `json:"countries"`
	}{out})
}
