package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Geography slice 4: the country writes C4-C10 (docs/geography/02-plan.md).
// Every outcome of each Express service, from the actors that decide it:
// GLOBAL (the only scope that may write), COUNTRY in and out of the country,
// CITY, an admin without settings:geography:write; validation failures,
// unknown refs (slug and uuid), every readiness transition, and repeats.
//
// Declared differences (each EXPECTED, checked, never ignored):
//
//	event:ACTION[:MILESTONE]  Go enqueues geography.country.changed in the
//	    write's transaction (ADR-0003 §9); Express has no outbox. The rule
//	    requires exactly that one message on Go (topic, key = the country,
//	    payload action, milestone, actorAdminId) and none on Express.
//	bodyorder  A body neither parser accepts, from a caller without the
//	    permission: Express parses before authentication (500), Go
//	    authorises first (403). The rule requires exactly those two answers.
//
// Not visible here, proven by Go tests (geography/internal/countries):
// (c) an audit failure rolls the write back; the optimistic lock (409); and
// (a)/(b) give no difference on these routes because the GLOBAL gate runs
// before the lookup on both sides. (d) Country.updatedAt: Prisma's
// @updatedAt bumps it on Express too, so the rows compare equal.

const countriesScenario = "slice 4 country writes"

// countryHarnessAlias is the provider-account alias of the ready fixture;
// both servers get a placeholder variable for it (servers.go), so its
// credentials resolve on both.
const countryHarnessAlias = "dualrun_harness"

// CountryHarnessVariable is that variable.
const CountryHarnessVariable = "FINANCE_PROVIDER_SECRET__DUALRUN_HARNESS__PLACEHOLDER"

// countrySpecs are the actors of the country scenario.
func (r *runner) countrySpecs() []adminSpec {
	return []adminSpec{
		{name: "geoglobal", role: "operations_admin", scope: "GLOBAL", actor: true, grants: true},
		{name: "geocountry", role: "operations_admin", scope: "COUNTRY", country: "READY", actor: true, grants: true},
		{name: "geokenya", role: "operations_admin", scope: "COUNTRY", country: "KE", actor: true, grants: true},
		{name: "geocity", role: "operations_admin", scope: "CITY", country: r.country, city: "A", actor: true, grants: true},
		{name: "georead", role: "merchant_ops", scope: "GLOBAL", actor: true, grants: true}, // no settings:geography:write
	}
}

