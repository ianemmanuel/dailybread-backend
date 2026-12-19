package areas

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the operational zone routes (slice 6), on the same
// footing as areas_test.go: one transaction, always rolled back, shapes in
// the South Atlantic. The area used throughout is square(-30,-40,1).

type zfix struct {
	*fixture
	z *ZoneHandlers
}

func newZoneFixture(t *testing.T) *zfix {
	f := newFixture(t)
	return &zfix{f, &ZoneHandlers{Store: store.NewZones(f.tx), Now: f.h.Now}}
}

func (r result) zone(t *testing.T) Zone {
	t.Helper()
	var z Zone
	if err := json.Unmarshal(r.Data, &z); err != nil {
		t.Fatalf("decode zone: %v (%s)", err, r.Data)
	}
	return z
}

func zver(z Zone) string { return ver(Area{UpdatedAt: z.UpdatedAt}) }

// authorizedArea is an authorized area drawn as square(-30,-40,1).
func (f *zfix) authorizedArea(name string) Area {
	return f.authorize(f.mustCreate(f.countryA, name, "geo-z-"+strings.ToLower(strings.ReplaceAll(name, " ", "-")), square(-30, -40, 1)))
}

func (f *zfix) zcall(scope iam.Scope, hf httpx.HandlerFunc, method, id, query, body string) result {
	f.t.Helper()
	return f.call(scope, f.actor, hf, method, id, query, body)
}

func (f *zfix) createZone(scope iam.Scope, areaID, name string, extra map[string]any) result {
	f.t.Helper()
	b := map[string]any{"marketplaceAreaId": areaID, "name": name, "publicName": name + " (public)"}
	for k, v := range extra {
		b[k] = v
	}
	body, _ := json.Marshal(b)
	return f.zcall(scope, f.z.CreateZone, "POST", "", "", string(body))
}

func (f *zfix) mustZone(areaID, name, boundary string) Zone {
	f.t.Helper()
	extra := map[string]any{}
	if boundary != "" {
		extra["boundaries"] = json.RawMessage(boundary)
	}
	r := f.createZone(f.global(), areaID, name, extra)
	if r.Status != http.StatusCreated {
		f.t.Fatalf("create zone %s: %d %s %s", name, r.Status, r.Code, r.Message)
	}
	return r.zone(f.t)
}

func (f *zfix) ztransition(hf httpx.HandlerFunc, z Zone, reason string) result {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": zver(z), "reason": reason})
	return f.zcall(f.global(), hf, "POST", z.ID, "", string(body))
}

func (f *zfix) activate(z Zone) Zone {
	f.t.Helper()
	r := f.ztransition(f.z.ActivateZone, z, "")
	if r.Status != http.StatusOK {
		f.t.Fatalf("activate: %d %s %s", r.Status, r.Code, r.Message)
	}
	return r.zone(f.t)
}

func (f *zfix) setZoneBoundary(z Zone, boundary, reason string) result {
	body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"boundaries":%s,"reason":%q}`, zver(z), boundary, reason)
	return f.zcall(f.global(), f.z.ZoneBoundary, "PUT", z.ID, "", body)
}

func (f *zfix) setCaps(z Zone, flags, reason string) result {
	body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":%q,%s}`, zver(z), reason, flags)
	return f.zcall(f.global(), f.z.ZoneCapabilities, "PATCH", z.ID, "", body)
}

func (f *zfix) getZone(z Zone) Zone {
	return f.zcall(f.global(), f.z.GetZone, "GET", z.ID, "", "").zone(f.t)
}

func (f *zfix) getArea(a Area) Area {
	return f.call(f.global(), f.actor, f.h.Get, "GET", a.ID, "", "").area(f.t)
}

// ---- covered by the area, sibling overlap ---------------------------------------

func TestZoneMustBeCoveredByItsArea(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Cover")
	for _, c := range []struct {
		name, shape string
		ok          bool
	}{
		{"inside", square(-29.9, -39.9, 0.3), true},
		{"the whole area (shares every edge)", square(-30, -40, 1), true},
		{"touching the area's edge from inside", square(-30, -40, 0.2), true},
		{"partly outside", square(-30.1, -40, 0.5), false},
		{"wholly outside", square(-20, -40, 0.5), false},
		{"larger than the area", square(-31, -41, 3), false},
	} {
		r := f.createZone(f.global(), a.ID, "Z "+c.name, map[string]any{"boundaries": json.RawMessage(c.shape)})
		if c.ok && r.Status != http.StatusCreated {
			t.Errorf("%s: %d %s %s", c.name, r.Status, r.Code, r.Message)
		}
		if !c.ok {
			expectCode(t, c.name, r, http.StatusConflict, "ZONE_OUTSIDE_AREA")
		}
		if r.Status == http.StatusCreated {
			// Retire so the next case's sibling check is independent of this one.
			f.ztransition(f.z.RetireZone, r.zone(t), "test")
		}
	}
	// A boundary change is covered-checked the same way.
	z := f.mustZone(a.ID, "Mover", square(-29.9, -39.9, 0.2))
	expectCode(t, "boundary leaves the area", f.setZoneBoundary(z, square(-30.5, -40.5, 0.4), ""), http.StatusConflict, "ZONE_OUTSIDE_AREA")
	if r := f.setZoneBoundary(z, square(-29.5, -39.5, 0.2), ""); r.Status != http.StatusOK {
		t.Errorf("boundary inside: %d %s", r.Status, r.Message)
	}
	// An invalid shape is refused before any spatial rule.
	bowtie := `{"type":"Polygon","coordinates":[[[-29.5,-39.5],[-29.2,-39.2],[-29.5,-39.2],[-29.2,-39.5],[-29.5,-39.5]]]}`
	expectCode(t, "bow-tie", f.setZoneBoundary(f.getZone(z), bowtie, ""), http.StatusBadRequest, "INVALID_GEOMETRY")
}

