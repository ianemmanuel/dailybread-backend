package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Customer Management Part 2 on the real server and a real database: a customer's
// saved addresses and the markets they chose.

const (
	custAddresses = "/api/customer/v1/addresses"
	custMarkets   = "/api/customer/v1/markets/"
)

// movers are customers with somewhere to live: three markets, in order of longitude.
type movers struct {
	*shoppers
	nbo, mba, abroad string // around 36.5, 30.5 and 10.5, all at latitude -1.5
}

func newMovers(t *testing.T, pool ...string) *movers {
	t.Helper()
	s := newShoppers(t, pool...)
	s.exec(`UPDATE "Country" SET "readyForCustomerOperations"=true`)
	area := func(country, slug string, lng int) string {
		return s.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
			VALUES ($1,$2,'City '||$2,$2,'Africa/Nairobi',$3,now()) RETURNING "id"`, country, slug, square(lng))
	}
	return &movers{s, area(s.country, "nbo", 36), area(s.country, "mba", 30), area(s.elsewhere, "abroad", 10)}
}

func square(lng int) string {
	return strings.NewReplacer("W", itoa(lng), "E", itoa(lng+1)).Replace(`{"type":"Polygon","coordinates":[[[W,-2],[E,-2],[E,-1],[W,-1],[W,-2]]]}`)
}

func home(lng float64, set ...obj) obj {
	o := obj{"addressLine1": "1 Acacia Way", "city": "Town", "latitude": -1.5, "longitude": lng}
	for _, s := range set {
		maps.Copy(o, s)
	}
	return o
}

func (m *movers) save(w who, body obj) obj {
	m.t.Helper()
	return m.want(m.call(w, "POST", custAddresses, body), 201, "").data
}

// edit sends the whole address as it was seen, with set on top.
func (m *movers) edit(w who, seen obj, set obj) res {
	body := obj{"expectedUpdatedAt": seen["updatedAt"]}
	for _, k := range []string{"label", "addressLine1", "addressLine2", "city", "postalCode", "deliveryInstructions", "latitude", "longitude"} {
		body[k] = seen[k]
	}
	maps.Copy(body, set)
	return m.call(w, "PUT", custAddresses+"/"+id(seen), body)
}

func (m *movers) session(w who) obj {
	m.t.Helper()
	return m.get(w, "/api/customer/v1/auth/session")
}

// has checks the customer's markets (slug: default address id, "" for none) and where
// they land, in the session and in the database.
func (m *movers) has(w who, lands string, want map[string]string) {
	m.t.Helper()
	d, got := m.session(w), map[string]string{}
	for _, k := range list(d, "markets") {
		a, _ := k["defaultAddressId"].(string)
		got[k["slug"].(string)] = a
	}
	if at, _ := d["defaultMarketSlug"].(string); at != lands || !maps.Equal(got, want) {
		m.t.Fatalf("lands in %q with %v, want %q with %v", at, got, lands, want)
	}
	rows := m.count(`SELECT count(*) FROM "ConsumerMarket" WHERE "consumerAccountId"=$1`, w.id)
	if rows != len(want) {
		m.t.Fatalf("%d market rows, want %d", rows, len(want))
	}
}

func (m *movers) choose(w who, slug string, body obj) {
	m.t.Helper()
	m.want(m.call(w, "PUT", custMarkets+slug, body), 200, "")
}

// ─── Saving ──────────────────────────────────────────────────────────────────

func TestSavingAnAddress(t *testing.T) {
	m := newMovers(t)
	ada, bob := m.joins("u_ada", "Ada", "L", "ada@example.test"), m.joins("u_bob", "", "", "bob@example.test")
	before := m.row(ada, "updatedAt")
	a := m.save(ada, home(36.5, obj{"label": " Home ", "addressLine2": "Flat 2, ring twice", "postalCode": "00100", "deliveryInstructions": "Blue gate\r\nAsk for Ada",
		"consumerAccountId": bob.id, "countryId": m.country, "status": "x"}))
	if a["label"] != "Home" || a["addressLine2"] != "Flat 2, ring twice" || a["deliveryInstructions"] != "Blue gate\nAsk for Ada" || a["countryId"] != m.country ||
		a["isDefault"] != true || a["market"].(obj)["slug"] != "nbo" || a["serviceability"].(obj)["status"] != "ELIGIBLE" || a["updatedAt"] == nil {
		t.Fatalf("%v", a)
	}
	if n := m.count(`SELECT count(*) FROM "ConsumerAddress" WHERE "consumerAccountId"=$1`, bob.id); n != 0 {
		t.Fatal("the body said whose it is")
	}
	// Their profile page is not out of date for it.
	if m.row(ada, "updatedAt") != before {
		t.Fatal("saving an address moved the account's version")
	}
	// A city is what they typed; the country is where the pin is.
	b := m.save(ada, home(10.5, obj{"city": "Atlantis"}))
	if b["countryId"] != m.elsewhere || b["city"] != "Atlantis" || b["label"] != nil || b["deliveryInstructions"] != nil {
		t.Fatalf("%v", b)
	}
	m.want(m.call(ada, "POST", custAddresses, home(10.5, obj{"countryId": m.country, "label": "x"})), 400, "COUNTRY_MISMATCH")
	m.want(m.call(ada, "POST", custAddresses, home(50)), 400, "OUTSIDE_COVERAGE")
	m.exec(`UPDATE "Country" SET "readyForCustomerOperations"=false WHERE "id"=$1`, m.elsewhere)
	m.want(m.call(ada, "POST", custAddresses, home(10.6)), 400, "OUTSIDE_COVERAGE")

	for _, bad := range []struct {
		code string
		set  obj
	}{
		{"FIELD_REQUIRED", obj{"addressLine1": "  "}}, {"FIELD_REQUIRED", obj{"city": nil}}, {"FIELD_INVALID", obj{"addressLine1": 7}},
		{"FIELD_INVALID", obj{"label": "a\u0000b"}}, {"FIELD_INVALID", obj{"city": "a\nb"}}, {"FIELD_TOO_LONG", obj{"label": strings.Repeat("é", 41)}},
		{"FIELD_TOO_LONG", obj{"deliveryInstructions": strings.Repeat("é", 301)}}, {"FIELD_TOO_LONG", obj{"postalCode": strings.Repeat("1", 21)}},
		{"INCOMPLETE_LOCATION", obj{"latitude": nil}}, {"LOCATION_REQUIRED", obj{"latitude": nil, "longitude": nil}},
		{"INVALID_LOCATION", obj{"latitude": "-1.5"}}, {"INVALID_LOCATION", obj{"latitude": 90.1}}, {"INVALID_LOCATION", obj{"longitude": -180.1}},
	} {
		m.want(m.call(ada, "POST", custAddresses, home(36.5, bad.set)), 400, bad.code)
	}
	if got := m.save(ada, home(36.5, obj{"deliveryInstructions": " " + strings.Repeat("é", 300)})); got["isDefault"] != false {
		t.Fatalf("a later address took the default: %v", got)
	}
	m.want(m.call(who{}, "GET", custAddresses, nil), 401, "MISSING_TOKEN")
	m.want(m.call(m.admin("", iam.PermCustomersProfilesRead), "GET", custAddresses, nil), 401, "INVALID_TOKEN")
}

// What passes does not stop an address being kept: only being outside does.
func TestARestrictedSpotCanBeSaved(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	m.exec(`INSERT INTO "GeographicRestriction" ("countryId","marketplaceAreaId","category","reason","blocksOrdering","startsAt") VALUES ($1,$2,'SECURITY','ZZ internal',true,now()-interval '1 hour')`, m.country, m.nbo)
	a := m.save(ada, home(36.5))
	if s := a["serviceability"].(obj); s["status"] != "LOCATION_RESTRICTED" || s["isEligible"] != false || a["market"].(obj)["slug"] != "nbo" {
		t.Fatalf("%v", a)
	}
}

func TestTheSameAddressTwice(t *testing.T) {
	m := newMovers(t)
	ada, bob := m.joins("u_ada", "", "", "ada@example.test"), m.joins("u_bob", "", "", "bob@example.test")
	a := m.save(ada, home(36.5, obj{"label": "Home"}))
	again := m.want(m.call(ada, "POST", custAddresses, home(36.5, obj{"label": " Home", "addressLine2": "", "postalCode": nil})), 200, "").data
	if id(again) != id(a) || again["updatedAt"] != a["updatedAt"] {
		t.Fatalf("%v", again)
	}
	// Anything else they wrote makes it another.
	for _, set := range []obj{{"label": "Work"}, {"label": "Home", "addressLine2": "Flat 3"}, {"label": "Home", "deliveryInstructions": "Back door"}, {"label": "Home", "longitude": 36.50001}, {"label": "home"}} {
		m.save(ada, home(36.5, set))
	}
	m.save(bob, home(36.5, obj{"label": "Home"}))
	// Nor by an edit.
	work := m.save(ada, home(36.5, obj{"label": "Gym"}))
	m.want(m.edit(ada, work, obj{"label": "Work"}), 409, "ADDRESS_ALREADY_SAVED")
	// Sent again asking for more, it is given that.
	if got := m.want(m.call(ada, "POST", custAddresses, home(36.5, obj{"label": "Gym", "isDefault": true})), 200, "").data; id(got) != id(work) || got["isDefault"] != true {
		t.Fatalf("%v", got)
	}
	// And when there is no room for another.
	for i := m.count(`SELECT count(*) FROM "ConsumerAddress" WHERE "consumerAccountId"=$1`, ada.id); i < 20; i++ {
		m.save(ada, home(36.5, obj{"label": "n" + itoa(i)}))
	}
	m.want(m.call(ada, "POST", custAddresses, home(36.5, obj{"label": "21st"})), 400, "TOO_MANY_ADDRESSES")
	m.want(m.call(ada, "POST", custAddresses, home(36.5, obj{"label": "Home"})), 200, "")
}

// ─── Changing ────────────────────────────────────────────────────────────────

func TestEditingAnAddress(t *testing.T) {
	m := newMovers(t)
	ada, bob := m.joins("u_ada", "", "", "ada@example.test"), m.joins("u_bob", "", "", "bob@example.test")
	a := m.save(ada, home(36.5))
	m.want(m.call(ada, "PUT", custAddresses+"/"+id(a), home(36.5)), 400, "MISSING_FIELDS")
	b := m.want(m.edit(ada, a, obj{"deliveryInstructions": "Side door", "label": "Home"}), 200, "").data
	if b["deliveryInstructions"] != "Side door" || b["updatedAt"] == a["updatedAt"] || b["createdAt"] != a["createdAt"] {
		t.Fatalf("%v", b)
	}
	// From what it was before: refused, and nothing written over.
	r := m.want(m.edit(ada, a, obj{"label": "Stale"}), 409, "ADDRESS_CHANGED")
	if strings.Contains(r.raw, "Side door") || m.one(`SELECT "label" FROM "ConsumerAddress" WHERE "id"=$1`, id(a)) != "Home" {
		t.Fatalf("%s", r.raw)
	}
	// Nothing changed is no change.
	if same := m.want(m.edit(ada, b, nil), 200, "").data; same["updatedAt"] != b["updatedAt"] {
		t.Fatalf("%v", same)
	}
	m.want(m.edit(ada, b, obj{"countryId": m.elsewhere}), 400, "COUNTRY_MISMATCH")
	m.want(m.edit(ada, b, obj{"longitude": 50}), 400, "OUTSIDE_COVERAGE")
	// Somebody else's is not there, for anything.
	for _, x := range []struct{ method, path string }{{"PUT", ""}, {"DELETE", ""}, {"PATCH", "/default"}} {
		for _, other := range []string{id(b), "nope"} {
			m.want(m.call(bob, x.method, custAddresses+"/"+other+x.path, home(36.5, obj{"expectedUpdatedAt": b["updatedAt"]})), 404, "ADDRESS_NOT_FOUND")
		}
	}
	// Its market closes: a word can still be corrected, and the pin not put back there.
	m.exec(`UPDATE "MarketplaceArea" SET "retiredAt"=now() WHERE "id"=$1`, m.nbo)
	c := m.want(m.edit(ada, b, obj{"addressLine1": "2 Acacia Way"}), 200, "").data
	if c["addressLine1"] != "2 Acacia Way" || c["countryId"] != m.country || c["market"] != nil {
		t.Fatalf("%v", c)
	}
	m.want(m.edit(ada, c, obj{"longitude": 36.6}), 400, "OUTSIDE_COVERAGE")
	m.want(m.call(ada, "PATCH", custAddresses+"/"+id(c)+"/default", nil), 409, "ADDRESS_OUTSIDE_MARKETS")
}

func TestMarketsFollowAddresses(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	m.has(ada, "", map[string]string{})
	a, b := m.save(ada, home(36.5)), m.save(ada, home(36.6))
	c := m.save(ada, home(30.5))
	m.has(ada, "mba", map[string]string{"nbo": id(a), "mba": id(c)}) // the last one used
	// A default is of one market, and no other moves.
	if d := m.want(m.call(ada, "PATCH", custAddresses+"/"+id(b)+"/default", nil), 200, "").data; d["isDefault"] != true {
		t.Fatalf("%v", d)
	}
	m.has(ada, "mba", map[string]string{"nbo": id(b), "mba": id(c)})
	// The default moves to another market: its old one falls back, the new one keeps its own.
	b = m.want(m.edit(ada, b, obj{"longitude": 30.6}), 200, "").data
	if b["market"].(obj)["slug"] != "mba" || b["isDefault"] != false {
		t.Fatalf("%v", b)
	}
	m.has(ada, "mba", map[string]string{"nbo": id(a), "mba": id(c)})
	if n := m.count(`SELECT count(*) FROM "ConsumerMarket" k JOIN "ConsumerAddress" d ON d."id"=k."defaultAddressId" WHERE k."marketplaceAreaId"=$1 AND d."id"=$2`, m.nbo, id(b)); n != 0 {
		t.Fatal("the market it left still points at it")
	}
	// The last one leaves for another country: that market goes, and the country follows.
	a = m.want(m.edit(ada, a, obj{"longitude": 10.5}), 200, "").data
	if a["countryId"] != m.elsewhere || a["isDefault"] != true {
		t.Fatalf("%v", a)
	}
	m.has(ada, "abroad", map[string]string{"abroad": id(a), "mba": id(c)})
	// Moved and made the default in one.
	b = m.want(m.edit(ada, b, obj{"longitude": 10.6, "isDefault": true}), 200, "").data
	m.has(ada, "abroad", map[string]string{"abroad": id(b), "mba": id(c)})
	// Deleting: a default falls back, the last takes the market along, twice is once.
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(b), nil), 200, "")
	m.has(ada, "abroad", map[string]string{"abroad": id(a), "mba": id(c)})
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(a), nil), 200, "")
	m.has(ada, "mba", map[string]string{"mba": id(c)})
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(a), nil), 404, "ADDRESS_NOT_FOUND")
}

// ─── Choosing ────────────────────────────────────────────────────────────────

func TestChoosingMarkets(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	m.choose(ada, "nbo", nil)
	m.choose(ada, "mba", obj{"isDefault": false})
	m.has(ada, "mba", map[string]string{"nbo": "", "mba": ""}) // on any device
	m.choose(ada, "nbo", nil)
	m.has(ada, "nbo", map[string]string{"nbo": "", "mba": ""})
	// One they set stays, whatever they choose or save after.
	m.choose(ada, "mba", obj{"isDefault": true})
	m.choose(ada, "abroad", nil)
	a := m.save(ada, home(36.5))
	m.has(ada, "mba", map[string]string{"nbo": id(a), "mba": "", "abroad": ""})
	m.choose(ada, "nbo", obj{"isDefault": true})
	m.has(ada, "nbo", map[string]string{"nbo": id(a), "mba": "", "abroad": ""})

	r := m.want(m.call(ada, "DELETE", custMarkets+"nbo", nil), 409, "MARKET_HAS_ADDRESSES")
	if !strings.Contains(r.raw, "Remove them first") {
		t.Fatal(r.raw)
	}
	// Chosen, it outlives its last address.
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(a), nil), 200, "")
	m.has(ada, "nbo", map[string]string{"nbo": "", "mba": "", "abroad": ""})
	d := m.want(m.call(ada, "DELETE", custMarkets+"nbo", nil), 200, "").data
	if len(list(d, "markets")) != 2 || d["defaultMarketSlug"] != "abroad" {
		t.Fatalf("%v", d)
	}
	m.want(m.call(ada, "DELETE", custMarkets+"nbo", nil), 200, "")
	m.has(ada, "abroad", map[string]string{"mba": "", "abroad": ""})
	// Saved first and chosen after is chosen.
	a = m.save(ada, home(36.5))
	if k := list(m.session(ada), "markets")[0]; k["slug"] != "nbo" || k["isChosen"] != false || k["addressCount"] != 1.0 {
		t.Fatalf("%v", k)
	}
	m.choose(ada, "nbo", nil)
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(a), nil), 200, "")
	m.has(ada, "nbo", map[string]string{"nbo": "", "mba": "", "abroad": ""})

	for _, method := range []string{"PUT", "DELETE"} {
		m.want(m.call(ada, method, custMarkets+"nowhere", nil), 404, "MARKET_NOT_FOUND")
	}
	m.exec(`UPDATE "MarketplaceArea" SET "retiredAt"=now() WHERE "id"=$1`, m.mba)
	m.want(m.call(ada, "PUT", custMarkets+"mba", nil), 404, "MARKET_NOT_FOUND")
	if got := list(m.session(ada), "markets"); len(got) != 2 {
		t.Fatalf("a closed market is offered: %v", got)
	}
}

// ─── Who may, and what is kept of it ─────────────────────────────────────────

func TestSuspendedCustomersChangeNothing(t *testing.T) {
	m := newMovers(t)
	boss, ada := m.boss(), m.joins("u_ada", "", "", "ada@example.test")
	a := m.save(ada, home(36.5))
	m.suspend(boss, ada)
	for _, x := range [][2]string{{"GET", custAddresses}, {"POST", custAddresses}, {"PUT", custAddresses + "/" + id(a)}, {"DELETE", custAddresses + "/" + id(a)},
		{"PATCH", custAddresses + "/" + id(a) + "/default"}, {"PUT", custMarkets + "nbo"}, {"DELETE", custMarkets + "nbo"}} {
		m.want(m.call(ada, x[0], x[1], home(36.5)), 403, "CUSTOMER_SUSPENDED")
	}
}

func TestPlacesAreAuditedWithoutWhatTheySay(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	a := m.save(ada, home(36.5, obj{"label": "Secretlabel", "addressLine1": "Secretstreet", "city": "Secretcity", "deliveryInstructions": "Secretgate"}))
	a = m.want(m.edit(ada, a, obj{"deliveryInstructions": "Secretdoor", "longitude": 30.5}), 200, "").data
	m.choose(ada, "nbo", obj{"isDefault": true})
	m.choose(ada, "nbo", nil) // again: nothing new
	m.want(m.call(ada, "DELETE", custAddresses+"/"+id(a), nil), 200, "")
	m.want(m.call(ada, "DELETE", custMarkets+"nbo", nil), 200, "")
	got := m.one(`SELECT string_agg("action", ' ' ORDER BY "createdAt", "action") FROM "AuditLog" WHERE "consumerAccountId"=$1 AND "entityType" IN ('ConsumerAddress','ConsumerMarket')`, ada.id)
	if got != "customer_address.created customer_address.updated customer_market.chosen customer_market.default_set customer_address.deleted customer_market.removed" {
		t.Fatal(got)
	}
	if f := m.one(`SELECT "changes"::text FROM "AuditLog" WHERE "action"='customer_address.updated'`); f != `{"fields": ["deliveryInstructions", "location"]}` {
		t.Fatal(f)
	}
	if n := m.count(`SELECT count(*) FROM "AuditLog" WHERE concat("changes"::text,"metadata"::text) ~* '(secret|30\.5|36\.5|example)'`); n != 0 {
		t.Fatal("what an address says is in the audit log")
	}
	// An admin of one market reads the account's history: it does not tell of the others.
	if n := len(list(m.get(m.boss(), custAdmin+"/accounts/"+ada.id+"/history"), "events")); n != 0 {
		t.Fatalf("%d events", n)
	}
}

// Looking at a city shows a customer to nobody; choosing it, or living there, does.
func TestChoosingIsWhatAdminsSee(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	mine := m.admin(m.country, iam.PermCustomersProfilesRead)
	m.exec(`UPDATE "AdminUserScope" SET "scopeType"='MARKET', "marketplaceAreaId"=$2 WHERE "adminUserId"=$1`, mine.id, m.nbo)
	sees := func(status int) {
		t.Helper()
		m.want(m.call(mine, "GET", custAdmin+"/accounts/"+ada.id, nil), status, map[int]string{404: "NOT_FOUND"}[status])
	}
	m.want(m.call(who{}, "GET", "/api/customer/v1/geo/markets/nbo", nil), 200, "")
	m.want(m.call(ada, "GET", "/api/customer/v1/geo/markets/nbo", nil), 200, "")
	sees(404)
	m.choose(ada, "mba", nil)
	sees(404)
	m.choose(ada, "nbo", nil)
	sees(200)
	m.want(m.call(ada, "DELETE", custMarkets+"nbo", nil), 200, "")
	sees(404)
	a := m.save(ada, home(36.5))
	sees(200)
	m.want(m.edit(ada, a, obj{"longitude": 30.5}), 200, "")
	sees(404)
}

// ─── Together ────────────────────────────────────────────────────────────────

// together sends them at once, and answers how many of each status came back. None may
// fail for the database's own reasons.
func (m *movers) together(reqs ...func() res) map[int]int {
	m.t.Helper()
	var wg sync.WaitGroup
	var mu sync.Mutex
	start, got := make(chan struct{}), map[int]int{}
	for _, do := range reqs {
		wg.Go(func() {
			<-start
			r := do()
			mu.Lock()
			defer mu.Unlock()
			if got[r.status]++; r.status >= 500 || strings.Contains(r.raw, "DUPLICATE_RECORD") {
				m.t.Errorf("%d %s", r.status, r.raw)
			}
		})
	}
	close(start)
	wg.Wait()
	return got
}

// queued sends them while another transaction holds the customer's account with what it
// did there, and lets that one commit only when every one of them is waiting for it.
func (m *movers) queued(w who, holds string, reqs ...func() res) map[int]int {
	m.t.Helper()
	ctx := context.Background()
	tx, err := m.db.Begin(ctx)
	if err != nil {
		m.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, holds, w.id); err != nil {
		m.t.Fatal(err)
	}
	done := make(chan map[int]int, 1)
	go func() { done <- m.together(reqs...) }()
	deadline := time.Now().Add(20 * time.Second)
	for m.count(`SELECT count(*) FROM pg_stat_activity WHERE "datname"=current_database() AND "wait_event_type"='Lock'`) < len(reqs) {
		if time.Now().After(deadline) {
			m.t.Fatal("the writes never waited for the account")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = tx.Commit(ctx); err != nil {
		m.t.Fatal(err)
	}
	return <-done
}

// sound: whatever ran together, what is left agrees with itself.
func (m *movers) sound(w who) {
	m.t.Helper()
	if n := m.count(`SELECT count(*) FROM "ConsumerMarket" WHERE "consumerAccountId"=$1 AND "isDefault"`, w.id); n > 1 {
		m.t.Fatalf("%d default markets", n)
	}
	lives := map[string]bool{}
	for _, a := range list(m.session(w), "addresses") {
		lives[a["market"].(obj)["id"].(string)] = true
	}
	rows, err := m.db.Query(context.Background(), `SELECT k."marketplaceAreaId", k."chosenAt" IS NOT NULL, k."defaultAddressId" IS NULL OR EXISTS
		(SELECT 1 FROM "ConsumerAddress" d WHERE d."id"=k."defaultAddressId" AND d."consumerAccountId"=k."consumerAccountId") FROM "ConsumerMarket" k WHERE k."consumerAccountId"=$1`, w.id)
	if err != nil {
		m.t.Fatal(err)
	}
	var area string
	var chosen, whole bool
	kept := map[string]bool{}
	if _, err = pgx.ForEachRow(rows, []any{&area, &chosen, &whole}, func() error {
		if kept[area] = true; !whole || !chosen && !lives[area] {
			m.t.Errorf("market %s: chosen %v, lived in %v, default whole %v", area, chosen, lives[area], whole)
		}
		return nil
	}); err != nil {
		m.t.Fatal(err)
	}
	for id := range lives {
		if !kept[id] {
			m.t.Errorf("an address in %s and no market for it", id)
		}
	}
}

// Three connections for thirty requests: a write that waited for a second one while it
// held the account would stop them all.
func TestParallelSavesKeepTheLimit(t *testing.T) {
	m := newMovers(t, "pool_max_conns=3")
	ada := m.joins("u_ada", "", "", "ada@example.test")
	reqs := []func() res{}
	for i := range 30 {
		reqs = append(reqs, func() res {
			return m.call(ada, "POST", custAddresses, home(36.1, obj{"label": itoa(i), "isDefault": i%2 == 0}))
		})
	}
	if got := m.together(reqs...); got[201] != 20 || got[400] != 10 {
		t.Fatalf("%v", got)
	}
	if n := m.count(`SELECT count(*) FROM "ConsumerAddress" WHERE "consumerAccountId"=$1`, ada.id); n != 20 {
		t.Fatalf("%d addresses", n)
	}
	m.sound(ada)
}

func TestParallelIdenticalSavesAreOneAddress(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	same := func() res { return m.call(ada, "POST", custAddresses, home(36.5, obj{"label": "Home"})) }
	if got := m.together(slices.Repeat([]func() res{same}, 12)...); got[201] != 1 || got[200] != 11 {
		t.Fatalf("%v", got)
	}
	if n := m.count(`SELECT count(*) FROM "ConsumerAddress"`); n != 1 {
		t.Fatalf("%d addresses", n)
	}
}

func TestParallelEditsAreOneEdit(t *testing.T) {
	m := newMovers(t, "pool_max_conns=14")
	ada := m.joins("u_ada", "", "", "ada@example.test")
	a := m.save(ada, home(36.5))
	reqs := []func() res{}
	for i := range 10 {
		reqs = append(reqs, func() res { return m.edit(ada, a, obj{"label": "v" + itoa(i)}) })
	}
	if got := m.queued(ada, `SELECT FROM "ConsumerAccount" WHERE "id"=$1 FOR UPDATE`, reqs...); got[200] != 1 || got[409] != 9 {
		t.Fatalf("%v", got)
	}
}

func TestParallelDefaultsAreOne(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	a, b := m.save(ada, home(36.5)), m.save(ada, home(36.6))
	reqs := []func() res{}
	for i := range 24 {
		reqs = append(reqs, func() res {
			switch i % 4 {
			case 0:
				return m.call(ada, "PATCH", custAddresses+"/"+id([]obj{a, b}[i/4%2])+"/default", nil)
			case 1:
				return m.call(ada, "POST", custAddresses, home(30.5, obj{"label": itoa(i), "isDefault": true}))
			}
			return m.call(ada, "PUT", custMarkets+[]string{"nbo", "mba", "abroad"}[i%3], obj{"isDefault": true})
		})
	}
	m.together(reqs...)
	m.sound(ada)
	if n := m.count(`SELECT count(*) FROM "ConsumerMarket" WHERE "isDefault"`); n != 1 {
		t.Fatalf("%d default markets", n)
	}
}

func TestRemovingAMarketWhileSavingInIt(t *testing.T) {
	m := newMovers(t)
	ada := m.joins("u_ada", "", "", "ada@example.test")
	for round := range 6 {
		m.choose(ada, "nbo", nil)
		reqs := []func() res{}
		for i := range 4 {
			reqs = append(reqs, func() res { return m.call(ada, "DELETE", custMarkets+"nbo", nil) },
				func() res { return m.call(ada, "POST", custAddresses, home(36.5, obj{"label": itoa(10*round + i)})) })
		}
		m.together(reqs...)
		m.sound(ada)
		reqs = nil
		for _, a := range list(m.session(ada), "addresses") {
			reqs = append(reqs, func() res { return m.call(ada, "DELETE", custAddresses+"/"+id(a), nil) })
		}
		m.together(append(reqs, func() res { return m.call(ada, "DELETE", custMarkets+"nbo", nil) })...)
		m.sound(ada)
	}
}

// The request was let in and is waiting for the account when the suspension commits.
func TestASuspensionStopsAWriteAlreadyLetIn(t *testing.T) {
	m := newMovers(t, "pool_max_conns=8")
	ada := m.joins("u_ada", "", "", "ada@example.test")
	a := m.save(ada, home(36.5))
	reqs := []func() res{
		func() res { return m.call(ada, "POST", custAddresses, home(36.6)) },
		func() res { return m.edit(ada, a, obj{"label": "x"}) },
		func() res { return m.call(ada, "DELETE", custAddresses+"/"+id(a), nil) },
		func() res { return m.call(ada, "PUT", custMarkets+"mba", nil) },
	}
	got := m.queued(ada, `UPDATE "ConsumerAccount" SET "status"='SUSPENDED', "suspendedAt"=now(), "suspensionReason"='ZZ why' WHERE "id"=$1`, reqs...)
	if got[403] != len(reqs) {
		t.Fatalf("%v", got)
	}
	if n := m.count(`SELECT count(*) FROM "ConsumerAddress" WHERE "label" IS NULL`); n != 1 {
		t.Fatal("a suspended customer's write went through")
	}
}

// ─── What the database itself refuses ────────────────────────────────────────

func refusedBy(t *testing.T, err error, constraint string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != constraint {
		t.Fatalf("%v, want %s", err, constraint)
	}
}

func TestPlacesConstraints(t *testing.T) {
	m := newMovers(t)
	ada, bob := m.joins("u_ada", "", "", "ada@example.test"), m.joins("u_bob", "", "", "bob@example.test")
	a := m.save(ada, home(36.5))
	m.save(bob, home(36.5))
	try := func(constraint, sql string, args ...any) {
		t.Helper()
		_, err := m.db.Exec(context.Background(), sql, args...)
		refusedBy(t, err, constraint)
	}
	try("ConsumerMarket_defaultAddressId_consumerAccountId_fkey", `UPDATE "ConsumerMarket" SET "defaultAddressId"=$1 WHERE "consumerAccountId"=$2`, id(a), bob.id)
	try("ConsumerMarket_defaultAddressId_consumerAccountId_fkey", `DELETE FROM "ConsumerAddress" WHERE "id"=$1`, id(a))
	try("ConsumerAddress_countryId_fkey", `UPDATE "ConsumerAddress" SET "countryId"='nowhere'`)
	try("ConsumerAddress_latitude_check", `UPDATE "ConsumerAddress" SET "latitude"=90.01`)
	try("ConsumerAddress_latitude_check", `UPDATE "ConsumerAddress" SET "latitude"='NaN'`)
	try("ConsumerAddress_longitude_check", `UPDATE "ConsumerAddress" SET "longitude"=-181`)
	m.exec(`DELETE FROM "ConsumerAccount" WHERE "id"=$1`, ada.id) // all of it goes together
}

// The two migrations on a database with customers in it. Between them the code they
// replace still runs: it deletes an address a market points at, and writes the country.
func TestCustomerPlacesMigrations(t *testing.T) {
	u, files := emptyDB(t)
	first := slices.IndexFunc(files, func(f string) bool { return strings.HasSuffix(filepath.Base(f), "_customer_addresses.sql") })
	if first < 0 || !strings.HasSuffix(files[first+1], "_customer_country_retired.sql") {
		t.Fatal("the two are not there, one after the other")
	}
	migrate(t, u, files[:first])
	f := &cfx{t: t, db: openDB(t, u)}
	country := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('ZZ','ZZ','KES','+990','zz','ACTIVE') RETURNING "id"`)
	ada := f.one(`INSERT INTO "ConsumerAccount" ("externalAuthId","email","countryId") VALUES ('u','ada@example.test',$1) RETURNING "id"`, country)
	address := f.one(`INSERT INTO "ConsumerAddress" ("consumerAccountId","addressLine1","city","countryId","latitude","longitude") VALUES ($1,'1 Way','X',$2,-1.5,36.5) RETURNING "id"`, ada, country)
	for i, slug := range []string{"set", "looked-at"} {
		area := f.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone") VALUES ($1,$2,$2,$2,'Africa/Nairobi') RETURNING "id"`, country, slug)
		f.exec(`INSERT INTO "ConsumerMarket" ("consumerAccountId","marketplaceAreaId","isDefault","defaultAddressId") VALUES ($1,$2,$3,$4)`, ada, area, i == 0, address)
	}
	migrate(t, u, files[first:first+1])
	if got := f.one(`SELECT string_agg(a."slug", ' ') FROM "ConsumerMarket" k JOIN "MarketplaceArea" a ON a."id"=k."marketplaceAreaId" WHERE k."chosenAt"=k."lastSelectedAt"`); got != "set" {
		t.Fatalf("chosen: %s", got)
	}
	f.exec(`UPDATE "ConsumerAccount" SET "countryId"=$1`, country)
	f.exec(`DELETE FROM "ConsumerAddress" WHERE "id"=$1`, address)
	if n := f.count(`SELECT count(*) FROM "ConsumerMarket" WHERE "defaultAddressId" IS NULL`); n != 2 {
		t.Fatalf("%d cleared", n)
	}
	migrate(t, u, files[first+1:first+2])
	if n := f.count(`SELECT count(*) FROM "ConsumerAccount"`); n != 1 {
		t.Fatal("the customer went with the column")
	}
}
