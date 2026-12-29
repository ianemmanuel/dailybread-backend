package countries

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the country writes against a migrated database: skip
// without DATABASE_URL; every row is written inside one transaction that is
// always rolled back. The other modules' answers (the launch checklist's
// inputs) are stubs, so each gate is driven directly.

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

type stubDeps struct {
	unreviewed                                      bool // the allergen list
	types, docs, outbound, inbound, activeMerchants int
	readiness                                       finance.Readiness
}

func (s *stubDeps) MerchantAccountCounts(context.Context, []string) (map[string]int, error) {
	return nil, nil
}
func (s *stubDeps) MerchantTypeLinkCounts(_ context.Context, ids []string) (map[string]merchant.MerchantTypeLinkCounts, error) {
	return map[string]merchant.MerchantTypeLinkCounts{ids[0]: {Total: s.types, Active: s.types}}, nil
}
func (s *stubDeps) CountriesOfferingMerchantTypes(context.Context) ([]string, error) { return nil, nil }
func (s *stubDeps) ActiveMerchantAccountCount(context.Context, string) (int, error) {
	return s.activeMerchants, nil
}
func (s *stubDeps) DocumentTypeCounts(_ context.Context, ids []string) (map[string]compliance.DocumentTypeCounts, error) {
	return map[string]compliance.DocumentTypeCounts{ids[0]: {Active: s.docs}}, nil
}
func (s *stubDeps) ActivePaymentMethodCounts(context.Context, string) (finance.PaymentMethodCounts, error) {
	return finance.PaymentMethodCounts{Outbound: s.outbound, Inbound: s.inbound}, nil
}
func (s *stubDeps) FinancialReadiness(context.Context, string) (finance.Readiness, error) {
	return s.readiness, nil
}

func (s *stubDeps) AllergensApproved(context.Context, store.DB, string) (bool, error) {
	return !s.unreviewed, nil
}
func (s *stubDeps) HoldAllergenApproval(context.Context, store.DB, string) (bool, error) {
	return !s.unreviewed, nil
}

func ready() finance.Readiness {
	r := finance.Readiness{FinanciallyReady: true, Reasons: []string{}}
	r.Collection.Ready, r.Payout.Ready = true, true
	return r
}

type fixture struct {
	t       *testing.T
	tx      pgx.Tx
	h       *Handlers
	deps    *stubDeps
	actor   string
	country string
	slug    string
}

