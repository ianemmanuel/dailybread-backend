// Package reviewtest is the fixture of the application and appeal tests: a
// country taking merchants, its document requirements answered by the real
// Compliance module, reviewers, and applicants.
package reviewtest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/subjects"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/suspensions"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Admins is IAM's reviewer directory, from a list.
type Admins struct{ List []*Admin }

// Admin is one reviewer.
type Admin struct {
	ID          string
	Scope       iam.Scope
	Keys        []iam.PermissionKey
	Unavailable bool
}

// AdminsHolding implements review.Admins.
func (a *Admins) AdminsHolding(ctx context.Context, key iam.PermissionKey, countryID string) ([]iam.AdminRef, error) {
	out := []iam.AdminRef{}
	for _, x := range a.List {
		if ref, st, _ := a.AdminStandingFor(ctx, x.ID, key, countryID); st == iam.AdminEligible {
			out = append(out, ref)
		}
	}
	return out, nil
}

// AdminStandingFor implements review.Admins.
func (a *Admins) AdminStandingFor(_ context.Context, id string, key iam.PermissionKey, countryID string) (iam.AdminRef, iam.AdminStanding, error) {
	for _, x := range a.List {
		if x.ID != id {
			continue
		}
		ref := iam.AdminRef{ID: id, FirstName: "Rev", LastName: id, Global: x.Scope.IsGlobal()}
		switch {
		case x.Unavailable:
			return ref, iam.AdminUnavailable, nil
		case !slices.Contains(x.Keys, key):
			return ref, iam.AdminNotCapable, nil
		case !x.Scope.IsCountryWide() || !x.Scope.Covers(countryID, ""):
			return ref, iam.AdminOutOfScope, nil
		}
		return ref, iam.AdminEligible, nil
	}
	return iam.AdminRef{}, iam.AdminNotFound, nil
}

// AdminNames implements review.Admins.
func (a *Admins) AdminNames(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "Admin " + id
	}
	return out, nil
}

// Documents is Compliance, as internal/app adapts it.
type Documents struct{ C *compliance.Module }

func application(s review.Subject) compliance.Application {
	return compliance.Application{Kind: compliance.Kind(s.Kind), ID: s.ID, Name: s.Name, Status: s.Status, MerchantID: s.MerchantID, OutletID: s.OutletID,
		Facts: compliance.Facts{CountryID: s.CountryID, CityID: s.CityID, MerchantTypeID: s.MerchantTypeID, OperatingFormatID: s.FormatID}}
}

func reqs(rs []compliance.ApplicationRequirement) []review.Requirement {
	out := make([]review.Requirement, len(rs))
	for i, r := range rs {
		out[i] = review.Requirement{DocumentTypeID: r.DocumentTypeID, Name: r.Name, Required: r.Required, LegallyMandatory: r.LegallyMandatory, Overridable: r.Overridable(), Standing: r.Standing}
		if d := r.Document; d != nil {
			out[i].Uploaded = true
			out[i].Document = &review.Document{ID: d.ID, DocumentTypeID: d.TypeID, Status: d.Status, Version: d.Version, ContentSHA256: d.SHA256}
		}
	}
	return out
}

// For implements review.Documents.
func (d Documents) For(ctx context.Context, db store.DB, s review.Subject, now time.Time) ([]review.Requirement, error) {
	rs, err := d.C.ApplicationRequirements(ctx, db, application(s), now)
	return reqs(rs), err
}

// Freeze implements review.Documents.
func (d Documents) Freeze(ctx context.Context, tx store.PgTx, s review.Subject, user string, now time.Time) (string, []review.Requirement, error) {
	id, rs, err := d.C.FreezeRequirements(ctx, tx, application(s), user, now)
	return id, reqs(rs), err
}

// Attach implements review.Documents.
func (d Documents) Attach(ctx context.Context, tx store.PgTx, s review.Subject, owner, admin string, now time.Time) error {
	return d.C.ApplicationApproved(ctx, tx, application(s), owner, admin, now)
}

// DiscardDraft implements review.Documents.
func (d Documents) DiscardDraft(ctx context.Context, db store.DB, app string) ([]string, error) {
	return d.C.DiscardDraftDocuments(ctx, db, app)
}

// TypeInCountry implements review.Documents.
func (d Documents) TypeInCountry(ctx context.Context, db store.DB, id, country string) (bool, error) {
	return d.C.DocumentTypeInCountry(ctx, db, id, country)
}

