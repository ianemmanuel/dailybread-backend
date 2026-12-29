package app

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

const (
	cuisinesA = catA + "/cuisines"
	cuisinesC = "/api/customer/v1/catalog/cuisines"
)

// none starts from empty lists: the migration brings the platform's own.
func (m *menu) none() {
	m.exec(`DELETE FROM "CuisineCountry"`)
	m.exec(`DELETE FROM "DietaryTagCountry"`)
	m.exec(`DELETE FROM "Cuisine"`)
	m.exec(`DELETE FROM "DietaryTag"`)
}

func slugs(rows []obj) string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r["slug"].(string))
	}
	return strings.Join(out, ",")
}

func (m *menu) purged(tag string) int {
	return m.count(`SELECT count(*)::int FROM "OutboxMessage" WHERE "topic"='catalogue.storefront.purge' AND "payload"->>'tag'=$1`, tag)
}

// The two lists: who may change them, what a rename keeps, and what a country offers.
func TestFoodTags(t *testing.T) {
	m := newMenu(t)
	m.none()
	keys := []iam.PermissionKey{iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite}
	global, here, there := m.admin("", keys...), m.admin(m.country, keys...), m.admin(m.elsewhere, keys...)
	market, reader := m.market(true, keys...), m.admin("", iam.PermSettingsFoodTagsRead)

	for _, path := range []string{"/cuisines", "/dietary-tags"} {
		at, verb := catA+path, map[string]string{"/cuisines": "cuisine", "/dietary-tags": "dietary_tag"}[path]
		m.want(m.call(here, "POST", at, obj{"name": "ZZ One"}), 403, "GLOBAL_SCOPE_REQUIRED")
		m.want(m.call(reader, "POST", at, obj{"name": "ZZ One"}), 403, "FORBIDDEN")
		m.want(m.call(global, "POST", at, obj{"name": " "}), 400, "VALIDATION_ERROR")
		var one obj
		m.logged(func() { one = m.ok(global, "POST", at, obj{"name": "ZZ One & Only", "description": "First"}) }, verb+".created")
		if one["code"] != "ZZ_ONE_ONLY" || one["slug"] != "zz-one-only" || one["canManage"] != true || one["canOffer"] != false {
			t.Fatalf("%v", one)
		}
		m.want(m.call(global, "POST", at, obj{"name": "zz one  only"}), 409, "DUPLICATE_RECORD")

		// A rename changes what people read, never the address.
		was := one
		m.want(m.call(global, "PATCH", at+"/"+id(one), obj{"name": "ZZ Renamed"}), 400, "MISSING_FIELDS")
		m.logged(func() {
			one = m.ok(global, "PATCH", at+"/"+id(one), obj{"name": "ZZ Renamed", "expectedUpdatedAt": one["updatedAt"]})
		}, verb+".updated")
		if one["slug"] != "zz-one-only" || one["code"] != "ZZ_ONE_ONLY" || one["description"] != "First" || one["name"] != "ZZ Renamed" {
			t.Fatalf("%v", one)
		}
		m.want(m.call(global, "PATCH", at+"/"+id(one), obj{"name": "ZZ Mine", "expectedUpdatedAt": was["updatedAt"]}), 409, "CATALOGUE_CHANGED")
		m.logged(func() {
			m.ok(global, "PATCH", at+"/"+id(one), obj{"name": "ZZ Renamed", "expectedUpdatedAt": one["updatedAt"]})
		})

		// What a country offers is that country's; another's does not exist.
		offer := func(w who, tag, country string, on bool) res {
			return m.call(w, "PUT", at+"/"+tag+"/countries/"+country, obj{"enabled": on})
		}
		m.want(offer(there, id(one), m.country, true), 404, "COUNTRY_NOT_FOUND")
		m.want(offer(market, id(one), m.country, true), 404, "COUNTRY_NOT_FOUND")
		m.want(offer(here, "nope", m.country, true), 404, "NOT_FOUND")
		m.want(m.call(there, "GET", at+"?countryId="+m.country, nil), 404, "COUNTRY_NOT_FOUND")
		m.logged(func() { m.want(offer(here, id(one), m.country, true), 200, "") }, verb+"_country.enabled")
		m.logged(func() { m.want(offer(here, id(one), m.country, true), 200, "") })
		if l := m.ok(market, "GET", at, nil); list(l, "tags")[0]["enabledInCountry"] != true || l["canOffer"] != false {
			t.Fatalf("a market admin's view: %v", l)
		}
		if l := m.ok(there, "GET", at, nil); list(l, "tags")[0]["enabledInCountry"] != false || l["countryEnabledCount"] != 0.0 || l["canOffer"] != true {
			t.Fatalf("elsewhere: %v", l)
		}
		m.logged(func() { m.want(offer(here, id(one), m.country, false), 200, "") }, verb+"_country.disabled")

		// All at once is one decision, and brings back nothing that was withdrawn.
		two := m.ok(global, "POST", at, obj{"name": "ZZ Two"})
		gone := m.ok(global, "POST", at, obj{"name": "ZZ Gone"})
		m.logged(func() {
			m.ok(global, "PATCH", at+"/"+id(gone), obj{"status": "SUSPENDED", "expectedUpdatedAt": gone["updatedAt"]})
		}, verb+".status_changed")
		m.want(offer(here, id(gone), m.country, true), 400, "TAG_NOT_ACTIVE")
		all := catA + "/countries/" + m.country + path
		m.want(m.call(there, "PUT", all, obj{"enabled": true}), 404, "COUNTRY_NOT_FOUND")
		m.logged(func() {
			if n := m.ok(here, "PUT", all, obj{"enabled": true}); n["changed"] != 2.0 {
				t.Fatalf("%v", n)
			}
		}, verb+"_country.bulk_enabled")
		if l := m.ok(here, "GET", at+"?availability=ENABLED", nil); slugs(list(l, "tags")) != "zz-one-only,zz-two" || l["activeTotal"] != 2.0 || l["countryEnabledCount"] != 2.0 {
			t.Fatalf("%v", l)
		}
		if l := m.ok(global, "GET", at+"?search=GONE", nil); slugs(list(l, "tags")) != "zz-gone" || l["total"] != 1.0 {
			t.Fatalf("%v", l)
		}

		// Withdrawn, it stays with who chose it, and is offered to nobody new.
		key := map[string]string{"/cuisines": "cuisineIds", "/dietary-tags": "dietaryTagIds"}[path]
		item := m.ok(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Dish "+verb, 100), obj{key: []string{id(two)}}))
		m.ok(global, "PATCH", at+"/"+id(two), obj{"status": "DEPRECATED", "expectedUpdatedAt": two["updatedAt"]})
		m.want(m.call(m.owner, "POST", catM+"/items", with(m.itemBody("ZZ Other "+verb, 100), obj{key: []string{id(two)}})), 400, "TAG_NOT_AVAILABLE")
		m.ok(m.owner, "PUT", catM+"/items/"+id(item), with(with(m.itemBody("ZZ Dish "+verb, 200), obj{key: []string{id(two)}}), obj{"expectedUpdatedAt": item["updatedAt"]}))
	}
	if m.purged("cuisines") == 0 || m.purged("city-inventory") == 0 {
		t.Fatal("customers were not told")
	}
}

// What merchants said of themselves is counted among those an admin sees, and
// comes from the same lists.
func TestFoodTagAdoption(t *testing.T) {
	m := newMenu(t)
	m.none()
	key := iam.PermSettingsFoodTagsRead
	global := m.admin("", key, iam.PermSettingsFoodTagsWrite)
	a, b := m.ok(global, "POST", cuisinesA, obj{"name": "ZZ A"}), m.ok(global, "POST", cuisinesA, obj{"name": "ZZ B"})
	d := m.ok(global, "POST", catA+"/dietary-tags", obj{"name": "ZZ D"})
	m.ok(global, "PUT", catA+"/countries/"+m.country+"/cuisines", obj{"enabled": true})
	m.ok(global, "PUT", catA+"/countries/"+m.country+"/dietary-tags", obj{"enabled": true})

	offered := m.ok(m.owner, "GET", mer+"/profile/food-tags", nil)
	if slugs(list(offered, "cuisines")) != "zz-a,zz-b" || slugs(list(offered, "dietaryTags")) != "zz-d" {
		t.Fatalf("%v", offered)
	}
	profile := m.one(`INSERT INTO "MerchantProfile" ("merchantAccountId","displayName") VALUES ($1,'ZZ Brand') RETURNING "id"`, m.owner.merchant)
	m.exec(`INSERT INTO "MerchantProfileCuisine" ("merchantProfileId","cuisineId") VALUES ($1,$2)`, profile, id(b))
	m.exec(`INSERT INTO "MerchantProfileDietaryTag" ("merchantProfileId","dietaryTagId") VALUES ($1,$2)`, profile, id(d))
	if p := m.ok(m.owner, "GET", mer+"/profile", nil); slugs(list(p, "cuisines")) != "zz-b" || slugs(list(p, "dietaryTags")) != "zz-d" {
		t.Fatalf("%v", p)
	}
	x := m.ok(m.admin(m.country, key), "GET", cuisinesA+"/adoption", nil)
	if got := list(x, "items"); slugs(got) != "zz-b,zz-a" || got[0]["share"] != 100.0 || x["unadoptedCount"] != 1.0 || x["offeredCount"] != 2.0 || x["profileTotal"] != 1.0 {
		t.Fatalf("%v", x)
	}
	if x := m.ok(m.admin(m.elsewhere, key), "GET", cuisinesA+"/adoption", nil); x["profileTotal"] != 0.0 || x["selectionTotal"] != 0.0 {
		t.Fatalf("another country's merchants were counted: %v", x)
	}
	if one := m.ok(global, "GET", cuisinesA+"/"+id(a), nil); one["merchantCount"] != 0.0 || len(list(one, "countries")) != 1 {
		t.Fatalf("%v", one)
	}
}

// A cuisine always has a picture that is there, or none.
func TestCuisineImage(t *testing.T) {
	m := newMenu(t)
	m.none()
	keys := []iam.PermissionKey{iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite}
	global, here := m.admin("", keys...), m.admin(m.country, keys...)
	c := m.ok(global, "POST", cuisinesA, obj{"name": "ZZ Pictured"})
	m.ok(global, "POST", cuisinesA, obj{"name": "ZZ Bare"})
	at := cuisinesA + "/" + id(c)
	var file bytes.Buffer
	_ = png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 1200, 900)))
	stage := func(body []byte) string {
		up := m.ok(global, "POST", at+"/image/uploads", obj{"contentType": "image/png", "fileSize": len(body)})
		m.files.store(m.files.put, body)
		return up["uploadId"].(string)
	}
	files := func(public, private int) {
		t.Helper()
		if m.media.count() != public || m.files.keys("catalog/cuisine-originals/") != private {
			t.Fatalf("%d public and %d originals, want %d and %d", m.media.count(), m.files.keys("catalog/cuisine-originals/"), public, private)
		}
	}
	url := func(o obj) string { i, _ := o["image"].(obj); s, _ := i["url"].(string); return s }

	m.want(m.call(here, "POST", at+"/image/uploads", obj{"contentType": "image/png", "fileSize": 10}), 403, "GLOBAL_SCOPE_REQUIRED")
	m.want(m.call(global, "POST", cuisinesA+"/nope/image/uploads", obj{"contentType": "image/png", "fileSize": 10}), 404, "NOT_FOUND")
	m.want(m.call(global, "PUT", at+"/image", obj{"alt": "Nothing", "expectedUpdatedAt": c["updatedAt"]}), 400, "NO_IMAGE")
	up := stage(file.Bytes())
	m.want(m.call(global, "PUT", at+"/image", obj{"uploadId": up}), 400, "MISSING_FIELDS")
	files(0, 0)
	stale := c["updatedAt"]
	m.logged(func() {
		c = m.ok(global, "PUT", at+"/image", obj{"uploadId": up, "alt": "A plate", "expectedUpdatedAt": stale})
	}, "cuisine.image.updated")
	files(1, 1)
	first := url(c)
	if !strings.HasPrefix(first, "https://media.example/catalog/cuisine/") || c["image"].(obj)["alt"] != "A plate" || c["image"].(obj)["width"] != 512.0 {
		t.Fatalf("%v", c["image"])
	}

	// Whatever fails, the old picture stays and the new one leaves nothing.
	m.want(m.call(global, "PUT", at+"/image", obj{"uploadId": stage(file.Bytes()), "expectedUpdatedAt": stale}), 409, "CATALOGUE_CHANGED")
	m.want(m.call(global, "PUT", at+"/image", obj{"uploadId": stage([]byte("<svg onload=alert(1)>")), "expectedUpdatedAt": c["updatedAt"]}), 400, "UNSUPPORTED_MEDIA_TYPE")
	m.media.refuse = true
	if r := m.call(global, "PUT", at+"/image", obj{"uploadId": stage(file.Bytes()), "expectedUpdatedAt": c["updatedAt"]}); r.status < 500 {
		t.Fatalf("storage down: %d", r.status)
	}
	m.media.refuse = false
	files(1, 1)
	m.exec(`CREATE FUNCTION fail_audit() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''no''; END'`)
	m.exec(`CREATE TRIGGER fail_audit BEFORE INSERT ON "AuditLog" FOR EACH ROW EXECUTE FUNCTION fail_audit()`)
	if r := m.call(global, "PUT", at+"/image", obj{"uploadId": stage(file.Bytes()), "expectedUpdatedAt": c["updatedAt"]}); r.status < 500 {
		t.Fatalf("an unrecorded change stood: %d", r.status)
	}
	m.exec(`DROP TRIGGER fail_audit ON "AuditLog"`)
	files(1, 1)

	// Customers see it at the same address, and the pictured first.
	if l := m.want(m.browse2(cuisinesC), 200, "").data; slugs(list(l, "cuisines")) != "zz-pictured,zz-bare" || l["total"] != 2.0 || url(list(l, "cuisines")[0]) != first {
		t.Fatalf("%v", l)
	}
	m.logged(func() {
		c = m.ok(global, "PUT", at+"/image", obj{"alt": "A bowl", "expectedUpdatedAt": c["updatedAt"]})
	}, "cuisine.image.alt-updated")
	c = m.ok(global, "PUT", at+"/image", obj{"uploadId": stage(file.Bytes()), "expectedUpdatedAt": c["updatedAt"]})
	files(1, 1)
	if url(c) == first || c["image"].(obj)["alt"] != "A bowl" {
		t.Fatalf("not replaced: %v", c["image"])
	}
	m.want(m.call(global, "DELETE", at+"/image", obj{"expectedUpdatedAt": stale}), 409, "CATALOGUE_CHANGED")
	m.logged(func() { c = m.ok(global, "DELETE", at+"/image", obj{"expectedUpdatedAt": c["updatedAt"]}) }, "cuisine.image.removed")
	files(0, 0)
	if c["image"] != nil || c["hasImage"] != false {
		t.Fatalf("%v", c)
	}
}

