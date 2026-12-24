// Package requirements is the ERP's configuration of document types and their
// versioned rules (architecture §5.2). A rule is one lineage (ruleId) for one
// document type and one applicability (city, business type, operating format,
// each or none); changing it closes the version in force and adds the next.
// No version is ever rewritten, so what was asked at any past instant can be
// read back.
package requirements

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Handlers serve /api/admin/v1/document-types.
type Handlers struct {
	Store     *store.Store
	Admins    ports.Admins
	Merchants ports.Merchants
	Countries ports.Countries
	Proofs    ports.PayoutProofs
	Now       func() time.Time
}

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errType       = refuse(404, "NOT_FOUND", "Document type not found")
	errRule       = refuse(404, "NOT_FOUND", "Requirement not found")
	errCountry    = refuse(404, "NOT_FOUND", "Country not found")
	errNoCountry  = refuse(400, "MISSING_FIELDS", "countryId is required")
	errReason     = refuse(400, "REASON_REQUIRED", "A reason of at least 5 characters is required")
	errNoChange   = refuse(400, "NO_CHANGE", "Nothing would change")
	errAssigned   = refuse(409, "ALREADY_ASSIGNED", "This document type already has a requirement for exactly this city, business type and operating format. Edit that one.")
	errVersion    = refuse(409, "REQUIREMENT_CHANGED", "This requirement was changed by someone else. Reload and try again.")
	errEnded      = refuse(409, "REQUIREMENT_ENDED", "This requirement has ended. Add a new one instead.")
	errInactive   = refuse(409, "DOCUMENT_TYPE_INACTIVE", "This document type is inactive. Activate it first.")
	errPayout     = refuse(400, "INVALID_SCOPE", "Payout account proofs are Finance's: they have no requirements here")
	errScope      = refuse(400, "INVALID_SCOPE", "scope must be MERCHANT or OUTLET. A city's own requirement is an OUTLET requirement for that city.")
	errScopeInUse = refuse(409, "SCOPE_CHANGE_BLOCKED", "Documents of this type have been uploaded, so its scope can no longer change. Deactivate it and create another.")
	errPast       = refuse(400, "EFFECTIVE_FROM_PAST", "effectiveFrom cannot be in the past: what applied then is history")
	errCity       = refuse(400, "CITY_COUNTRY_MISMATCH", "That city is not in this country")
	errKind       = refuse(400, "MERCHANT_TYPE_NOT_FOUND", "That business type does not exist")
	errFormat     = refuse(400, "OPERATING_FORMAT_NOT_FOUND", "That operating format does not exist")
)

func text(p *string, field string, limit int, errs *[]httpx.FieldError) {
	if p == nil {
		return
	}
	if *p = strings.TrimSpace(*p); len([]rune(*p)) > limit {
		*errs = append(*errs, httpx.FieldError{Field: field, Message: fmt.Sprintf("must be at most %d characters", limit)})
	}
}

// ruleBody is a requirement's terms.
type ruleBody struct {
	CityID             string     `json:"cityId"`
	MerchantTypeID     string     `json:"merchantTypeId"`
	OperatingFormatID  string     `json:"operatingFormatId"`
	Required           *bool      `json:"isRequired"`
	LegallyMandatory   bool       `json:"legallyMandatory"`
	VerificationMethod string     `json:"verificationMethod"`
	Severity           string     `json:"severity"`
	RequiresExpiry     *bool      `json:"requiresExpiry"`
	WarningDays        *int       `json:"expiryWarningDays"`
	GraceDays          *int       `json:"gracePeriodDays"`
	Action             string     `json:"enforcementAction"`
	EffectiveFrom      *time.Time `json:"effectiveFrom"`
	Reason             string     `json:"changeReason"`
	// Version is the version an edit was made from.
	Version int `json:"version"`
	// Impact is whom the admin saw a serious change reaches (impact.go).
	Impact *Reach `json:"acknowledgedImpact"`
}

func orDefault(v *string, d string) {
	if *v == "" {
		*v = d
	}
}

// Validate implements httpx.Validator: it fills the defaults (Express's, and
// no grace for what the law requires) and checks the values.
func (b *ruleBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	bad := func(f, m string) { errs = append(errs, httpx.FieldError{Field: f, Message: m}) }
	yes, warn, grace := true, 30, 0
	if b.Required == nil {
		b.Required = &yes
	}
	if b.RequiresExpiry == nil {
		b.RequiresExpiry = &yes
	}
	if b.WarningDays == nil {
		b.WarningDays = &warn
	}
	if b.GraceDays == nil {
		b.GraceDays = &grace
	}
	orDefault(&b.VerificationMethod, "MANUAL")
	orDefault(&b.Severity, "MEDIUM")
	orDefault(&b.Action, rules.Warn)
	if !slices.Contains([]string{"MANUAL", "EXTERNAL", "HYBRID"}, b.VerificationMethod) {
		bad("verificationMethod", "must be MANUAL, EXTERNAL or HYBRID")
	}
	if !slices.Contains([]string{"LOW", "MEDIUM", "CRITICAL"}, b.Severity) {
		bad("severity", "must be LOW, MEDIUM or CRITICAL")
	}
	if !slices.Contains([]string{rules.Warn, rules.RestrictOrders, rules.SuspendOutlet, rules.SuspendMerchant}, b.Action) {
		bad("enforcementAction", "must be WARN, RESTRICT_ORDERS, SUSPEND_OUTLET or SUSPEND_MERCHANT")
	}
	if *b.WarningDays < 0 || *b.WarningDays > 365 {
		bad("expiryWarningDays", "must be 0 to 365")
	}
	if *b.GraceDays < 0 || *b.GraceDays > 365 {
		bad("gracePeriodDays", "must be 0 to 365")
	}
	if b.LegallyMandatory && !*b.Required {
		bad("isRequired", "what the law requires cannot be optional")
	}
	if b.LegallyMandatory && *b.GraceDays != 0 {
		bad("gracePeriodDays", "what the law requires has no grace period")
	}
	if b.Reason = strings.TrimSpace(b.Reason); len([]rune(b.Reason)) > 1000 {
		bad("changeReason", "must be at most 1000 characters")
	}
	return errs
}