func TestZoneOfAnAreaWithoutBoundary(t *testing.T) {
	f := newZoneFixture(t)
	a := f.mustCreate(f.countryA, "Bare", "geo-z-bare", "")
	expectCode(t, "boundary in a boundaryless area", f.createZone(f.global(), a.ID, "Z", map[string]any{"boundaries": json.RawMessage(square(-29.9, -39.9, 0.1))}),
		http.StatusConflict, "AREA_BOUNDARY_REQUIRED")
	expectCode(t, "from the boundary of a boundaryless area", f.createZone(f.global(), a.ID, "Z", map[string]any{"fromAreaBoundary": true}),
		http.StatusConflict, "AREA_BOUNDARY_REQUIRED")
	// A boundaryless draft zone is allowed; it cannot be activated.
	z := f.mustZone(a.ID, "No shape", "")
	expectCode(t, "activate without a boundary", f.ztransition(f.z.ActivateZone, z, ""), http.StatusBadRequest, "ZONE_BOUNDARY_REQUIRED")
}

func TestCreateFromAreaBoundary(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Whole")
	r := f.createZone(f.global(), a.ID, "Whole market", map[string]any{"fromAreaBoundary": true})
	if r.Status != http.StatusCreated {
		t.Fatalf("%d %s %s", r.Status, r.Code, r.Message)
	}
	z := r.zone(t)
	if string(z.Boundaries) == "null" || z.State != ZoneDraft {
		t.Errorf("zone: state %s boundary %s", z.State, z.Boundaries)
	}
	same := f.count(`SELECT count(*) FROM "OperationalZone" z JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
		WHERE z."id" = $1 AND extensions.ST_Equals(z."geom", a."geom")`, z.ID)
	if same != 1 {
		t.Error("the zone's geometry is not the area's")
	}
	// Both a drawn boundary and the flag is a client error.
	expectCode(t, "both", f.createZone(f.global(), a.ID, "Both", map[string]any{"fromAreaBoundary": true, "boundaries": json.RawMessage(square(-29.9, -39.9, 0.1))}),
		http.StatusBadRequest, "VALIDATION_ERROR")
	// It then conflicts with any sibling, as a drawn one would.
	expectCode(t, "sibling inside the whole", f.createZone(f.global(), a.ID, "Inner", map[string]any{"boundaries": json.RawMessage(square(-29.9, -39.9, 0.1))}),
		http.StatusConflict, "ZONE_OVERLAP")
	// And it is activatable straight away: a market launched as a whole is one zone.
	if z = f.activate(z); z.State != ZoneActive {
		t.Errorf("state %s", z.State)
	}
}

// TestCreateFromAreaBoundaryObeysTheSiblingRules is the regression for the
// copy path that once skipped the overlap check: the area's boundary is
// checked like any drawn one. Against the original implementation the first
// case returned 201 and left two overlapping live zones.
func TestCreateFromAreaBoundaryObeysTheSiblingRules(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Copy rules")
	sibling := f.mustZone(a.ID, "Existing", square(-29.5, -39.5, 0.2))
	whole := map[string]any{"fromAreaBoundary": true}

	expectCode(t, "overlapping live sibling", f.createZone(f.global(), a.ID, "Whole", whole), http.StatusConflict, "ZONE_OVERLAP")
	if n := f.count(`SELECT count(*) FROM "OperationalZone" WHERE "marketplaceAreaId" = $1 AND "name" = 'Whole'`, a.ID); n != 0 {
		t.Fatalf("a refused copy left %d rows", n)
	}
	// A sibling that is only a draft with a boundary counts too, active or not.
	if got := f.getZone(sibling); got.State != ZoneDraft {
		t.Fatalf("sibling state %s", got.State)
	}
	// A sibling without a boundary occupies no ground.
	f.mustZone(a.ID, "Undrawn", "")
	// Once the sibling is retired its ground is free: the copy is accepted.
	if r := f.ztransition(f.z.RetireZone, f.getZone(sibling), "replaced"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d %s", r.Status, r.Message)
	}
	r := f.createZone(f.global(), a.ID, "Whole", whole)
	if r.Status != http.StatusCreated {
		t.Fatalf("copy after the sibling retired: %d %s %s", r.Status, r.Code, r.Message)
	}
	// A second copy is refused: the first now holds the whole ground.
	expectCode(t, "second whole-area copy", f.createZone(f.global(), a.ID, "Whole again", whole), http.StatusConflict, "ZONE_OVERLAP")
	// A copy in another area is unaffected by this area's zones.
	a2 := f.authorize(f.mustCreate(f.countryA, "Copy rules two", "geo-z-copy-rules-two", square(-25, -40, 1)))
	if r := f.createZone(f.global(), a2.ID, "Whole", whole); r.Status != http.StatusCreated {
		t.Errorf("another area: %d %s %s", r.Status, r.Code, r.Message)
	}
	// Nothing is left overlapping in either area.
	if n := f.count(`SELECT count(*) FROM "OperationalZone" x JOIN "OperationalZone" y
		ON x."marketplaceAreaId" = y."marketplaceAreaId" AND x."id" < y."id"
		WHERE x."marketplaceAreaId" IN ($1, $2) AND x."retiredAt" IS NULL AND y."retiredAt" IS NULL
		AND extensions.ST_Intersects(x."geom", y."geom") AND NOT extensions.ST_Touches(x."geom", y."geom")`, a.ID, a2.ID); n != 0 {
		t.Errorf("%d overlapping live sibling pairs", n)
	}
}

