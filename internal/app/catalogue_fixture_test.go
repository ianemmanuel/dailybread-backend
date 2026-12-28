package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

const (
	catM = "/api/merchant/v1/catalogue"
	catA = "/api/admin/v1/catalogue"
)

// media is an in-memory public bucket.
type media struct {
	mu      sync.Mutex
	objects map[string][]byte
	refuse  bool
}

func (*media) Enabled() bool         { return true }
func (*media) URL(key string) string { return "https://media.example/" + key }

func (m *media) Put(_ context.Context, key, _ string, body []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refuse {
		return errors.New("media: down")
	}
	m.objects[key] = body
	return nil
}

func (m *media) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

func (m *media) count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.objects) }

// menu is a merchant with two outlets, and what its menu is made of.
type menu struct {
	*cfx
	owner     who
	outlets   []string
	itemType  string
	allergens []string
	media     *media
}

type obj = map[string]any

func newMenu(t *testing.T) *menu {
	t.Helper()
	f := newCfx(t)
	m := &menu{cfx: f, media: &media{objects: map[string][]byte{}}}
	f.m.catalogue.UseUploads(f.files)
	f.m.catalogue.UsePublicMedia(m.media)
	f.exec(`INSERT INTO "Currency" ("code","name","symbol","minorUnitDigits") VALUES ('KES','ZZ Shilling','KSh',2)`)
	m.owner = f.merchant()
	m.outlets = []string{f.outlet(m.owner.merchant, "ACTIVE"), f.outlet(m.owner.merchant, "ACTIVE")}
	m.itemType = f.one(`SELECT "id" FROM "MenuItemType" WHERE "status"='ACTIVE' ORDER BY "position" LIMIT 1`)
	for i := range 3 {
		m.allergens = append(m.allergens, f.one(`SELECT "id" FROM "Allergen" ORDER BY "position","id" OFFSET $1 LIMIT 1`, i))
	}
	// The actions' stored names, spelled out as the ERP sends them (MealReasonActions), never the module's constants.
	f.exec(`INSERT INTO "AdminActionReason" ("code","label","description","appliesTo") SELECT 'ZZ_'||n, 'ZZ '||n, 'Please change this: '||n, ARRAY[a]
		FROM (VALUES ('DISH_SEND_BACK','menu_item.sent_back'), ('DISH_BAN','menu_item.banned'), ('DISH_SUSPEND','menu_item.suspended'),
			('GROUP_SEND_BACK','modifier_group.sent_back'), ('LISTING_HIDE','meal.hidden'), ('LISTING_SUSPEND','meal.suspended')) x(n, a)`)
	return m
}