// fits checks the terms against the document type's scope and country.
func (h *Handlers) fits(ctx context.Context, tx *store.Tx, b *ruleBody, d sqlc.DocumentTypeConfig) error {
	bad := func(f, m string) error { return httpx.Validation(httpx.FieldError{Field: f, Message: m}) }
	switch string(d.Scope) {
	case rules.ScopeMerchant:
		if b.CityID != "" {
			return bad("cityId", "a merchant is country-wide: only an outlet requirement can be for one city")
		}
		if b.OperatingFormatID != "" {
			return bad("operatingFormatId", "only an outlet has an operating format")
		}
		if b.Action == rules.SuspendOutlet {
			return bad("enforcementAction", "a merchant requirement suspends the merchant, not an outlet")
		}
	case rules.ScopeOutlet:
		if b.Action == rules.SuspendMerchant {
			return bad("enforcementAction", "an outlet requirement suspends the outlet, not the merchant")
		}
	case "CITY": // a legacy scope: give the type OUTLET scope first
		return errScope
	default:
		return errPayout
	}
	if b.CityID != "" {
		if ok, err := h.Countries.CityInCountry(ctx, tx.Tx, b.CityID, d.CountryId); err != nil {
			return err
		} else if !ok {
			return errCity
		}
	}
	if b.MerchantTypeID != "" {
		if ts, err := h.Merchants.BusinessTypes(ctx, tx.Tx, []string{b.MerchantTypeID}); err != nil {
			return err
		} else if !ts[b.MerchantTypeID].Live {
			return errKind
		}
	}
	if b.OperatingFormatID != "" {
		fs, err := h.Merchants.OperatingFormats(ctx, tx.Tx, []string{b.OperatingFormatID})
		if err != nil {
			return err
		}
		if _, ok := fs[b.OperatingFormatID]; !ok {
			return errFormat
		}
	}
	return nil
}

type typeBody struct {
	Name         *string   `json:"name"`
	Description  *string   `json:"description"`
	Scope        string    `json:"scope"`
	CountryID    string    `json:"countryId"`
	Instructions *string   `json:"instructions"`
	SampleURL    *string   `json:"sampleUrl"`
	Rule         *ruleBody `json:"requirement"`
}