func newFixture(t *testing.T) *fixture {
	tx := testTx(t)
	ctx := context.Background()
	f := &fixture{t: t, tx: tx, deps: &stubDeps{types: 1, docs: 1, outbound: 1, inbound: 1, readiness: ready()}}
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('country-writes@geo.test', 'C', 'W') RETURNING "id"`).Scan(&f.actor); err != nil {
		t.Fatal(err)
	}
	f.slug = "geo-writes-test"
	if err := tx.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status", "updatedAt")
		VALUES ('Geo Writes', 'QZ', 'KES', '+999', $1, 'INACTIVE', '2026-01-01T00:00:00Z') RETURNING "id"`, f.slug).Scan(&f.country); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO "City" ("name", "countryId", "status") VALUES ('Geo City', $1, 'ACTIVE')`, f.country); err != nil {
		t.Fatal(err)
	}
	f.addArea("geo-writes-area", true, false)
	f.h = &Handlers{Store: store.NewCountries(tx), Merchants: f.deps, DocumentTypes: f.deps, Finance: f.deps, Allergens: f.deps,
		Now: func() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }}
	return f
}

// addArea inserts a marketplace area of the fixture's country: a draft, an
// authorized one, or a retired one (the launch checklist counts only the
// authorized, non-retired kind, decision 11).
func (f *fixture) addArea(slug string, authorized, retired bool) {
	f.t.Helper()
	var authorizedAt, retiredAt any
	if authorized {
		authorizedAt = "2026-01-01T00:00:00Z"
	}
	if retired {
		retiredAt = "2026-02-01T00:00:00Z"
	}
	_, err := f.tx.Exec(context.Background(), `INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone",
		"boundaries", "authorizedAt", "retiredAt", "updatedAt")
		VALUES ($1, $2, $2, $2, 'Africa/Nairobi', '{"type":"Polygon","coordinates":[[[0,0],[0,1],[1,1],[1,0],[0,0]]]}'::jsonb,
		$3::timestamp, $4::timestamp, '2026-01-01T00:00:00Z')`, f.country, slug, authorizedAt, retiredAt)
	if err != nil {
		f.t.Fatal(err)
	}
}

type result struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    json.RawMessage
}

func (f *fixture) call(scope iam.Scope, action, ref, contentType, body string) result {
	f.t.Helper()
	var rd *strings.Reader
	if body != "" || contentType != "" {
		rd = strings.NewReader(body)
	}
	var req *http.Request
	if rd != nil {
		req = httptest.NewRequest("PATCH", "/api/admin/v1/countries/"+ref+"/"+action, rd)
		req.Header.Set("Content-Type", contentType)
	} else {
		req = httptest.NewRequest("PATCH", "/api/admin/v1/countries/"+ref+"/"+action, nil)
	}
	req.SetPathValue("countryRef", ref)
	req = req.WithContext(admintest.WithAdmin(req.Context(), f.actor, scope))
	h := map[string]httpx.HandlerFunc{
		"activate": f.h.Activate, "deactivate": f.h.Deactivate,
		"ready-for-merchants": f.h.MerchantOnboarding(true), "not-ready-for-merchants": f.h.MerchantOnboarding(false),
		"ready-for-customers": f.h.CustomerOperations(true), "not-ready-for-customers": f.h.CustomerOperations(false),
		"inspection-policy": f.h.InspectionPolicy,
	}[action]
	rec := httptest.NewRecorder()
	if err := h(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var out result
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	out.Status = rec.Code
	return out
}

func (f *fixture) want(r result, status int, code string) {
	f.t.Helper()
	if r.Status != status || r.Code != code {
		f.t.Fatalf("got %d %q (%s), want %d %q", r.Status, r.Code, r.Message, status, code)
	}
}

type countryRow struct {
	Status, Policy        string
	ReadyM, ReadyC        bool
	ReadyMAt, ReadyCAt    *time.Time
	ReadyMBy, ReadyCBy    *string
	UpdatedAt             time.Time
	Audits, Events        int
	LastAction, LastEvent string
}

func (f *fixture) row() countryRow {
	f.t.Helper()
	var c countryRow
	err := f.tx.QueryRow(context.Background(), `SELECT "status"::text, "outletInspectionPolicy"::text,
		"readyForMerchantOnboarding", "readyForCustomerOperations", "merchantOnboardingReadyAt", "customerOperationsReadyAt",
		"merchantOnboardingReadyById", "customerOperationsReadyById", "updatedAt",
		(SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'Country' AND "entityId" = c."id"),
		(SELECT count(*) FROM "OutboxMessage" WHERE "topic" = $2 AND "key" = c."id"),
		coalesce((SELECT "action" FROM "AuditLog" WHERE "entityType" = 'Country' AND "entityId" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), ''),
		coalesce((SELECT "payload"::text FROM "OutboxMessage" WHERE "topic" = $2 AND "key" = c."id" ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), '')
		FROM "Country" c WHERE "id" = $1`, f.country, TopicCountryChanged).Scan(
		&c.Status, &c.Policy, &c.ReadyM, &c.ReadyC, &c.ReadyMAt, &c.ReadyCAt, &c.ReadyMBy, &c.ReadyCBy, &c.UpdatedAt,
		&c.Audits, &c.Events, &c.LastAction, &c.LastEvent)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func TestEveryWriteIsGlobalOnlyBeforeTheLookup(t *testing.T) {
	f := newFixture(t)
	for _, scope := range []iam.Scope{iam.CountryScope(f.country), iam.CountryScope("other"), iam.MarketScope("a", f.country), iam.NoScope} {
		for _, action := range []string{"activate", "deactivate", "ready-for-merchants", "not-ready-for-merchants",
			"ready-for-customers", "not-ready-for-customers"} {
			for _, ref := range []string{f.slug, "no-such-country"} {
				r := f.call(scope, action, ref, "", "")
				f.want(r, 403, "SCOPE_FORBIDDEN")
				if r.Message != "Operation beyond your current scope" {
					t.Fatalf("message %q", r.Message)
				}
			}
		}
		// C10 checks the field first (the controller), then the gate.
		f.want(f.call(scope, "inspection-policy", f.slug, "application/json", `{}`), 400, "MISSING_FIELDS")
		f.want(f.call(scope, "inspection-policy", "nope", "application/json", `{"policy":"ALL"}`), 403, "SCOPE_FORBIDDEN")
	}
	if c := f.row(); c.Audits != 0 || c.Events != 0 {
		t.Fatalf("refusals wrote: %+v", c)
	}
}

func TestNotFoundBySlugAndID(t *testing.T) {
	f := newFixture(t)
	for _, ref := range []string{"no-such-country", "00000000-0000-4000-8000-000000000000"} {
		for _, action := range []string{"activate", "deactivate", "ready-for-merchants", "not-ready-for-merchants",
			"ready-for-customers", "not-ready-for-customers"} {
			f.want(f.call(iam.GlobalScope, action, ref, "", ""), 404, "NOT_FOUND")
		}
		f.want(f.call(iam.GlobalScope, "inspection-policy", ref, "application/json", `{"policy":"ALL"}`), 404, "NOT_FOUND")
	}
	// The id works as a ref too.
	f.want(f.call(iam.GlobalScope, "not-ready-for-merchants", f.country, "", ""), 200, "")
}

func TestActivationGatesThenLifecycle(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope

	f.deps.types, f.deps.docs, f.deps.outbound = 0, 0, 0
	f.deps.readiness = finance.Readiness{Reasons: []string{"PAYOUTS_DISABLED", "CURRENCY_INACTIVE"}}
	r := f.call(g, "activate", f.slug, "", "")
	f.want(r, 400, "COUNTRY_NOT_READY")
	if want := "Resolve before activating this country: a merchant category, a document, a merchant payout method, financial readiness (merchant payouts disabled; configured currency is inactive)"; r.Message != want {
		t.Fatalf("message %q", r.Message)
	}
	f.deps.types, f.deps.docs, f.deps.outbound, f.deps.readiness = 1, 1, 1, ready()

	r = f.call(g, "activate", f.slug, "", "")
	f.want(r, 400, "READINESS_NOT_CONFIRMED")
	if r.Message != "Mark this country ready for merchant onboarding and customer operations before activating it" {
		t.Fatalf("message %q", r.Message)
	}

	// Customers before merchants is refused.
	f.want(f.call(g, "ready-for-customers", f.slug, "", ""), 400, "MERCHANT_ONBOARDING_NOT_READY")

	f.deps.types = 0
	r = f.call(g, "ready-for-merchants", f.slug, "", "")
	f.want(r, 400, "COUNTRY_NOT_READY")
	f.deps.types = 1
	r = f.call(g, "ready-for-merchants", f.slug, "", "")
	f.want(r, 200, "")
	if r.Message != "Country marked ready for merchant onboarding" || string(r.Data) != `{"success":true}` {
		t.Fatalf("%q %s", r.Message, r.Data)
	}
	c := f.row()
	if !c.ReadyM || c.ReadyMAt == nil || c.ReadyMBy == nil || *c.ReadyMBy != f.actor || c.LastAction != "country.merchant_onboarding_ready_changed" {
		t.Fatalf("after ready-for-merchants: %+v", c)
	}
	if !c.UpdatedAt.Equal(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("updatedAt not set by the write: %v", c.UpdatedAt)
	}
	if !strings.Contains(c.LastEvent, `"action": "readiness_changed"`) || !strings.Contains(c.LastEvent, `"milestone": "merchantOnboarding"`) {
		t.Fatalf("event %s", c.LastEvent)
	}

	r = f.call(g, "activate", f.slug, "", "")
	f.want(r, 400, "READINESS_NOT_CONFIRMED")
	if r.Message != "Mark this country ready for customer operations before activating it" {
		t.Fatalf("message %q", r.Message)
	}

	f.deps.inbound = 0
	f.want(f.call(g, "ready-for-customers", f.slug, "", ""), 400, "COUNTRY_NOT_READY")
	f.deps.inbound = 1
	f.deps.readiness.Collection.Ready = false
	f.deps.readiness.Collection.Reasons = []string{"COLLECTIONS_DISABLED"}
	r = f.call(g, "ready-for-customers", f.slug, "", "")
	f.want(r, 400, "COLLECTION_NOT_READY")
	if r.Message != "Resolve collection readiness first: customer collections disabled" {
		t.Fatalf("message %q", r.Message)
	}
	f.deps.readiness = ready()
	// Nobody has approved its allergen list: customers are not let in, by either door.
	f.deps.unreviewed = true
	f.want(f.call(g, "ready-for-customers", f.slug, "", ""), 400, "ALLERGENS_NOT_APPROVED")
	f.deps.unreviewed = false
	f.want(f.call(g, "ready-for-customers", f.slug, "", ""), 200, "")
	f.deps.unreviewed = true
	f.want(f.call(g, "activate", f.slug, "", ""), 400, "ALLERGENS_NOT_APPROVED")
	f.deps.unreviewed = false

	r = f.call(g, "activate", f.slug, "", "")
	f.want(r, 200, "")
	if r.Message != "Country activated" {
		t.Fatalf("message %q", r.Message)
	}
	f.want(f.call(g, "activate", f.slug, "", ""), 400, "ALREADY_ACTIVE")

	f.deps.activeMerchants = 3
	r = f.call(g, "deactivate", f.slug, "", "")
	f.want(r, 200, "")
	if string(r.Data) != `{"success":true,"activeMerchantCount":3}` || r.Message != "Country deactivated" {
		t.Fatalf("%q %s", r.Message, r.Data)
	}
	c = f.row()
	if c.Status != "INACTIVE" || c.ReadyM || c.ReadyC || c.ReadyMAt != nil || c.ReadyCBy != nil {
		t.Fatalf("deactivate did not reset: %+v", c)
	}
	var meta string
	if err := f.tx.QueryRow(context.Background(), `SELECT "metadata"::text FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'country.deactivated'`, f.country).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(meta, `"activeMerchantCount": 3`) {
		t.Fatalf("metadata %s", meta)
	}
	f.want(f.call(g, "deactivate", f.slug, "", ""), 400, "ALREADY_INACTIVE")

	// 3 readiness writes (merchants, customers) + activate + deactivate.
	if c.Audits != 4 || c.Events != 4 {
		t.Fatalf("audits %d events %d", c.Audits, c.Events)
	}
}

func TestPayoutGateIsKeptButUnreachableThroughTheChecklist(t *testing.T) {
	f := newFixture(t)
	f.deps.readiness = ready()
	f.deps.readiness.Payout.Ready = false
	f.deps.readiness.Payout.Reasons = []string{"PAYOUTS_DISABLED"}
	// The stub lets payout fail while FinanciallyReady stays true, which the
	// real rule never does: only so the branch is exercised.
	r := f.call(iam.GlobalScope, "ready-for-merchants", f.slug, "", "")
	f.want(r, 400, "PAYOUT_NOT_READY")
	if r.Message != "Resolve payout readiness first: merchant payouts disabled" {
		t.Fatalf("message %q", r.Message)
	}
}

func TestNotReadyHasNoNoOpCheck(t *testing.T) {
	f := newFixture(t)
	for range 2 {
		r := f.call(iam.GlobalScope, "not-ready-for-customers", f.slug, "", "")
		f.want(r, 200, "")
		if r.Message != "Country marked not ready for customer operations" {
			t.Fatalf("message %q", r.Message)
		}
	}
	if c := f.row(); c.Audits != 2 || c.Events != 2 {
		t.Fatalf("repeats: %+v", c)
	}
}

func TestInspectionPolicyBodies(t *testing.T) {
	f := newFixture(t)
	g := iam.GlobalScope
	for _, b := range []struct {
		ct, body string
		status   int
		code     string
	}{
		{"", "", 500, "INTERNAL_SERVER_ERROR"},                                   // no body: req.body undefined
		{"text/plain", "policy=ALL", 500, "INTERNAL_SERVER_ERROR"},               // unparsed type: undefined
		{"application/json", `{"policy":`, 500, "INTERNAL_SERVER_ERROR"},         // malformed
		{"application/json", `"ALL"`, 500, "INTERNAL_SERVER_ERROR"},              // strict mode
		{"application/json", `{"policy":"ALL"} x`, 500, "INTERNAL_SERVER_ERROR"}, // trailing data
		{"application/json", `{}`, 400, "MISSING_FIELDS"},
		{"application/json", `[]`, 400, "MISSING_FIELDS"},
		{"application/json", `{"policy":""}`, 400, "MISSING_FIELDS"},
		{"application/json", `{"policy":0}`, 400, "MISSING_FIELDS"},
		{"application/json", `{"policy":null}`, 400, "MISSING_FIELDS"},
		{"application/json", `{"policy":"all"}`, 400, "INVALID_POLICY"},
		{"application/json", `{"policy":["ALL"]}`, 400, "INVALID_POLICY"},
		{"application/json", `{"policy":1}`, 400, "INVALID_POLICY"},
		{"application/x-www-form-urlencoded", "policy=ALL&policy=NONE", 400, "INVALID_POLICY"},
		{"application/x-www-form-urlencoded", "policy=NONE", 200, ""},
		{"application/json; charset=utf-8", `{"policy":"ALL"}`, 200, ""},
		{"application/json", `{"policy":"ALL"}`, 200, ""},
	} {
		r := f.call(g, "inspection-policy", f.slug, b.ct, b.body)
		if r.Status != b.status || r.Code != b.code {
			t.Errorf("%s %q: got %d %q, want %d %q", b.ct, b.body, r.Status, r.Code, b.status, b.code)
		}
	}
	c := f.row()
	if c.Policy != "ALL" || c.Audits != 3 || c.Events != 0 {
		t.Fatalf("after policies: %+v", c)
	}
	// A malformed body is refused on every write, before anything else.
	f.want(f.call(g, "activate", f.slug, "application/json", `{`), 500, "INTERNAL_SERVER_ERROR")
}

func TestStaleVersionIs409AndWritesNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	before := f.row()
	// Another writer moves updatedAt after this request read the row.
	err := f.h.Store.Write(ctx, func(tx *store.CountryTx) error {
		return tx.SetInspectionPolicy(ctx, f.country, store.Version{Time: before.UpdatedAt.Add(-time.Second), Valid: true}, time.Now(), "ALL")
	})
	if !errors.Is(err, store.ErrStale) {
		t.Fatalf("stale write: %v", err)
	}
	wc := &writeCtx{actorID: f.actor}
	if err := f.h.lookup(httptestRef(f.slug), wc); err != nil {
		t.Fatal(err)
	}
	if _, err := f.tx.Exec(ctx, `UPDATE "Country" SET "updatedAt" = "updatedAt" + interval '1 second' WHERE "id" = $1`, f.country); err != nil {
		t.Fatal(err)
	}
	err = f.h.commit(ctx, wc, time.Now(), func(tx *store.CountryTx) error {
		return tx.SetInspectionPolicy(ctx, wc.country.ID, wc.country.UpdatedAt, time.Now(), "NONE")
	}, "country.inspection_policy_changed", map[string]any{}, nil, nil)
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusConflict || he.Code != "CONCURRENT_MODIFICATION" {
		t.Fatalf("got %v", err)
	}
	if c := f.row(); c.Policy != before.Policy || c.Audits != 0 {
		t.Fatalf("stale write left rows: %+v", c)
	}
}

func TestAuditFailureRollsTheWriteBack(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	before := f.row()
	wc := &writeCtx{actorID: "no-such-admin"} // AuditLog.adminUserId is a foreign key
	if err := f.h.lookup(httptestRef(f.slug), wc); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err := f.h.commit(ctx, wc, now, func(tx *store.CountryTx) error {
		return tx.SetInspectionPolicy(ctx, wc.country.ID, wc.country.UpdatedAt, now, "NONE")
	}, "country.inspection_policy_changed", map[string]any{}, nil, nil)
	if err == nil {
		t.Fatal("audit insert with an unknown admin succeeded")
	}
	if c := f.row(); c.Policy != before.Policy || !c.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("write survived its audit failure: %+v", c)
	}
}

func httptestRef(ref string) *http.Request {
	req := httptest.NewRequest("PATCH", "/x", nil)
	req.SetPathValue("countryRef", ref)
	return req
}

// Decision 11: the launch checklist and activation need an authorized,
// non-retired marketplace area. A city (a locality), a draft area and a
// retired area do not count.
func TestChecklistCountsOnlyAuthorizedAreas(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	g := iam.GlobalScope
	if _, err := f.tx.Exec(ctx, `DELETE FROM "MarketplaceArea" WHERE "countryId" = $1`, f.country); err != nil {
		t.Fatal(err)
	}
	f.addArea("geo-writes-draft", false, false)
	f.addArea("geo-writes-retired", true, true)

	r := f.call(g, "activate", f.slug, "", "")
	f.want(r, 400, "COUNTRY_NOT_READY")
	if want := "Resolve before activating this country: an authorized marketplace area"; r.Message != want {
		t.Fatalf("message %q, want %q (the fixture's City must not count)", r.Message, want)
	}
	cl, err := f.h.checklist(ctx, f.country)
	if err != nil {
		t.Fatal(err)
	}
	if cl.AuthorizedAreaCount != 0 || cl.ReadyToActivate {
		t.Fatalf("draft and retired areas counted: %+v", cl)
	}

	f.addArea("geo-writes-live", true, false)
	if cl, err = f.h.checklist(ctx, f.country); err != nil {
		t.Fatal(err)
	}
	if cl.AuthorizedAreaCount != 1 || !cl.ReadyToActivate {
		t.Fatalf("an authorized area did not count: %+v", cl)
	}
}
