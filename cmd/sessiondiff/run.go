package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

// Fixture mode: create a principal for every case the session endpoints
// distinguish, sign each in through Clerk as its app's browser would, send
// the same token to Express and to Go, and require identical status and
// bytes. Everything created is recorded in the manifest and deleted at the
// end, whatever happened.

type tcase struct {
	name    string
	realm   harness.Realm
	email   string
	clerkID string
	rowID   string // the principal row (AdminUser / MerchantUser / ConsumerAccount)
	// after the cache wait, just before comparing: what webhooks must not see
	late func(ctx context.Context) error
	// provisions: Go provisions this principal on the first request (8E,
	// ADR-0002 §2.8) where Express answers "not provisioned". The case passes
	// when Express refuses first, Go then answers 200, and Express, asked
	// again, returns Go's bytes from the row Go created.
	provisions bool
	// goOnly: the exact bytes Go adds that Express never sends (slice 13: a
	// MARKET session's scope.market, because Express may not read an area's
	// name). The case requires them in Go's body exactly once and never in
	// Express's, removes them, and compares the rest byte for byte.
	goOnly string
}

// areaAName is the fixture area of the MARKET admin case, as Go's session names it.
const areaAName = "Diffton Ops"

type runner struct {
	ctx     context.Context
	fx      *fixtures
	clerk   map[harness.Realm]*harness.Clerk
	marker  string
	cases   []*tcase
	express string
	goURL   string
	out     string
	logf    func(string, ...any)
	http    *http.Client

	// shared fixture ids
	country, cityA, kenya           string
	areaA, areaB, areaC             string // the customer's markets (MarketplaceAreas); also the MARKET admin scopes
	merchantType, docType           string
	payMethod                       string
	countryAdmin                    string
	flagMerchant, suspendedMerchant string
	ix                              *identityFixtures
	cx                              *countryFixtures
}

var paths = map[harness.Realm]string{
	harness.Admin:    "/api/admin/v1/auth/session",
	harness.Merchant: "/api/merchant/v1/auth/session",
	harness.Customer: "/api/customer/v1/auth/session",
}

func (r *runner) email(name string) string {
	return fmt.Sprintf("sessiondiff-%s-%s+clerk_test@example.com", r.marker, name)
}

// user creates the Clerk user of a case and records it.
func (r *runner) user(c *tcase) error {
	c.email = r.email(c.name)
	id, err := r.clerk[c.realm].CreateUser(c.email)
	if err != nil {
		return err
	}
	c.clerkID = id
	r.cases = append(r.cases, c)
	return r.fx.m.addClerk(c.realm, id)
}

func (r *runner) ins(table string, cols []string, vals ...any) (string, error) {
	return r.fx.insert(r.ctx, table, cols, vals...)
}

// ---- geography ------------------------------------------------------------

// The customer geography sits in the empty South Atlantic (around 20°W
// 41°S), away from every area of the dev database: marketplace areas never
// overlap (ADR-0003 decision 2), and geography() refuses to run if one
// already covers this ground. Area A is the market whose point policy is
// each address's serviceability (geography slice 10), and, with area B (a
// second listed market, no addresses) and area C (a draft, never listed),
// what the customer's chosen markets (ConsumerMarket) are keyed by. A market
// is never a City; the cities (localities: a name and a status, slice 12)
// remain for admin scopes and outlets.
const (
	areaA = `{"type":"Polygon","coordinates":[[[-20.4,-41.4],[-20.1,-41.4],[-20.1,-41.2],[-20.4,-41.2],[-20.4,-41.4]]]}`
	areaB = `{"type":"Polygon","coordinates":[[[-20.0,-41.4],[-19.8,-41.4],[-19.8,-41.2],[-20.0,-41.2],[-20.0,-41.4]]]}`
	// Central: active, ordering on. Annex: a draft (§5.2 rule 4: not open).
	zoneCentral = `{"type":"Polygon","coordinates":[[[-20.3,-41.38],[-20.22,-41.38],[-20.22,-41.22],[-20.3,-41.22],[-20.3,-41.38]]]}`
	zoneAnnex   = `{"type":"MultiPolygon","coordinates":[[[[-20.2,-41.38],[-20.12,-41.38],[-20.12,-41.22],[-20.2,-41.22],[-20.2,-41.38]]]]}`
	// A restriction blocking ordering, in the area outside every zone.
	restrictionGate = `{"type":"Polygon","coordinates":[[[-20.2,-41.4],[-20.1,-41.4],[-20.1,-41.385],[-20.2,-41.385],[-20.2,-41.4]]]}`
)