// A copy of the area boundary is judged on the boundary as it is when the
// write holds the lock, not on a stale read: the copy still lands inside the
// area, and ground a boundary change gave up is never part of it.
func TestCreateFromAreaBoundaryUsesTheCurrentBoundary(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Copy current")
	if r := f.zcall(f.global(), f.h.Boundary, "PUT", a.ID, "",
		fmt.Sprintf(`{"expectedUpdatedAt":%q,"boundaries":%s}`, ver(a), square(-29.5, -39.5, 0.5))); r.Status != http.StatusOK {
		t.Fatalf("shrink: %d %s", r.Status, r.Message)
	}
	z := f.createZone(f.global(), a.ID, "Shrunk", map[string]any{"fromAreaBoundary": true}).zone(t)
	if n := f.count(`SELECT count(*) FROM "OperationalZone" z JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
		WHERE z."id" = $1 AND extensions.ST_Equals(z."geom", a."geom")`, z.ID); n != 1 {
		t.Error("the copy is not the area's current boundary")
	}
}

func TestSiblingZonesMayTouchButNeverOverlap(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Siblings")
	z1 := f.mustZone(a.ID, "West", square(-30, -40, 0.4))
	for _, c := range []struct {
		name, shape string
		ok          bool
	}{
		{"sharing an edge", square(-29.6, -40, 0.4), true},
		{"touching at a corner", square(-29.2, -39.6, 0.2), true},
		{"partial overlap", square(-29.9, -39.9, 0.2), false},
		{"inside a sibling", square(-29.95, -39.95, 0.1), false},
		{"containing a sibling", square(-30, -40, 0.9), false},
		{"identical", square(-30, -40, 0.4), false},
	} {
		r := f.createZone(f.global(), a.ID, "S "+c.name, map[string]any{"boundaries": json.RawMessage(c.shape)})
		if c.ok && r.Status != http.StatusCreated {
			t.Errorf("%s: %d %s %s", c.name, r.Status, r.Code, r.Message)
		}
		if !c.ok {
			expectCode(t, c.name, r, http.StatusConflict, "ZONE_OVERLAP")
		}
	}
	// A zone never conflicts with itself when its boundary is rewritten.
	if r := f.setZoneBoundary(z1, square(-30, -40, 0.35), ""); r.Status != http.StatusOK {
		t.Errorf("redraw: %d %s", r.Status, r.Message)
	}
	// A retired sibling no longer counts, and its name can be reused.
	if r := f.ztransition(f.z.RetireZone, f.getZone(z1), "replaced"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d %s", r.Status, r.Message)
	}
	if r := f.createZone(f.global(), a.ID, "West", map[string]any{"boundaries": json.RawMessage(square(-30, -40, 0.4))}); r.Status != http.StatusCreated {
		t.Errorf("reuse the retired zone's ground and name: %d %s %s", r.Status, r.Code, r.Message)
	}
	// A live sibling's name is taken (names are unique per area).
	expectCode(t, "duplicate name", f.createZone(f.global(), a.ID, "West", nil), http.StatusConflict, "ZONE_NAME_TAKEN")
}

func TestZonesOfDifferentAreasAreIndependent(t *testing.T) {
	f := newZoneFixture(t)
	a1 := f.authorizedArea("One")
	a2 := f.authorize(f.mustCreate(f.countryA, "Two", "geo-z-two", square(-25, -40, 1)))
	f.mustZone(a1.ID, "Same name", square(-29.9, -39.9, 0.2))
	f.mustZone(a2.ID, "Same name", square(-24.9, -39.9, 0.2)) // unique per area, not globally
}

// ---- lifecycle ---------------------------------------------------------------