// countryFixtures builds the countries the scenario writes (dev database,
// before the snapshot). Slugs: dualrun-<marker>-ready, -bare, -noinbound,
// -nocollect.
func (r *runner) countryFixtures() error {
	m, M := r.marker, strings.ToUpper(r.marker)
	q := r.dev.pool.QueryRow
	methods := map[string]string{}
	rows, err := r.dev.pool.Query(r.ctx, `SELECT DISTINCT ON ("type") "type"::text, "id" FROM "PaymentMethod" ORDER BY "type", "id"`)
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
	for _, t := range []string{"CARD", "BANK", "MOBILE_MONEY"} {
		if methods[t] == "" {
			return fmt.Errorf("seed payment method of type %s missing", t)
		}
	}
	var flutterwave, merchantType string
	if err := q(r.ctx, `SELECT "id" FROM "PaymentProvider" WHERE "code" = 'FLUTTERWAVE' AND "status" = 'ACTIVE'`).Scan(&flutterwave); err != nil {
		return fmt.Errorf("seed provider FLUTTERWAVE: %w", err)
	}
	if err := q(r.ctx, `SELECT "id" FROM "MerchantType" WHERE "status" = 'ACTIVE' AND "deletedAt" IS NULL ORDER BY "id" LIMIT 1`).Scan(&merchantType); err != nil {
		return fmt.Errorf("a seeded ACTIVE merchant type: %w", err)
	}

	country := func(suffix, code string, merchantsReady bool) (string, error) {
		return r.ins("Country", []string{"name", "code", "currency", "currencyCode", "phoneCode", "slug", "status", "readyForMerchantOnboarding"},
			"Dualrun "+m+" "+suffix, code+M, "KES", "KES", "+998", "dualrun-"+m+"-"+suffix, "INACTIVE", merchantsReady)
	}
	account := func(countryID string, caps []string) (string, error) {
		return r.ins("CountryProviderAccount", []string{"countryId", "paymentProviderId", "status", "environment", "secretAlias", "enabledCapabilities"},
			countryID, flutterwave, "ACTIVE", "TEST", countryHarnessAlias, caps)
	}
	method := func(countryID, typ, direction string, accountID any) error {
		_, err := r.ins("CountryPaymentMethod", []string{"countryId", "paymentMethodId", "direction", "countryProviderAccountId"},
			countryID, methods[typ], direction, accountID)
		return err
	}
	config := func(countryID string, verify any) error {
		mode := "MANUAL"
		if verify != nil {
			mode = "PROVIDER"
		}
		_, err := r.ins("CountryFinancialConfig", []string{"countryId", "status", "currencyCode", "collectionsEnabled", "payoutsEnabled",
			"bankVerificationMode", "bankVerificationProviderAccountId"}, countryID, "ACTIVE", "KES", true, true, mode, verify)
		return err
	}
	launch := func(countryID, citySuffix string) error { // merchant type, document, city
		if _, err := r.ins("MerchantTypeCountry", []string{"countryId", "merchantTypeId", "status"}, countryID, merchantType, "ACTIVE"); err != nil {
			return err
		}
		if _, err := r.ins("DocumentTypeConfig", []string{"name", "code", "scope", "countryId", "status"},
			"Dualrun permit", "DR_PERMIT", "MERCHANT", countryID, "ACTIVE"); err != nil {
			return err
		}
		_, err := r.ins("City", []string{"countryId", "name", "timezone", "slug", "status"},
			countryID, "Dualrun "+citySuffix, "Africa/Nairobi", "dualrun-"+m+"-"+citySuffix, "ACTIVE")
		return err
	}

	// READY: every checklist item and every readiness dimension satisfied;
	// four merchants, two of them live (ACTIVE and not deleted).
	ready, err := country("ready", "R", false)
	if err != nil {
		return err
	}
	collect, err := account(ready, []string{"COLLECTION_CARD", "COLLECTION_MOBILE_MONEY"})
	if err != nil {
		return err
	}
	pay, err := account(ready, []string{"PAYOUT_BANK", "PAYOUT_MOBILE_MONEY"})
	if err != nil {
		return err
	}
	verify, err := account(ready, []string{"BANK_ACCOUNT_RESOLUTION", "BANK_LIST"})
	if err != nil {
		return err
	}
	for _, e := range []error{
		method(ready, "CARD", "INBOUND", collect), method(ready, "BANK", "OUTBOUND", pay),
		config(ready, verify), launch(ready, "readyton"),
	} {
		if e != nil {
			return e
		}
	}
	n := 0
	for _, mc := range []struct {
		status  string
		deleted bool
	}{{"ACTIVE", false}, {"ACTIVE", false}, {"SUSPENDED", false}, {"ACTIVE", true}} {
		n++
		app, err := r.ins("MerchantApplication", []string{"countryId", "merchantTypeId", "status", "legalBusinessName"},
			ready, merchantType, "APPROVED", "Dualrun "+m)
		if err != nil {
			return err
		}
		var deletedAt any
		if mc.deleted {
			deletedAt = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		}
		if _, err := r.ins("MerchantAccount", []string{"applicationId", "countryId", "merchantTypeId", "status", "legalBusinessName",
			"businessEmail", "businessPhone", "ownerFirstName", "ownerLastName", "businessAddress", "deletedAt"},
			app, ready, merchantType, mc.status, fmt.Sprintf("Dualrun %s %d", m, n), fmt.Sprintf("dualrun-%s-m%d@example.com", m, n),
			fmt.Sprintf("+998700%04d", n), "Owner", "Dual", "1 Test Road", deletedAt); err != nil {
			return err
		}
	}

	// BARE: nothing configured (every activation reason, every financial one).
	bare, err := country("bare", "B", false)
	if err != nil {
		return err
	}
	// NOINBOUND: merchants already confirmed, no customer payment method.
	noInbound, err := country("noinbound", "I", true)
	if err != nil {
		return err
	}
	// NOCOLLECT: merchants confirmed, an inbound method wired to nothing:
	// the inbound count passes, collection readiness does not.
	noCollect, err := country("nocollect", "C", true)
	if err != nil {
		return err
	}
	if err := method(noCollect, "CARD", "INBOUND", nil); err != nil {
		return err
	}
	r.geo = map[string]string{"READY": ready, "BARE": bare, "NOINBOUND": noInbound, "NOCOLLECT": noCollect}
	return nil
}