func (r *runner) geography() error {
	var err error
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t.UTC() }
	m := r.marker
	if r.country, err = r.ins("Country",
		[]string{"name", "code", "currency", "currencyCode", "phoneCode", "slug", "status", "readyForCustomerOperations"},
		"Sessiondiff "+m, "X"+strings.ToUpper(m), "KES", "KES", "+999", "sessiondiff-"+m, "ACTIVE", true); err != nil {
		return err
	}
	if r.cityA, err = r.ins("City", []string{"countryId", "name", "status"},
		r.country, "Diffton", "ACTIVE"); err != nil {
		return err
	}
	var taken int
	if err := r.fx.db.QueryRow(r.ctx, `SELECT count(*) FROM "MarketplaceArea"
		WHERE "retiredAt" IS NULL AND (
			extensions.ST_Intersects("geom", extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON($1::text), 4326)) OR
			extensions.ST_Intersects("geom", extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON($2::text), 4326)))`,
		areaA, areaB).Scan(&taken); err != nil {
		return fmt.Errorf("area overlap check: %w", err)
	}
	if taken > 0 {
		return fmt.Errorf("a marketplace area of the dev database already covers the fixture ground; move the fixtures")
	}
	area, err := r.ins("MarketplaceArea", []string{"countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt"},
		r.country, areaAName, "Diffton", "diffton-area-"+m, "Africa/Nairobi", areaA, at("2026-11-01T00:00:00Z"))
	if err != nil {
		return err
	}
	r.areaA = area
	if r.areaB, err = r.ins("MarketplaceArea", []string{"countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt"},
		r.country, "Ashby Ops", "Ashby", "ashby-area-"+m, "Africa/Nairobi", areaB, at("2026-11-01T00:00:00Z")); err != nil {
		return err
	}
	// A draft: not listed, so a customer's row for it is never offered.
	// A draft area is also the invalid MARKET scope of the admin cases.
	if r.areaC, err = r.ins("MarketplaceArea", []string{"countryId", "name", "publicName", "slug", "timezone"},
		r.country, "Closedham Ops", "Closedham", "closedham-area-"+m, "Africa/Nairobi"); err != nil {
		return err
	}
	if _, err = r.ins("OperationalZone", []string{"marketplaceAreaId", "name", "publicName", "boundaries", "orderingEnabled",
		"platformDeliveryEnabled", "activatedAt"},
		area, "Central", "Central Diffton", zoneCentral, true, true, at("2026-11-01T00:00:00Z")); err != nil {
		return err
	}
	if _, err = r.ins("OperationalZone", []string{"marketplaceAreaId", "name", "publicName", "boundaries", "orderingEnabled"},
		area, "Annex", "Diffton Annex", zoneAnnex, true); err != nil {
		return err
	}
	if _, err = r.ins("GeographicRestriction", []string{"countryId", "boundaries", "category", "reason", "blocksOrdering", "startsAt"},
		r.country, restrictionGate, "SECURITY", "sessiondiff: never sent to a customer", true, at("2026-11-01T00:00:00Z")); err != nil {
		return err
	}
	q := r.fx.db.QueryRow
	if err := q(r.ctx, `SELECT "id" FROM "Country" WHERE "code" = 'KE'`).Scan(&r.kenya); err != nil {
		return fmt.Errorf("seed country KE: %w", err)
	}
	if err := q(r.ctx, `SELECT "id" FROM "MerchantType" ORDER BY "name" LIMIT 1`).Scan(&r.merchantType); err != nil {
		return fmt.Errorf("seed merchant type: %w", err)
	}
	if err := q(r.ctx, `SELECT "id" FROM "DocumentTypeConfig" LIMIT 1`).Scan(&r.docType); err != nil {
		return fmt.Errorf("seed document type: %w", err)
	}
	var method string
	if err := q(r.ctx, `SELECT "id" FROM "PaymentMethod" ORDER BY "id" LIMIT 1`).Scan(&method); err != nil {
		return fmt.Errorf("seed payment method: %w", err)
	}
	var direction string
	if err := q(r.ctx, `SELECT e.enumlabel FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid
		WHERE t.typname = 'PaymentDirection' ORDER BY e.enumsortorder DESC LIMIT 1`).Scan(&direction); err != nil {
		return fmt.Errorf("payment direction: %w", err)
	}
	r.payMethod, err = r.ins("CountryPaymentMethod", []string{"countryId", "paymentMethodId", "direction"}, r.country, method, direction)
	return err
}