func TestZoneLifecycleTransitions(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Life")
	z := f.mustZone(a.ID, "Cycle", square(-29.9, -39.9, 0.3))
	if z.State != ZoneDraft || z.ActivatedAt != nil {
		t.Fatalf("new zone: %+v", z)
	}
	expectCode(t, "deactivate a draft", f.ztransition(f.z.DeactivateZone, z, "x"), http.StatusConflict, "ZONE_NOT_ACTIVE")
	z = f.activate(z)
	if z.State != ZoneActive || z.ActivatedAt == nil || z.ActivatedByID == nil || *z.ActivatedByID != f.actor {
		t.Fatalf("activated: %+v", z)
	}
	// ACTIVE: not activatable, not deletable, a deactivate and a retire reason are required.
	expectCode(t, "activate twice", f.ztransition(f.z.ActivateZone, z, ""), http.StatusConflict, "ZONE_ALREADY_ACTIVE")
	expectCode(t, "delete an active zone", f.zcall(f.global(), f.z.DeleteZone, "DELETE", z.ID, "expectedUpdatedAt="+zver(z), ""), http.StatusConflict, "ZONE_NOT_DRAFT")
	expectCode(t, "deactivate without a reason", f.ztransition(f.z.DeactivateZone, z, ""), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "retire without a reason", f.ztransition(f.z.RetireZone, z, ""), http.StatusBadRequest, "VALIDATION_ERROR")
	// A stale version is a 409.
	stale := z
	stale.UpdatedAt = httpx.Time(z.CreatedAt)
	expectCode(t, "stale deactivate", f.ztransition(f.z.DeactivateZone, stale, "x"), http.StatusConflict, "CONCURRENT_MODIFICATION")
	// Deactivate clears activatedAt; the zone is a draft again.
	r := f.ztransition(f.z.DeactivateZone, z, "pausing")
	if r.Status != http.StatusOK {
		t.Fatalf("deactivate: %d %s", r.Status, r.Message)
	}
	z = r.zone(t)
	if z.State != ZoneDraft || z.ActivatedAt != nil || z.ActivatedByID != nil {
		t.Errorf("deactivated: %+v", z)
	}
	// Once activated, never deleted (history stays whole): retire instead.
	expectCode(t, "delete a once-active zone", f.zcall(f.global(), f.z.DeleteZone, "DELETE", z.ID, "expectedUpdatedAt="+zver(z), ""), http.StatusConflict, "ZONE_WAS_ACTIVATED")
	z = f.activate(z)
	r = f.ztransition(f.z.RetireZone, z, "closed")
	if r.Status != http.StatusOK {
		t.Fatalf("retire an active zone: %d %s", r.Status, r.Message)
	}
	z = r.zone(t)
	if z.State != ZoneRetired || z.RetiredAt == nil {
		t.Fatalf("retired: %+v", z)
	}
	// RETIRED is terminal.
	for name, hf := range map[string]httpx.HandlerFunc{"activate": f.z.ActivateZone, "deactivate": f.z.DeactivateZone, "retire": f.z.RetireZone} {
		expectCode(t, name+" a retired zone", f.ztransition(hf, z, "x"), http.StatusConflict, "ZONE_RETIRED")
	}
	expectCode(t, "update a retired zone", f.zcall(f.global(), f.z.UpdateZone, "PATCH", z.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"name":"x"}`, zver(z))), http.StatusConflict, "ZONE_RETIRED")
	expectCode(t, "boundary of a retired zone", f.setZoneBoundary(z, square(-29.9, -39.9, 0.1), ""), http.StatusConflict, "ZONE_RETIRED")
	expectCode(t, "capabilities of a retired zone", f.setCaps(z, `"orderingEnabled":true`, "x"), http.StatusConflict, "ZONE_RETIRED")
	// A draft retires without ever being active, and a never-active draft deletes.
	d := f.mustZone(a.ID, "Draft retire", square(-29.5, -39.5, 0.1))
	if r := f.ztransition(f.z.RetireZone, d, "not needed"); r.Status != http.StatusOK {
		t.Errorf("retire a draft: %d %s", r.Status, r.Message)
	}
	e := f.mustZone(a.ID, "Draft delete", square(-29.5, -39.5, 0.1))
	if r := f.zcall(f.global(), f.z.DeleteZone, "DELETE", e.ID, "expectedUpdatedAt="+zver(e), ""); r.Status != http.StatusOK {
		t.Errorf("delete a draft: %d %s", r.Status, r.Message)
	}
	if n := f.count(`SELECT count(*) FROM "OperationalZone" WHERE "id" = $1`, e.ID); n != 0 {
		t.Error("the deleted draft is still there")
	}
	if n := f.count(`SELECT count(*) FROM "GeographyRevision" WHERE "entityId" = $1 AND "action" = 'deleted'`, e.ID); n != 1 {
		t.Error("the deleted draft kept no history")
	}
}

func TestActivationNeedsAnAuthorizedArea(t *testing.T) {
	f := newZoneFixture(t)
	a := f.mustCreate(f.countryA, "Not yet", "geo-z-notyet", square(-30, -40, 1)) // a draft area
	z := f.mustZone(a.ID, "Early", square(-29.9, -39.9, 0.2))
	expectCode(t, "activate in a draft area", f.ztransition(f.z.ActivateZone, z, ""), http.StatusConflict, "AREA_NOT_AUTHORIZED")
	a = f.authorize(a)
	z = f.activate(z)
	f.ztransition(f.z.DeactivateZone, z, "pause")
	// A retired area takes no new zone and no zone change.
	if r := f.transition(f.h.Retire, f.getArea(a), "closing"); r.Status != http.StatusOK {
		t.Fatalf("retire the area: %d %s %s", r.Status, r.Code, r.Message)
	}
	expectCode(t, "create in a retired area", f.createZone(f.global(), a.ID, "Late", nil), http.StatusConflict, "AREA_RETIRED")
	expectCode(t, "activate in a retired area", f.ztransition(f.z.ActivateZone, f.getZone(z), ""), http.StatusConflict, "AREA_RETIRED")
	expectCode(t, "redraw in a retired area", f.setZoneBoundary(f.getZone(z), square(-29.8, -39.8, 0.1), ""), http.StatusConflict, "AREA_RETIRED")
}

func TestZoneActionsFor(t *testing.T) {
	for _, c := range []struct {
		name                                                string
		state                                               string
		hasBoundary, areaAuth, ever, canWrite, canCapsRight bool
		want                                                ZoneActions
	}{
		{"draft, full rights", ZoneDraft, true, true, false, true, true, ZoneActions{Edit: true, EditBoundary: true, EditCapabilities: true, Activate: true, Retire: true, Delete: true}},
		{"draft without a boundary", ZoneDraft, false, true, false, true, true, ZoneActions{Edit: true, EditBoundary: true, EditCapabilities: true, Retire: true, Delete: true}},
		{"draft in an unauthorized area", ZoneDraft, true, false, false, true, true, ZoneActions{Edit: true, EditBoundary: true, EditCapabilities: true, Retire: true, Delete: true}},
		{"draft once active: no delete", ZoneDraft, true, true, true, true, true, ZoneActions{Edit: true, EditBoundary: true, EditCapabilities: true, Activate: true, Retire: true}},
		{"draft, write only", ZoneDraft, true, true, false, true, false, ZoneActions{Edit: true, EditBoundary: true, Retire: true, Delete: true}},
		{"draft, capabilities only", ZoneDraft, true, true, false, false, true, ZoneActions{EditCapabilities: true, Activate: true}},
		{"active", ZoneActive, true, true, true, true, true, ZoneActions{Edit: true, EditBoundary: true, EditCapabilities: true, Deactivate: true, Retire: true}},
		{"active, write only", ZoneActive, true, true, true, true, false, ZoneActions{Edit: true, EditBoundary: true, Retire: true}},
		{"retired", ZoneRetired, true, true, true, true, true, ZoneActions{}},
		{"no rights", ZoneDraft, true, true, false, false, false, ZoneActions{}},
	} {
		if got := ZoneActionsFor(c.state, c.hasBoundary, c.areaAuth, c.ever, c.canWrite, c.canCapsRight); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// ---- capabilities ----------------------------------------------------------------

func TestCapabilityFlags(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Caps")
	z := f.mustZone(a.ID, "Flags", square(-29.9, -39.9, 0.3))
	if (z.Capabilities != Capabilities{}) {
		t.Fatalf("a new zone starts with every capability off: %+v", z.Capabilities)
	}
	expectCode(t, "no flag", f.zcall(f.global(), f.z.ZoneCapabilities, "PATCH", z.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q}`, zver(z))), http.StatusBadRequest, "VALIDATION_ERROR")
	// Independent booleans, not a ladder: any combination may be configured.
	r := f.setCaps(z, `"mealPlansEnabled":true,"pickupEnabled":true`, "")
	if r.Status != http.StatusOK {
		t.Fatalf("%d %s %s", r.Status, r.Code, r.Message)
	}
	z = r.zone(t)
	if want := (Capabilities{PickupEnabled: true, MealPlansEnabled: true}); z.Capabilities != want {
		t.Errorf("caps %+v, want %+v (ordering stays off; no inheritance)", z.Capabilities, want)
	}
	if z.State != ZoneDraft {
		t.Errorf("flags changed the state: %s", z.State)
	}
	// Absent = unchanged; false switches off.
	z = f.setCaps(z, `"orderingEnabled":true,"pickupEnabled":false`, "").zone(t)
	if want := (Capabilities{OrderingEnabled: true, MealPlansEnabled: true}); z.Capabilities != want {
		t.Errorf("caps %+v, want %+v", z.Capabilities, want)
	}
	// Active: the state stays, and a reason is required (§4.2).
	z = f.activate(z)
	expectCode(t, "active, no reason", f.setCaps(z, `"platformDeliveryEnabled":true`, ""), http.StatusBadRequest, "VALIDATION_ERROR")
	r = f.setCaps(z, `"platformDeliveryEnabled":true,"merchantDeliveryEnabled":true`, "launching delivery")
	if r.Status != http.StatusOK {
		t.Fatalf("%d %s %s", r.Status, r.Code, r.Message)
	}
	z = r.zone(t)
	if z.State != ZoneActive || !z.Capabilities.PlatformDeliveryEnabled || !z.Capabilities.MerchantDeliveryEnabled {
		t.Errorf("after: %+v", z)
	}
	expectCode(t, "stale", f.setCaps(Zone{ID: z.ID, UpdatedAt: httpx.Time(z.CreatedAt)}, `"pickupEnabled":true`, "x"), http.StatusConflict, "CONCURRENT_MODIFICATION")
}

