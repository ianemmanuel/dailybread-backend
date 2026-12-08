package main

import (
	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"

	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Geography slice 3: the country reads (Go ADR-0003; recon 06 C1, C3, P7).
// Every admin actor the other cases create, the merchant actors and an
// anonymous caller send every request below to Express and to Go. Six
// fixture countries cover ready and not-ready launch checklists, every
// financial-readiness reason, empty and paged lists and the P7 filter.
//
// Only two differences are allowed, each recognised exactly, never
// normalised away:
//
//	(a) G-5: a country outside the admin's scope. Express answers 403
//	    SCOPE_FORBIDDEN; Go must answer 404 with the bytes of an unknown
//	    country.
//	(b) Decision 9: a CITY admin. Go must answer Express's bytes minus
//	    `_count` (C1) or `checklist` (C3), and nothing else.
//
// (c) Country.updatedAt adds nothing: C3 already returned it (findUnique
// returns every column) and C1/P7 never did.

// harnessSecretAlias is the provider-account alias the "ready" fixture uses.
// Both backends must be started with a (placeholder) variable for it, so
// that its credentials resolve: see the check in countryFixtures.
const harnessSecretAlias = "sessiondiff_harness"

// HarnessSecretVariable is the variable both backends need for the run.
const HarnessSecretVariable = "FINANCE_PROVIDER_SECRET__SESSIONDIFF_HARNESS__PLACEHOLDER"

type countryFixture struct {
	id, slug string
}

type countryFixtures struct {
	all      []countryFixture // r.country first, then F1..F5
	ready    string           // the fully ready country's slug
	notFound []byte           // Go's body for an unknown country
}

// countryFixtures builds F1..F5 and gives the session fixture country the
// merchant type and document type a P7 entry and a checklist need.
func (r *runner) countryFixtures() error {
	m, M := r.marker, strings.ToUpper(r.marker)
	cf := &countryFixtures{}
	r.cx = cf
	q := r.fx.db.QueryRow

	methods := map[string]string{} // PaymentMethod type → one id
	rows, err := r.fx.db.Query(r.ctx, `SELECT DISTINCT ON ("type") "type"::text, "id" FROM "PaymentMethod" ORDER BY "type", "id"`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t, id string
		if err := rows.Scan(&t, &id); err != nil {
			rows.Close()
			return err
		}
		methods[t] = id
	}
	rows.Close()
	for _, t := range []string{"CARD", "BANK", "MOBILE_MONEY", "DIGITAL_WALLET"} {
		if methods[t] == "" {
			return fmt.Errorf("seed payment method of type %s missing", t)
		}
	}
	var flutterwave string
	if err := q(r.ctx, `SELECT "id" FROM "PaymentProvider" WHERE "code" = 'FLUTTERWAVE' AND "status" = 'ACTIVE'`).Scan(&flutterwave); err != nil {
		return fmt.Errorf("seed provider FLUTTERWAVE: %w", err)
	}
	var kes string
	if err := q(r.ctx, `SELECT "status"::text FROM "Currency" WHERE "code" = 'KES'`).Scan(&kes); err != nil || kes != "ACTIVE" {
		return fmt.Errorf("seed currency KES missing or not ACTIVE (%s): %w", kes, err)
	}

	// Catalogue fixtures: a suspended merchant type and a deleted one (P7
	// must skip both), an inactive provider (no adapter) and an inactive currency.
	suspendedType, err := r.ins("MerchantType", []string{"name", "slug", "status"}, "Sessiondiff suspended "+m, "sd-suspended-"+m, "SUSPENDED")
	if err != nil {
		return err
	}
	deletedType, err := r.ins("MerchantType", []string{"name", "slug", "deletedAt"}, "Sessiondiff deleted "+m, "sd-deleted-"+m, time.Now().UTC())
	if err != nil {
		return err
	}
	deadProvider, err := r.ins("PaymentProvider", []string{"code", "name", "status"}, "SDX"+M, "Sessiondiff "+m, "INACTIVE")
	if err != nil {
		return err
	}
	deadCurrency, err := r.ins("Currency", []string{"code", "name", "status"}, "Q"+M, "Sessiondiff "+m, "INACTIVE")
	if err != nil {
		return err
	}

	country := func(suffix, code, status string, currencyCode any, timezones any) (countryFixture, error) {
		slug := "sessiondiff-" + m + "-" + strings.ToLower(suffix)
		id, err := r.ins("Country", []string{"name", "code", "currency", "currencyCode", "phoneCode", "slug", "status", "timezones"},
			"Sessiondiff "+m+" "+suffix, code+M, "KES", currencyCode, "+998", slug, status, timezones)
		return countryFixture{id: id, slug: slug}, err
	}
	account := func(countryID, provider, status, env, alias string, caps []string) (string, error) {
		return r.ins("CountryProviderAccount", []string{"countryId", "paymentProviderId", "status", "environment", "secretAlias", "enabledCapabilities"},
			countryID, provider, status, env, alias, caps)
	}
	method := func(countryID, typ, direction string, accountID any) error {
		_, err := r.ins("CountryPaymentMethod", []string{"countryId", "paymentMethodId", "direction", "countryProviderAccountId"},
			countryID, methods[typ], direction, accountID)
		return err
	}
	config := func(countryID, status string, currencyCode any, collections, payouts bool, mode string, bankAccount any) error {
		_, err := r.ins("CountryFinancialConfig", []string{"countryId", "status", "currencyCode", "collectionsEnabled", "payoutsEnabled",
			"bankVerificationMode", "bankVerificationProviderAccountId"}, countryID, status, currencyCode, collections, payouts, mode, bankAccount)
		return err
	}
	typeLink := func(countryID, typeID, status string) error {
		_, err := r.ins("MerchantTypeCountry", []string{"countryId", "merchantTypeId", "status"}, countryID, typeID, status)
		return err
	}
	docType := func(countryID, code, status string) error {
		_, err := r.ins("DocumentTypeConfig", []string{"name", "code", "scope", "countryId", "status"},
			"Sessiondiff permit", code, "MERCHANT", countryID, status)
		return err
	}
	tz := []string{"Africa/Nairobi", "Africa/Kampala"}

	// The session country: an ACTIVE country with cities, merchants, an
	// unwired outbound method (geography()), now an offered merchant type.
	var sessionSlug string
	if err := q(r.ctx, `SELECT "slug" FROM "Country" WHERE "id" = $1`, r.country).Scan(&sessionSlug); err != nil {
		return err
	}
	cf.all = append(cf.all, countryFixture{id: r.country, slug: sessionSlug})
	if err := typeLink(r.country, r.merchantType, "ACTIVE"); err != nil {
		return err
	}
	if err := docType(r.country, "SD_PERMIT", "ACTIVE"); err != nil {
		return err
	}

	// F1 Ready: every checklist item and every readiness dimension satisfied.
	f1, err := country("Ready", "R", "ACTIVE", "KES", tz)
	if err != nil {
		return err
	}
	cf.ready = f1.slug
	collect, err := account(f1.id, flutterwave, "ACTIVE", "TEST", harnessSecretAlias, []string{"COLLECTION_CARD", "COLLECTION_MOBILE_MONEY"})
	if err != nil {
		return err
	}
	pay, err := account(f1.id, flutterwave, "ACTIVE", "TEST", harnessSecretAlias, []string{"PAYOUT_BANK", "PAYOUT_MOBILE_MONEY"})
	if err != nil {
		return err
	}
	verify, err := account(f1.id, flutterwave, "ACTIVE", "TEST", harnessSecretAlias, []string{"BANK_ACCOUNT_RESOLUTION", "BANK_LIST"})
	if err != nil {
		return err
	}
	for _, e := range []error{
		method(f1.id, "CARD", "INBOUND", collect), method(f1.id, "MOBILE_MONEY", "INBOUND", collect),
		method(f1.id, "BANK", "OUTBOUND", pay),
		config(f1.id, "ACTIVE", "KES", true, true, "PROVIDER", verify),
		typeLink(f1.id, suspendedType, "ACTIVE"), typeLink(f1.id, r.merchantType, "ACTIVE"),
		docType(f1.id, "SD_PERMIT", "ACTIVE"), docType(f1.id, "SD_OLD", "INACTIVE"),
	} {
		if e != nil {
			return e
		}
	}
	// Its cities: one ACTIVE with every optional column set (numbers in the
	// bounding box written as Postgres keeps them, 1.50 and 1e1), one INACTIVE.
	if _, err := r.ins("City", []string{"countryId", "name", "code", "timezone", "slug", "status", "latitude", "longitude",
		"osmId", "boundarySource", "boundarySetAt", "boundingBox"},
		f1.id, "Readyville", "READYVILLE_"+M, "Africa/Nairobi", "readyville-"+m, "ACTIVE", -1.25, 36.8125,
		"1234567", "OSM", time.Date(2026, 11, 30, 8, 0, 0, 120_000_000, time.UTC), `{"north":-1.20,"south":-1.5,"east":36.90,"west":1e1}`); err != nil {
		return err
	}
	if _, err := r.ins("City", []string{"countryId", "name", "timezone", "slug", "status"},
		f1.id, "Asleep", "Africa/Nairobi", "asleep-"+m, "INACTIVE"); err != nil {
		return err
	}

	// F2 Bare: INACTIVE, nothing configured, no timezones (NULL), no cities.
	f2, err := country("Bare", "B", "INACTIVE", nil, nil)
	if err != nil {
		return err
	}
	if err := typeLink(f2.id, r.merchantType, "ACTIVE"); err != nil { // INACTIVE country: not in P7
		return err
	}

	// F3 Draft: config DRAFT, inactive currency, both switches off, and an
	// unhealthy account (SUSPENDED, LIVE, inactive provider without an
	// adapter, no credentials) that lacks bank verification and collection.
	f3, err := country("Draft", "D", "ACTIVE", "Q"+M, tz)
	if err != nil {
		return err
	}
	sick, err := account(f3.id, deadProvider, "SUSPENDED", "LIVE", "sessiondiff_absent", []string{"PAYOUT_BANK"})
	if err != nil {
		return err
	}
	for _, e := range []error{
		method(f3.id, "CARD", "INBOUND", sick), method(f3.id, "MOBILE_MONEY", "OUTBOUND", nil),
		config(f3.id, "DRAFT", "Q"+M, false, false, "PROVIDER", sick),
		typeLink(f3.id, r.merchantType, "INACTIVE"), // inactive link: not in P7
	} {
		if e != nil {
			return e
		}
	}

	// F4 Manual: MANUAL verification, the config names no currency (the
	// country's KES applies), an unwired inbound method, and a BANK payout
	// wired to an account without a payout capability.
	f4, err := country("Manual", "M", "ACTIVE", "KES", tz)
	if err != nil {
		return err
	}
	noPayout, err := account(f4.id, flutterwave, "ACTIVE", "TEST", harnessSecretAlias, []string{"COLLECTION_CARD"})
	if err != nil {
		return err
	}
	for _, e := range []error{
		method(f4.id, "CARD", "INBOUND", nil), method(f4.id, "BANK", "OUTBOUND", noPayout),
		config(f4.id, "ACTIVE", nil, true, true, "MANUAL", nil),
		typeLink(f4.id, deletedType, "ACTIVE"), // deleted type: not in P7
	} {
		if e != nil {
			return e
		}
	}

	// F5 Nocurrency: no currency anywhere, PROVIDER mode with no
	// verification account, and a payout account that is a DRAFT without
	// credentials; collection is healthy.
	f5, err := country("Nocurrency", "N", "ACTIVE", nil, []string{})
	if err != nil {
		return err
	}
	ok5, err := account(f5.id, flutterwave, "ACTIVE", "TEST", harnessSecretAlias, []string{"COLLECTION_CARD"})
	if err != nil {
		return err
	}
	draft5, err := account(f5.id, flutterwave, "DRAFT", "TEST", "sessiondiff_absent", []string{"PAYOUT_MOBILE_MONEY"})
	if err != nil {
		return err
	}
	for _, e := range []error{
		method(f5.id, "DIGITAL_WALLET", "INBOUND", ok5), method(f5.id, "MOBILE_MONEY", "OUTBOUND", draft5),
		config(f5.id, "ACTIVE", nil, true, true, "PROVIDER", nil),
		typeLink(f5.id, r.merchantType, "ACTIVE"),
	} {
		if e != nil {
			return e
		}
	}
	cf.all = append(cf.all, f1, f2, f3, f4, f5)
	_ = deadCurrency
	return nil
}

// countryRequests is every admin request.
func (r *runner) countryRequests() []string {
	const c = "/api/admin/v1/countries"
	m := r.marker
	q := []string{c, c + "/"}
	for _, s := range []string{
		"search=" + m, "search=" + m + "&status=ACTIVE", "search=" + m + "&status=INACTIVE", "search=" + strings.ToUpper(m),
		"search=" + m + "&page=2&pageSize=4", "search=" + m + "&page=3&pageSize=4", "search=" + m + "&pageSize=0",
		"search=" + m + "&pageSize=-2", "search=" + m + "&page=-1&pageSize=-2", "search=" + m + "&page=2&pageSize=-2",
		"search=" + m + "&page=0", "search=" + m + "&page=-3", "page=abc", "pageSize=abc", "search=" + m + "&pageSize=1.7",
		"search=" + m + "&page=0x2&pageSize=2", "search=" + m + "&page=&pageSize=", "search=" + m + "&page=1&page=2",
		"search=" + m + "&pageSize=2&pageSize=3", "search=a&search=b", "status=bogus", "status=active",
		"status=ACTIVE&status=INACTIVE", "status=&search=" + m, "search=%25", "search=_", "search=no-such-country-" + m,
		"pageSize=300", "status=INACTIVE&pageSize=7&page=4", "page=99999999999999999999",
	} {
		q = append(q, c+"?"+s)
	}
	for _, f := range r.cx.all {
		q = append(q, c+"/"+f.slug, c+"/"+f.id, c+"/"+strings.ToUpper(f.id))
	}
	q = append(q, c+"/"+r.cx.all[1].slug+"/", c+"/ke", c+"/KE", c+"/no-such-country-"+m,
		c+"/00000000-0000-4000-8000-000000000000", c+"/insights", c+"/"+r.kenya)
	return q
}

var metaRequests = []string{"/api/meta/v1/countries", "/api/meta/v1/countries/"}

func countryRouteName(path string) string {
	p := strings.SplitN(path, "?", 2)[0]
	switch {
	case strings.HasPrefix(p, "/api/meta/"):
		return "P7 onboarding countries"
	case p == "/api/admin/v1/countries" || p == "/api/admin/v1/countries/":
		return "C1 countries"
	}
	return "C3 country"
}

// countryVerdict is how one request compared.
type countryVerdict string

const (
	verdictMatch   countryVerdict = "MATCH"
	verdictScope   countryVerdict = "EXPECTED (a) out of scope → 404"
	verdictCity    countryVerdict = "EXPECTED (b) CITY: identity only"
	verdictDiff    countryVerdict = "DIFF"
	cityActorName                 = "admin-city"
	unknownCountry                = "/api/admin/v1/countries/no-such-country-"
)

// classify applies the two allowed differences, exactly.
func (r *runner) classify(actor, path string, es, gs int, eb, gb []byte) countryVerdict {
	if es == gs && string(eb) == string(gb) {
		return verdictMatch
	}
	// (a): Express refused the scope; Go says what it says for an unknown country.
	if es == http.StatusForbidden && gs == http.StatusNotFound && errorCode(eb) == "SCOPE_FORBIDDEN" &&
		string(gb) == string(r.cx.notFound) {
		return verdictScope
	}
	// (b): Express's bytes for a CITY admin minus the country-wide parts.
	if actor == cityActorName && es == http.StatusOK && gs == http.StatusOK {
		x, err1 := harness.ParseOrdered(eb)
		y, err2 := harness.ParseOrdered(gb)
		if err1 == nil && err2 == nil {
			removed := 0
			if data := child(x, "data"); data != nil {
				if list := child(data, "countries"); list != nil {
					for _, c := range list.Vals {
						removed += drop(c, "_count")
					}
				} else {
					removed += drop(data, "checklist")
				}
			}
			if removed > 0 && len(harness.DiffNodes("$", x, y)) == 0 {
				return verdictCity
			}
		}
	}
	return verdictDiff
}

func errorCode(b []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(b, &e)
	return e.Code
}

func child(n *harness.Node, key string) *harness.Node {
	if n == nil || n.Kind != "object" {
		return nil
	}
	for i, k := range n.Keys {
		if k == key {
			return n.Vals[i]
		}
	}
	return nil
}

func drop(n *harness.Node, key string) int {
	if n == nil || n.Kind != "object" {
		return 0
	}
	for i, k := range n.Keys {
		if k == key {
			n.Keys = append(n.Keys[:i], n.Keys[i+1:]...)
			n.Vals = append(n.Vals[:i], n.Vals[i+1:]...)
			return 1
		}
	}
	return 0
}

// allReadinessReasons is FinancialReadinessReason (@repo/types enums/finance.ts).
var allReadinessReasons = []string{
	"FINANCIAL_CONFIG_MISSING", "FINANCIAL_CONFIG_NOT_ACTIVE", "CURRENCY_NOT_CONFIGURED", "CURRENCY_INACTIVE",
	"PROVIDER_ACCOUNT_NOT_CONFIGURED", "PROVIDER_ACCOUNT_NOT_ACTIVE", "PROVIDER_INACTIVE", "PROVIDER_ENVIRONMENT_MISMATCH",
	"COLLECTIONS_DISABLED", "NO_COLLECTION_CAPABILITY", "NO_VALID_INBOUND_PAYMENT_METHOD", "PAYOUTS_DISABLED",
	"NO_PAYOUT_CAPABILITY", "NO_VALID_OUTBOUND_PAYOUT_METHOD", "NO_BANK_VERIFICATION_CAPABILITY",
	"PROVIDER_ADAPTER_UNAVAILABLE", "PROVIDER_CREDENTIALS_UNRESOLVED", "NO_INBOUND_METHOD_WIRED_TO_PROVIDER",
	"NO_OUTBOUND_METHOD_WIRED_TO_PROVIDER",
}

// compareCountries sends every request for every actor and tallies verdicts
// per route. It fails on any DIFF, on a fixture that does not reach its
// intended state, and on a readiness reason no fixture produced.
func (r *runner) compareCountries(ctx context.Context) (bool, error) {
	type tally struct{ match, scope, city, diff int }
	byRoute := map[string]*tally{}
	ok := true
	n := 0
	reasons := map[string]bool{}
	readySeen := false

	send := func(base, path, tok string) (int, []byte, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		res, err := r.http.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		return res.StatusCode, b, err
	}

	run := func(actor string, paths []string, token func() (string, error)) error {
		for _, path := range paths {
			tok, err := token()
			if err != nil {
				return fmt.Errorf("%s token: %w", actor, err)
			}
			es, eb, err := send(r.express, path, tok)
			if err != nil {
				return fmt.Errorf("express %s: %w", path, err)
			}
			gs, gb, err := send(r.goURL, path, tok)
			if err != nil {
				return fmt.Errorf("go %s: %w", path, err)
			}
			rt := countryRouteName(path)
			if byRoute[rt] == nil {
				byRoute[rt] = &tally{}
			}
			if actor == "admin-global" && es == http.StatusOK && rt == "C3 country" {
				var body struct {
					Data struct {
						Slug      string
						Checklist *struct {
							FinancialReadinessReasons []string
							ReadyToActivate           bool
						}
					}
				}
				if json.Unmarshal(eb, &body) == nil && body.Data.Checklist != nil {
					for _, x := range body.Data.Checklist.FinancialReadinessReasons {
						reasons[x] = true
					}
					if body.Data.Slug == r.cx.ready && body.Data.Checklist.ReadyToActivate {
						readySeen = true
					}
				}
			}
			v := r.classify(actor, path, es, gs, eb, gb)
			t := byRoute[rt]
			switch v {
			case verdictMatch:
				t.match++
				continue
			case verdictScope:
				t.scope++
				continue
			case verdictCity:
				t.city++
				continue
			}
			ok = false
			t.diff++
			n++
			var diffs []string
			if es != gs {
				diffs = append(diffs, fmt.Sprintf("status %d vs %d", es, gs))
			}
			diffs = append(diffs, harness.JSONDiff(eb, gb)...)
			base := filepath.Join(r.out, fmt.Sprintf("%s-country-%03d", r.marker, n))
			_ = os.WriteFile(base+".express.json", eb, 0o600)
			_ = os.WriteFile(base+".go.json", gb, 0o600)
			_ = os.WriteFile(base+".request.txt", []byte(actor+" "+path+"\n"), 0o600)
			r.logf("DIFF %-29s %-24s #%03d %s", actor, rt, n, strings.Join(diffs, "; "))
		}
		return nil
	}

	// Go's body for an unknown country, the reference for (a).
	adminCases := []*tcase{}
	merchantCases := []*tcase{}
	for _, c := range r.cases {
		switch c.realm {
		case harness.Admin:
			adminCases = append(adminCases, c)
		case harness.Merchant:
			merchantCases = append(merchantCases, c)
		}
	}
	for _, c := range adminCases {
		if c.name != "admin-global" {
			continue
		}
		s, err := r.clerk[c.realm].SignIn(c.clerkID)
		if err != nil {
			return false, err
		}
		tok, err := s.Token()
		if err != nil {
			return false, err
		}
		st, b, err := send(r.goURL, unknownCountry+r.marker, tok)
		if err != nil {
			return false, err
		}
		if st != http.StatusNotFound {
			return false, fmt.Errorf("go answered %d for an unknown country", st)
		}
		r.cx.notFound = b
	}

	tokens := func(c *tcase) func() (string, error) {
		var tok string
		var minted time.Time
		var s *harness.Session
		return func() (string, error) {
			if s == nil {
				var err error
				if s, err = r.clerk[c.realm].SignIn(c.clerkID); err != nil {
					return "", err
				}
			}
			if time.Since(minted) > 30*time.Second {
				var err error
				if tok, err = s.Token(); err != nil {
					return "", err
				}
				minted = time.Now()
			}
			return tok, nil
		}
	}
	anonymous := func() (string, error) { return "", nil }

	adminPaths := r.countryRequests()
	for _, c := range adminCases {
		if err := run(c.name, adminPaths, tokens(c)); err != nil {
			return false, err
		}
	}
	if err := run("anonymous", append(append([]string{}, adminPaths[:3]...), metaRequests...), anonymous); err != nil {
		return false, err
	}
	for _, c := range merchantCases {
		if err := run(c.name, metaRequests, tokens(c)); err != nil {
			return false, err
		}
	}

	names := make([]string, 0, len(byRoute))
	for k := range byRoute {
		names = append(names, k)
	}
	sort.Strings(names)
	r.logf("%-24s %6s %13s %13s %6s", "COUNTRY ROUTE", "MATCH", "EXPECTED (a)", "EXPECTED (b)", "DIFF")
	for _, k := range names {
		t := byRoute[k]
		r.logf("%-24s %6d %13d %13d %6d", k, t.match, t.scope, t.city, t.diff)
	}
	r.logf("  (a) G-5: out of scope answers 404, the bytes of an unknown country, where Express answered 403 SCOPE_FORBIDDEN")
	r.logf("  (b) decision 9: a CITY admin gets Express's bytes without _count (C1) / checklist (C3)")
	r.logf("  %d admin actors × %d requests, anonymous × %d, %d merchant actors × %d",
		len(adminCases), len(adminPaths), 3+len(metaRequests), len(merchantCases), len(metaRequests))

	var missing []string
	for _, x := range allReadinessReasons {
		if !reasons[x] {
			missing = append(missing, x)
		}
	}
	if len(missing) > 0 {
		ok = false
		r.logf("FIXTURE readiness reasons never produced: %s", strings.Join(missing, ", "))
	} else {
		r.logf("  readiness: all %d reasons produced by the fixtures", len(allReadinessReasons))
	}
	if !readySeen {
		ok = false
		r.logf("FIXTURE %s is not ready to activate: start BOTH backends with %s set (any non-blank placeholder)",
			r.cx.ready, HarnessSecretVariable)
	} else {
		r.logf("  readiness: %s is ready to activate", r.cx.ready)
	}
	return ok, nil
}