// ---- admins ---------------------------------------------------------------

type adminSpec struct {
	name, role        string // role "" = no role
	scope, scopeArea  string // GLOBAL | COUNTRY | MARKET | "" (none)
	scopeCountry      string
	middle            any
	link, suspendLate bool
}

func (r *runner) admins() error {
	var roles = map[string]string{}
	rows, err := r.fx.db.Query(r.ctx, `SELECT "name", "id" FROM "AdminRole" WHERE "name" IN ('super_admin', 'merchant_ops')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			return err
		}
		roles[n] = id
	}
	rows.Close()
	specs := []adminSpec{
		{name: "admin-global", role: "super_admin", scope: "GLOBAL", middle: "Q", link: true},
		{name: "admin-country", role: "merchant_ops", scope: "COUNTRY", scopeCountry: r.country, link: true},
		{name: "admin-country-quiet", role: "merchant_ops", scope: "COUNTRY", scopeCountry: r.kenya, link: true},
		{name: "admin-market", role: "merchant_ops", scope: "MARKET", scopeCountry: r.country, scopeArea: r.areaA, link: true},
		{name: "admin-market-draft", role: "merchant_ops", scope: "MARKET", scopeCountry: r.country, scopeArea: r.areaC, link: true},
		{name: "admin-no-role", scope: "COUNTRY", scopeCountry: r.country, link: true},
		{name: "admin-no-scope", role: "merchant_ops", link: true},
		{name: "admin-suspended", role: "merchant_ops", scope: "COUNTRY", scopeCountry: r.country, link: true, suspendLate: true},
		{name: "admin-unlinked", role: "merchant_ops", scope: "COUNTRY", scopeCountry: r.country},
	}
	for _, s := range specs {
		c := &tcase{name: s.name, realm: harness.Admin}
		var roleID any
		if s.role != "" {
			roleID = roles[s.role]
		}
		// The row exists, ACTIVE, before the Clerk user does: the admin webhook
		// then skips it ("already active") instead of deleting the user.
		id, err := r.ins("AdminUser", []string{"email", "firstName", "middleName", "lastName", "status", "isActive", "roleId"},
			r.email(s.name), "Session", s.middle, strings.TrimPrefix(s.name, "admin-"), "active", true, roleID)
		if err != nil {
			return err
		}
		c.rowID = id
		if s.role != "" {
			rows, err := r.fx.db.Query(r.ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
				SELECT $1, rp."permissionId", $1 FROM "AdminRolePermission" rp WHERE rp."roleId" = $2 RETURNING "id"`, id, roles[s.role])
			if err != nil {
				return err
			}
			var ids []string
			for rows.Next() {
				var g string
				if err := rows.Scan(&g); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, g)
			}
			rows.Close()
			for _, g := range ids {
				if err := r.fx.m.addRow("AdminUserPermission", g); err != nil {
					return err
				}
			}
		}
		if s.scope != "" {
			var country, area any
			if s.scopeCountry != "" {
				country = s.scopeCountry
			}
			if s.scopeArea != "" {
				area = s.scopeArea
			}
			if _, err := r.ins("AdminUserScope", []string{"adminUserId", "scopeType", "countryId", "marketplaceAreaId"}, id, s.scope, country, area); err != nil {
				return err
			}
		}
		if err := r.user(c); err != nil {
			return err
		}
		if s.link {
			if err := r.fx.update(r.ctx, "AdminUser", id, `"externalAuthId" = $2`, c.clerkID); err != nil {
				return err
			}
		}
		if s.suspendLate {
			c.late = func(ctx context.Context) error {
				return r.fx.update(ctx, "AdminUser", id, `"status" = 'suspended', "isActive" = false`)
			}
		}
		if s.name == "admin-country" {
			r.countryAdmin = id
		}
		if s.name == "admin-market" {
			c.goOnly = `,"market":{"id":"` + r.areaA + `","name":"` + areaAName + `"}`
		}
	}
	return nil
}