// ---- the area rules that depend on zones ---------------------------------------------

func TestAreaBoundaryChangeRechecksZones(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Shrink")
	f.mustZone(a.ID, "Inner", square(-29.8, -39.8, 0.2))
	edge := f.mustZone(a.ID, "Edge", square(-30, -40, 0.1))
	gone := f.mustZone(a.ID, "Gone", square(-29.4, -39.9, 0.4))
	f.ztransition(f.z.RetireZone, gone, "old")
	// Shrinking to exclude "Edge" is refused and names only that zone; a retired zone does not hold the area open.
	r := f.setBoundary(f.global(), a, square(-29.9, -39.9, 0.9))
	expectCode(t, "shrink past a zone", r, http.StatusConflict, "ZONE_OUTSIDE_AREA")
	if !strings.Contains(r.Message, "Edge") || strings.Contains(r.Message, "Inner") || strings.Contains(r.Message, "Gone") {
		t.Errorf("the refusal should name only the zone left outside: %q", r.Message)
	}
	// Retiring the zone that sticks out makes the shrink legal.
	f.ztransition(f.z.RetireZone, f.getZone(edge), "outside")
	if r := f.setBoundary(f.global(), f.getArea(a), square(-29.9, -39.9, 0.9)); r.Status != http.StatusOK {
		t.Errorf("shrink around the remaining zone: %d %s %s", r.Status, r.Code, r.Message)
	}
	// Clearing a draft area's boundary under a zone that has one is refused.
	d := f.mustCreate(f.countryA, "Draft shrink", "geo-z-dshrink", square(-20, -40, 1))
	f.mustZone(d.ID, "Under", square(-19.9, -39.9, 0.2))
	body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"boundaries":null}`, ver(d))
	expectCode(t, "clear the boundary", f.call(f.global(), f.actor, f.h.Boundary, "PUT", d.ID, "", body), http.StatusConflict, "ZONE_OUTSIDE_AREA")
}

func TestAreaRetireAndDeleteWithZones(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Hold")
	z := f.activate(f.mustZone(a.ID, "Live", square(-29.9, -39.9, 0.2)))
	expectCode(t, "retire with an active zone", f.transition(f.h.Retire, a, "closing"), http.StatusConflict, "AREA_HAS_ACTIVE_ZONES")
	f.ztransition(f.z.DeactivateZone, z, "pause")
	// A deactivated zone no longer holds the area open.
	if r := f.transition(f.h.Retire, f.getArea(a), "closing"); r.Status != http.StatusOK {
		t.Errorf("retire: %d %s %s", r.Status, r.Code, r.Message)
	}
	// A draft area with any zone cannot be deleted.
	d := f.mustCreate(f.countryA, "Draft with zone", "geo-z-dwz", square(-20, -40, 1))
	f.mustZone(d.ID, "Child", square(-19.9, -39.9, 0.2))
	expectCode(t, "delete an area with a zone", f.call(f.global(), f.actor, f.h.Delete, "DELETE", d.ID, "expectedUpdatedAt="+ver(d), ""), http.StatusConflict, "AREA_HAS_ZONES")
}

// ---- history, audit, events ----------------------------------------------------------

func TestEveryZoneWriteRecordsRevisionAuditAndEvent(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Recorded")
	z := f.mustZone(a.ID, "Rec", square(-29.9, -39.9, 0.3))
	z = f.setZoneBoundary(z, square(-29.9, -39.9, 0.25), "").zone(t)
	z = f.setCaps(z, `"orderingEnabled":true`, "").zone(t)
	z = f.zcall(f.global(), f.z.UpdateZone, "PATCH", z.ID, "", fmt.Sprintf(`{"expectedUpdatedAt":%q,"publicName":"Rec Public"}`, zver(z))).zone(t)
	z = f.activate(z)
	z = f.ztransition(f.z.DeactivateZone, z, "pause").zone(t)
	z = f.activate(z)
	if r := f.ztransition(f.z.RetireZone, z, "done"); r.Status != http.StatusOK {
		t.Fatalf("retire: %d", r.Status)
	}
	ctx := context.Background()
	rows, err := f.tx.Query(ctx, `SELECT r."action", l."action", l."metadata"->>'revisionId' = r."id", r."snapshot"->>'publicName'
		FROM "GeographyRevision" r JOIN "AuditLog" l ON l."entityType" = 'OperationalZone' AND l."entityId" = r."entityId" AND l."metadata"->>'revisionId' = r."id"
		WHERE r."entityType" = 'OPERATIONAL_ZONE' AND r."entityId" = $1 ORDER BY r."createdAt"`, z.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var action, audit, pub string
		var linked bool
		if err := rows.Scan(&action, &audit, &linked, &pub); err != nil {
			t.Fatal(err)
		}
		if audit != "operational_zone."+action || !linked {
			t.Errorf("%s: audit %s linked=%v", action, audit, linked)
		}
		got = append(got, action)
	}
	if want := "created boundary_changed capabilities_changed updated activated deactivated activated retired"; strings.Join(got, " ") != want {
		t.Errorf("revisions: %v, want %s", got, want)
	}
	var events []string
	erows, err := f.tx.Query(ctx, `SELECT "payload"->>'action', "payload"->>'areaId' = $2, "payload"->>'countryId' = $3, "payload"->>'actorAdminId' = $4
		FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $5 ORDER BY "createdAt", "payload"->>'action'`, TopicZoneChanged, a.ID, f.countryA, f.actor, z.ID)
	if err != nil {
		t.Fatal(err)
	}
	for erows.Next() {
		var s string
		var okArea, okCountry, okActor bool
		_ = erows.Scan(&s, &okArea, &okCountry, &okActor)
		if !okArea || !okCountry || !okActor {
			t.Errorf("event %s has a wrong payload", s)
		}
		events = append(events, s)
	}
	// §9 lists activated, deactivated, capabilities_changed, boundary_changed, retired; create and rename emit nothing.
	if len(events) != 6 {
		t.Errorf("events: %v (want 6: boundary_changed, capabilities_changed, activated ×2, deactivated, retired)", events)
	}
	h := f.zcall(f.global(), f.z.ZoneHistory, "GET", z.ID, "", "")
	var revs []Revision
	if err := json.Unmarshal(h.Data, &revs); err != nil || len(revs) != 8 || revs[0].Action != "retired" || revs[0].Actor.Name != "Area Tester" {
		t.Errorf("history: %d %s err=%v", len(revs), h.Data, err)
	}
}

func TestZoneAuditFailureRollsBackTheWrite(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Zrollback")
	z := f.mustZone(a.ID, "Rb", square(-29.9, -39.9, 0.3))
	ghost := "00000000-0000-0000-0000-00000000dead"
	body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": zver(z)})
	if r := f.call(iam.GlobalScope, ghost, f.z.ActivateZone, "POST", z.ID, "", string(body)); r.Status < 400 {
		t.Fatalf("activate with an unauditable actor succeeded: %d", r.Status)
	}
	if after := f.getZone(z); after.State != ZoneDraft || zver(after) != zver(z) {
		t.Errorf("the zone changed although its audit row failed: %+v", after)
	}
	if n := f.count(`SELECT count(*) FROM "OutboxMessage" WHERE "key" = $1 AND "payload"->>'action' = 'activated'`, z.ID); n != 0 {
		t.Errorf("%d events kept from the rolled-back write", n)
	}
}

// ---- scope ---------------------------------------------------------------------------------

func TestZoneScopeMatrix(t *testing.T) {
	f := newZoneFixture(t)
	aA := f.authorizedArea("Zone scope A")
	aB := f.authorize(f.mustCreate(f.countryB, "Zone scope B", "geo-z-scope-b", square(-25, -40, 1)))
	zA := f.mustZone(aA.ID, "In A", square(-29.9, -39.9, 0.2))
	zB := f.mustZone(aB.ID, "In B", square(-24.9, -39.9, 0.2))
	aA2 := f.authorize(f.mustCreate(f.countryA, "Zone scope A two", "geo-z-scope-a2", square(-35, -40, 1)))
	zA2 := f.mustZone(aA2.ID, "In A two", square(-34.9, -39.9, 0.2))

	list := func(s iam.Scope) []string {
		r := f.zcall(s, f.z.ListZones, "GET", "", "", "")
		var body struct{ Items []Zone }
		_ = json.Unmarshal(r.Data, &body)
		var ids []string
		for _, z := range body.Items {
			if z.ID == zA.ID || z.ID == zB.ID || z.ID == zA2.ID {
				ids = append(ids, z.ID)
			}
		}
		return ids
	}
	if got := list(iam.GlobalScope); len(got) != 3 {
		t.Errorf("GLOBAL list sees %d of 3", len(got))
	}
	if got := list(iam.CountryScope(f.countryA)); len(got) != 2 {
		t.Errorf("COUNTRY list: %v", got)
	}
	// MARKET (slice 13 decision 5): the zones of its own area only.
	country, market := iam.CountryScope(f.countryA), iam.MarketScope(aA.ID, f.countryA)
	if got := list(market); len(got) != 1 || got[0] != zA.ID {
		t.Errorf("MARKET list: %v", got)
	}
	if r := f.zcall(country, f.z.GetZone, "GET", zA.ID, "", ""); r.Status != http.StatusOK {
		t.Errorf("COUNTRY get own: %d", r.Status)
	}
	for name, hf := range map[string]httpx.HandlerFunc{"get": f.z.GetZone, "history": f.z.ZoneHistory} {
		if r := f.zcall(market, hf, "GET", zA.ID, "", ""); r.Status != http.StatusOK {
			t.Errorf("MARKET %s of its own zone: %d", name, r.Status)
		}
	}
	if r := f.zcall(market, f.z.GetZone, "GET", zA.ID, "", ""); r.Status == http.StatusOK {
		var z Zone
		_ = json.Unmarshal(r.Data, &z)
		if z.Actions == nil || *z.Actions != (ZoneActions{}) {
			t.Errorf("MARKET must be offered no zone action: %+v", z.Actions)
		}
	}
	bodyFor := func(z Zone) string {
		return fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","name":"x","orderingEnabled":true,"boundaries":null}`, zver(z))
	}
	for _, c := range []struct {
		name  string
		scope iam.Scope
		id    string
		body  string
	}{
		{"COUNTRY, another country's zone", country, zB.ID, bodyFor(zB)},
		{"MARKET, another area's zone in its country", market, zA2.ID, bodyFor(zA2)},
		{"MARKET, another country's zone", market, zB.ID, bodyFor(zB)},
		{"unknown id", iam.GlobalScope, "00000000-0000-0000-0000-000000000000", bodyFor(zA)},
	} {
		for name, call := range map[string]func() result{
			"get":          func() result { return f.zcall(c.scope, f.z.GetZone, "GET", c.id, "", "") },
			"history":      func() result { return f.zcall(c.scope, f.z.ZoneHistory, "GET", c.id, "", "") },
			"update":       func() result { return f.zcall(c.scope, f.z.UpdateZone, "PATCH", c.id, "", c.body) },
			"boundary":     func() result { return f.zcall(c.scope, f.z.ZoneBoundary, "PUT", c.id, "", c.body) },
			"capabilities": func() result { return f.zcall(c.scope, f.z.ZoneCapabilities, "PATCH", c.id, "", c.body) },
			"activate":     func() result { return f.zcall(c.scope, f.z.ActivateZone, "POST", c.id, "", c.body) },
			"deactivate":   func() result { return f.zcall(c.scope, f.z.DeactivateZone, "POST", c.id, "", c.body) },
			"retire":       func() result { return f.zcall(c.scope, f.z.RetireZone, "POST", c.id, "", c.body) },
			"delete": func() result {
				return f.zcall(c.scope, f.z.DeleteZone, "DELETE", c.id, "expectedUpdatedAt=2026-01-01T00:00:00.000Z", "")
			},
		} {
			r := call()
			if r.Status != http.StatusNotFound || r.Message != "Operational zone not found" {
				t.Errorf("%s, %s: %d %s %q (want the unknown-id 404)", c.name, name, r.Status, r.Code, r.Message)
			}
		}
	}
	// Creating in an area outside the scope: the area is "not found", the same bytes as an unknown id.
	unknown := f.createZone(iam.GlobalScope, "00000000-0000-0000-0000-000000000000", "X", nil)
	for name, r := range map[string]result{
		"COUNTRY creates in another country's area": f.createZone(country, aB.ID, "X", nil),
		"MARKET creates in its own area":            f.createZone(market, aA.ID, "X", nil),
	} {
		expectCode(t, name, r, http.StatusNotFound, "NOT_FOUND")
		if r.Message != unknown.Message {
			t.Errorf("%s: %q differs from the unknown-area refusal %q", name, r.Message, unknown.Message)
		}
	}
	// MARKET writes nothing on its own zone: the unknown-id 404 on every path.
	own := bodyFor(zA)
	for name, call := range map[string]func() result{
		"update":       func() result { return f.zcall(market, f.z.UpdateZone, "PATCH", zA.ID, "", own) },
		"boundary":     func() result { return f.zcall(market, f.z.ZoneBoundary, "PUT", zA.ID, "", own) },
		"capabilities": func() result { return f.zcall(market, f.z.ZoneCapabilities, "PATCH", zA.ID, "", own) },
		"activate":     func() result { return f.zcall(market, f.z.ActivateZone, "POST", zA.ID, "", own) },
		"deactivate":   func() result { return f.zcall(market, f.z.DeactivateZone, "POST", zA.ID, "", own) },
		"retire":       func() result { return f.zcall(market, f.z.RetireZone, "POST", zA.ID, "", own) },
		"delete": func() result {
			return f.zcall(market, f.z.DeleteZone, "DELETE", zA.ID, "expectedUpdatedAt="+zver(zA), "")
		},
	} {
		if r := call(); r.Status != http.StatusNotFound {
			t.Errorf("MARKET %s of its own zone: %d %s (want 404)", name, r.Status, r.Code)
		}
	}
	if r := f.createZone(country, aA.ID, "Mine", nil); r.Status != http.StatusCreated {
		t.Errorf("COUNTRY creates in its own area: %d %s", r.Status, r.Code)
	}
}