// TypeNames implements review.Documents.
func (d Documents) TypeNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error) {
	return d.C.DocumentTypeNames(ctx, db, ids)
}

// Counts implements review.Documents.
func (d Documents) Counts(ctx context.Context, db store.DB, ids []string) (map[string]int, error) {
	return d.C.ApplicationDocumentCounts(ctx, db, ids)
}

// Suspensions are the real COMPLIANCE suspension records.
type Suspensions struct{}

// Apply implements compliance.Suspensions.
func (Suspensions) Apply(ctx context.Context, tx compliance.Tx, kind compliance.Kind, id, reason string, by compliance.Actor, now time.Time) (bool, error) {
	return suspensions.Apply(ctx, tx, string(kind), id, reason, store.Actor(by), now)
}

// Lift implements compliance.Suspensions.
func (Suspensions) Lift(ctx context.Context, tx compliance.Tx, kind compliance.Kind, id, reason string, by compliance.Actor, now time.Time) (bool, error) {
	return suspensions.Lift(ctx, tx, string(kind), id, reason, store.Actor(by), now)
}

// Merchants answers Compliance from package subjects, as internal/app's adapter
// does from the module.
type Merchants struct{}

func outletFacts(o subjects.Outlet) compliance.OutletFacts {
	return compliance.OutletFacts{ID: o.ID, Name: o.Name, Address: o.Address, CityID: o.CityID, FormatID: o.FormatID, Status: o.Status, CreatedAt: o.CreatedAt,
		Merchant: compliance.MerchantFacts(o.Merchant)}
}

func gone(err error) error {
	switch {
	case errors.Is(err, subjects.ErrMerchantNotFound):
		return compliance.ErrMerchantNotFound
	case errors.Is(err, subjects.ErrOutletNotFound):
		return compliance.ErrOutletNotFound
	}
	return err
}

// SettleMerchant implements compliance.Merchants.
func (Merchants) SettleMerchant(ctx context.Context, tx compliance.Tx, id string) (compliance.MerchantFacts, error) {
	m, err := subjects.MerchantForSettlement(ctx, tx, id)
	return compliance.MerchantFacts(m), gone(err)
}

// SettleOutlet implements compliance.Merchants.
func (Merchants) SettleOutlet(ctx context.Context, tx compliance.Tx, id string) (compliance.OutletFacts, error) {
	o, err := subjects.OutletForSettlement(ctx, tx, id)
	return outletFacts(o), gone(err)
}

// Merchant implements compliance.Merchants.
func (Merchants) Merchant(ctx context.Context, db compliance.DB, id string) (compliance.MerchantFacts, error) {
	m, err := subjects.MerchantByID(ctx, db, id)
	return compliance.MerchantFacts(m), gone(err)
}

// Outlet implements compliance.Merchants.
func (Merchants) Outlet(ctx context.Context, db compliance.DB, id string) (compliance.OutletFacts, error) {
	o, err := subjects.OutletByID(ctx, db, id)
	return outletFacts(o), gone(err)
}

// Lookup implements compliance.Merchants.
func (Merchants) Lookup(ctx context.Context, db compliance.DB, q compliance.Lookup) (ms []compliance.MerchantFacts, os []compliance.OutletFacts, err error) {
	merchants, outlets, err := subjects.Lookup(ctx, db, subjects.Query(q))
	for _, m := range merchants {
		ms = append(ms, compliance.MerchantFacts(m))
	}
	for _, o := range outlets {
		os = append(os, outletFacts(o))
	}
	return ms, os, err
}

// OutletIDs implements compliance.Merchants.
func (Merchants) OutletIDs(ctx context.Context, db compliance.DB, merchantID string) ([]string, error) {
	return subjects.OutletIDs(ctx, db, merchantID)
}

// Page implements compliance.Merchants.
func (Merchants) Page(ctx context.Context, db compliance.DB, kind compliance.Kind, afterID string, limit int) ([]string, error) {
	if kind == compliance.KindOutlet {
		return subjects.OutletPage(ctx, db, afterID, limit)
	}
	return subjects.MerchantPage(ctx, db, afterID, limit)
}

