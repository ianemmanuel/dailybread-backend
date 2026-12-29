package profiles

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

func sp(s string) *string { return &s }

func TestResolveInheritsAddsAndExcludes(t *testing.T) {
	m := Merchant{Fields: Fields{DisplayName: sp("Brand"), Tagline: sp("Fresh")}, CategoryIDs: []string{"a", "b"}, CuisineIDs: []string{"x"}}
	o := Override{Fields: Fields{Tagline: sp("Airport")}, Categories: []Choice{{"b", ModeExclude}, {"c", ModeAdd}}, Cuisines: []Choice{{"y", ModeAdd}}}
	e := Resolve(m, o)
	if *e.DisplayName != "Brand" || *e.Tagline != "Airport" {
		t.Fatalf("fields: %v %v", *e.DisplayName, *e.Tagline)
	}
	if !reflect.DeepEqual(e.CategoryIDs, []string{"a", "c"}) || !reflect.DeepEqual(e.CuisineIDs, []string{"x", "y"}) {
		t.Fatalf("lists: %v %v", e.CategoryIDs, e.CuisineIDs)
	}
	// A stale override (the merchant dropped what the outlet excluded) changes nothing.
	m.CategoryIDs = []string{"a"}
	if got := Resolve(m, o).CategoryIDs; !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("stale: %v", got)
	}
	if src := Source(m, o); src["tagline"] != "OUTLET" || src["displayName"] != "MERCHANT" {
		t.Fatalf("source: %v", src)
	}
}

func TestPublicViewCarriesNoOverrideOrSource(t *testing.T) {
	typ := reflect.TypeOf(PublicView{})
	for i := 0; i < typ.NumField(); i++ {
		n := strings.ToLower(typ.Field(i).Name)
		if strings.Contains(n, "override") || strings.Contains(n, "source") || strings.Contains(n, "mode") {
			t.Fatalf("public view exposes %s", n)
		}
	}
}

func TestOwnKey(t *testing.T) {
	good := "profile-media/logo/m1/f.png"
	for k, want := range map[string]bool{good: true, "profile-media/cover/m1/f.png": false, "profile-media/logo/m2/f.png": false,
		"profile-media/logo/m1/../m2/f.png": false, "profile-media/logo/m1/a/b": false} {
		kp := k
		if got := ownKey(&kp, "logo", "m1"); got != want {
			t.Errorf("%s: %v", k, got)
		}
	}
	if !ownKey(nil, "logo", "m1") {
		t.Error("nil inherits")
	}
}

type fx struct {
	t                         *testing.T
	db                        pgx.Tx
	h                         *Handlers
	user, merchant, outlet    string
	country, catA, catB, catC string
}