func (m *menu) browse2(path string) res { m.t.Helper(); return m.call(who{}, "GET", path, nil) }

// What customers read of the cuisines.
func TestPublicCuisines(t *testing.T) {
	m := newMenu(t)
	m.none()
	keys := []iam.PermissionKey{iam.PermSettingsFoodTagsRead, iam.PermSettingsFoodTagsWrite}
	global := m.admin("", keys...)
	a, b := m.ok(global, "POST", cuisinesA, obj{"name": "ZZ A"}), m.ok(global, "POST", cuisinesA, obj{"name": "ZZ B"})
	for _, country := range []string{m.country, m.elsewhere} {
		m.ok(global, "PUT", cuisinesA+"/"+id(a)+"/countries/"+country, obj{"enabled": true})
	}
	read := func(q string) string { return slugs(list(m.want(m.browse2(cuisinesC+q), 200, "").data, "cuisines")) }
	if got := read(""); got != "zz-a,zz-b" {
		t.Fatal(got)
	}
	if got := read("?countryId=" + m.country); got != "zz-a" {
		t.Fatal(got)
	}
	if got := read("?limit=1"); got != "zz-a" {
		t.Fatal(got)
	}
	if got := read("?pageSize=1&page=2"); got != "zz-b" {
		t.Fatal(got)
	}
	// Only a country that customers can order in is named.
	m.exec(`UPDATE "Country" SET "readyForCustomerOperations" = ("id" = $1)`, m.country)
	one := m.want(m.browse2(cuisinesC+"/zz-a"), 200, "").data
	if ids := one["countryIds"].([]any); len(ids) != 1 || ids[0] != m.country {
		t.Fatalf("%v", one)
	}
	// Renamed, it is where it was; withdrawn, it is nowhere.
	m.ok(global, "PATCH", cuisinesA+"/"+id(a), obj{"name": "ZZ New name", "expectedUpdatedAt": m.ok(global, "GET", cuisinesA+"/"+id(a), nil)["updatedAt"]})
	if got := m.want(m.browse2(cuisinesC+"/zz-a"), 200, "").data["cuisine"].(obj); got["name"] != "ZZ New name" {
		t.Fatalf("%v", got)
	}
	m.ok(global, "PATCH", cuisinesA+"/"+id(b), obj{"status": "SUSPENDED", "expectedUpdatedAt": b["updatedAt"]})
	m.want(m.browse2(cuisinesC+"/zz-b"), 404, "CUISINE_NOT_FOUND")
	m.want(m.browse2(cuisinesC+"/nope"), 404, "CUISINE_NOT_FOUND")
	if got := read(""); got != "zz-a" {
		t.Fatal(got)
	}
}