// BusinessTypes implements compliance.Merchants.
func (Merchants) BusinessTypes(ctx context.Context, db compliance.DB, ids []string) (map[string]compliance.BusinessType, error) {
	ts, err := subjects.BusinessTypes(ctx, db, ids)
	out := map[string]compliance.BusinessType{}
	for id, t := range ts {
		out[id] = compliance.BusinessType(t)
	}
	return out, err
}

// OperatingFormats implements compliance.Merchants.
func (Merchants) OperatingFormats(ctx context.Context, db compliance.DB, ids []string) (map[string]string, error) {
	return subjects.OperatingFormats(ctx, db, ids)
}

// OutletApproval implements compliance.Merchants.
func (Merchants) OutletApproval(ctx context.Context, db compliance.DB, outletID string) (string, time.Time, error) {
	return subjects.OutletApproval(ctx, db, outletID)
}

// CountReached implements compliance.Merchants.
func (Merchants) CountReached(ctx context.Context, db compliance.DB, kind compliance.Kind, f compliance.Facts) (merchants, outlets int, err error) {
	return subjects.CountReached(ctx, db, kind == compliance.KindOutlet, subjects.Facts{CountryID: f.CountryID, CityID: f.CityID, MerchantTypeID: f.MerchantTypeID, FormatID: f.OperatingFormatID})
}

// Countries answers Compliance as Geography does. Geography itself imports
// this module, so its contract is exercised in internal/app.
type Countries struct{}

// Country implements compliance.Countries.
func (Countries) Country(ctx context.Context, db compliance.DB, id string) (compliance.Country, error) {
	c := compliance.Country{ID: id}
	err := db.QueryRow(ctx, `SELECT "name", COALESCE("timezones"[1], 'UTC'), "outletInspectionPolicy"::text FROM "Country" WHERE "id" = $1`, id).Scan(&c.Name, &c.Timezone, &c.InspectionPolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		err = compliance.ErrCountryNotFound
	}
	return c, err
}

// CountryIDBySlug implements compliance.Countries.
func (Countries) CountryIDBySlug(ctx context.Context, db compliance.DB, slug string) (id string, err error) {
	err = db.QueryRow(ctx, `SELECT "id" FROM "Country" WHERE "slug" = $1`, slug).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = compliance.ErrCountryNotFound
	}
	return id, err
}

func names(ctx context.Context, db compliance.DB, sql string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	rows, err := db.Query(ctx, sql, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// CountryNames implements compliance.Countries.
func (Countries) CountryNames(ctx context.Context, db compliance.DB, ids []string) (map[string]string, error) {
	return names(ctx, db, `SELECT "id", "name" FROM "Country" WHERE "id" = ANY($1)`, ids)
}

// CityNames implements compliance.Countries.
func (Countries) CityNames(ctx context.Context, db compliance.DB, ids []string) (map[string]string, error) {
	return names(ctx, db, `SELECT "id", "name" FROM "City" WHERE "id" = ANY($1)`, ids)
}

// CityInCountry implements compliance.Countries.
func (Countries) CityInCountry(ctx context.Context, db compliance.DB, cityID, countryID string) (ok bool, err error) {
	err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "City" WHERE "id" = $1 AND "countryId" = $2)`, cityID, countryID).Scan(&ok)
	return ok, err
}

// Compliance is the real module, wired to the two above.
func Compliance(db store.TxDB) *compliance.Module {
	c := compliance.New(db, compliance.Deps{})
	c.UseMerchants(Merchants{})
	c.UseCountries(Countries{})
	c.UseSuspensions(Suspensions{})
	return c
}

// Gate is Geography's onboarding answer.
type Gate struct {
	Closed bool
	Down   bool
}

// OpenForMerchantOnboarding implements applications.Onboarding.
func (g *Gate) OpenForMerchantOnboarding(context.Context, string) (bool, error) {
	if g.Down {
		return false, errors.New("down")
	}
	return !g.Closed, nil
}

// Fx is the fixture.
type Fx struct {
	T         *testing.T
	DB        store.TxDB
	Store     *store.Store
	Docs      Documents
	Admins    *Admins
	Gate      *Gate
	Clock     time.Time
	Country   string
	Elsewhere string // another country
	City      string
	Type      string
	// Merchant document types: Critical and Medium are required, Optional is not.
	Critical, Medium, Optional string
	n                          int
}

// New builds the fixture on db.
func New(t *testing.T, db store.TxDB) *Fx {
	t.Helper()
	f := &Fx{T: t, DB: db, Store: store.New(db, nil), Docs: Documents{Compliance(db)}, Admins: &Admins{}, Gate: &Gate{},
		Clock: time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)}
	f.Country = f.One(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('ZZ Review','ZZRV','KES','+99971','zz-review','ACTIVE') RETURNING "id"`)
	f.Elsewhere = f.One(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('ZZ Elsewhere','ZZEW','KES','+99972','zz-elsewhere','ACTIVE') RETURNING "id"`)
	f.City = f.One(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Review City',$1,'ACTIVE') RETURNING "id"`, f.Country)
	f.Type = f.One(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Review Type','zz-review-type') RETURNING "id"`)
	for _, c := range []string{f.Country, f.Elsewhere} {
		f.Exec(`INSERT INTO "MerchantTypeCountry" ("merchantTypeId","countryId","status") VALUES ($1,$2,'ACTIVE')`, f.Type, c)
	}
	f.Critical = f.DocType("MERCHANT", "CRITICAL", true)
	f.Medium = f.DocType("MERCHANT", "MEDIUM", true)
	f.Optional = f.DocType("MERCHANT", "MEDIUM", false)
	return f
}

// Now is a clock that moves one minute at every reading.
func (f *Fx) Now() time.Time { f.Clock = f.Clock.Add(time.Minute); return f.Clock }

// One runs a statement that returns one text value.
func (f *Fx) One(sql string, args ...any) string {
	f.T.Helper()
	var v string
	if err := f.DB.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.T.Fatalf("%v\n%s", err, sql)
	}
	return v
}