func (b *typeBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	text(b.Name, "name", 120, &errs)
	text(b.Description, "description", 1000, &errs)
	text(b.Instructions, "instructions", 2000, &errs)
	text(b.SampleURL, "sampleUrl", 500, &errs)
	if b.SampleURL != nil && *b.SampleURL != "" && !strings.HasPrefix(*b.SampleURL, "https://") {
		errs = append(errs, httpx.FieldError{Field: "sampleUrl", Message: "must be an https:// address"})
	}
	if b.Name != nil && *b.Name == "" {
		errs = append(errs, httpx.FieldError{Field: "name", Message: "is required"})
	}
	if b.Rule != nil {
		errs = append(errs, b.Rule.Validate()...)
	}
	return errs
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// ─── Reading ─────────────────────────────────────────────────────────────────

type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func ref(id pgtype.Text, names map[string]string) *named {
	if !id.Valid {
		return nil
	}
	return &named{id.String, names[id.String]}
}

// labels name what rules are for.
type labels struct{ cities, types, formats map[string]string }

func (h *Handlers) labels(ctx context.Context, rows []sqlc.RulesOfTypesRow) (labels, error) {
	var cities, types, formats []string
	add := func(ids *[]string, id pgtype.Text) {
		if id.Valid && !slices.Contains(*ids, id.String) {
			*ids = append(*ids, id.String)
		}
	}
	for _, r := range rows {
		add(&cities, r.CityId)
		add(&types, r.MerchantTypeId)
		add(&formats, r.OperatingFormatId)
	}
	l, db := labels{types: map[string]string{}}, h.Store.DB()
	var err error
	if l.cities, err = h.Countries.CityNames(ctx, db, cities); err != nil {
		return l, err
	}
	if l.formats, err = h.Merchants.OperatingFormats(ctx, db, formats); err != nil {
		return l, err
	}
	ts, err := h.Merchants.BusinessTypes(ctx, db, types)
	for id, t := range ts {
		l.types[id] = t.Name
	}
	return l, err
}

// RuleView is one version of a rule.
type RuleView struct {
	ID                 string      `json:"id"`
	RuleID             string      `json:"ruleId"`
	Version            int         `json:"version"`
	City               *named      `json:"city"`
	MerchantType       *named      `json:"merchantType"`
	OperatingFormat    *named      `json:"operatingFormat"`
	Required           bool        `json:"isRequired"`
	LegallyMandatory   bool        `json:"legallyMandatory"`
	VerificationMethod string      `json:"verificationMethod"`
	Severity           string      `json:"severity"`
	RequiresExpiry     bool        `json:"requiresExpiry"`
	WarningDays        int         `json:"expiryWarningDays"`
	GraceDays          int         `json:"gracePeriodDays"`
	Action             string      `json:"enforcementAction"`
	EffectiveFrom      httpx.Time  `json:"effectiveFrom"`
	EffectiveTo        *httpx.Time `json:"effectiveTo"`
	// State is IN_FORCE, SCHEDULED, ENDED, or CANCELLED (never came into force).
	State     string     `json:"state"`
	Reason    *string    `json:"changeReason"`
	CreatedBy *string    `json:"createdByName"`
	CreatedAt httpx.Time `json:"createdAt"`

	typeID, createdBy string
}

func tm(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

func ruleView(r sqlc.RulesOfTypesRow, l labels, now time.Time) RuleView {
	from, to := r.EffectiveFrom.Time, store.Time(r.EffectiveTo)
	st := "IN_FORCE"
	switch {
	case to != nil && !to.After(from):
		st = "CANCELLED"
	case to != nil && !to.After(now):
		st = "ENDED"
	case from.After(now):
		st = "SCHEDULED"
	}
	return RuleView{ID: r.ID, RuleID: r.RuleId, Version: int(r.Version), City: ref(r.CityId, l.cities), MerchantType: ref(r.MerchantTypeId, l.types),
		OperatingFormat: ref(r.OperatingFormatId, l.formats), Required: r.IsRequired, LegallyMandatory: r.LegallyMandatory, VerificationMethod: r.VerificationMethod,
		Severity: r.Severity, RequiresExpiry: r.RequiresExpiry, WarningDays: int(r.ExpiryWarningDays), GraceDays: int(r.GracePeriodDays), Action: r.EnforcementAction,
		EffectiveFrom: httpx.Time(from), EffectiveTo: tm(to), State: st, Reason: store.Ptr(r.ChangeReason), CreatedAt: httpx.Time(r.CreatedAt.Time),
		typeID: r.DocumentTypeId, createdBy: r.CreatedByAdminId.String}
}

// TypeView is a document type with its rules: those in force or scheduled,
// or (Get) every version there ever was.
type TypeView struct {
	ID                 string      `json:"id"`
	Name               string      `json:"name"`
	Code               string      `json:"code"`
	Description        *string     `json:"description"`
	Scope              string      `json:"scope"`
	CountryID          string      `json:"countryId"`
	Instructions       *string     `json:"instructions"`
	SampleURL          *string     `json:"sampleUrl"`
	Status             string      `json:"status"`
	DeactivatedAt      *httpx.Time `json:"deactivatedAt"`
	DeactivationReason *string     `json:"deactivationReason"`
	DeactivatedByName  *string     `json:"deactivatedByName"`
	CreatedAt          httpx.Time  `json:"createdAt"`
	UpdatedAt          httpx.Time  `json:"updatedAt"`
	// DocumentCount is null when Finance could not count its proofs: unknown,
	// never told as none.
	DocumentCount *int       `json:"documentCount"`
	Requirements  []RuleView `json:"requirements"`
	History       []RuleView `json:"history,omitempty"`

	deactivatedBy string
}

func typeView(d sqlc.DocumentTypeConfig, documents *int) TypeView {
	return TypeView{ID: d.ID, Name: d.Name, Code: d.Code, Description: store.Ptr(d.Description), Scope: string(d.Scope), CountryID: d.CountryId,
		Instructions: store.Ptr(d.Instructions), SampleURL: store.Ptr(d.SampleUrl), Status: string(d.Status), DeactivatedAt: tm(store.Time(d.DeactivatedAt)),
		DeactivationReason: store.Ptr(d.DeactivationReason), CreatedAt: httpx.Time(d.CreatedAt.Time), UpdatedAt: httpx.Time(d.UpdatedAt.Time),
		DocumentCount: documents, Requirements: []RuleView{}, deactivatedBy: d.DeactivatedByAdminId.String}
}

// fill adds the rules and the admins' names.
func (h *Handlers) fill(ctx context.Context, ts []TypeView, history bool) error {
	ids, admins := make([]string, len(ts)), []string{}
	at := map[string]int{}
	for i := range ts {
		ids[i], at[ts[i].ID] = ts[i].ID, i
		if ts[i].deactivatedBy != "" {
			admins = append(admins, ts[i].deactivatedBy)
		}
	}
	rows, err := h.Store.Q.RulesOfTypes(ctx, ids)
	if err != nil {
		return err
	}
	called, err := h.labels(ctx, rows)
	if err != nil {
		return err
	}
	now := h.now()
	views := make([]RuleView, len(rows))
	for i, r := range rows {
		views[i] = ruleView(r, called, now)
		if history && views[i].createdBy != "" {
			admins = append(admins, views[i].createdBy)
		}
	}
	names := map[string]string{}
	if h.Admins != nil && len(admins) > 0 {
		if names, err = h.Admins.AdminNames(ctx, admins); err != nil {
			return err
		}
	}
	name := func(id string) *string {
		if n, ok := names[id]; ok && id != "" {
			return &n
		}
		return nil
	}
	for i := range ts {
		ts[i].DeactivatedByName = name(ts[i].deactivatedBy)
	}
	for _, v := range views {
		t := &ts[at[v.typeID]]
		v.CreatedBy = name(v.createdBy)
		if v.State == "IN_FORCE" || v.State == "SCHEDULED" {
			t.Requirements = append(t.Requirements, v)
		}
		if history {
			t.History = append(t.History, v)
		}
	}
	return nil
}

func (h *Handlers) country(r *http.Request) (string, error) {
	id := strings.TrimSpace(r.URL.Query().Get("countryId"))
	if id == "" {
		return "", errNoCountry
	}
	if !ports.AdminOf(r).Covers(id) {
		return "", errCountry
	}
	return id, nil
}

// Paging reads page and pageSize (at most 100).
func Paging(r *http.Request, size int) (page, pageSize int) {
	page, pageSize = 1, size
	if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && n > 0 && n < 100000 {
		page = n
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("pageSize")); err == nil && n > 0 {
		pageSize = min(n, 100)
	}
	return page, pageSize
}

// List: GET /api/admin/v1/document-types?countryId=…
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	c, err := h.country(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	page, size := Paging(r, 10)
	p := sqlc.DocumentTypesParams{CountryID: c, Scope: store.Text(q.Get("scope")), Status: store.Text(q.Get("status")), Search: store.Text(strings.TrimSpace(q.Get("search"))),
		RowLimit: int32(size), RowOffset: int32((page - 1) * size)} //nolint:gosec // bounded above
	if v, err := strconv.ParseBool(q.Get("isRequired")); err == nil {
		p.IsRequired = pgtype.Bool{Bool: v, Valid: true}
	}
	rows, err := h.Store.Q.DocumentTypes(r.Context(), p)
	if err != nil {
		return err
	}
	n, err := h.Store.Q.CountDocumentTypes(r.Context(), sqlc.CountDocumentTypesParams{CountryID: c, Scope: p.Scope, Status: p.Status, Search: p.Search, IsRequired: p.IsRequired})
	if err != nil {
		return err
	}
	ids := make([]string, len(rows))
	for i, d := range rows {
		ids[i] = d.ID
	}
	proofs := h.proofs(r.Context(), ids)
	ts := make([]TypeView, len(rows))
	for i, d := range rows {
		ts[i] = typeView(sqlc.DocumentTypeConfig{ID: d.ID, Name: d.Name, Code: d.Code, Description: d.Description, Scope: d.Scope, CountryId: d.CountryId, Instructions: d.Instructions,
			SampleUrl: d.SampleUrl, Status: d.Status, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, DeactivatedAt: d.DeactivatedAt, DeactivatedByAdminId: d.DeactivatedByAdminId,
			DeactivationReason: d.DeactivationReason}, total(d.Documents, proofs, d.ID))
	}
	if err := h.fill(r.Context(), ts, false); err != nil {
		return err
	}
	return httpx.Success(w, 200, "Document types fetched", map[string]any{"documentTypes": ts, "total": n, "page": page, "pageSize": size,
		"totalPages": max(1, (int(n)+size-1)/size)})
}

// scoped reads a type in the admin's scope.
func scoped(a ports.Admin, d sqlc.DocumentTypeConfig, err error) (sqlc.DocumentTypeConfig, error) {
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !a.Covers(d.CountryId) {
		return d, errType
	}
	return d, err
}

// proofs is Finance's count of each type's payout proofs, for a page that shows
// it: nil when Finance cannot answer, which costs the page that number only.
func (h *Handlers) proofs(ctx context.Context, ids []string) map[string]int {
	n, err := h.Proofs.PayoutProofsOfTypes(ctx, h.Store.DB(), ids)
	if err != nil {
		logger.FromContext(ctx).Warn("payout proofs not counted; the document count is shown as unknown", "err", err.Error())
		return nil
	}
	return n
}

// total is every document of a type, or nil when the proofs are not known.
func total(own int32, proofs map[string]int, id string) *int {
	if proofs == nil {
		return nil
	}
	n := int(own) + proofs[id]
	return &n
}

// usage counts every document of a type before a write that depends on there
// being none: Compliance's own, and the payout proofs Finance keeps. When
// Finance cannot answer, the write does not happen.
func (h *Handlers) usage(ctx context.Context, q *sqlc.Queries, db store.DB, id string) (int, error) {
	own, err := q.DocumentTypeUsage(ctx, id)
	if err != nil {
		return 0, err
	}
	proofs, err := h.Proofs.PayoutProofsOfTypes(ctx, db, []string{id})
	return int(own) + proofs[id], err
}

func (h *Handlers) view(ctx context.Context, id string) (TypeView, error) {
	d, err := h.Store.Q.DocumentTypeRow(ctx, id)
	if err != nil {
		return TypeView{}, err
	}
	own, err := h.Store.Q.DocumentTypeUsage(ctx, id)
	if err != nil {
		return TypeView{}, err
	}
	ts := []TypeView{typeView(d, total(own, h.proofs(ctx, []string{id}), id))}
	err = h.fill(ctx, ts, true)
	return ts[0], err
}

// saved answers a write that is committed. A type that then cannot be read back
// is answered without it (data is null): the save did not fail.
func (h *Handlers) saved(w http.ResponseWriter, r *http.Request, status int, msg, id string) error {
	v, err := h.view(r.Context(), id)
	if err != nil {
		logger.FromContext(r.Context()).Error("document type saved, but not read back", "documentTypeId", id, "err", err.Error())
		return httpx.Success(w, status, msg, nil)
	}
	return httpx.Success(w, status, msg, v)
}

// Get: GET /api/admin/v1/document-types/{id}, with every version of its rules.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	d, err := h.Store.Q.DocumentTypeRow(r.Context(), r.PathValue("id"))
	if _, err := scoped(ports.AdminOf(r), d, err); err != nil {
		return err
	}
	v, err := h.view(r.Context(), d.ID)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Document type fetched", v)
}

// Preview: GET /api/admin/v1/document-types/requirements: what a merchant or
// an outlet with these facts would be asked for now, resolved by the rules
// everything else uses, with the versions that decided it.
func (h *Handlers) Preview(w http.ResponseWriter, r *http.Request) error {
	c, err := h.country(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	kinds := []store.Kind{store.Merchant, store.Outlet}
	if s := q.Get("scope"); s != "" {
		if s != rules.ScopeMerchant && s != rules.ScopeOutlet {
			return errScope
		}
		kinds = []store.Kind{store.Kind(s)}
	}
	type row struct {
		rules.Requirement
		Scope string `json:"scope"`
	}
	out := []row{}
	for _, k := range kinds {
		f := rules.Facts{CountryID: c, MerchantTypeID: q.Get("merchantTypeId")}
		if k == store.Outlet {
			f.CityID, f.OperatingFormatID = q.Get("cityId"), q.Get("operatingFormatId")
		}
		rs, err := state.Resolved(r.Context(), h.Store.Q, k, f, h.now())
		if err != nil {
			return err
		}
		for _, x := range rs {
			out = append(out, row{x, string(k)})
		}
	}
	return httpx.Success(w, 200, "Requirements fetched", out)
}

// ─── Writing ─────────────────────────────────────────────────────────────────

// scopePayout is a proof of who owns a payout account. This is the catalogue of
// document types, so it is named here; Finance alone asks for it and keeps it.
const scopePayout = "PAYOUT_ACCOUNT"

var notWord = regexp.MustCompile(`[^A-Z0-9]+`)

// code derives the type's code from its name, as Express did.
func code(name string, taken []string) string {
	base := strings.Trim(notWord.ReplaceAllString(strings.ToUpper(name), "_"), "_")
	if base == "" {
		base = "DOCUMENT"
	}
	if len(base) > 60 {
		base = strings.Trim(base[:60], "_")
	}
	c := base
	for n := 2; slices.Contains(taken, c); n++ {
		c = fmt.Sprintf("%s_%d", base, n)
	}
	return c
}

func opt(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return store.Text(*s)
}

// Create: POST /api/admin/v1/document-types, optionally with its first rule.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b typeBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now, preview := ports.AdminOf(r), h.now(), previewing(r)
	if b.Name == nil || b.CountryID == "" || b.Scope == "" {
		return refuse(400, "MISSING_FIELDS", "name, countryId and scope are required")
	}
	switch b.Scope {
	case rules.ScopeMerchant, rules.ScopeOutlet:
	case scopePayout: // the kind of proof Finance asks for; whether it does is Finance's rule
		if b.Rule != nil {
			return errPayout
		}
	default:
		return errScope
	}
	if !a.Covers(b.CountryID) {
		return errCountry
	}
	if _, err := h.Countries.Country(r.Context(), h.Store.DB(), b.CountryID); errors.Is(err, ports.ErrCountryNotFound) {
		return errCountry
	} else if err != nil {
		return err
	}
	var id string
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		ctx := r.Context()
		if err := tx.Q.LockCountryDocumentTypes(ctx, b.CountryID); err != nil {
			return err
		}
		taken, err := tx.Q.DocumentTypeCodes(ctx, b.CountryID)
		if err != nil {
			return err
		}
		d, err := tx.Q.InsertDocumentType(ctx, sqlc.InsertDocumentTypeParams{Name: *b.Name, Code: code(*b.Name, taken), Description: opt(b.Description), Scope: b.Scope,
			CountryID: b.CountryID, Instructions: opt(b.Instructions), SampleUrl: opt(b.SampleURL), AdminID: a.ID, Now: store.TS(now)})
		if err != nil {
			return err
		}
		id = d.ID
		if err := tx.Audit(ctx, a.By(), "document_type.created", "DocumentTypeConfig", id,
			map[string]any{"after": map[string]any{"name": d.Name, "code": d.Code, "scope": b.Scope, "countryId": b.CountryID}}, nil, now); err != nil {
			return err
		}
		if b.Rule == nil {
			if preview {
				return previewed{Impact{from: now, EffectiveFrom: httpx.Time(now), Earliest: httpx.Time(now), JustificationLength: JustificationLen}}
			}
			return nil
		}
		return h.add(ctx, tx, a, d, b.Rule, preview, now)
	})
	if done, err := answered(w, err); done || err != nil {
		return err
	}
	return h.saved(w, r, 201, "Document type created", id)
}

