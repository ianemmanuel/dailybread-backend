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

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// TestConcurrentOverlappingZonesExactlyOneSucceeds: two writers create
// overlapping sibling zones at the same moment, each pausing after its
// checks (the window a lock-free check would race through). Exactly one may
// commit.
func TestConcurrentOverlappingZonesExactlyOneSucceeds(t *testing.T) {
	pool := throwawayDB(t)
	ctx := context.Background()
	var actor, country, areaID string
	if err := pool.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('zrace@geo.test', 'Race', 'Tester') RETURNING "id"`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
		VALUES ('ZRace', 'QX', 'KES', '+999', 'zrace', 'INACTIVE') RETURNING "id"`).Scan(&country); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt")
		VALUES ($1, 'ZRace area', 'ZRace', 'zrace-area', 'Africa/Nairobi', $2::jsonb, CURRENT_TIMESTAMP) RETURNING "id"`, country, square(-30, -40, 1)).Scan(&areaID); err != nil {
		t.Fatal(err)
	}

	for round, shapes := range [][2]string{
		{square(-29.9, -39.9, 0.3), square(-29.8, -39.8, 0.3)}, // partial overlap
		{square(-29.5, -39.5, 0.2), square(-29.5, -39.5, 0.2)}, // identical
		{square(-29.4, -39.4, 0.4), square(-29.3, -39.3, 0.1)}, // containment
	} {
		var once sync.Once
		var entered sync.WaitGroup
		entered.Add(1)
		h := &ZoneHandlers{Store: store.NewZones(pool),
			afterOverlapCheck: func() { once.Do(entered.Done); time.Sleep(300 * time.Millisecond) }}
		f := &fixture{t: t, actor: actor}
		start := make(chan struct{})
		results := make([]result, 2)
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				body, _ := json.Marshal(map[string]any{"marketplaceAreaId": areaID, "name": fmt.Sprintf("ZRace %d-%d", round, i),
					"publicName": "ZRace", "boundaries": json.RawMessage(shapes[i])})
				results[i] = f.call(iam.GlobalScope, actor, h.CreateZone, "POST", "", "", string(body))
			}()
		}
		close(start)
		wg.Wait()
		codes := []string{fmt.Sprintf("%d %s", results[0].Status, results[0].Code), fmt.Sprintf("%d %s", results[1].Status, results[1].Code)}
		sort.Strings(codes)
		if codes[0] != "201 " || codes[1] != "409 ZONE_OVERLAP" {
			t.Errorf("round %d: %v, want exactly one 201 and one 409 ZONE_OVERLAP", round, codes)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM "OperationalZone" WHERE "name" LIKE $1`, fmt.Sprintf("ZRace %d-%%", round)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("round %d: %d zones committed, want 1", round, n)
		}
	}
}

