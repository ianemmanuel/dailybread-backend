package areas

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// TestConcurrentOverlappingCreatesExactlyOneSucceeds proves the global
// area-boundary lock (ADR-0003 §2.4). Two writers create overlapping areas
// at the same moment; each pauses after its overlap check (the window a
// lock-free check would race through). Exactly one may commit.
//
// The winner must COMMIT for the loser to see it, which the shared dev
// database's rule (tests only read or roll back) forbids. So the test builds
// a throwaway database (geo_conc_<random>) on the same server: PostGIS as
// ADR-0004 §5 prescribes, then every migration in db/migrations. It drops
// it afterwards.
func TestConcurrentOverlappingCreatesExactlyOneSucceeds(t *testing.T) {
	pool := throwawayDB(t)
	ctx := context.Background()
	var actor, country string
	if err := pool.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('race@geo.test', 'Race', 'Tester') RETURNING "id"`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO "Country" ("name", "code", "currency", "phoneCode", "slug", "status")
		VALUES ('Race', 'QX', 'KES', '+999', 'race', 'INACTIVE') RETURNING "id"`).Scan(&country); err != nil {
		t.Fatal(err)
	}

	for round, shapes := range [][2]string{
		{square(-30, -40, 1), square(-29.5, -39.5, 1)},  // partial overlap
		{square(-20, -40, 1), square(-20, -40, 1)},      // identical
		{square(-10, -40, 2), square(-9.5, -39.5, 0.5)}, // containment
	} {
		var entered sync.WaitGroup
		entered.Add(1)
		var once sync.Once
		h := &Handlers{Store: store.NewAreas(pool),
			// The first writer through the check waits long enough for the
			// second to reach it too. With the lock, the second is still
			// blocked on it; without, it would pass the check as well.
			afterOverlapCheck: func() { once.Do(entered.Done); time.Sleep(300 * time.Millisecond) }}
		f := &fixture{t: t, h: h, actor: actor}

		start := make(chan struct{})
		results := make([]result, 2)
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				body, _ := json.Marshal(map[string]any{"countryId": country, "name": fmt.Sprintf("Race %d-%d", round, i),
					"publicName": "Race", "slug": fmt.Sprintf("race-%d-%d", round, i), "timezone": "Africa/Nairobi",
					"boundaries": json.RawMessage(shapes[i])})
				results[i] = f.callNoT(iam.GlobalScope, actor, h.Create, string(body))
			}()
		}
		close(start)
		wg.Wait()

		codes := []string{fmt.Sprintf("%d %s", results[0].Status, results[0].Code), fmt.Sprintf("%d %s", results[1].Status, results[1].Code)}
		sort.Strings(codes)
		if codes[0] != "201 " || codes[1] != "409 AREA_OVERLAP" {
			t.Errorf("round %d: %v, want exactly one 201 and one 409 AREA_OVERLAP", round, codes)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM "MarketplaceArea" WHERE "name" LIKE $1`, fmt.Sprintf("Race %d-%%", round)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("round %d: %d areas committed, want 1", round, n)
		}
	}
}

// callNoT is call without t.Helper/t.Fatal (safe from a goroutine).
func (f *fixture) callNoT(scope iam.Scope, actor string, hf func(http.ResponseWriter, *http.Request) error, body string) result {
	return f.call(scope, actor, hf, "POST", "", "", body)
}

// throwawayDB creates, migrates and (at cleanup) drops a database on the
// DATABASE_URL server. Skips without DATABASE_URL, like every DB test.
func throwawayDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("DATABASE_URL")
	if base == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "geo_conc_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name+` TEMPLATE template0`); err != nil {
		_ = admin.Close(ctx)
		t.Skipf("cannot create a throwaway database (needs CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		_ = admin.Close(context.Background())
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	// Build the schema on a plain connection: enums do not exist yet, so the
	// pool's AfterConnect (which registers them) comes after.
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS extensions; CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions`); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "..", "..", "db", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found (%v)", err)
	}
	sort.Strings(files)
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", filepath.Base(file), err)
		}
	}
	_ = conn.Close(ctx)
	pool, err := database.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	pool.Config().MaxConns = 4
	t.Cleanup(pool.Close)
	return pool
}