func TestZoneFiltersAndValidation(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Filters")
	z1 := f.mustZone(a.ID, "Alpha", square(-29.9, -39.9, 0.2))
	f.mustZone(a.ID, "Beta", square(-29.6, -39.9, 0.2))
	z1 = f.activate(z1)
	count := func(q string) int {
		r := f.zcall(f.global(), f.z.ListZones, "GET", "", q, "")
		var body struct{ Items []Zone }
		_ = json.Unmarshal(r.Data, &body)
		n := 0
		for _, z := range body.Items {
			if z.MarketplaceAreaID == a.ID {
				n++
			}
		}
		return n
	}
	if n := count("areaId=" + a.ID); n != 2 {
		t.Errorf("by area: %d", n)
	}
	if n := count("areaId=" + a.ID + "&state=active"); n != 1 {
		t.Errorf("active: %d", n)
	}
	if n := count("areaId=" + a.ID + "&state=draft"); n != 1 {
		t.Errorf("draft: %d", n)
	}
	expectCode(t, "bad state", f.zcall(f.global(), f.z.ListZones, "GET", "", "state=paused", ""), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "no name", f.createZone(f.global(), a.ID, "", nil), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "no area", f.zcall(f.global(), f.z.CreateZone, "POST", "", "", `{"name":"x","publicName":"x"}`), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "update without a version", f.zcall(f.global(), f.z.UpdateZone, "PATCH", z1.ID, "", `{"name":"y"}`), http.StatusBadRequest, "VALIDATION_ERROR")
	// An active zone's boundary can change (with a reason) but not vanish.
	expectCode(t, "clear an active zone's boundary", f.setZoneBoundary(z1, "null", "x"), http.StatusBadRequest, "ZONE_BOUNDARY_REQUIRED")
	expectCode(t, "redraw an active zone without a reason", f.setZoneBoundary(z1, square(-29.9, -39.9, 0.1), ""), http.StatusBadRequest, "VALIDATION_ERROR")
	if r := f.setZoneBoundary(z1, square(-29.9, -39.9, 0.1), "tighter"); r.Status != http.StatusOK {
		t.Errorf("redraw with a reason: %d %s %s", r.Status, r.Code, r.Message)
	}
}

// TestZoneGeomIndexIsUsed: the sibling and area-boundary checks can use the
// GiST index (ADR-0004 §7), not only a sequential scan.
func TestZoneGeomIndexIsUsed(t *testing.T) {
	f := newZoneFixture(t)
	a := f.authorizedArea("Index")
	f.mustZone(a.ID, "Probe", square(-29.9, -39.9, 0.1))
	ctx := context.Background()
	if _, err := f.tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := f.tx.Query(ctx, `EXPLAIN SELECT z."id" FROM "OperationalZone" z
		WHERE extensions.ST_Intersects(z."geom", extensions.ST_SetSRID(extensions.ST_GeomFromGeoJSON($1::text), 4326))`, square(-29.9, -39.9, 0.1))
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var l string
		_ = rows.Scan(&l)
		plan.WriteString(l + "\n")
	}
	if !strings.Contains(plan.String(), "OperationalZone_geom_idx") {
		t.Errorf("plan does not use the GiST index:\n%s", plan.String())
	}
}