// change runs fn on a locked type in the admin's scope and answers the type.
func (h *Handlers) change(w http.ResponseWriter, r *http.Request, msg string, fn func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error) error {
	a, id, now := ports.AdminOf(r), r.PathValue("id"), h.now()
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		d, err := tx.Q.LockDocumentType(r.Context(), id)
		if d, err = scoped(a, d, err); err != nil {
			return err
		}
		return fn(r.Context(), tx, a, d, now)
	})
	if done, err := answered(w, err); done || err != nil {
		return err
	}
	return h.saved(w, r, 200, msg, id)
}

func texts(d sqlc.DocumentTypeConfig) map[string]any {
	return map[string]any{"name": d.Name, "description": store.Ptr(d.Description), "instructions": store.Ptr(d.Instructions), "sampleUrl": store.Ptr(d.SampleUrl)}
}

// Update: PATCH /api/admin/v1/document-types/{id}: its words. What is asked is
// changed through its requirements.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b typeBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	return h.change(w, r, "Document type updated", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		p := sqlc.UpdateDocumentTypeParams{ID: d.ID, Name: d.Name, Description: d.Description, Instructions: d.Instructions, SampleUrl: d.SampleUrl, Now: store.TS(now)}
		if b.Name != nil {
			p.Name = *b.Name
		}
		for _, f := range []struct {
			in *string
			to *pgtype.Text
		}{{b.Description, &p.Description}, {b.Instructions, &p.Instructions}, {b.SampleURL, &p.SampleUrl}} {
			if f.in != nil {
				*f.to = store.Text(*f.in)
			}
		}
		n, err := tx.Q.UpdateDocumentType(ctx, p)
		if err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "document_type.updated", "DocumentTypeConfig", d.ID, map[string]any{"before": texts(d), "after": texts(n)}, nil, now)
	})
}