// Exec runs a statement.
func (f *Fx) Exec(sql string, args ...any) {
	f.T.Helper()
	if _, err := f.DB.Exec(context.Background(), sql, args...); err != nil {
		f.T.Fatalf("%v\n%s", err, sql)
	}
}

// Count counts rows.
func (f *Fx) Count(sql string, args ...any) int {
	f.T.Helper()
	var n int
	if err := f.DB.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.T.Fatalf("%v\n%s", err, sql)
	}
	return n
}

func (f *Fx) seq() string { f.n++; return string(rune('a'+f.n/26)) + string(rune('a'+f.n%26)) }

// DocType adds a document type to the country, and the rule that asks for it
// (since long before the fixture's clock). A CRITICAL one stops trading.
func (f *Fx) DocType(scope, severity string, required bool) string {
	return f.Rule(scope, severity, required, false)
}

// Rule is DocType, for a document the law may ask for.
func (f *Fx) Rule(scope, severity string, required, legal bool) string {
	c := "ZZ_" + scope + "_" + f.seq()
	id := f.One(`INSERT INTO "DocumentTypeConfig" ("name","code","scope","countryId","isRequired","requiresExpiry","complianceSeverity")
		VALUES ($1,$1,$2,$3,$4,false,$5) RETURNING "id"`, c, scope, f.Country, required, severity)
	action := "WARN"
	if required && severity == "CRITICAL" {
		action = "RESTRICT_ORDERS"
	}
	f.Exec(`INSERT INTO "DocumentRequirement" ("ruleId","version","documentTypeId","countryId","scope","isRequired","legallyMandatory","severity","enforcementAction","gracePeriodDays","requiresExpiry","expiryWarningDays","effectiveFrom")
		VALUES (gen_random_uuid()::text,1,$1,$2,$3,$4,$5,$6,$7,0,false,30,'2020-01-01')`, id, f.Country, scope, required, legal, severity, action)
	return id
}