// ---- merchants ------------------------------------------------------------

func (r *runner) merchants() error {
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t.UTC() }
	n := 0
	app := func(mu, status string, extra map[string]any) (string, error) {
		cols := []string{"userId", "countryId", "merchantTypeId", "status"}
		vals := []any{mu, r.country, r.merchantType, status}
		for _, k := range []string{"submittedAt", "reviewedAt", "approvedAt", "rejectionReason", "revisionNotes", "reasonCode"} {
			if v, ok := extra[k]; ok {
				cols, vals = append(cols, k), append(vals, v)
			}
		}
		return r.ins("MerchantApplication", cols, vals...)
	}
	account := func(c *tcase, mu, status string, extra map[string]any) (string, error) {
		a, err := app(mu, "APPROVED", map[string]any{"submittedAt": at("2026-11-01T08:00:00Z"), "approvedAt": at("2026-11-02T09:30:00.250Z")})
		if err != nil {
			return "", err
		}
		n++
		cols := []string{"userId", "applicationId", "countryId", "merchantTypeId", "status", "legalBusinessName",
			"businessEmail", "businessPhone", "ownerFirstName", "ownerLastName", "businessAddress"}
		vals := []any{mu, a, r.country, r.merchantType, status, "Diff Foods " + c.name,
			c.email, fmt.Sprintf("+999700%04d", n), "Owner", c.name, "1 Test Road"}
		for _, k := range []string{"suspensionReason", "suspendedAt", "suspensionUntil"} {
			if v, ok := extra[k]; ok {
				cols, vals = append(cols, k), append(vals, v)
			}
		}
		id, err := r.ins("MerchantAccount", cols, vals...)
		if err != nil {
			return "", err
		}
		// The approval of an application makes its applicant the merchant's admin.
		_, err = r.ins("MerchantMember", []string{"merchantId", "merchantUserId", "role", "status", "outletScope", "joinedAt"},
			id, mu, "MERCHANT_ADMIN", "ACTIVE", "ALL", at("2026-11-02T09:30:00.250Z"))
		return id, err
	}
	outlet := func(acc string, closedUntil any) error {
		_, err := r.ins("Outlet", []string{"merchantId", "name", "cityId", "addressLine1", "latitude", "longitude", "temporarilyClosedUntil"},
			acc, "Main", r.cityA, "1 Test Road", -1.3, 36.8, closedUntil)
		return err
	}
	payout := func(acc, verification string, isDefault bool) error {
		_, err := r.ins("MerchantPayoutAccount", []string{"merchantId", "countryPaymentMethodId", "verificationStatus", "isDefault"},
			acc, r.payMethod, verification, isDefault)
		return err
	}
	profile := func(acc, review string, published bool) error {
		_, err := r.ins("MerchantProfile", []string{"merchantAccountId", "displayName", "reviewStatus", "isPublished"},
			acc, "Diff Kitchen", review, published)
		return err
	}

	type spec struct {
		name  string
		build func(c *tcase, mu string) error
	}
	specs := []spec{
		{"merchant-not-started", nil},
		{"merchant-draft", func(c *tcase, mu string) error { _, err := app(mu, "DRAFT", nil); return err }},
		{"merchant-submitted", func(c *tcase, mu string) error {
			_, err := app(mu, "SUBMITTED", map[string]any{"submittedAt": at("2026-11-20T10:15:30.123Z")})
			return err
		}},
		{"merchant-under-review", func(c *tcase, mu string) error {
			_, err := app(mu, "UNDER_REVIEW", map[string]any{"submittedAt": at("2026-11-20T10:15:30Z")})
			return err
		}},
		{"merchant-needs-revision", func(c *tcase, mu string) error {
			_, err := app(mu, "NEEDS_REVISION", map[string]any{"submittedAt": at("2026-11-20T10:15:30Z"),
				"reviewedAt": at("2026-11-21T11:00:00Z"), "revisionNotes": "Upload a clearer permit", "reasonCode": "DOCS_UNCLEAR"})
			return err
		}},
		{"merchant-rejected", func(c *tcase, mu string) error {
			_, err := app(mu, "REJECTED", map[string]any{"submittedAt": at("2026-11-20T10:15:30Z"),
				"reviewedAt": at("2026-11-22T12:00:00Z"), "rejectionReason": "Outside service area", "reasonCode": "OUT_OF_AREA"})
			return err
		}},
		// APPROVED with no account: Express logs a data inconsistency and reports PENDING_REVIEW.
		{"merchant-approved-no-account", func(c *tcase, mu string) error {
			_, err := app(mu, "APPROVED", map[string]any{"approvedAt": at("2026-11-23T08:00:00Z")})
			return err
		}},
		{"merchant-active-bare", func(c *tcase, mu string) error { _, err := account(c, mu, "ACTIVE", nil); return err }},
		{"merchant-active-live", func(c *tcase, mu string) error {
			acc, err := account(c, mu, "ACTIVE", nil)
			if err == nil {
				err = payout(acc, "VERIFIED", true)
			}
			if err == nil {
				err = payout(acc, "PENDING", false)
			}
			if err == nil {
				err = profile(acc, "AUTO_APPROVED", true)
			}
			if err == nil {
				err = outlet(acc, nil)
			}
			return err
		}},
		{"merchant-active-flagged", func(c *tcase, mu string) error {
			acc, err := account(c, mu, "ACTIVE", nil)
			if err == nil {
				r.flagMerchant = acc
				err = payout(acc, "PENDING", false)
			}
			if err == nil {
				err = profile(acc, "FLAGGED", false)
			}
			if err == nil {
				err = outlet(acc, time.Now().UTC().Add(48*time.Hour))
			}
			return err
		}},
		{"merchant-suspended", func(c *tcase, mu string) error {
			acc, err := account(c, mu, "SUSPENDED", map[string]any{"suspensionReason": "Food safety review",
				"suspendedAt": at("2026-11-25T07:45:00.5Z"), "suspensionUntil": at("2027-01-01T00:00:00Z")})
			r.suspendedMerchant = acc
			return err
		}},
		{"merchant-banned", func(c *tcase, mu string) error {
			return r.fx.update(r.ctx, "MerchantUser", mu, `"isBanned" = true, "banReason" = 'Repeated fraud', "bannedAt" = $2`,
				at("2026-11-26T15:00:00.007Z"))
		}},
		{"merchant-inactive-user", func(c *tcase, mu string) error {
			return r.fx.update(r.ctx, "MerchantUser", mu, `"isActive" = false`)
		}},
		{"merchant-unprovisioned", nil},
	}
	for _, s := range specs {
		c := &tcase{name: s.name, realm: harness.Merchant}
		if err := r.user(c); err != nil {
			return err
		}
		mu, err := r.fx.principal(r.ctx, "MerchantUser", c.clerkID, c.email)
		if err != nil {
			return err
		}
		c.rowID = mu
		if s.name == "merchant-unprovisioned" {
			c.late, c.provisions = r.deprovision("MerchantUser", c), true
			continue
		}
		if s.build != nil {
			if err := s.build(c, mu); err != nil {
				return fmt.Errorf("%s: %w", s.name, err)
			}
		}
	}
	return nil
}