type reasonBody struct {
	Reason string `json:"reason"`
	Scope  string `json:"scope"`
	Impact *Reach `json:"acknowledgedImpact"`
}

// Deactivate: PATCH …/{id}/deactivate: the document stops being asked for.
func (h *Handlers) Deactivate(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Reason = strings.TrimSpace(b.Reason); len([]rune(b.Reason)) < 5 {
		return errReason
	}
	return h.change(w, r, "Document type deactivated", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		if err := noLegal(ctx, tx, d, now); err != nil {
			return err
		}
		return status(ctx, tx, a, d, "INACTIVE", map[string]any{"reason": b.Reason}, now)
	})
}

// Activate: PATCH …/{id}/activate {reason, acknowledgedImpact}. Its
// requirements apply anew. When they can stop somebody, that takes what adding
// them would: they come into force with notice, each as its next version.
func (h *Handlers) Activate(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.Reason = strings.TrimSpace(b.Reason)
	return h.change(w, r, "Document type activated", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		if d.Status == "ACTIVE" {
			return errNoChange
		}
		meta := map[string]any{}
		if b.Reason != "" {
			meta["reason"] = b.Reason
		}
		if string(d.Scope) != rules.ScopeMerchant && string(d.Scope) != rules.ScopeOutlet {
			if previewing(r) {
				return previewed{Impact{from: now, EffectiveFrom: httpx.Time(now), Earliest: httpx.Time(now), JustificationLength: JustificationLen}}
			}
			return status(ctx, tx, a, d, "ACTIVE", meta, now) // it asks nobody for anything
		}
		vs, err := versions(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		im, err := h.weigh(ctx, tx, d, proposal{after: func(at time.Time) []rules.Version { return postponed(vs, at, now) }, facts: rules.Facts{CountryID: d.CountryId}}, now)
		if err != nil {
			return err
		}
		if err := im.admit(a, previewing(r), b.Reason, b.Impact, meta); err != nil {
			return err
		}
		for _, l := range standingRules(vs, im.from) {
			if !im.from.After(now) {
				break // nothing to give notice of
			}
			last, err := tx.Q.LatestRuleVersion(ctx, l.RuleID)
			if err != nil {
				return err
			}
			if err := end(ctx, tx, last, now, now); err != nil {
				return err
			}
			if _, err := tx.Q.InsertRequirement(ctx, again(last, im.from, b.Reason, a.ID, now)); err != nil {
				return err
			}
		}
		return status(ctx, tx, a, d, "ACTIVE", meta, now)
	})
}