// User adds a merchant login.
func (f *Fx) User() string {
	s := f.seq()
	return f.One(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ($1,$2) RETURNING "id"`, "user_zz_review_"+s, "zz-review-"+s+"@example.test")
}

// Admin adds a reviewer with a scope and permissions.
func (f *Fx) Admin(scope iam.Scope, keys ...iam.PermissionKey) *Admin {
	s := f.seq()
	a := &Admin{Scope: scope, Keys: keys, ID: f.One(`INSERT INTO "AdminUser" ("email","firstName","lastName","isActive","status")
		VALUES ($1,'Rev',$2,true,'active') RETURNING "id"`, "zz-reviewer-"+s+"@example.test", s)}
	f.Admins.List = append(f.Admins.List, a)
	return a
}

// Reply is a response.
type Reply struct {
	Status int
	Code   string          `json:"code"`
	Msg    string          `json:"message"`
	Data   json.RawMessage `json:"data"`
}

// Into decodes the data.
func (r Reply) Into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Data, v); err != nil {
		t.Fatalf("%v: %s", err, r.Data)
	}
}

func do(ctx context.Context, h httpx.HandlerFunc, method, target, body string, path map[string]string) Reply {
	req := httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range path {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	if err := h(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	out := Reply{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Data == nil {
		out.Data = rec.Body.Bytes()
	}
	out.Status = rec.Code
	return out
}

// As calls a handler as an admin, on id.
func (f *Fx) As(a *Admin, h httpx.HandlerFunc, id, body string) Reply {
	return do(admintest.WithAdminPermissions(context.Background(), a.ID, a.Scope, a.Keys...), h, http.MethodPost, "/x", body, map[string]string{"id": id})
}

// List calls a list handler as an admin.
func (f *Fx) List(a *Admin, h httpx.HandlerFunc, query string) Reply {
	return do(admintest.WithAdminPermissions(context.Background(), a.ID, a.Scope, a.Keys...), h, http.MethodGet, "/x?"+query, "", nil)
}

// By calls a handler as a login with no merchant.
func (f *Fx) By(user string, h httpx.HandlerFunc, body string) Reply {
	return do(merchanttest.WithMerchant(context.Background(), user, ""), h, http.MethodPost, "/x", body, nil)
}

// For calls a handler as the merchant's admin.
func (f *Fx) For(user, merchant string, h httpx.HandlerFunc, id, body string) Reply {
	return do(merchanttest.WithMerchant(context.Background(), user, merchant), h, http.MethodPost, "/x", body, map[string]string{"id": id})
}

// Want fails unless the reply has the status and code.
func (f *Fx) Want(r Reply, status int, code string) Reply {
	f.T.Helper()
	if r.Status != status || r.Code != code {
		f.T.Fatalf("got %d %q %s, want %d %q", r.Status, r.Code, r.Msg, status, code)
	}
	return r
}

// Reviewed is a decision's body: the application's latest submission, and body's fields.
func (f *Fx) Reviewed(app, body string) string {
	f.T.Helper()
	id := f.One(`SELECT COALESCE((SELECT s."id" FROM "ReviewSubmission" s JOIN "ReviewCase" c ON c."id" = s."caseId"
		WHERE $1 IN (c."merchantApplicationId", c."outletApplicationId") ORDER BY s."round" DESC LIMIT 1), '')`, app)
	if body = strings.TrimPrefix(strings.TrimSpace(body), "{"); body != "" && body != "}" {
		return `{"submissionId":"` + id + `",` + body
	}
	return `{"submissionId":"` + id + `"}`
}

// Upload gives a merchant application a document, as the Express backend does.
func (f *Fx) Upload(app, docType, status string) string {
	return f.One(`INSERT INTO "MerchantDocument" ("applicationId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,$3,'a.pdf',$4) RETURNING "id"`,
		app, docType, "k/"+f.seq(), status)
}

// Merchant adds an ACTIVE merchant with its admin member.
func (f *Fx) Merchant(country string) (merchant, user string) {
	user = f.User()
	s := f.seq()
	app := f.One(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status","legalBusinessName") VALUES ($1,$2,$3,'APPROVED',$4) RETURNING "id"`, country, f.Type, user, "ZZ Biz "+s)
	merchant = f.One(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail","businessPhone","ownerFirstName",
		"ownerLastName","businessAddress","userId","status") VALUES ($1,$2,$3,$4,$5,$6,'O','W','Road',$7,'ACTIVE') RETURNING "id"`,
		f.Type, app, country, "ZZ Biz "+s, "biz-"+s+"@example.test", "+99971000"+s, user)
	f.Exec(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,'MERCHANT_ADMIN','ACTIVE','ALL',now())`, merchant, user)
	if country == f.Country { // its documents are in order
		for _, t := range []string{f.Critical, f.Medium} {
			f.Exec(`INSERT INTO "MerchantDocument" ("merchantId","documentTypeId","storageKey","documentName","status") VALUES ($1,$2,$3,'a.pdf','APPROVED')`, merchant, t, "k/"+f.seq())
		}
	}
	return merchant, user
}

var _ store.TxDB = (pgx.Tx)(nil)