// flags gives the fixture country one of each thing an admin's nav dots count.
func (r *runner) flags() error {
	if _, err := r.ins("MerchantComplianceCase", []string{"merchantId", "documentTypeId", "issueType", "severity", "status"},
		r.flagMerchant, r.docType, "MISSING", "LOW", "OPEN"); err != nil {
		return err
	}
	if _, err := r.ins("MerchantAppeal", []string{"subjectType", "reason", "createdByAdminId", "merchantId", "status"},
		"ACCOUNT_SUSPENSION", "We fixed it", r.countryAdmin, r.suspendedMerchant, "OPEN"); err != nil {
		return err
	}
	_, err := r.ins("MenuItem", []string{"merchantId", "name", "basePriceMinor", "status", "reviewStatus"},
		r.flagMerchant, "Diff Pilau", 45000, "ACTIVE", "FLAGGED")
	return err
}

// deprovision removes the principal row, so the realm must answer "not provisioned".
func (r *runner) deprovision(table string, c *tcase) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := r.fx.db.Exec(ctx, fmt.Sprintf(`DELETE FROM %q WHERE "externalAuthId" = $1 AND "email" LIKE $2`, table),
			c.clerkID, "%"+r.marker+"%")
		return err
	}
}

// ---- customers ------------------------------------------------------------

