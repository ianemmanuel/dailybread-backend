package areas

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Database tests of the geographic restriction routes (slice 7): one
// transaction, always rolled back, shapes in the South Atlantic, and an
// injected clock so every state is judged at an exact instant.

var t0 = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type rfix struct {
	*zfix
	r   *RestrictionHandlers
	now time.Time
}

func newRestrictionFixture(t *testing.T) *rfix {
	f := &rfix{zfix: newZoneFixture(t), now: t0}
	f.r = &RestrictionHandlers{Store: store.NewRestrictions(f.tx), Now: func() time.Time { return f.now }}
	return f
}

func (r result) restriction(t *testing.T) GeographicRestriction {
	t.Helper()
	var g GeographicRestriction
	if err := json.Unmarshal(r.Data, &g); err != nil {
		t.Fatalf("decode restriction: %v (%s)", err, r.Data)
	}
	return g
}

func rver(g GeographicRestriction) string {
	return time.Time(g.UpdatedAt).UTC().Format("2006-01-02T15:04:05.000Z")
}

func at(d time.Duration) string { return t0.Add(d).Format("2006-01-02T15:04:05.000Z") }

func (f *rfix) rcall(scope iam.Scope, hf httpx.HandlerFunc, method, id, query, body string) result {
	f.t.Helper()
	return f.call(scope, f.actor, hf, method, id, query, body)
}

// create posts a restriction: extra overrides the defaults (a security
// restriction blocking ordering, starting now, open-ended).
func (f *rfix) create(scope iam.Scope, target map[string]any, extra map[string]any) result {
	f.t.Helper()
	b := map[string]any{"category": "SECURITY", "reason": "Protest on the main road", "effects": map[string]any{"blocksOrdering": true}}
	maps.Copy(b, target)
	maps.Copy(b, extra)
	body, _ := json.Marshal(b)
	return f.rcall(scope, f.r.CreateRestriction, "POST", "", "", string(body))
}

func (f *rfix) must(target, extra map[string]any) GeographicRestriction {
	f.t.Helper()
	r := f.create(f.global(), target, extra)
	if r.Status != http.StatusCreated {
		f.t.Fatalf("create restriction: %d %s %s", r.Status, r.Code, r.Message)
	}
	return r.restriction(f.t)
}

func (f *rfix) get(g GeographicRestriction) GeographicRestriction {
	f.t.Helper()
	return f.rcall(f.global(), f.r.GetRestriction, "GET", g.ID, "", "").restriction(f.t)
}

func (f *rfix) modify(g GeographicRestriction, fields map[string]any) result {
	f.t.Helper()
	b := map[string]any{"expectedUpdatedAt": rver(g)}
	maps.Copy(b, fields)
	body, _ := json.Marshal(b)
	return f.rcall(f.global(), f.r.ModifyRestriction, "PATCH", g.ID, "", string(body))
}

func (f *rfix) lift(g GeographicRestriction, reason string) result {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": rver(g), "reason": reason})
	return f.rcall(f.global(), f.r.LiftRestriction, "POST", g.ID, "", string(body))
}

func (f *rfix) list(scope iam.Scope, query string) []GeographicRestriction {
	f.t.Helper()
	r := f.rcall(scope, f.r.ListRestrictions, "GET", "", query, "")
	if r.Status != http.StatusOK {
		f.t.Fatalf("list %q: %d %s", query, r.Status, r.Message)
	}
	var out struct{ Items []GeographicRestriction }
	if err := json.Unmarshal(r.Data, &out); err != nil {
		f.t.Fatal(err)
	}
	return out.Items
}

func idSet(l []GeographicRestriction) map[string]bool {
	m := map[string]bool{}
	for _, g := range l {
		m[g.ID] = true
	}
	return m
}

// ---- state at exact instants -----------------------------------------------------