// TestConcurrentCreateFromAreaBoundaryCannotOverlap: regression for the copy
// path that skipped the checks. Two copies of the whole area race (each
// pausing after its checks), and a copy races a drawn zone. In every pairing
// exactly one commits and the other is refused ZONE_OVERLAP, so no two live
// siblings ever overlap. The pause hook sits after the overlap check, which
// the copy path did not reach before the fix.
func TestConcurrentCreateFromAreaBoundaryCannotOverlap(t *testing.T) {
	pool := throwawayDB(t)
	ctx := context.Background()
	var actor, country string
	if err := pool.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('zrace3@geo.test', 'Race', 'Tester') RETURNING "id"`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
		VALUES ('ZRace3', 'QZ', 'KES', '+999', 'zrace3', 'INACTIVE') RETURNING "id"`).Scan(&country); err != nil {
		t.Fatal(err)
	}
	for round, pair := range [][2]string{{"copy", "copy"}, {"copy", "drawn"}, {"drawn", "copy"}} {
		var areaID string
		if err := pool.QueryRow(ctx, `INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt")
			VALUES ($1, $2, 'ZRace3', $3, 'Africa/Nairobi', $4::jsonb, CURRENT_TIMESTAMP) RETURNING "id"`,
			country, fmt.Sprintf("ZRace3 area %d", round), fmt.Sprintf("zrace3-area-%d", round), square(-10+float64(round)*3, -40, 1)).Scan(&areaID); err != nil {
			t.Fatal(err)
		}
		west := -10 + float64(round)*3
		var once sync.Once
		var entered sync.WaitGroup
		entered.Add(1)
		h := &ZoneHandlers{Store: store.NewZones(pool),
			afterOverlapCheck: func() { once.Do(entered.Done); time.Sleep(300 * time.Millisecond) }}
		f := &fixture{t: t, actor: actor}
		start := make(chan struct{})
		results := make([]result, 2)
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				b := map[string]any{"marketplaceAreaId": areaID, "name": fmt.Sprintf("ZRace3 %d-%d", round, i), "publicName": "ZRace3"}
				if pair[i] == "copy" {
					b["fromAreaBoundary"] = true
				} else {
					b["boundaries"] = json.RawMessage(square(west+0.2, -39.8, 0.3))
				}
				body, _ := json.Marshal(b)
				results[i] = f.call(iam.GlobalScope, actor, h.CreateZone, "POST", "", "", string(body))
			}()
		}
		close(start)
		wg.Wait()
		codes := []string{fmt.Sprintf("%d %s", results[0].Status, results[0].Code), fmt.Sprintf("%d %s", results[1].Status, results[1].Code)}
		sort.Strings(codes)
		if codes[0] != "201 " || codes[1] != "409 ZONE_OVERLAP" {
			t.Errorf("round %d %v: %v, want exactly one 201 and one 409 ZONE_OVERLAP", round, pair, codes)
		}
		var overlapping int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM "OperationalZone" x JOIN "OperationalZone" y
			ON x."marketplaceAreaId" = y."marketplaceAreaId" AND x."id" < y."id"
			WHERE x."marketplaceAreaId" = $1 AND x."retiredAt" IS NULL AND y."retiredAt" IS NULL
			AND extensions.ST_Intersects(x."geom", y."geom") AND NOT extensions.ST_Touches(x."geom", y."geom")`, areaID).Scan(&overlapping); err != nil {
			t.Fatal(err)
		}
		if overlapping != 0 {
			t.Errorf("round %d %v: %d overlapping live sibling pairs", round, pair, overlapping)
		}
	}
}

// TestAreaShrinkRacingAZoneCreateNeverLeavesAZoneOutside: an area boundary
// change and a zone create run at the same moment, the zone drawn on ground
// the area is giving up. Either the zone commits first (and the shrink is
// refused) or the shrink commits first (and the zone is refused). Both
// succeeding would leave a zone outside its area (G-8).
func TestAreaShrinkRacingAZoneCreateNeverLeavesAZoneOutside(t *testing.T) {
	pool := throwawayDB(t)
	ctx := context.Background()
	var actor, country string
	if err := pool.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('zrace2@geo.test', 'Race', 'Tester') RETURNING "id"`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
		VALUES ('ZRace2', 'QY', 'KES', '+999', 'zrace2', 'INACTIVE') RETURNING "id"`).Scan(&country); err != nil {
		t.Fatal(err)
	}
	for round := range 3 {
		var areaID string
		var updatedAt time.Time
		if err := pool.QueryRow(ctx, `INSERT INTO "MarketplaceArea" ("countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt")
			VALUES ($1, $2, 'ZRace2', $3, 'Africa/Nairobi', $4::jsonb, CURRENT_TIMESTAMP) RETURNING "id", "updatedAt"`,
			country, fmt.Sprintf("ZRace2 area %d", round), fmt.Sprintf("zrace2-area-%d", round), square(-20+float64(round)*3, -40, 1)).Scan(&areaID, &updatedAt); err != nil {
			t.Fatal(err)
		}
		west := -20 + float64(round)*3
		ah := &Handlers{Store: store.NewAreas(pool)}
		zh := &ZoneHandlers{Store: store.NewZones(pool)}
		f := &fixture{t: t, actor: actor}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var shrink, zone result
		wg.Add(2)
		go func() { // the area gives up its western half
			defer wg.Done()
			<-start
			body := fmt.Sprintf(`{"expectedUpdatedAt":%q,"boundaries":%s}`, updatedAt.UTC().Format("2006-01-02T15:04:05.000Z"), square(west+0.5, -40, 0.5))
			shrink = f.call(iam.GlobalScope, actor, ah.Boundary, "PUT", areaID, "", body)
		}()
		go func() { // a zone is drawn on that western half
			defer wg.Done()
			<-start
			body, _ := json.Marshal(map[string]any{"marketplaceAreaId": areaID, "name": "West", "publicName": "West",
				"boundaries": json.RawMessage(square(west+0.1, -39.9, 0.3))})
			zone = f.call(iam.GlobalScope, actor, zh.CreateZone, "POST", "", "", string(body))
		}()
		close(start)
		wg.Wait()
		if shrink.Status == http.StatusOK && zone.Status == http.StatusCreated {
			t.Errorf("round %d: both the shrink and the zone committed", round)
		}
		var outside int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM "OperationalZone" z JOIN "MarketplaceArea" a ON a."id" = z."marketplaceAreaId"
			WHERE a."id" = $1 AND z."retiredAt" IS NULL AND NOT extensions.ST_CoveredBy(z."geom", a."geom")`, areaID).Scan(&outside); err != nil {
			t.Fatal(err)
		}
		if outside != 0 {
			t.Errorf("round %d: %d zones outside their area (shrink %d %s, zone %d %s)", round, outside, shrink.Status, shrink.Code, zone.Status, zone.Code)
		}
	}
}