// standingRules are the last versions that are open and begin before at.
func standingRules(vs []rules.Version, at time.Time) []rules.Version {
	var out []rules.Version
	for _, v := range vs {
		if v.To == nil && v.From.Before(at) {
			out = append(out, v)
		}
	}
	return out
}

// postponed is a type's versions with every standing rule closed now and begun
// again at at.
func postponed(vs []rules.Version, at, now time.Time) []rules.Version {
	if !at.After(now) {
		return vs
	}
	for _, l := range standingRules(vs, at) {
		own, others := ofRule(vs, l.RuleID)
		next := l
		next.From, next.To = at, nil
		vs = append(slices.Concat(others, changed(own, now, nil, now)), next)
	}
	return vs
}

// again is a version's terms as its rule's next version.
func again(l sqlc.DocumentRequirement, from time.Time, reason, adminID string, now time.Time) sqlc.InsertRequirementParams {
	return sqlc.InsertRequirementParams{RuleID: store.Text(l.RuleId), Version: l.Version + 1, DocumentTypeID: l.DocumentTypeId, Scope: string(l.Scope), CountryID: l.CountryId,
		CityID: l.CityId, MerchantTypeID: l.MerchantTypeId, OperatingFormatID: l.OperatingFormatId, IsRequired: l.IsRequired, LegallyMandatory: l.LegallyMandatory,
		VerificationMethod: string(l.VerificationMethod), Severity: string(l.Severity), RequiresExpiry: l.RequiresExpiry, ExpiryWarningDays: l.ExpiryWarningDays,
		GracePeriodDays: l.GracePeriodDays, EnforcementAction: string(l.EnforcementAction), EffectiveFrom: store.TS(from), AdminID: adminID, ChangeReason: store.Text(reason), Now: store.TS(now)}
}

func status(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, to string, meta map[string]any, now time.Time) error {
	if string(d.Status) == to {
		return errNoChange
	}
	reason, _ := meta["reason"].(string)
	p := sqlc.SetDocumentTypeStatusParams{ID: d.ID, Status: to, Now: store.TS(now)}
	verb := "activated"
	if to == "ACTIVE" {
		p.ActivatedAt = store.TS(now) // its requirements apply anew, from now
	} else {
		verb, p.DeactivatedAt, p.AdminID, p.Reason = "deactivated", store.TS(now), store.Text(a.ID), store.Text(reason)
	}
	if _, err := tx.Q.SetDocumentTypeStatus(ctx, p); err != nil {
		return err
	}
	return tx.Audit(ctx, a.By(), "document_type."+verb, "DocumentTypeConfig", d.ID,
		map[string]any{"before": map[string]any{"status": string(d.Status)}, "after": map[string]any{"status": to}}, meta, now)
}

// SetScope: PATCH …/{id}/scope, only while no document of the type exists.
// Its rules were written for the other scope, so they end.
func (h *Handlers) SetScope(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Scope != rules.ScopeMerchant && b.Scope != rules.ScopeOutlet {
		return errScope
	}
	return h.change(w, r, "Scope changed", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		if string(d.Scope) == b.Scope {
			return errNoChange
		}
		n, err := h.usage(ctx, tx.Q, tx.Tx, d.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return errScopeInUse
		}
		if err := noLegal(ctx, tx, d, now); err != nil {
			return err
		}
		rows, err := tx.Q.RulesOfTypes(ctx, []string{d.ID})
		if err != nil {
			return err
		}
		for _, v := range rows {
			if v.EffectiveTo.Valid {
				continue
			}
			last, err := tx.Q.LatestRuleVersion(ctx, v.RuleId)
			if err != nil {
				return err
			}
			if err := end(ctx, tx, last, now, now); err != nil {
				return err
			}
		}
		if _, err := tx.Q.SetDocumentTypeScope(ctx, sqlc.SetDocumentTypeScopeParams{ID: d.ID, Scope: b.Scope, Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "document_type.scope_changed", "DocumentTypeConfig", d.ID,
			map[string]any{"before": map[string]any{"scope": string(d.Scope)}, "after": map[string]any{"scope": b.Scope}}, nil, now)
	})
}