func (r *runner) customers() error {
	at := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t.UTC() }
	for _, name := range []string{"customer-empty", "customer-book", "customer-suspended", "customer-unprovisioned"} {
		c := &tcase{name: name, realm: harness.Customer}
		if err := r.user(c); err != nil {
			return err
		}
		id, err := r.fx.principal(r.ctx, "ConsumerAccount", c.clerkID, c.email)
		if err != nil {
			return err
		}
		c.rowID = id
		switch name {
		case "customer-suspended":
			if err := r.fx.update(r.ctx, "ConsumerAccount", id, `"status" = 'SUSPENDED'`); err != nil {
				return err
			}
		case "customer-unprovisioned":
			c.late, c.provisions = r.deprovision("ConsumerAccount", c), true
		case "customer-book":
			if err := r.fx.update(r.ctx, "ConsumerAccount", id, `"fullName" = 'Book Keeper', "phone" = '+254700000001', "countryId" = $2`, r.country); err != nil {
				return err
			}
			addr := func(label, line2, city string, lat, lon float64, created string) (string, error) {
				var l2 any
				if line2 != "" {
					l2 = line2
				}
				return r.ins("ConsumerAddress", []string{"consumerAccountId", "label", "addressLine1", "addressLine2", "city",
					"countryId", "latitude", "longitude", "createdAt"},
					id, label, "1 Diff Lane", l2, city, r.country, lat, lon, at(created))
			}
			home, err := addr("Home", "Flat 2", "Diffton", -41.33, -20.27, "2026-11-01T10:00:00Z") // Central: ELIGIBLE
			if err != nil {
				return err
			}
			if _, err = addr("Work", "", "Diffton", -41.28, -20.18, "2026-11-02T10:00:00.5Z"); err != nil { // Annex, a draft: DESTINATION_NOT_OPEN
				return err
			}
			if _, err = addr("Edge", "", "Diffton", -41.21, -20.25, "2026-11-03T10:00:00Z"); err != nil { // area, no zone: ELIGIBLE
				return err
			}
			if _, err = addr("Gate", "", "Diffton", -41.39, -20.16, "2026-11-03T12:00:00Z"); err != nil { // restricted: LOCATION_RESTRICTED
				return err
			}
			if _, err = addr("Away", "", "Elsewhere", 10.0, 10.0, "2026-11-04T10:00:00Z"); err != nil { // no area: no market
				return err
			}
			if _, err = r.ins("ConsumerMarket", []string{"consumerAccountId", "marketplaceAreaId", "isDefault", "defaultAddressId", "lastSelectedAt"},
				id, r.areaA, true, home, at("2026-11-05T09:00:00Z")); err != nil {
				return err
			}
			if _, err = r.ins("ConsumerMarket", []string{"consumerAccountId", "marketplaceAreaId", "isDefault", "lastSelectedAt"},
				id, r.areaB, false, at("2026-11-06T09:00:00Z")); err != nil {
				return err
			}
			if _, err = r.ins("ConsumerMarket", []string{"consumerAccountId", "marketplaceAreaId", "isDefault"}, id, r.areaC, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- comparing ------------------------------------------------------------

type outcome struct {
	c                   *tcase
	expStatus, goStatus int
	size                int
	what                string
	diffs               []string
	err                 error
	skipped             string
}

func (r *runner) compare(c *tcase) outcome {
	o := outcome{c: c}
	s, err := r.clerk[c.realm].SignIn(c.clerkID)
	if err != nil {
		o.err = err
		return o
	}
	tok, err := s.Token()
	if err != nil {
		o.err = err
		return o
	}
	if azp, sub := harness.ClaimFacts(tok); azp != harness.Origins[c.realm] || sub != c.clerkID {
		o.err = fmt.Errorf("token does not look like the app's (azp ok=%v, sub ok=%v)", azp == harness.Origins[c.realm], sub == c.clerkID)
		return o
	}
	get := func(base string) (int, []byte, error) {
		req, _ := http.NewRequestWithContext(r.ctx, http.MethodGet, base+paths[c.realm], nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := r.http.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		return res.StatusCode, b, err
	}
	var eb, gb []byte
	if o.expStatus, eb, err = get(r.express); err != nil {
		o.err = fmt.Errorf("express: %w", err)
		return o
	}
	if c.realm == harness.Merchant && o.expStatus == http.StatusNotFound {
		// Merchant Part 4 retired Express's merchant session: nothing to compare.
		o.skipped = "Express no longer serves " + paths[c.realm]
		return o
	}
	if o.goStatus, gb, err = get(r.goURL); err != nil {
		o.err = fmt.Errorf("go: %w", err)
		return o
	}
	o.size = len(eb)
	o.what = describe(string(c.realm), eb)
	if c.realm == harness.Merchant {
		var bad string
		if gb, bad = stripMembership(eb, gb); bad != "" {
			o.diffs = append(o.diffs, bad)
		}
	}
	if c.provisions {
		return r.compareProvisioned(c, o, get, eb, gb)
	}
	if c.goOnly != "" {
		if n := strings.Count(string(gb), c.goOnly); n != 1 || strings.Contains(string(eb), c.goOnly) {
			o.diffs = append(o.diffs, fmt.Sprintf("go-only field: %d in go (want 1), in express %v (want false)", n, strings.Contains(string(eb), c.goOnly)))
		}
		gb = []byte(strings.Replace(string(gb), c.goOnly, "", 1))
	}
	if o.expStatus != o.goStatus {
		o.diffs = append(o.diffs, fmt.Sprintf("status %d vs %d", o.expStatus, o.goStatus))
	}
	if string(eb) != string(gb) {
		o.diffs = append(o.diffs, harness.JSONDiff(eb, gb)...)
		base := filepath.Join(r.out, r.marker+"-"+c.name)
		_ = os.WriteFile(base+".express.json", eb, 0o600)
		_ = os.WriteFile(base+".go.json", gb, 0o600)
	}
	return o
}

// compareProvisioned checks a first-request provisioning case (see tcase).
func (r *runner) compareProvisioned(c *tcase, o outcome, get func(string) (int, []byte, error), eb, gb []byte) outcome {
	if o.expStatus != http.StatusUnauthorized && o.expStatus != http.StatusServiceUnavailable {
		o.diffs = append(o.diffs, fmt.Sprintf("express answered %d, not unprovisioned", o.expStatus))
	}
	if o.goStatus != http.StatusOK {
		o.diffs = append(o.diffs, fmt.Sprintf("go answered %d, did not provision", o.goStatus))
		return o
	}
	// Record the row Go created, so the manifest lists it (the sweep would
	// catch it anyway, by Clerk id).
	table := map[harness.Realm]string{harness.Merchant: "MerchantUser", harness.Customer: "ConsumerAccount"}[c.realm]
	var id string
	if err := r.fx.db.QueryRow(r.ctx, fmt.Sprintf(`SELECT "id" FROM %q WHERE "externalAuthId" = $1`, table), c.clerkID).Scan(&id); err != nil {
		o.err = fmt.Errorf("go answered 200 but no %s row: %w", table, err)
		return o
	}
	if err := r.fx.m.addRow(table, id); err != nil {
		o.err = err
		return o
	}
	st, eb2, err := get(r.express)
	if err != nil {
		o.err = fmt.Errorf("express (again): %w", err)
		return o
	}
	o.what = fmt.Sprintf("%s → go provisioned; express again: %s", o.what, describe(string(c.realm), eb2))
	if st != http.StatusOK {
		o.diffs = append(o.diffs, fmt.Sprintf("express again answered %d", st))
	}
	if string(eb2) != string(gb) {
		o.diffs = append(o.diffs, harness.JSONDiff(eb2, gb)...)
		base := filepath.Join(r.out, r.marker+"-"+c.name)
		_ = os.WriteFile(base+".express.json", eb2, 0o600)
		_ = os.WriteFile(base+".go.json", gb, 0o600)
	}
	return o
}

func runFixtures(ctx context.Context, r *runner) (ok bool, err error) {
	r.logf("sessiondiff run %s: creating fixtures", r.marker)
	steps := []struct {
		name string
		fn   func() error
	}{{"geography", r.geography}, {"admins", r.admins}, {"identity", r.identity}, {"merchants", r.merchants}, {"flags", r.flags}, {"customers", r.customers}, {"countries", r.countryFixtures}}
	geoReady := time.Now()
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return false, fmt.Errorf("fixtures (%s): %w", s.name, err)
		}
	}
	r.logf("  %d Clerk users, %d rows created", len(r.fx.m.Clerk), len(r.fx.m.Rows))

	// Express caches some reads for 60 s (the customer markets no longer: they
	// are read from Geography on every request), and webhooks for the
	// new users must have landed before a row is removed or a status changed.
	if wait := time.Until(geoReady.Add(65 * time.Second)); wait > 0 {
		r.logf("  waiting %s for the caches and webhooks", wait.Round(time.Second))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	for _, c := range r.cases {
		if c.late != nil {
			if err := c.late(ctx); err != nil {
				return false, fmt.Errorf("%s: %w", c.name, err)
			}
		}
	}

	r.logf("%-29s %-7s %-4s %-4s %5s  %-6s %s", "CASE", "REALM", "EXP", "GO", "BYTES", "RESULT", "WHAT EXPRESS RETURNED")
	ok = true
	for _, c := range r.cases {
		o := r.compare(c)
		res := "MATCH"
		switch {
		case o.skipped != "":
			res = "SKIP " + o.skipped
		case o.err != nil:
			res, ok = "ERROR "+o.err.Error(), false
		case len(o.diffs) > 0:
			res, ok = "DIFF "+strings.Join(o.diffs, "; ")+" (bodies in -out)", false
		}
		r.logf("%-29s %-7s %-4s %-4s %5s  %-6s %s", c.name, c.realm, strconv.Itoa(o.expStatus), strconv.Itoa(o.goStatus), strconv.Itoa(o.size), res, o.what)
	}
	idOK, err := r.compareIdentity(ctx)
	if err != nil {
		return false, err
	}
	countriesOK, err := r.compareCountries(ctx)
	if err != nil {
		return false, err
	}
	return ok && idOK && countriesOK, nil
}

// membershipRe is the merchant session's one additive field (merchant PLAN
// 1.2, the only expected difference from Express): the member's role,
// permissions and outlet scope, a flat object under data.
var membershipRe = regexp.MustCompile(`(,)?"membership":(?:null|\{"merchantId":"[^"]*","role":"(MERCHANT_ADMIN|OUTLET_MANAGER|STAFF)","permissions":\[[^\]]*\],"outletScope":"(ALL|RESTRICTED)","outletIds":\[[^\]]*\]\})(,)?`)

// stripMembership removes Go's membership field so the rest of the body must
// still be byte-equal to Express's. It is narrow on purpose: the field must
// appear exactly once in Go's body, never in Express's, and have exactly the
// approved shape; anything else is reported and nothing else is excused.
func stripMembership(express, goBody []byte) ([]byte, string) {
	if bytes.Contains(express, []byte(`"membership"`)) {
		return goBody, "express already serves membership: retire the harness rule"
	}
	found := membershipRe.FindAllIndex(goBody, -1)
	if len(found) == 0 {
		return goBody, "" // no membership (an unprovisioned or non-member case): compared as is
	}
	if len(found) != 1 || bytes.Count(goBody, []byte(`"membership"`)) != 1 {
		return goBody, fmt.Sprintf("go-only membership: %d in go (want 1)", len(found))
	}
	m := membershipRe.FindSubmatch(goBody)
	repl := []byte("")
	if len(m[1]) > 0 && len(m[4]) > 0 {
		repl = []byte(",") // between two fields
	}
	return membershipRe.ReplaceAllLiteral(goBody, repl), ""
}
