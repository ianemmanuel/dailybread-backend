package areas

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

type raceDB struct {
	pool                       *pgxpool.Pool
	actor, country, area, zone string
}

func newRaceDB(t *testing.T, tag string) raceDB {
	t.Helper()
	pool := throwawayDB(t)
	ctx := context.Background()
	d := raceDB{pool: pool}
	if err := pool.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ($1, 'Race', 'Tester') RETURNING "id"`, tag+"@geo.test").Scan(&d.actor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
		VALUES ($1, 'QX', 'KES', '+999', $2, 'INACTIVE') RETURNING "id"`, tag, tag).Scan(&d.country); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt")
		VALUES ($1, $2, $2, $2, 'Africa/Nairobi', $3::jsonb, CURRENT_TIMESTAMP) RETURNING "id"`, d.country, tag+" area", square(-30, -40, 1)).Scan(&d.area); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "OperationalZone" ("marketplaceAreaId", "name", "publicName", "boundaries", "activatedAt")
		VALUES ($1, $2, $2, $3::jsonb, CURRENT_TIMESTAMP) RETURNING "id"`, d.area, tag+" zone", square(-29.9, -39.9, 0.3)).Scan(&d.zone); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d raceDB) handlers(t *testing.T, h *RestrictionHandlers) *rfix {
	return &rfix{zfix: &zfix{fixture: &fixture{t: t, actor: d.actor}}, r: h}
}

// TestConcurrentModifyAndLiftExactlyOneWins: a modify and a lift of the same
// restriction, both having read the same version, race (each pausing after
// the row lock and its state check, the window a check-then-write would race
// through). Exactly one commits; the other is refused as stale or lifted,
// and the row, its history and its events show only the winner.
func TestConcurrentModifyAndLiftExactlyOneWins(t *testing.T) {
	d := newRaceDB(t, "rrace1")
	ctx := context.Background()
	var pause bool
	var mu sync.Mutex
	h := &RestrictionHandlers{Store: store.NewRestrictions(d.pool), afterCheck: func() {
		mu.Lock()
		p := pause
		mu.Unlock()
		if p {
			time.Sleep(150 * time.Millisecond)
		}
	}}
	f := d.handlers(t, h)
	for round := range 6 {
		body, _ := json.Marshal(map[string]any{"marketplaceAreaId": d.area, "category": "SECURITY", "reason": "race",
			"effects": map[string]any{"blocksOrdering": true}})
		cr := f.call(iam.GlobalScope, d.actor, h.CreateRestriction, "POST", "", "", string(body))
		if cr.Status != http.StatusCreated {
			t.Fatalf("create: %d %s", cr.Status, cr.Message)
		}
		g := cr.restriction(t)
		mu.Lock()
		pause = round%2 == 0 // alternate: a forced overlap, and a free race
		mu.Unlock()
		mod, _ := json.Marshal(map[string]any{"expectedUpdatedAt": rver(g), "changeReason": "x", "category": "OTHER"})
		lift, _ := json.Marshal(map[string]any{"expectedUpdatedAt": rver(g), "reason": "done"})
		start := make(chan struct{})
		res := make([]result, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			res[0] = f.call(iam.GlobalScope, d.actor, h.ModifyRestriction, "PATCH", g.ID, "", string(mod))
		}()
		go func() {
			defer wg.Done()
			<-start
			res[1] = f.call(iam.GlobalScope, d.actor, h.LiftRestriction, "POST", g.ID, "", string(lift))
		}()
		close(start)
		wg.Wait()
		ok := 0
		for _, r := range res {
			if r.Status == http.StatusOK {
				ok++
			} else if r.Status != http.StatusConflict {
				t.Errorf("round %d: loser got %d %s %s", round, r.Status, r.Code, r.Message)
			}
		}
		if ok != 1 {
			t.Errorf("round %d: %d writers succeeded (%d %s / %d %s), want exactly 1", round, ok, res[0].Status, res[0].Code, res[1].Status, res[1].Code)
		}
		var revs int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM "GeographyRevision" WHERE "entityType" = 'RESTRICTION' AND "entityId" = $1`, g.ID).Scan(&revs); err != nil {
			t.Fatal(err)
		}
		var events int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM "OutboxMessage" WHERE "topic" = $1 AND "key" = $2`, TopicRestrictionChanged, g.ID).Scan(&events); err != nil {
			t.Fatal(err)
		}
		if revs != 2 || events != 2 {
			t.Errorf("round %d: %d revisions and %d events, want 2 each (created + the winner)", round, revs, events)
		}
		// Whatever won, a lifted restriction was not modified afterwards.
		var lifted bool
		var cat string
		if err := d.pool.QueryRow(ctx, `SELECT "liftedAt" IS NOT NULL, "category" FROM "GeographicRestriction" WHERE "id" = $1`, g.ID).Scan(&lifted, &cat); err != nil {
			t.Fatal(err)
		}
		if lifted == (cat == "OTHER") {
			t.Errorf("round %d: lifted=%v category=%s: both writers' effects are on the row", round, lifted, cat)
		}
	}
}

