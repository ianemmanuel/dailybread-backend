package areas

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Outlets left outside (decision 7; slice 9). Merchant Management's
// OutletLocations is faked: Geography only ever sees the points it hands over.

type fakeOutlets struct {
	all   []merchant.OutletLocation
	calls int
}

func (f *fakeOutlets) OutletLocations(_ context.Context, countryIDs []string) ([]merchant.OutletLocation, error) {
	f.calls++
	out := []merchant.OutletLocation{}
	for _, o := range f.all {
		if slices.Contains(countryIDs, o.CountryID) {
			out = append(out, o)
		}
	}
	return out, nil
}

func outlet(id, country string, lng, lat float64) merchant.OutletLocation {
	return merchant.OutletLocation{ID: id, Name: id + " name", MerchantID: "m-" + id, MerchantName: "Merchant " + id,
		CountryID: country, CityID: "city-" + id, Latitude: lat, Longitude: lng}
}

func (f *fixture) leftOutsideEvents(areaID string) []OutletsLeftOutside {
	f.t.Helper()
	rows, err := f.tx.Query(context.Background(), `SELECT "payload" FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $2 ORDER BY "createdAt"`,
		TopicOutletsLeftOutside, areaID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []OutletsLeftOutside
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			f.t.Fatal(err)
		}
		var e OutletsLeftOutside
		if err := json.Unmarshal(raw, &e); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func TestOutletsLeftOutsideEvent(t *testing.T) {
	f := newFixture(t)
	// A: lng -30..-29; B (same country) touches it at lng -29.
	outlets := &fakeOutlets{}
	f.h.Outlets = outlets
	a := f.authorize(f.mustCreate(f.countryA, "Left A", "geo-t-left-a", square(-30, -40, 1)))
	f.authorize(f.mustCreate(f.countryA, "Left B", "geo-t-left-b", square(-29, -40, 1)))
	outlets.all = []merchant.OutletLocation{
		outlet("o-west", f.countryA, -29.9, -39.5),   // stays in A
		outlet("o-east", f.countryA, -29.2, -39.5),   // left outside by the shrink
		outlet("o-edge", f.countryA, -29, -39.5),     // on the A|B edge: B still covers it
		outlet("o-b", f.countryA, -28.5, -39.5),      // in B only
		outlet("o-far", f.countryA, -10, -10),        // never covered: not "left" outside
		outlet("o-other", f.countryB, -29.15, -39.5), // another country: never read for A
	}

	// A change that leaves nobody outside emits no left-outside event.
	r := f.setBoundary(f.global(), a, square(-30, -40, 1))
	if r.Status != http.StatusOK {
		t.Fatalf("same boundary: %d %s", r.Status, r.Code)
	}
	a = r.area(t)
	if ev := f.leftOutsideEvents(a.ID); len(ev) != 0 {
		t.Fatalf("no outlet left outside, yet events: %+v", ev)
	}

	// Shrink A to lng -30..-29.5.
	r = f.setBoundary(f.global(), a, square(-30, -40, 0.5))
	if r.Status != http.StatusOK {
		t.Fatalf("shrink: %d %s", r.Status, r.Code)
	}
	a = r.area(t)
	ev := f.leftOutsideEvents(a.ID)
	if len(ev) != 1 || !slices.Equal(ev[0].OutletIDs, []string{"o-east"}) || ev[0].Action != "boundary_changed" ||
		ev[0].CountryID != f.countryA || ev[0].ActorAdminID != f.actor || ev[0].RevisionID == "" {
		t.Fatalf("shrink events: %+v", ev)
	}
	// The event names the revision of the same write.
	if n := f.count(`SELECT count(*) FROM "GeographyRevision" WHERE "id" = $1 AND "entityId" = $2 AND "action" = 'boundary_changed'`,
		ev[0].RevisionID, a.ID); n != 1 {
		t.Errorf("revision %s not the boundary change's", ev[0].RevisionID)
	}

	// Retire A: o-west is left outside; o-east already was, so it is not named again.
	if r := f.transition(f.h.Retire, a, "closing"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d %s", r.Status, r.Code)
	}
	ev = f.leftOutsideEvents(a.ID)
	if len(ev) != 2 || !slices.Equal(ev[1].OutletIDs, []string{"o-west"}) || ev[1].Action != "retired" {
		t.Fatalf("retire events: %+v", ev)
	}
}

func TestDraftAreaChangesDetectNothing(t *testing.T) {
	f := newFixture(t)
	outlets := &fakeOutlets{}
	f.h.Outlets = outlets
	d := f.mustCreate(f.countryA, "Left Draft", "geo-t-left-d", square(-30, -40, 1))
	outlets.all = []merchant.OutletLocation{outlet("o-in", f.countryA, -29.5, -39.5)}
	if r := f.setBoundary(f.global(), d, square(-30, -40, 0.2)); r.Status != http.StatusOK {
		t.Fatalf("draft boundary: %d", r.Status)
	}
	if outlets.calls != 0 || len(f.leftOutsideEvents(d.ID)) != 0 {
		t.Errorf("a draft covers no outlet: %d reads, events %+v", outlets.calls, f.leftOutsideEvents(d.ID))
	}
}

func TestOutletsOutsideList(t *testing.T) {
	f := newFixture(t)
	f.authorize(f.mustCreate(f.countryA, "List A", "geo-t-list-a", square(-30, -40, 1)))
	f.authorize(f.mustCreate(f.countryB, "List B", "geo-t-list-b", square(-25, -40, 1)))
	f.mustCreate(f.countryA, "List draft", "geo-t-list-d", square(-20, -40, 1)) // a draft covers nothing
	outlets := &fakeOutlets{all: []merchant.OutletLocation{
		outlet("a-in", f.countryA, -29.5, -39.5),
		outlet("a-out", f.countryA, -10, -10),
		outlet("a-draft", f.countryA, -19.5, -39.5),
		outlet("a-in-b", f.countryA, -24.5, -39.5), // in country B's area: covered (no area of its own country needed)
		outlet("b-out", f.countryB, -11, -11),
	}}
	h := &OutsideHandlers{Store: store.NewMerchantGeo(f.tx), Outlets: outlets}
	list := func(scope iam.Scope) (int, []string) {
		req := httptest.NewRequest("GET", "/api/admin/v1/geography/outlets-outside", nil)
		req = req.WithContext(admintest.WithAdmin(req.Context(), f.actor, scope))
		rec := httptest.NewRecorder()
		if err := h.OutletsOutside(rec, req); err != nil {
			httpx.WriteError(rec, req, err)
		}
		var body struct {
			Data struct {
				Outlets []outsideOutletJSON `json:"outlets"`
			} `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		var ids []string
		for _, o := range body.Data.Outlets {
			ids = append(ids, o.ID)
			if o.Name == "" || o.MerchantName == "" || o.CityID == "" {
				t.Errorf("row %s lacks its names: %+v", o.ID, o)
			}
		}
		slices.Sort(ids)
		return rec.Code, ids
	}
	if code, ids := list(iam.GlobalScope); code != 200 || !slices.Equal(ids, []string{"a-draft", "a-out", "b-out"}) {
		t.Errorf("GLOBAL: %d %v", code, ids)
	}
	if code, ids := list(iam.CountryScope(f.countryA)); code != 200 || !slices.Equal(ids, []string{"a-draft", "a-out"}) {
		t.Errorf("COUNTRY A: %d %v", code, ids)
	}
	if code, ids := list(iam.CountryScope(f.countryB)); code != 200 || !slices.Equal(ids, []string{"b-out"}) {
		t.Errorf("COUNTRY B: %d %v", code, ids)
	}
	if code, ids := list(iam.MarketScope("geo-o-any-area", f.countryA)); code != 404 || len(ids) != 0 {
		t.Errorf("MARKET: %d %v (want 404)", code, ids)
	}
	if code, ids := list(iam.NoScope); code != 404 || len(ids) != 0 {
		t.Errorf("no scope: %d %v (want 404)", code, ids)
	}
}