func terms(r sqlc.DocumentRequirement) map[string]any {
	return map[string]any{"version": r.Version, "cityId": store.Ptr(r.CityId), "merchantTypeId": store.Ptr(r.MerchantTypeId), "operatingFormatId": store.Ptr(r.OperatingFormatId),
		"isRequired": r.IsRequired, "legallyMandatory": r.LegallyMandatory, "verificationMethod": string(r.VerificationMethod), "severity": string(r.Severity),
		"requiresExpiry": r.RequiresExpiry, "expiryWarningDays": r.ExpiryWarningDays, "gracePeriodDays": r.GracePeriodDays, "enforcementAction": string(r.EnforcementAction),
		"effectiveFrom": r.EffectiveFrom.Time}
}

// start is when a version comes into force: now, or a later instant.
func (b *ruleBody) start(now time.Time) (time.Time, error) {
	if b.EffectiveFrom == nil {
		return now, nil
	}
	if b.EffectiveFrom.Before(now.Add(-time.Minute)) {
		return now, errPast
	}
	if b.EffectiveFrom.Before(now) {
		return now, nil
	}
	return b.EffectiveFrom.UTC().Truncate(time.Millisecond), nil
}

func (b *ruleBody) row(d sqlc.DocumentTypeConfig, ruleID string, version int32, from time.Time, adminID string, now time.Time) sqlc.InsertRequirementParams {
	return sqlc.InsertRequirementParams{RuleID: store.Text(ruleID), Version: version, DocumentTypeID: d.ID, Scope: string(d.Scope), CountryID: d.CountryId,
		CityID: store.Text(b.CityID), MerchantTypeID: store.Text(b.MerchantTypeID), OperatingFormatID: store.Text(b.OperatingFormatID), IsRequired: *b.Required,
		LegallyMandatory: b.LegallyMandatory, VerificationMethod: b.VerificationMethod, Severity: b.Severity, RequiresExpiry: *b.RequiresExpiry,
		ExpiryWarningDays: int32(*b.WarningDays), GracePeriodDays: int32(*b.GraceDays), EnforcementAction: b.Action, //nolint:gosec // 0..365
		EffectiveFrom: store.TS(from), AdminID: adminID, ChangeReason: store.Text(b.Reason), Now: store.TS(now)}
}

func assigned(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "DocumentRequirement_open_key" {
		return errAssigned
	}
	return err
}

// version is the terms as a version of a rule, for weighing them.
func (b *ruleBody) version(ruleID string) *rules.Version {
	return &rules.Version{RuleID: ruleID, CityID: b.CityID, MerchantTypeID: b.MerchantTypeID, OperatingFormatID: b.OperatingFormatID, Required: *b.Required,
		LegallyMandatory: b.LegallyMandatory, RequiresExpiry: *b.RequiresExpiry, VerificationMethod: b.VerificationMethod, Severity: b.Severity, Action: b.Action,
		GraceDays: *b.GraceDays}
}

func (b *ruleBody) facts(countryID string) rules.Facts {
	return rules.Facts{CountryID: countryID, CityID: b.CityID, MerchantTypeID: b.MerchantTypeID, OperatingFormatID: b.OperatingFormatID}
}

// asked is when the change is asked to take effect; nil: no day was given.
func (b *ruleBody) asked(from time.Time) *time.Time {
	if b.EffectiveFrom == nil {
		return nil
	}
	return &from
}

func (h *Handlers) add(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, b *ruleBody, preview bool, now time.Time) error {
	if d.Status != "ACTIVE" {
		return errInactive
	}
	if err := h.fits(ctx, tx, b, d); err != nil {
		return err
	}
	from, err := b.start(now)
	if err != nil {
		return err
	}
	last, err := tx.Q.RuleEndFor(ctx, sqlc.RuleEndForParams{DocumentTypeID: d.ID, CityID: store.Text(b.CityID), MerchantTypeID: store.Text(b.MerchantTypeID),
		OperatingFormatID: store.Text(b.OperatingFormatID)})
	if err != nil {
		return err
	}
	want := b.asked(from)
	if last.Valid && last.Time.After(from) {
		want = &last.Time // the one it follows is still in force until then
	}
	vs, err := versions(ctx, tx, d.ID)
	if err != nil {
		return err
	}
	const fresh = "new"
	im, err := h.weigh(ctx, tx, d, proposal{before: vs, after: oneRule(vs, fresh, b.version(fresh), now), ruleID: fresh, facts: b.facts(d.CountryId), from: want}, now)
	if err != nil {
		return err
	}
	meta := map[string]any{}
	if b.Reason != "" {
		meta["reason"] = b.Reason
	}
	if err := im.admit(a, preview, b.Reason, b.Impact, meta); err != nil {
		return err
	}
	n, err := tx.Q.InsertRequirement(ctx, b.row(d, "", 1, im.from, a.ID, now))
	if err != nil {
		return assigned(err)
	}
	meta["ruleId"], meta["requirementId"] = n.RuleId, n.ID
	return tx.Audit(ctx, a.By(), "document_requirement.created", "DocumentTypeConfig", d.ID, map[string]any{"after": terms(n)}, meta, now)
}