// TestConcurrentLiftsExactlyOneWins: two lifts of one restriction.
func TestConcurrentLiftsExactlyOneWins(t *testing.T) {
	d := newRaceDB(t, "rrace2")
	h := &RestrictionHandlers{Store: store.NewRestrictions(d.pool)}
	f := d.handlers(t, h)
	body, _ := json.Marshal(map[string]any{"operationalZoneId": d.zone, "category": "SECURITY", "reason": "race",
		"effects": map[string]any{"blocksPickup": true}})
	g := f.call(iam.GlobalScope, d.actor, h.CreateRestriction, "POST", "", "", string(body)).restriction(t)
	lift, _ := json.Marshal(map[string]any{"expectedUpdatedAt": rver(g), "reason": "done"})
	start := make(chan struct{})
	res := make([]result, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res[i] = f.call(iam.GlobalScope, d.actor, h.LiftRestriction, "POST", g.ID, "", string(lift))
		}()
	}
	close(start)
	wg.Wait()
	codes := []string{fmt.Sprintf("%d", res[0].Status), fmt.Sprintf("%d", res[1].Status)}
	sort.Strings(codes)
	if codes[0] != "200" || codes[1] != "409" {
		t.Errorf("%v (%s / %s), want one 200 and one 409", codes, res[0].Code, res[1].Code)
	}
}

// TestRetirementWaitsForARestrictionBeingCreated: a restriction's create
// share-locks its target. A retirement that arrives while the create is in
// flight waits for it, so no restriction is ever created after the target's
// retirement committed (and the reverse order is refused: see
// TestRetiredTargetCannotBeRestricted).
func TestRetirementWaitsForARestrictionBeingCreated(t *testing.T) {
	d := newRaceDB(t, "rrace3")
	ctx := context.Background()
	rs := store.NewRestrictions(d.pool)
	zh := &ZoneHandlers{Store: store.NewZones(d.pool)}
	f := d.handlers(t, &RestrictionHandlers{Store: rs})

	locked, release := make(chan struct{}), make(chan struct{})
	created := make(chan error, 1)
	go func() {
		created <- rs.Write(ctx, func(tx *store.RestrictionTx) error {
			if _, err := tx.ShareLockZone(ctx, d.zone); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	var upd time.Time
	if err := d.pool.QueryRow(ctx, `SELECT "updatedAt" FROM "OperationalZone" WHERE "id" = $1`, d.zone).Scan(&upd); err != nil {
		t.Fatal(err)
	}
	retired := make(chan result, 1)
	go func() {
		body, _ := json.Marshal(map[string]any{"expectedUpdatedAt": upd.UTC().Format("2006-01-02T15:04:05.000Z"), "reason": "closing"})
		retired <- f.call(iam.GlobalScope, d.actor, zh.RetireZone, "POST", d.zone, "", string(body))
	}()
	select {
	case r := <-retired:
		t.Fatalf("the retirement did not wait for the create's lock: %d %s", r.Status, r.Message)
	case <-time.After(400 * time.Millisecond):
	}
	close(release)
	if err := <-created; err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-retired:
		if r.Status != http.StatusOK {
			t.Errorf("retire after the create finished: %d %s %s", r.Status, r.Code, r.Message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the retirement never finished")
	}
}