// A merchant or an outlet that may no longer be shown is taken off the pages the
// customer app keeps.
func TestLifecycleReachesTheStorefront(t *testing.T) {
	m := newMenu(t)
	boss := m.admin(m.country, iam.PermMerchantsAccountsSuspend, iam.PermMerchantsAccountsReinstate, iam.PermMerchantsOutletsModerate, iam.PermMerchantsOutletsRead)
	told := func(what string, fn func()) {
		t.Helper()
		m.exec(`DELETE FROM "OutboxMessage"`)
		fn()
		if n := m.purged("city-inventory"); n != 1 {
			t.Fatalf("%s: %d purges", what, n)
		}
	}
	account, outlet := erp+"/accounts/"+m.owner.merchant, erp+"/outlets/"
	told("suspended", func() { m.ok(boss, "POST", account+"/suspend", obj{"reason": "Unsafe kitchen reported"}) })
	told("reinstated", func() { m.ok(boss, "POST", account+"/reinstate", obj{"reason": "The kitchen passed"}) })
	told("outlet suspended", func() { m.ok(boss, "POST", outlet+m.outlets[0]+"/suspend", obj{"reason": "Unsafe kitchen reported"}) })
	told("outlet closed", func() { m.ok(boss, "POST", outlet+m.outlets[1]+"/decommission", obj{"reason": "Closed for good now"}) })
}