// countryRetired: the slice-4 cutover deletes Express's country write routes
// (the route manifest snapshot loses them), and then there is nothing to
// compare. A missing snapshot (not a DailyBread checkout) retires nothing.
func countryRetired(expressDir string) string {
	snap, ok := routeSnapshot(expressDir)
	if !ok || strings.Contains(snap, "PATCH /countries/:countryRef/activate ") {
		return ""
	}
	return "retired: the Express backend's country write routes were removed by the slice-4 cutover (live-check proves Go serves them)"
}

// iamRetired: the 8F-2 cutover deleted Express's /users and
// /merchant-reviewers routes, so the 8F-2 scenarios have no Express side.
func iamRetired(expressDir string) string {
	snap, ok := routeSnapshot(expressDir)
	if !ok || strings.Contains(snap, " /users") {
		return ""
	}
	return "retired: the Express backend's admin identity routes were removed by the 8F-2 cutover"
}

// routeSnapshotFile is the Express route manifest's snapshot, relative to
// the Express backend's directory.
const routeSnapshotFile = "src/modules/admin/routes/v1/__snapshots__/route-manifest.test.ts.snap"

func routeSnapshot(expressDir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(expressDir, filepath.FromSlash(routeSnapshotFile)))
	return string(b), err == nil
}

const countries = "/api/admin/v1/countries"

func patch(name, actor, ref, action string, body *string) step {
	return step{name: name, actor: actor, method: "PATCH", path: countries + "/" + ref + "/" + action, body: body}
}

func expect(st step, rule string) step { st.expect = rule; return st }