func TestRestrictionStateAtTheExactInstants(t *testing.T) {
	start, end := t0.Add(time.Hour), t0.Add(2*time.Hour)
	lifted := t0.Add(90 * time.Minute)
	for _, c := range []struct {
		name   string
		lifted *time.Time
		ends   *time.Time
		now    time.Time
		want   string
	}{
		{"1 ms before startsAt", nil, &end, start.Add(-time.Millisecond), RestrictionScheduled},
		{"exactly startsAt", nil, &end, start, RestrictionActive},
		{"1 ms after startsAt", nil, &end, start.Add(time.Millisecond), RestrictionActive},
		{"1 ms before endsAt", nil, &end, end.Add(-time.Millisecond), RestrictionActive},
		{"exactly endsAt", nil, &end, end, RestrictionExpired},
		{"long after endsAt", nil, &end, end.Add(24 * time.Hour), RestrictionExpired},
		{"no endsAt, far future", nil, nil, end.Add(1000 * time.Hour), RestrictionActive},
		{"lifted while active", &lifted, &end, lifted.Add(time.Minute), RestrictionLifted},
		{"lifted before startsAt (a cancellation)", &lifted, &end, t0, RestrictionLifted},
		{"lifted, and past endsAt: still lifted", &lifted, &end, end.Add(time.Hour), RestrictionLifted},
	} {
		if got := RestrictionStateAt(c.lifted, start, c.ends, c.now); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestRestrictionStateFilterAgreesWithTheDerivation pins the SQL list filter
// to RestrictionStateAt at every boundary instant: for each clock reading the
// restriction is in exactly the one state filter the Go rule names, and the
// state the API serves is that state.
func TestRestrictionStateFilterAgreesWithTheDerivation(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("State")
	g := f.must(map[string]any{"marketplaceAreaId": a.ID}, map[string]any{"startsAt": at(time.Hour), "endsAt": at(2 * time.Hour)})
	open := f.must(map[string]any{"marketplaceAreaId": a.ID}, nil) // starts now, until lifted
	cancelled := f.must(map[string]any{"marketplaceAreaId": a.ID}, map[string]any{"startsAt": at(time.Hour)})
	if r := f.lift(cancelled, "Not needed after all"); r.Status != http.StatusOK {
		t.Fatalf("lift: %d %s", r.Status, r.Message)
	}
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{0, RestrictionScheduled}, {time.Hour - time.Millisecond, RestrictionScheduled}, {time.Hour, RestrictionActive},
		{2*time.Hour - time.Millisecond, RestrictionActive}, {2 * time.Hour, RestrictionExpired}, {5 * time.Hour, RestrictionExpired},
	} {
		f.now = t0.Add(c.d)
		if got := f.get(g).State; got != c.want {
			t.Errorf("+%s: served %s, want %s", c.d, got, c.want)
		}
		for _, s := range []string{"scheduled", "active", "expired", "lifted"} {
			in := idSet(f.list(f.global(), "state="+s))[g.ID]
			if in != (strings.ToUpper(s) == c.want) {
				t.Errorf("+%s: state=%s lists it: %v (state is %s)", c.d, s, in, c.want)
			}
		}
		if f.get(open).State != RestrictionActive || !idSet(f.list(f.global(), "state=active"))[open.ID] {
			t.Errorf("+%s: an open-ended restriction is always active", c.d)
		}
		if f.get(cancelled).State != RestrictionLifted || !idSet(f.list(f.global(), "state=lifted"))[cancelled.ID] {
			t.Errorf("+%s: a cancelled restriction is lifted", c.d)
		}
		// The dev database may hold other rows: judge only the three this test made.
		all := idSet(f.list(f.global(), ""))
		if !all[g.ID] || !all[open.ID] || !all[cancelled.ID] {
			t.Errorf("+%s: the unfiltered list is missing one of this test's restrictions", c.d)
		}
	}
	if r := f.rcall(f.global(), f.r.ListRestrictions, "GET", "", "state=bogus", ""); r.Status != http.StatusBadRequest {
		t.Errorf("bad state filter: %d", r.Status)
	}
}

// ---- targets, effects, window --------------------------------------------------

func TestRestrictionHasExactlyOneTarget(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Targets")
	z := f.activate(f.mustZone(a.ID, "TZ", square(-29.9, -39.9, 0.3)))
	own := json.RawMessage(square(-20, -30, 0.5))
	for _, c := range []struct {
		name   string
		target map[string]any
	}{
		{"none", map[string]any{}},
		{"boundary + area", map[string]any{"boundaries": own, "countryId": f.countryA, "marketplaceAreaId": a.ID}},
		{"area + zone", map[string]any{"marketplaceAreaId": a.ID, "operationalZoneId": z.ID}},
		{"all three", map[string]any{"boundaries": own, "countryId": f.countryA, "marketplaceAreaId": a.ID, "operationalZoneId": z.ID}},
	} {
		expectCode(t, c.name, f.create(f.global(), c.target, nil), http.StatusBadRequest, "VALIDATION_ERROR")
	}
	expectCode(t, "boundary without country", f.create(f.global(), map[string]any{"boundaries": own}, nil), http.StatusBadRequest, "VALIDATION_ERROR")

	b := f.must(map[string]any{"boundaries": own, "countryId": f.countryB}, nil)
	if b.TargetKind != TargetBoundary || b.CountryID != f.countryB || b.MarketplaceArea != nil || b.OperationalZone != nil || string(b.Geometry) == "null" {
		t.Errorf("own boundary: %+v", b)
	}
	ar := f.must(map[string]any{"marketplaceAreaId": a.ID}, nil)
	if ar.TargetKind != TargetArea || ar.CountryID != f.countryA || ar.MarketplaceArea == nil || string(ar.Boundaries) != "null" ||
		string(ar.Geometry) == "null" || ar.MarketplaceArea.State != StateAuthorized {
		t.Errorf("area target (its geometry is read, not copied): %+v", ar)
	}
	zr := f.must(map[string]any{"operationalZoneId": z.ID}, nil)
	if zr.TargetKind != TargetZone || zr.CountryID != f.countryA || zr.OperationalZone == nil || zr.OperationalZone.MarketplaceAreaID != a.ID ||
		zr.OperationalZone.State != ZoneActive || string(zr.Boundaries) != "null" {
		t.Errorf("zone target: %+v", zr)
	}
	if n := f.count(`SELECT count(*) FROM "GeographicRestriction" WHERE "id" = ANY($1) AND "boundaries" IS NOT NULL`, []string{ar.ID, zr.ID}); n != 0 {
		t.Errorf("%d area/zone restrictions stored a copy of the geometry", n)
	}
	expectCode(t, "country mismatch", f.create(f.global(), map[string]any{"marketplaceAreaId": a.ID, "countryId": f.countryB}, nil), http.StatusBadRequest, "VALIDATION_ERROR")

	// A draft area may be restricted before launch (L14); a change to a
	// target's geometry shows in what the restriction covers.
	draft := f.mustCreate(f.countryA, "Draft target", "geo-r-draft", "")
	if r := f.create(f.global(), map[string]any{"marketplaceAreaId": draft.ID}, nil); r.Status != http.StatusCreated {
		t.Errorf("restricting a draft area: %d %s", r.Status, r.Message)
	}
	before := string(ar.Geometry)
	if r := f.setBoundary(f.global(), f.getArea(a), square(-30, -40, 1.5)); r.Status != http.StatusOK {
		t.Fatalf("area boundary change: %d %s", r.Status, r.Message)
	}
	if after := string(f.get(ar).Geometry); after == before {
		t.Error("a restriction on an area still shows the old shape after the area changed")
	}
	expectCode(t, "unknown area", f.create(f.global(), map[string]any{"marketplaceAreaId": "nope"}, nil), http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "unknown zone", f.create(f.global(), map[string]any{"operationalZoneId": "nope"}, nil), http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "unknown country", f.create(f.global(), map[string]any{"boundaries": own, "countryId": "nope"}, nil), http.StatusNotFound, "NOT_FOUND")
	expectCode(t, "open ring", f.create(f.global(), map[string]any{"countryId": f.countryA,
		"boundaries": json.RawMessage(`{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,1]]]}`)}, nil), http.StatusBadRequest, "INVALID_GEOMETRY")
	expectCode(t, "self-intersecting", f.create(f.global(), map[string]any{"countryId": f.countryA,
		"boundaries": json.RawMessage(`{"type":"Polygon","coordinates":[[[0,0],[2,2],[2,0],[0,2],[0,0]]]}`)}, nil), http.StatusBadRequest, "INVALID_GEOMETRY")
	// Restrictions overlap freely: several combine by union (§5).
	f.must(map[string]any{"boundaries": own, "countryId": f.countryB}, nil)
}

func TestRestrictionNeedsAtLeastOneEffect(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Effects")
	tgt := map[string]any{"marketplaceAreaId": a.ID}
	expectCode(t, "no effects", f.create(f.global(), tgt, map[string]any{"effects": map[string]any{}}), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "all false", f.create(f.global(), tgt, map[string]any{"effects": map[string]any{"blocksOrdering": false, "blocksPickup": false}}), http.StatusBadRequest, "VALIDATION_ERROR")
	for _, k := range []string{"blocksRegistration", "blocksOrdering", "blocksPlatformDelivery", "blocksMerchantDelivery", "blocksPickup"} {
		g := f.must(tgt, map[string]any{"effects": map[string]any{k: true}})
		n := 0
		for name, on := range effectsMap(g.Effects) {
			if on {
				n++
				if name != k {
					t.Errorf("%s: %s is also set", k, name)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d effects set, want exactly 1", k, n)
		}
	}
	g := f.must(tgt, map[string]any{"effects": map[string]any{"blocksPlatformDelivery": true, "blocksMerchantDelivery": true}})
	if !g.Effects.BlocksPlatformDelivery || !g.Effects.BlocksMerchantDelivery || g.Effects.BlocksOrdering {
		t.Errorf("all delivery: %+v", g.Effects)
	}
	one := f.must(tgt, nil)
	expectCode(t, "remove last effect", f.modify(one, map[string]any{"effects": map[string]any{"blocksOrdering": false}}), http.StatusBadRequest, "VALIDATION_ERROR")

	// The database refuses the same shapes (CHECKs, direct SQL).
	for name, sql := range map[string]string{
		"effect":     `INSERT INTO "GeographicRestriction" ("countryId","marketplaceAreaId","category","reason","startsAt") VALUES ($1,$2,'OTHER','x',now())`,
		"one_target": `INSERT INTO "GeographicRestriction" ("countryId","category","reason","blocksPickup","startsAt") VALUES ($1,'OTHER','x',true,now())`,
		"window":     `INSERT INTO "GeographicRestriction" ("countryId","marketplaceAreaId","category","reason","blocksPickup","startsAt","endsAt") VALUES ($1,$2,'OTHER','x',true,now(),now())`,
		"category":   `INSERT INTO "GeographicRestriction" ("countryId","marketplaceAreaId","category","reason","blocksPickup","startsAt") VALUES ($1,$2,'BOGUS','x',true,now())`,
		"lift":       `INSERT INTO "GeographicRestriction" ("countryId","marketplaceAreaId","category","reason","blocksPickup","startsAt","liftedAt") VALUES ($1,$2,'OTHER','x',true,now(),now())`,
	} {
		sp := "sp_" + name
		if _, err := f.tx.Exec(context.Background(), "SAVEPOINT "+sp); err != nil {
			t.Fatal(err)
		}
		args := []any{f.countryA, a.ID}
		if name == "one_target" {
			args = args[:1]
		}
		_, err := f.tx.Exec(context.Background(), sql, args...)
		if err == nil || !strings.Contains(err.Error(), "GeographicRestriction_"+name+"_check") {
			t.Errorf("DB CHECK %s: %v", name, err)
		}
		if _, err := f.tx.Exec(context.Background(), "ROLLBACK TO SAVEPOINT "+sp); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRestrictionCreateValidatesTextAndWindow(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Window")
	tgt := map[string]any{"marketplaceAreaId": a.ID}
	for name, extra := range map[string]map[string]any{
		"unknown category":   {"category": "WEATHER"},
		"no reason":          {"reason": "  "},
		"long reason":        {"reason": strings.Repeat("x", 501)},
		"starts in the past": {"startsAt": at(-time.Hour)},
		"ends before start":  {"startsAt": at(time.Hour), "endsAt": at(30 * time.Minute)},
		"ends at start":      {"startsAt": at(time.Hour), "endsAt": at(time.Hour)},
		"ends in the past":   {"endsAt": at(-time.Second)},
		"ends now":           {"endsAt": at(0)},
	} {
		if r := f.create(f.global(), tgt, extra); r.Status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.Status, r.Code)
		}
	}
	imm := f.must(tgt, nil)
	if time.Time(imm.StartsAt) != t0 || imm.EndsAt != nil || imm.State != RestrictionActive {
		t.Errorf("immediate: %+v", imm)
	}
	sch := f.must(tgt, map[string]any{"category": "regulatory", "startsAt": at(time.Hour), "endsAt": at(3 * time.Hour)})
	if sch.State != RestrictionScheduled || sch.Category != "REGULATORY" || time.Time(*sch.EndsAt) != t0.Add(3*time.Hour) {
		t.Errorf("scheduled: %+v", sch)
	}
	if r := f.create(f.global(), tgt, map[string]any{"startsAt": at(-5 * time.Second)}); r.Status != http.StatusCreated {
		t.Errorf("start 5 s ago: %d %s", r.Status, r.Message)
	}
	for _, c := range RestrictionCategories {
		if r := f.create(f.global(), tgt, map[string]any{"category": c}); r.Status != http.StatusCreated {
			t.Errorf("category %s: %d %s", c, r.Status, r.Message)
		}
	}
}

func TestRetiredTargetCannotBeRestricted(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Retired")
	z := f.mustZone(a.ID, "RZ", square(-29.9, -39.9, 0.3))
	if r := f.ztransition(f.z.RetireZone, z, "gone"); r.Status != http.StatusOK {
		t.Fatalf("retire zone: %d %s", r.Status, r.Message)
	}
	expectCode(t, "retired zone", f.create(f.global(), map[string]any{"operationalZoneId": z.ID}, nil), http.StatusConflict, "RESTRICTION_TARGET_RETIRED")
	// A restriction made earlier survives the retirement and stays readable.
	a2 := f.authorize(f.mustCreate(f.countryA, "Retired 2", "geo-r-retired-2", square(-20, -40, 1)))
	g := f.must(map[string]any{"marketplaceAreaId": a2.ID}, nil)
	if r := f.transition(f.h.Retire, a2, "closing"); r.Status != http.StatusOK {
		t.Fatalf("retire area: %d %s", r.Status, r.Message)
	}
	if got := f.get(g); got.MarketplaceArea == nil || got.MarketplaceArea.State != StateRetired || got.State != RestrictionActive {
		t.Errorf("after the area retired: %+v", got)
	}
	expectCode(t, "retired area", f.create(f.global(), map[string]any{"marketplaceAreaId": a2.ID}, nil), http.StatusConflict, "RESTRICTION_TARGET_RETIRED")
}

// ---- modify and lift -------------------------------------------------------------

// A refusal names the field the client sent: the modify note is changeReason,
// and the restriction's own reason stays "reason" everywhere else.
func TestRestrictionReasonFieldNames(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("FieldNames")
	act := f.must(map[string]any{"marketplaceAreaId": a.ID}, nil)

	only := func(label string, r result, want string) {
		t.Helper()
		expectCode(t, label, r, http.StatusBadRequest, "VALIDATION_ERROR")
		if got := r.fieldNames(); len(got) != 1 || got[0] != want {
			t.Errorf("%s: names fields %v, want only %q", label, got, want)
		}
	}
	only("active, no change note", f.modify(act, map[string]any{"category": "OTHER"}), "changeReason")
	only("active, blank change note", f.modify(act, map[string]any{"changeReason": "  "}), "changeReason")
	only("change note too long", f.modify(act, map[string]any{"changeReason": strings.Repeat("x", maxReason+1)}), "changeReason")
	// Its own reason is still "reason", also in the same request as a valid note.
	only("blank restriction reason", f.modify(act, map[string]any{"reason": " ", "changeReason": "note"}), "reason")
	only("lift without a reason", f.lift(act, ""), "reason")
}

func TestModifyRules(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Modify")
	tgt := map[string]any{"marketplaceAreaId": a.ID}

	// Scheduled: everything but the target may change, the start included.
	s := f.must(tgt, map[string]any{"startsAt": at(time.Hour), "endsAt": at(2 * time.Hour)})
	f.now = t0.Add(time.Second) // updatedAt is the clock: keep versions distinct
	r := f.modify(s, map[string]any{"category": "INFRASTRUCTURE", "reason": "Bridge closed", "startsAt": at(90 * time.Minute),
		"endsAt": at(4 * time.Hour), "effects": map[string]any{"blocksPickup": true, "blocksOrdering": false}})
	if r.Status != http.StatusOK {
		t.Fatalf("modify scheduled: %d %s %s", r.Status, r.Code, r.Message)
	}
	m := r.restriction(t)
	if m.Category != "INFRASTRUCTURE" || m.Reason != "Bridge closed" || time.Time(m.StartsAt) != t0.Add(90*time.Minute) ||
		time.Time(*m.EndsAt) != t0.Add(4*time.Hour) || !m.Effects.BlocksPickup || m.Effects.BlocksOrdering || m.State != RestrictionScheduled {
		t.Errorf("modified: %+v", m)
	}
	if time.Time(m.UpdatedAt).Equal(time.Time(s.UpdatedAt)) {
		t.Error("updatedAt did not move")
	}
	f.now = t0.Add(2 * time.Second)
	if r := f.modify(m, map[string]any{"endsAt": nil}); r.Status != http.StatusOK || r.restriction(t).EndsAt != nil {
		t.Errorf("clear endsAt: %d %s", r.Status, r.Message)
	}
	m = f.get(m)
	expectCode(t, "end before start", f.modify(m, map[string]any{"endsAt": at(time.Hour)}), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "start in the past", f.modify(m, map[string]any{"startsAt": at(-time.Hour)}), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "start removed", f.modify(m, map[string]any{"startsAt": nil}), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "stale version", f.modify(s, map[string]any{"category": "OTHER"}), http.StatusConflict, "CONCURRENT_MODIFICATION")
	expectCode(t, "boundary on an area target", f.modify(m, map[string]any{"boundaries": json.RawMessage(square(-20, -30, 1))}), http.StatusBadRequest, "VALIDATION_ERROR")

	// Active: the start is fixed, a note is required, end and effects may change.
	act := f.must(tgt, nil)
	expectCode(t, "active, no change note", f.modify(act, map[string]any{"category": "OTHER"}), http.StatusBadRequest, "VALIDATION_ERROR")
	f.now = t0.Add(time.Minute)
	expectCode(t, "active, new start", f.modify(act, map[string]any{"changeReason": "x", "startsAt": at(2 * time.Minute)}), http.StatusConflict, "RESTRICTION_STARTED")
	r = f.modify(act, map[string]any{"changeReason": "Now ends tonight", "endsAt": at(10 * time.Hour), "effects": map[string]any{"blocksMerchantDelivery": true}})
	if r.Status != http.StatusOK || r.restriction(t).EndsAt == nil || !r.restriction(t).Effects.BlocksMerchantDelivery || !r.restriction(t).Effects.BlocksOrdering {
		t.Errorf("modify active: %d %s %s", r.Status, r.Code, r.Message)
	}
	f.now = t0.Add(2 * time.Minute)
	act = f.get(act)
	if r := f.modify(act, map[string]any{"changeReason": "same start", "startsAt": time.Time(act.StartsAt).Format("2006-01-02T15:04:05.000Z")}); r.Status != http.StatusOK {
		t.Errorf("unchanged start on an active restriction: %d %s", r.Status, r.Message)
	}
	// A scheduled one that has since started can no longer move its start.
	late := f.must(tgt, map[string]any{"startsAt": at(time.Hour + 5*time.Minute)})
	f.now = t0.Add(2 * time.Hour)
	expectCode(t, "start moved after it began", f.modify(late, map[string]any{"changeReason": "x", "startsAt": at(3 * time.Hour)}), http.StatusConflict, "RESTRICTION_STARTED")

	// Own boundary: may be redrawn (validated by PostGIS), never removed.
	f.now = t0
	b := f.must(map[string]any{"boundaries": json.RawMessage(square(-20, -30, 0.5)), "countryId": f.countryA}, nil)
	before := string(b.Boundaries)
	f.now = t0.Add(time.Second)
	r = f.modify(b, map[string]any{"changeReason": "Wider cordon", "boundaries": json.RawMessage(square(-20, -30, 0.8))})
	if r.Status != http.StatusOK || string(r.restriction(t).Boundaries) == before {
		t.Errorf("redraw: %d %s", r.Status, r.Message)
	}
	b = f.get(b)
	expectCode(t, "remove boundary", f.modify(b, map[string]any{"changeReason": "x", "boundaries": nil}), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "invalid redraw", f.modify(b, map[string]any{"changeReason": "x",
		"boundaries": json.RawMessage(`{"type":"Polygon","coordinates":[[[0,0],[2,2],[2,0],[0,2],[0,0]]]}`)}), http.StatusBadRequest, "INVALID_GEOMETRY")
}

func TestExpiredAndLiftedAreImmutable(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Immutable")
	tgt := map[string]any{"marketplaceAreaId": a.ID}

	exp := f.must(tgt, map[string]any{"endsAt": at(time.Hour)})
	f.now = t0.Add(time.Hour - time.Millisecond)
	if r := f.modify(exp, map[string]any{"changeReason": "last moment", "category": "OTHER"}); r.Status != http.StatusOK {
		t.Errorf("1 ms before endsAt: %d %s", r.Status, r.Message)
	}
	exp = f.get(exp)
	f.now = t0.Add(time.Hour) // the exact endsAt instant: already expired
	expectCode(t, "modify at endsAt", f.modify(exp, map[string]any{"changeReason": "x", "category": "SECURITY"}), http.StatusConflict, "RESTRICTION_EXPIRED")
	expectCode(t, "lift at endsAt", f.lift(exp, "too late"), http.StatusConflict, "RESTRICTION_EXPIRED")
	if f.get(exp).State != RestrictionExpired {
		t.Error("not expired at endsAt")
	}
	if n := f.count(`SELECT count(*) FROM "GeographicRestriction" WHERE "id" = $1 AND "liftedAt" IS NULL AND "category" = 'OTHER'`, exp.ID); n != 1 {
		t.Error("an expired restriction changed")
	}

	f.now = t0.Add(2 * time.Hour)
	l := f.must(tgt, nil)
	f.now = t0.Add(2*time.Hour + time.Second)
	lr := f.lift(l, "Resolved")
	if lr.Status != http.StatusOK {
		t.Fatalf("lift: %d %s", lr.Status, lr.Message)
	}
	lifted := lr.restriction(t)
	if lifted.State != RestrictionLifted || lifted.LiftedAt == nil || lifted.LiftReason == nil || *lifted.LiftReason != "Resolved" || lifted.LiftedByID == nil || *lifted.LiftedByID != f.actor {
		t.Errorf("lifted: %+v", lifted)
	}
	expectCode(t, "modify lifted", f.modify(lifted, map[string]any{"changeReason": "x", "category": "OTHER"}), http.StatusConflict, "RESTRICTION_LIFTED")
	expectCode(t, "lift twice", f.lift(lifted, "again"), http.StatusConflict, "RESTRICTION_LIFTED")
	f.now = t0.Add(500 * time.Hour)
	expectCode(t, "modify lifted later", f.modify(lifted, map[string]any{"changeReason": "x"}), http.StatusConflict, "RESTRICTION_LIFTED")
	if f.get(lifted).State != RestrictionLifted {
		t.Error("lifted restriction changed state")
	}
}

func TestLiftRules(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Lift")
	tgt := map[string]any{"marketplaceAreaId": a.ID}
	g := f.must(tgt, nil)
	expectCode(t, "no reason", f.lift(g, " "), http.StatusBadRequest, "VALIDATION_ERROR")
	expectCode(t, "no version", f.rcall(f.global(), f.r.LiftRestriction, "POST", g.ID, "", `{"reason":"x"}`), http.StatusBadRequest, "VALIDATION_ERROR")
	f.now = t0.Add(time.Second)
	if r := f.lift(g, "Roads reopened"); r.Status != http.StatusOK {
		t.Fatalf("lift active: %d %s", r.Status, r.Message)
	}
	// A lift before startsAt is a cancellation: lifted, and never active.
	sch := f.must(tgt, map[string]any{"startsAt": at(time.Hour)})
	f.now = t0.Add(2 * time.Second)
	if r := f.lift(sch, "Called off"); r.Status != http.StatusOK || r.restriction(t).State != RestrictionLifted {
		t.Errorf("cancel: %d %s", r.Status, r.Message)
	}
	f.now = t0.Add(3 * time.Hour)
	if f.get(sch).State != RestrictionLifted {
		t.Error("a cancelled restriction became active at its start")
	}
	expectCode(t, "lift again", f.lift(g, "x"), http.StatusConflict, "RESTRICTION_LIFTED")
	f.now = t0.Add(4 * time.Hour)
	g2 := f.must(tgt, nil)
	f.now = t0.Add(4*time.Hour + time.Second)
	f.modify(g2, map[string]any{"changeReason": "x", "category": "OTHER"})
	expectCode(t, "lift on a stale version", f.lift(g2, "x"), http.StatusConflict, "CONCURRENT_MODIFICATION")
}

// ---- history, audit, events ------------------------------------------------------

func TestRestrictionWritesLeaveRevisionAuditAndEvent(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("History")
	g := f.must(map[string]any{"marketplaceAreaId": a.ID}, nil)
	f.now = t0.Add(time.Minute)
	g = f.modify(g, map[string]any{"changeReason": "Widened", "effects": map[string]any{"blocksPickup": true}}).restriction(t)
	f.now = t0.Add(2 * time.Minute)
	if r := f.lift(g, "Over"); r.Status != http.StatusOK {
		t.Fatalf("lift: %d", r.Status)
	}
	// Refused writes leave nothing behind.
	f.modify(g, map[string]any{"category": "OTHER"})
	f.lift(g, "again")

	h := f.rcall(f.global(), f.r.RestrictionHistory, "GET", g.ID, "", "")
	var hist []Revision
	if err := json.Unmarshal(h.Data, &hist); err != nil || len(hist) != 3 {
		t.Fatalf("history: %v %s", err, h.Data)
	}
	if hist[0].Action != "lifted" || hist[1].Action != "modified" || hist[2].Action != "created" ||
		hist[2].Actor.ID != f.actor || hist[0].Reason == nil || *hist[0].Reason != "Over" {
		t.Errorf("history: %+v", hist)
	}
	var snap struct {
		Category     string
		LiftedAt     *string
		BlocksPickup bool
	}
	if err := json.Unmarshal(hist[0].Snapshot, &snap); err != nil || snap.LiftedAt == nil || !snap.BlocksPickup || snap.Category != "SECURITY" {
		t.Errorf("the revision snapshot is the whole row after the change: %v %s", err, hist[0].Snapshot)
	}
	if strings.Contains(string(hist[0].Snapshot), `"geom"`) {
		t.Error("the snapshot holds the generated geometry")
	}
	for _, action := range []string{"restriction.created", "restriction.modified", "restriction.lifted"} {
		if n := f.count(`SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'GeographicRestriction' AND "entityId" = $1 AND "action" = $2 AND "adminUserId" = $3`, g.ID, action, f.actor); n != 1 {
			t.Errorf("%s: %d audit rows, want 1", action, n)
		}
	}
	rows, err := f.tx.Query(context.Background(), `SELECT "payload"->>'action' FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $2 ORDER BY "createdAt", "id"`, TopicRestrictionChanged, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		actions = append(actions, s)
	}
	rows.Close()
	if len(actions) != 3 {
		t.Fatalf("%d events %v, want 3", len(actions), actions)
	}
	var payload string
	if err := f.tx.QueryRow(context.Background(), `SELECT "payload"::text FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $2 LIMIT 1`, TopicRestrictionChanged, g.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"Protest", "SECURITY", "coordinates"} {
		if strings.Contains(payload, leak) {
			t.Errorf("the event copies data (%s): %s", leak, payload)
		}
	}
}

// ---- scope -----------------------------------------------------------------------

func TestRestrictionScopeIs404(t *testing.T) {
	f := newRestrictionFixture(t)
	aA := f.authorizedArea("Scope A")
	zA := f.activate(f.mustZone(aA.ID, "scope-z", square(-29.9, -39.9, 0.3)))
	gA := f.must(map[string]any{"marketplaceAreaId": aA.ID}, nil)
	gB := f.must(map[string]any{"boundaries": json.RawMessage(square(-20, -30, 0.5)), "countryId": f.countryB}, nil)

	countryA, countryB := iam.CountryScope(f.countryA), iam.CountryScope(f.countryB)
	got := idSet(f.list(countryA, ""))
	if !got[gA.ID] || got[gB.ID] {
		t.Errorf("country A scope lists %v", got)
	}
	for name, hf := range map[string]httpx.HandlerFunc{"get": f.r.GetRestriction, "history": f.r.RestrictionHistory} {
		if r := f.rcall(countryA, hf, "GET", gB.ID, "", ""); r.Status != http.StatusNotFound || r.Code != "NOT_FOUND" {
			t.Errorf("%s of another country: %d %s", name, r.Status, r.Code)
		}
	}
	body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","changeReason":"x","category":"OTHER"}`, rver(gB))
	for name, hf := range map[string]httpx.HandlerFunc{"modify": f.r.ModifyRestriction, "lift": f.r.LiftRestriction} {
		if r := f.rcall(countryA, hf, "POST", gB.ID, "", body); r.Status != http.StatusNotFound || r.Code != "NOT_FOUND" {
			t.Errorf("%s of another country: %d %s", name, r.Status, r.Code)
		}
	}
	// A refusal never reveals another country's area, zone or country.
	bArea := f.mustCreate(f.countryB, "Scope B", "geo-r-scope-b", square(-10, -40, 1))
	for name, tgt := range map[string]map[string]any{
		"other country's area":      {"marketplaceAreaId": bArea.ID},
		"unknown area":              {"marketplaceAreaId": "nope"},
		"other country (own shape)": {"countryId": f.countryB, "boundaries": json.RawMessage(square(-5, -5, 1))},
		"unknown country":           {"countryId": "nope", "boundaries": json.RawMessage(square(-5, -5, 1))},
	} {
		if r := f.create(countryA, tgt, nil); r.Status != http.StatusNotFound || r.Code != "NOT_FOUND" {
			t.Errorf("%s: %d %s", name, r.Status, r.Code)
		}
	}
	expectCode(t, "zone of another country", f.create(countryB, map[string]any{"operationalZoneId": zA.ID}, nil), http.StatusNotFound, "NOT_FOUND")
	if r := f.create(countryA, map[string]any{"operationalZoneId": zA.ID}, nil); r.Status != http.StatusCreated {
		t.Errorf("zone in scope: %d %s", r.Status, r.Message)
	}
	// A MARKET scope (slice 13 decision 5) reads the restrictions on its own
	// area and that area's zones; never an own-boundary restriction of its
	// country, nor another area's; and writes none.
	gZ := f.must(map[string]any{"operationalZoneId": zA.ID}, nil)
	gOwnA := f.must(map[string]any{"boundaries": json.RawMessage(square(-15, -30, 0.5)), "countryId": f.countryA}, nil)
	aA2 := f.mustCreate(f.countryA, "Scope A two", "geo-r-scope-a2", square(-35, -40, 1))
	gA2 := f.must(map[string]any{"marketplaceAreaId": aA2.ID}, nil)
	market := iam.MarketScope(aA.ID, f.countryA)
	got = idSet(f.list(market, ""))
	if !got[gA.ID] || !got[gZ.ID] || got[gOwnA.ID] || got[gA2.ID] || got[gB.ID] {
		t.Errorf("market scope lists %v", got)
	}
	for name, hf := range map[string]httpx.HandlerFunc{"get": f.r.GetRestriction, "history": f.r.RestrictionHistory} {
		for _, id := range []string{gA.ID, gZ.ID} {
			if r := f.rcall(market, hf, "GET", id, "", ""); r.Status != http.StatusOK {
				t.Errorf("market %s own %s: %d", name, id, r.Status)
			}
		}
		for _, id := range []string{gOwnA.ID, gA2.ID, gB.ID} {
			expectCode(t, "market "+name+" out of its area", f.rcall(market, hf, "GET", id, "", ""), http.StatusNotFound, "NOT_FOUND")
		}
	}
	ownBody := fmt.Sprintf(`{"expectedUpdatedAt":%q,"reason":"x","changeReason":"x","category":"OTHER"}`, rver(gA))
	for name, hf := range map[string]httpx.HandlerFunc{"modify": f.r.ModifyRestriction, "lift": f.r.LiftRestriction} {
		expectCode(t, "market "+name+" own", f.rcall(market, hf, "POST", gA.ID, "", ownBody), http.StatusNotFound, "NOT_FOUND")
	}
	expectCode(t, "market create", f.create(market, map[string]any{"marketplaceAreaId": aA.ID}, nil), http.StatusNotFound, "NOT_FOUND")
	if l := f.list(countryA, "countryId="+f.countryB); len(l) != 0 {
		t.Errorf("country filter crossed the scope: %d", len(l))
	}
}

func TestRestrictionListFilters(t *testing.T) {
	f := newRestrictionFixture(t)
	a1, a2 := f.authorizedArea("Filter 1"), f.mustCreate(f.countryB, "Filter 2", "geo-r-filter-2", square(-10, -40, 1))
	z := f.activate(f.mustZone(a1.ID, "fz", square(-29.9, -39.9, 0.3)))
	gArea := f.must(map[string]any{"marketplaceAreaId": a1.ID}, nil)
	gZone := f.must(map[string]any{"operationalZoneId": z.ID}, nil)
	gOwn := f.must(map[string]any{"countryId": f.countryB, "boundaries": json.RawMessage(square(-5, -5, 1))}, nil)
	gA2 := f.must(map[string]any{"marketplaceAreaId": a2.ID}, nil)
	for query, want := range map[string][]string{
		"targetKind=boundary":         {gOwn.ID},
		"targetKind=marketplace_area": {gArea.ID, gA2.ID},
		"targetKind=operational_zone": {gZone.ID},
		"areaId=" + a1.ID:             {gArea.ID, gZone.ID}, // the area itself and its zones
		"zoneId=" + z.ID:              {gZone.ID},
		"countryId=" + f.countryB:     {gOwn.ID, gA2.ID},
		"countryId=" + f.countryA:     {gArea.ID, gZone.ID},
	} {
		// Judge only the four rows this test made (the dev database may hold others):
		// each is listed exactly when the filter should list it.
		got := idSet(f.list(f.global(), query))
		wantSet := map[string]bool{}
		for _, id := range want {
			wantSet[id] = true
		}
		for _, id := range []string{gArea.ID, gZone.ID, gOwn.ID, gA2.ID} {
			if got[id] != wantSet[id] {
				t.Errorf("%s: lists %s = %v, want %v", query, id, got[id], wantSet[id])
			}
		}
	}
	if r := f.rcall(f.global(), f.r.ListRestrictions, "GET", "", "targetKind=sphere", ""); r.Status != http.StatusBadRequest {
		t.Errorf("bad target kind: %d", r.Status)
	}
}

func TestZoneAndAreaWithRestrictionsCannotBeDeleted(t *testing.T) {
	f := newRestrictionFixture(t)
	a := f.authorizedArea("Keep")
	z := f.mustZone(a.ID, "keep-z", square(-29.9, -39.9, 0.3))
	f.must(map[string]any{"operationalZoneId": z.ID}, nil)
	expectCode(t, "delete zone", f.zcall(f.global(), f.z.DeleteZone, "DELETE", z.ID, "expectedUpdatedAt="+zver(z), ""), http.StatusConflict, "ZONE_HAS_RESTRICTIONS")
	d := f.mustCreate(f.countryA, "Keep draft", "geo-r-keep-draft", square(-20, -40, 1))
	f.must(map[string]any{"marketplaceAreaId": d.ID}, nil)
	expectCode(t, "delete area", f.call(f.global(), f.actor, f.h.Delete, "DELETE", d.ID, "expectedUpdatedAt="+ver(d), ""), http.StatusConflict, "AREA_HAS_RESTRICTIONS")
}

func TestRestrictionActionsTable(t *testing.T) {
	for _, c := range []struct {
		state string
		write bool
		want  RestrictionActions
	}{
		{RestrictionScheduled, true, RestrictionActions{Modify: true, ModifyStart: true, Lift: true}},
		{RestrictionActive, true, RestrictionActions{Modify: true, Lift: true}},
		{RestrictionExpired, true, RestrictionActions{}},
		{RestrictionLifted, true, RestrictionActions{}},
		{RestrictionScheduled, false, RestrictionActions{}},
		{RestrictionActive, false, RestrictionActions{}},
	} {
		if got := RestrictionActionsFor(c.state, c.write); got != c.want {
			t.Errorf("%s write=%v: %+v, want %+v", c.state, c.write, got, c.want)
		}
	}
}