// member is another person of the merchant.
func (m *menu) member(role string, outlets ...string) who {
	m.t.Helper()
	u, scope := m.user(), "RESTRICTED"
	if len(outlets) == 0 {
		scope = "ALL"
	}
	u.merchant = m.owner.merchant
	id := m.one(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,$3::"MerchantRole",'ACTIVE',$4::"OutletScopeType",now()) RETURNING "id"`,
		u.merchant, u.id, role, scope)
	for _, o := range outlets {
		m.exec(`INSERT INTO "MerchantMemberOutlet" ("memberId","merchantId","outletId") VALUES ($1,$2,$3)`, id, u.merchant, o)
	}
	return u
}

// market is an admin of an area around lng 36.82, lat -1.28 or of an empty one.
func (m *menu) market(here bool, keys ...iam.PermissionKey) who {
	m.t.Helper()
	at := 36
	if !here {
		at = 10
	}
	area := m.one(`INSERT INTO "MarketplaceArea" ("countryId","name","publicName","slug","timezone","boundaries","authorizedAt")
		VALUES ($1,'ZZ '||$2::text,'ZZ '||$2::text,'zz-'||$2::text,'Africa/Nairobi',$3,now()) RETURNING "id"`, m.country, fmt.Sprint(m.seq()),
		fmt.Sprintf(`{"type":"Polygon","coordinates":[[[%d,-2],[%d,-2],[%d,-1],[%d,-1],[%d,-2]]]}`, at, at+1, at+1, at, at))
	a := m.admin(m.country, keys...)
	m.exec(`UPDATE "AdminUserScope" SET "scopeType"='MARKET', "marketplaceAreaId"=$2 WHERE "adminUserId"=$1`, a.id, area)
	return a
}

// ok is a call that must succeed.
func (m *menu) ok(w who, method, path string, body any) obj {
	m.t.Helper()
	r := m.call(w, method, path, body)
	if r.status != 200 && r.status != 201 {
		m.t.Fatalf("%s %s: %d %.500s", method, path, r.status, r.raw)
	}
	return r.data
}

func with(base obj, more obj) obj {
	out := maps.Clone(base)
	maps.Copy(out, more)
	return out
}

func (m *menu) itemBody(name string, price int, groups ...string) obj {
	return obj{"name": name, "description": nil, "portionSize": nil, "ingredients": nil, "prepTimeMinutes": nil, "basePriceMinor": price, "typeId": m.itemType, "sectionId": nil,
		"allergens": nil, "cuisineIds": []string{}, "dietaryTagIds": []string{}, "groupIds": append([]string{}, groups...), "slots": []any{}, "images": []any{}}
}

// priced is a price rule: nil is the item's own price, a number a price of the
// outlet's own.
func priced(price any) obj {
	if v, ok := price.(int); ok {
		return obj{"mode": "EXACT", "amountMinor": v}
	}
	return obj{"mode": "INHERITED"}
}

func fixed(v int) obj   { return obj{"mode": "FIXED", "amountMinor": v} }
func percent(v int) obj { return obj{"mode": "PERCENTAGE", "bps": v} }

func at(outlet string, price any) obj {
	if o, ok := price.(obj); ok {
		return obj{"outletId": outlet, "offered": true, "price": o}
	}
	return obj{"outletId": outlet, "offered": true, "price": priced(price)}
}

// seen is an offering as the merchant saw it.
func seen(price any) obj {
	return obj{"expected": obj{"offered": true, "price": at("", price)["price"]}}
}

// item is an item on the menu, offered at both outlets at its own price.
func (m *menu) item(name string, price int, groups ...string) obj {
	m.t.Helper()
	b := with(m.itemBody(name, price, groups...), obj{"offerings": []any{at(m.outlets[0], nil), at(m.outlets[1], nil)}})
	return m.status(m.ok(m.owner, "POST", catM+"/items", b), "ACTIVE")
}

func (m *menu) status(item obj, to string) obj {
	m.t.Helper()
	return m.ok(m.owner, "POST", catM+"/items/"+id(item)+"/status", obj{"status": to, "expectedUpdatedAt": item["updatedAt"]})
}

func (m *menu) get(path string) obj { m.t.Helper(); return m.ok(m.owner, "GET", catM+path, nil) }

func id(o obj) string { s, _ := o["id"].(string); return s }

func list(o obj, key string) []obj {
	out := []obj{}
	xs, _ := o[key].([]any)
	for _, x := range xs {
		out = append(out, x.(obj))
	}
	return out
}

func own(name string, price int) obj { return obj{"name": name, "priceMinor": price} }

func groupBody(name, kind string, least, most int, choices ...obj) obj {
	return obj{"name": name, "description": nil, "kind": kind, "minSelect": least, "maxSelect": most, "choices": choices}
}

func (m *menu) group(name, kind string, least, most int, choices ...obj) obj {
	m.t.Helper()
	return m.ok(m.owner, "POST", catM+"/modifier-groups", groupBody(name, kind, least, most, choices...))
}

func (m *menu) addOn(name string, price int) obj {
	m.t.Helper()
	return m.ok(m.owner, "POST", catM+"/add-ons", obj{"name": name, "description": nil, "priceMinor": price, "allergens": nil})
}

func (m *menu) audits() []string {
	m.t.Helper()
	rows, err := m.db.Query(context.Background(), `SELECT "action" FROM "AuditLog" ORDER BY "createdAt", "action"`)
	if err != nil {
		m.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			m.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// logged runs fn and checks the audit rows it adds, in any order.
func (m *menu) logged(fn func(), want ...string) {
	m.t.Helper()
	m.exec(`DELETE FROM "AuditLog"`)
	fn()
	got := m.audits()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		m.t.Fatalf("audited %s\nwant %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}