func (f *fx) one(sql string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func newFx(t *testing.T) *fx {
	tx := testdb.Tx(t)
	f := &fx{t: t, db: tx}
	f.h = &Handlers{Tags: realTags{}, Store: store.New(tx, nil), Now: func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }}
	f.country = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Prof','ZZPF','KES','+99971','zz-prof') RETURNING "id"`)
	city := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Prof City',$1,'ACTIVE') RETURNING "id"`, f.country)
	mtype := f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Prof Type','zz-prof-type') RETURNING "id"`)
	f.user = f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ('user_zz_prof','zz-prof@example.test') RETURNING "id"`)
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, f.country, mtype, f.user)
	f.merchant = f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
		"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId") VALUES ($1,$2,$3,'ZZ Prof Ltd','zz-prof-biz@example.test','+99970','Z','Z','Somewhere',$4) RETURNING "id"`, mtype, app, f.country, f.user)
	f.outlet = f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status","isMainOutlet")
		VALUES ($1,$2,'ZZ Outlet','1 Road',-1.28,36.82,'ACTIVE',true) RETURNING "id"`, f.merchant, city)
	prof := f.one(`INSERT INTO "MerchantProfile" ("merchantAccountId","displayName","tagline") VALUES ($1,'Brand','Fresh') RETURNING "id"`, f.merchant)
	for i, p := range []*string{&f.catA, &f.catB, &f.catC} {
		*p = f.one(`INSERT INTO "BusinessCategory" ("code","name","slug") VALUES ($1,$1,$1) RETURNING "id"`, "zz-prof-cat-"+string(rune('a'+i)))
		f.one(`INSERT INTO "BusinessCategoryCountry" ("businessCategoryId","countryId") VALUES ($1,$2) RETURNING "businessCategoryId"`, *p, f.country)
	}
	f.one(`INSERT INTO "MerchantProfileBusinessCategory" ("merchantProfileId","businessCategoryId") VALUES ($1,$2) RETURNING "merchantProfileId"`, prof, f.catA)
	return f
}

type out struct {
	Status int
	Code   string `json:"code"`
	Data   struct {
		Overrides struct{ Tagline *string }
		Effective struct {
			Tagline             *string
			BusinessCategoryIDs []string `json:"businessCategoryIds"`
		}
		Inherited struct{ Tagline *string }
		Names     map[string]string
		UpdatedAt *string `json:"updatedAt"`
	} `json:"data"`
	Errors []httpx.FieldError `json:"errors"`
}

func (f *fx) do(user, merchant, outlet, body string, put bool) out {
	f.t.Helper()
	m := "GET"
	if put {
		m = "PUT"
	}
	req := httptest.NewRequest(m, "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("outletId", outlet)
	req = req.WithContext(merchanttest.WithMerchant(req.Context(), user, merchant))
	rec := httptest.NewRecorder()
	hf := f.h.Get
	if put {
		hf = f.h.Put
	}
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var o out
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	o.Status = rec.Code
	return o
}

func TestPutOverridesAndLocks(t *testing.T) {
	f := newFx(t)
	r := f.do(f.user, f.merchant, f.outlet, `{"tagline":"Airport","businessCategories":[{"id":"`+f.catB+`","mode":"ADD"},{"id":"`+f.catA+`","mode":"EXCLUDE"}]}`, true)
	if r.Status != 200 || *r.Data.Effective.Tagline != "Airport" || !reflect.DeepEqual(r.Data.Effective.BusinessCategoryIDs, []string{f.catB}) {
		t.Fatalf("put: %+v", r)
	}
	// A second write without the version is a conflict; with it, it succeeds.
	if r2 := f.do(f.user, f.merchant, f.outlet, `{}`, true); r2.Status != 409 {
		t.Fatalf("no version: %d", r2.Status)
	}
	if r3 := f.do(f.user, f.merchant, f.outlet, `{"updatedAt":"`+*r.Data.UpdatedAt+`"}`, true); r3.Status != 200 || *r3.Data.Effective.Tagline != "Fresh" {
		t.Fatalf("clear: %+v", r3)
	}
	// Nothing to add that the merchant has; nothing to exclude that it lacks.
	if r4 := f.do(f.user, f.merchant, f.outlet, `{"businessCategories":[{"id":"`+f.catA+`","mode":"ADD"}]}`, true); r4.Status != 400 && r4.Status != 422 {
		t.Fatalf("redundant add: %d", r4.Status)
	}
}

func TestAnotherMerchantsOutletIs404(t *testing.T) {
	f := newFx(t)
	if r := f.do(f.user, "other-merchant", f.outlet, ``, false); r.Status != 404 {
		t.Fatalf("read: %d", r.Status)
	}
	if r := f.do(f.user, "other-merchant", f.outlet, `{"tagline":"x"}`, true); r.Status != 404 {
		t.Fatalf("write: %d", r.Status)
	}
	f.one(`UPDATE "Outlet" SET "status"='DECOMMISSIONED',"decommissionedAt"=CURRENT_TIMESTAMP,"decommissionReason"='test' WHERE "id"=$1 RETURNING "id"`, f.outlet)
	if r := f.do(f.user, f.merchant, f.outlet, `{"tagline":"x"}`, true); r.Status != 403 || r.Code != "OUTLET_DECOMMISSIONED" {
		t.Fatalf("decommissioned: %d %s", r.Status, r.Code)
	}
}

func TestEveryWriteIsAudited(t *testing.T) {
	f := newFx(t)
	f.do(f.user, f.merchant, f.outlet, `{"tagline":"Airport"}`, true)
	if f.one(`SELECT count(*)::text FROM "AuditLog" WHERE "entityId"=$1 AND "action"='outlet.profile_changed'`, f.outlet) != "1" {
		t.Fatal("no audit row")
	}
	if f.one(`SELECT count(*)::text FROM "OutboxMessage" WHERE "topic"='merchant.outlet.changed' AND "key"=$1`, f.outlet) != "1" {
		t.Fatal("no outbox row")
	}
}

// Customers read these words, so they are reviewed like every other: nothing an
// outlet says instead of its merchant escapes the screening.
func TestOverrideTextIsScreened(t *testing.T) {
	f := newFx(t)
	review := func() string {
		return f.one(`SELECT "reviewStatus"::text || ':' || array_to_string("flagReasons", ',') FROM "Outlet" WHERE "id"=$1`, f.outlet)
	}
	put := func(body string) string {
		t.Helper()
		if v := f.do(f.user, f.merchant, f.outlet, "", false).Data.UpdatedAt; v != nil {
			body = `{"updatedAt":"` + *v + `",` + body[1:]
		}
		if r := f.do(f.user, f.merchant, f.outlet, body, true); r.Status != 200 {
			t.Fatalf("put %s: %+v", body, r)
		}
		return review()
	}
	if got := put(`{"displayName":"KFC"}`); got != "FLAGGED:POSSIBLE_IMPERSONATION" {
		t.Fatalf("impersonation: %s", got)
	}
	if got := put(`{"displayName":"Airport Branch"}`); got != "AUTO_APPROVED:" {
		t.Fatalf("corrected: %s", got)
	}
	if got := put(`{"displayName":"Airport Branch","tagline":"shit food"}`); got != "FLAGGED:INAPPROPRIATE_DESCRIPTION" {
		t.Fatalf("tagline: %s", got)
	}
	// An admin's approval stands while the words do not change.
	f.one(`UPDATE "Outlet" SET "reviewStatus"='MANUALLY_APPROVED' WHERE "id"=$1 RETURNING "id"`, f.outlet)
	if got := put(`{"displayName":"Airport Branch","tagline":"shit food","publicPhone":"+254700000000"}`); got != "MANUALLY_APPROVED:INAPPROPRIATE_DESCRIPTION" {
		t.Fatalf("phone only: %s", got)
	}
}

func TestReadNamesWhatItListsAndWhatItInherits(t *testing.T) {
	f := newFx(t)
	r := f.do(f.user, f.merchant, f.outlet, `{"tagline":"Airport","businessCategories":[{"id":"`+f.catB+`","mode":"ADD"}]}`, true)
	if *r.Data.Inherited.Tagline != "Fresh" || r.Data.Names[f.catA] != "zz-prof-cat-a" || r.Data.Names[f.catB] != "zz-prof-cat-b" {
		t.Fatalf("%+v", r)
	}
}

// An image is deleted only when neither the merchant nor any outlet shows it.
func TestSharedImagesAreKept(t *testing.T) {
	f := newFx(t)
	key := func(n string) string { return "profile-media/logo/" + f.merchant + "/" + n + ".png" }
	f.one(`UPDATE "MerchantProfile" SET "logoStorageKey"=$2 WHERE "merchantAccountId"=$1 RETURNING "id"`, f.merchant, key("both"))
	f.do(f.user, f.merchant, f.outlet, `{"logoStorageKey":"`+key("outlet")+`"}`, true)
	free, err := unshown(t.Context(), f.h.Store.Q, f.merchant, []string{key("both"), key("outlet"), key("gone")})
	if err != nil || !reflect.DeepEqual(free, []string{key("gone")}) {
		t.Fatalf("%v %v", free, err)
	}
}