// AddRule: POST …/{id}/requirements.
func (h *Handlers) AddRule(w http.ResponseWriter, r *http.Request) error {
	var b ruleBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	return h.change(w, r, "Requirement added", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		return h.add(ctx, tx, a, d, &b, previewing(r), now)
	})
}

// end closes a rule's last version at at. One not yet in force is closed with
// an empty period, and the version before it runs to at instead.
func end(ctx context.Context, tx *store.Tx, last sqlc.DocumentRequirement, at, now time.Time) error {
	to := at
	if last.EffectiveFrom.Time.After(now) {
		if _, err := tx.Q.MoveRequirementEnd(ctx, sqlc.MoveRequirementEndParams{RuleID: last.RuleId, Version: last.Version, Was: last.EffectiveFrom,
			EffectiveTo: store.TS(at), Now: store.TS(now)}); err != nil {
			return err
		}
		to = last.EffectiveFrom.Time
	}
	return closed(tx.Q.CloseRequirement(ctx, sqlc.CloseRequirementParams{ID: last.ID, EffectiveTo: store.TS(to), Now: store.TS(now)}))
}

func closed(n int64, err error) error {
	if err == nil && n == 0 {
		return errVersion
	}
	return err
}

// last reads a rule's last version, and checks an edit was made from it.
func last(ctx context.Context, tx *store.Tx, d sqlc.DocumentTypeConfig, ruleID string, version int) (sqlc.DocumentRequirement, error) {
	l, err := tx.Q.LatestRuleVersion(ctx, ruleID)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && l.DocumentTypeId != d.ID:
		return l, errRule
	case err != nil:
		return l, err
	case l.EffectiveTo.Valid:
		return l, errEnded
	case int(l.Version) != version:
		return l, errVersion
	}
	return l, nil
}

// EditRule: PUT …/{id}/requirements/{ruleId}: the rule's next version. Its
// applicability stays; another one is another rule. One that loosens the law,
// or can stop merchants it could not, takes effect with notice (impact.go).
func (h *Handlers) EditRule(w http.ResponseWriter, r *http.Request) error {
	var b ruleBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if len([]rune(b.Reason)) < 5 && !previewing(r) {
		return errReason
	}
	return h.change(w, r, "Requirement changed", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		l, err := last(ctx, tx, d, r.PathValue("ruleId"), b.Version)
		if err != nil {
			return err
		}
		b.CityID, b.MerchantTypeID, b.OperatingFormatID = l.CityId.String, l.MerchantTypeId.String, l.OperatingFormatId.String
		if err := h.fits(ctx, tx, &b, d); err != nil {
			return err
		}
		from, err := b.start(now)
		if err != nil {
			return err
		}
		vs, err := versions(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		im, err := h.weigh(ctx, tx, d, proposal{before: vs, after: oneRule(vs, l.RuleId, b.version(l.RuleId), now), ruleID: l.RuleId, facts: b.facts(d.CountryId), from: b.asked(from)}, now)
		if err != nil {
			return err
		}
		meta := map[string]any{"previousRequirementId": l.ID, "reason": b.Reason}
		if err := im.admit(a, previewing(r), b.Reason, b.Impact, meta); err != nil {
			return err
		}
		if err := end(ctx, tx, l, im.from, now); err != nil {
			return err
		}
		n, err := tx.Q.InsertRequirement(ctx, b.row(d, l.RuleId, l.Version+1, im.from, a.ID, now))
		if err != nil {
			return assigned(err)
		}
		meta["ruleId"], meta["requirementId"] = n.RuleId, n.ID
		return tx.Audit(ctx, a.By(), "document_requirement.changed", "DocumentTypeConfig", d.ID, map[string]any{"before": terms(l), "after": terms(n)}, meta, now)
	})
}

// EndRule: POST …/{id}/requirements/{ruleId}/end: the document stops being
// asked for by this rule. Its versions stay. What the law requires ends with
// notice, and so does a rule that shielded merchants from a harder one
// (impact.go).
func (h *Handlers) EndRule(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Reason  string `json:"reason"`
		Version int    `json:"version"`
		Impact  *Reach `json:"acknowledgedImpact"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if b.Reason = strings.TrimSpace(b.Reason); len([]rune(b.Reason)) < 5 && !previewing(r) {
		return errReason
	}
	return h.change(w, r, "Requirement ended", func(ctx context.Context, tx *store.Tx, a ports.Admin, d sqlc.DocumentTypeConfig, now time.Time) error {
		l, err := last(ctx, tx, d, r.PathValue("ruleId"), b.Version)
		if err != nil {
			return err
		}
		vs, err := versions(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		im, err := h.weigh(ctx, tx, d, proposal{before: vs, after: oneRule(vs, l.RuleId, nil, now), ruleID: l.RuleId,
			facts: rules.Facts{CountryID: d.CountryId, CityID: l.CityId.String, MerchantTypeID: l.MerchantTypeId.String, OperatingFormatID: l.OperatingFormatId.String}}, now)
		if err != nil {
			return err
		}
		at, meta := im.from, map[string]any{"ruleId": l.RuleId, "requirementId": l.ID, "reason": b.Reason}
		if err := im.admit(a, previewing(r), b.Reason, b.Impact, meta); err != nil {
			return err
		}
		if l.EffectiveFrom.Time.Before(at) {
			err = closed(tx.Q.CloseRequirement(ctx, sqlc.CloseRequirementParams{ID: l.ID, EffectiveTo: store.TS(at), Now: store.TS(now)}))
		} else {
			err = end(ctx, tx, l, at, now)
		}
		if err != nil {
			return err
		}
		meta["endsAt"] = at
		return tx.Audit(ctx, a.By(), "document_requirement.ended", "DocumentTypeConfig", d.ID, map[string]any{"before": terms(l)}, meta, now)
	})
}