func countrySteps() []step {
	const ready, bare = "{geo:READY:slug}", "{geo:BARE:slug}"
	writes := []string{"activate", "deactivate", "ready-for-merchants", "not-ready-for-merchants",
		"ready-for-customers", "not-ready-for-customers"}
	var st []step
	// Who may write: only GLOBAL, refused before the lookup.
	for _, a := range writes {
		st = append(st,
			patch(a+" COUNTRY in", "geocountry", ready, a, nil),
			patch(a+" COUNTRY out", "geokenya", ready, a, nil),
			patch(a+" CITY", "geocity", ready, a, nil),
			patch(a+" COUNTRY unknown ref", "geocountry", "no-such-country", a, nil),
			patch(a+" no write permission", "georead", ready, a, nil),
			patch(a+" unknown slug", "geoglobal", "no-such-country", a, nil),
			patch(a+" unknown uuid", "geoglobal", "00000000-0000-4000-8000-000000000000", a, nil),
		)
	}
	policy := func(name, actor, ref, ctype string, body *string) step {
		s := patch(name, actor, ref, "inspection-policy", body)
		s.ctype = ctype
		return s
	}
	st = append(st,
		// C10's body is checked by the controller, before the gate.
		policy("policy COUNTRY no body", "geocountry", ready, "", nil),
		policy("policy COUNTRY missing", "geocountry", ready, "", s(`{}`)),
		policy("policy COUNTRY valid", "geocountry", ready, "", s(`{"policy":"ALL"}`)),
		policy("policy CITY invalid", "geocity", ready, "", s(`{"policy":"nope"}`)),
		policy("policy no write permission", "georead", ready, "", s(`{"policy":"ALL"}`)),
		policy("policy no body", "geoglobal", ready, "", nil),
		policy("policy empty JSON", "geoglobal", ready, "", s("")),
		policy("policy array", "geoglobal", ready, "", s(`[]`)),
		policy("policy empty string", "geoglobal", ready, "", s(`{"policy":""}`)),
		policy("policy null", "geoglobal", ready, "", s(`{"policy":null}`)),
		policy("policy zero", "geoglobal", ready, "", s(`{"policy":0}`)),
		policy("policy lower case", "geoglobal", ready, "", s(`{"policy":"all"}`)),
		policy("policy number", "geoglobal", ready, "", s(`{"policy":1}`)),
		policy("policy array value", "geoglobal", ready, "", s(`{"policy":["ALL"]}`)),
		policy("policy malformed", "geoglobal", ready, "", s(`{"policy":`)),
		policy("policy JSON string", "geoglobal", ready, "", s(`"ALL"`)),
		policy("policy text/plain", "geoglobal", ready, "text/plain", s(`policy=ALL`)),
		policy("policy form repeated", "geoglobal", ready, "application/x-www-form-urlencoded", s(`policy=ALL&policy=NONE`)),
		policy("policy unknown slug", "geoglobal", "no-such-country", "", s(`{"policy":"ALL"}`)),
		policy("policy unknown uuid", "geoglobal", "00000000-0000-4000-8000-000000000000", "", s(`{"policy":"ALL"}`)),
		policy("policy ALL", "geoglobal", ready, "", s(`{"policy":"ALL"}`)),
		policy("policy ALL again", "geoglobal", ready, "", s(`{"policy":"ALL"}`)),
		policy("policy NONE by form", "geoglobal", ready, "application/x-www-form-urlencoded", s(`policy=NONE`)),
		policy("policy by id", "geoglobal", "{geo:READY:id}", "", s(`{"policy":"MEAL_PLAN_ONLY"}`)),
		// A bad body on any write, before anything else.
		patch("activate malformed body", "geoglobal", ready, "activate", s(`{`)),
		expect(patch("activate malformed body, no permission", "georead", ready, "activate", s(`{`)), "bodyorder"),

		// BARE: nothing configured.
		patch("bare activate", "geoglobal", bare, "activate", nil),
		patch("bare ready for merchants", "geoglobal", bare, "ready-for-merchants", nil),
		patch("bare ready for customers", "geoglobal", bare, "ready-for-customers", nil),
		expect(patch("bare not ready for merchants", "geoglobal", bare, "not-ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:BARE"),
		expect(patch("bare not ready for customers", "geoglobal", bare, "not-ready-for-customers", nil), "event:readiness_changed:customerOperations:BARE"),
		patch("bare deactivate", "geoglobal", bare, "deactivate", nil),
		// Customer gates.
		patch("no inbound: ready for customers", "geoglobal", "{geo:NOINBOUND:slug}", "ready-for-customers", nil),
		patch("no collection: ready for customers", "geoglobal", "{geo:NOCOLLECT:slug}", "ready-for-customers", nil),

		// READY: the whole go-live sequence, with its refusals and repeats.
		patch("activate before readiness", "geoglobal", ready, "activate", nil),
		patch("customers before merchants", "geoglobal", ready, "ready-for-customers", nil),
		expect(patch("ready for merchants", "geoglobal", ready, "ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:READY"),
		expect(patch("ready for merchants again", "geoglobal", ready, "ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:READY"),
		patch("activate before customers", "geoglobal", ready, "activate", nil),
		expect(patch("ready for customers", "geoglobal", "{geo:READY:id}", "ready-for-customers", nil), "event:readiness_changed:customerOperations:READY"),
		expect(patch("activate", "geoglobal", ready, "activate", nil), "event:activated::READY"),
		patch("activate again", "geoglobal", ready, "activate", nil),
		expect(patch("not ready for customers while active", "geoglobal", ready, "not-ready-for-customers", nil), "event:readiness_changed:customerOperations:READY"),
		expect(patch("ready for customers again", "geoglobal", ready, "ready-for-customers", nil), "event:readiness_changed:customerOperations:READY"),
		expect(patch("deactivate (two live merchants)", "geoglobal", ready, "deactivate", nil), "event:deactivated::READY"),
		patch("deactivate again", "geoglobal", ready, "deactivate", nil),
		patch("customers after deactivation", "geoglobal", ready, "ready-for-customers", nil),
		expect(patch("ready for merchants after deactivation", "geoglobal", ready, "ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:READY"),
		expect(patch("not ready for merchants", "geoglobal", ready, "not-ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:READY"),
		expect(patch("not ready for merchants again", "geoglobal", ready, "not-ready-for-merchants", nil), "event:readiness_changed:merchantOnboarding:READY"),
		patch("trailing slash", "geoglobal", ready, "activate/", nil),
	)
	return st
}

// outboxRow is a new OutboxMessage row, captured raw (outside the id
// symbols, so Go's extra rows never shift the numbering).
type outboxRow struct {
	Topic   string          `json:"topic"`
	Key     string          `json:"key"`
	Payload json.RawMessage `json:"payload"`
}

// eventRule checks "event:ACTION:MILESTONE:FIXTURE": exactly one Go message,
// none on Express; then sets them aside.
func (r *runner) eventRule(arg string, res [2]*result) error {
	parts := strings.Split(arg, ":")
	if len(parts) != 3 {
		return fmt.Errorf("event rule %q: want ACTION:MILESTONE:FIXTURE", arg)
	}
	action, milestone, fixture := parts[0], parts[1], parts[2]
	if len(res[0].outbox) != 0 {
		return fmt.Errorf("express wrote %d outbox message(s)", len(res[0].outbox))
	}
	if len(res[1].outbox) != 1 {
		return fmt.Errorf("go wrote %d outbox message(s), want 1", len(res[1].outbox))
	}
	o := res[1].outbox[0]
	var p struct {
		CountryID    string `json:"countryId"`
		Action       string `json:"action"`
		Milestone    string `json:"milestone"`
		ActorAdminID string `json:"actorAdminId"`
	}
	if err := json.Unmarshal(o.Payload, &p); err != nil {
		return err
	}
	want := r.geo[fixture]
	if o.Topic != "geography.country.changed" || o.Key != want || p.CountryID != want || p.Action != action ||
		p.Milestone != milestone || p.ActorAdminID != r.ids["geoglobal"] {
		return fmt.Errorf("go's message is not the declared one (topic %s, action %s, milestone %q, key is fixture: %v, actor is geoglobal: %v)",
			o.Topic, p.Action, p.Milestone, o.Key == want, p.ActorAdminID == r.ids["geoglobal"])
	}
	res[1].outbox = nil
	return nil
}

// bodyOrderRule checks "bodyorder": Express 500 INTERNAL_SERVER_ERROR (its
// body parser runs before authentication), Go 403 FORBIDDEN (it
// authorises first); no rows on either side. Then the bodies are set equal.
func (r *runner) bodyOrderRule(res [2]*result) error {
	if res[0].status != 500 || !strings.Contains(string(res[0].body), `"code":"INTERNAL_SERVER_ERROR"`) {
		return fmt.Errorf("express answered %d, want 500 INTERNAL_SERVER_ERROR", res[0].status)
	}
	if res[1].status != 403 {
		return fmt.Errorf("go answered %d, want 403", res[1].status)
	}
	res[1].status, res[1].body = res[0].status, res[0].body
	return nil
}
