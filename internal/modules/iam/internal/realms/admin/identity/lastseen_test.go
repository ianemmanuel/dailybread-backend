package identity

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
)

// TestLastSeenNeverCausesAVersionConflict proves that Go's lastSeenAt write
// (admin.TouchLastSeen) can never make a concurrent admin write answer a
// version-conflict 409 (8F plan §8 #1, ADR-0002 §3.5 as amended).
//
// A version conflict has exactly two sources (pinned by
// TestVersionConflictsHaveTwoSources): lockVersions (409
// CONCURRENT_MODIFICATION) and assertVersion (409 ACCOUNT_CHANGED), and both
// compare "updatedAt" only. The race is a lastSeenAt write landing between a
// write's read of a row and its check of that row's version. This test puts
// one exactly there — for the actor and for the target, on a row never seen
// before (lastSeenAt NULL) and on one whose throttle window has passed — and
// both checks still pass, because updatedAt is byte-identical before and
// after. Inside one transaction that is always rolled back: the interleaving
// is deterministic instead of hoped-for.
func TestLastSeenNeverCausesAVersionConflict(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var actorID, targetID string
	for _, p := range []struct {
		dst   *string
		email string
		seen  any
	}{{&actorID, "lastseen-actor@lastseen.test", nil}, {&targetID, "lastseen-target@lastseen.test", time.Now().UTC().Add(-time.Hour)}} {
		if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName", "status", "isActive", "lastSeenAt")
			VALUES ($1, 'L', 'S', 'active', true, $2) RETURNING "id"`, p.email, p.seen).Scan(p.dst); err != nil {
			t.Fatal(err)
		}
	}

	// 1. A write reads both rows (its versions)...
	actor, err := userByID(ctx, tx, actorID)
	if err != nil {
		t.Fatal(err)
	}
	target, err := userByID(ctx, tx, targetID)
	if err != nil {
		t.Fatal(err)
	}
	expected := time.Time(target.UpdatedAt).UTC().Format("2006-01-02T15:04:05.000Z") // what the ERP sends

	// 2. ...then lastSeenAt is written for both, as a concurrent request would...
	now := time.Now()
	for _, id := range []string{actorID, targetID} {
		wrote, err := admin.TouchLastSeen(ctx, tx, id, now)
		if err != nil {
			t.Fatal(err)
		}
		if !wrote {
			t.Fatalf("TouchLastSeen did not write %s (lastSeenAt NULL or older than the throttle)", id)
		}
	}

	// ...and updatedAt is untouched.
	for _, u := range []*userRow{actor, target} {
		var stored, seen time.Time
		if err := tx.QueryRow(ctx, `SELECT "updatedAt", "lastSeenAt" FROM "AdminUser" WHERE "id" = $1`, u.ID).Scan(&stored, &seen); err != nil {
			t.Fatal(err)
		}
		if !stored.Equal(time.Time(u.UpdatedAt)) {
			t.Fatalf("TouchLastSeen changed updatedAt: %v → %v", time.Time(u.UpdatedAt), stored)
		}
		if !seen.Equal(now.UTC().Truncate(time.Millisecond)) {
			t.Fatalf("lastSeenAt = %v, want %v", seen, now)
		}
	}

	// 3. The write's version checks, after the lastSeenAt write: no 409.
	if err := assertVersion(target, expected, true); err != nil {
		t.Fatalf("assertVersion after a lastSeenAt write: %v", err)
	}
	if err := lockVersions(ctx, tx, actor, target); err != nil {
		t.Fatalf("lockVersions after a lastSeenAt write: %v", err)
	}

	// A real change still conflicts (the guard is not simply disabled): a
	// write with the pre-lock version now finds the row changed.
	if err := lockVersions(ctx, tx, actor); errCode(err) != "CONCURRENT_MODIFICATION" {
		t.Fatalf("a stale version after a real change: %v, want CONCURRENT_MODIFICATION", err)
	}
}

// TestTouchLastSeenThrottles: at most one write per admin.LastSeenThrottle.
func TestTouchLastSeenThrottles(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "lastName") VALUES ('throttle@lastseen.test', 'T', 'L') RETURNING "id"`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{t0, true},                   // never seen
		{t0.Add(time.Minute), false}, // inside the window
		{t0.Add(4 * time.Minute), false},
		{t0.Add(admin.LastSeenThrottle + time.Second), true},
	} {
		wrote, err := admin.TouchLastSeen(ctx, tx, id, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if wrote != c.want {
			t.Fatalf("touch at +%s: wrote %v, want %v", c.at.Sub(t0), wrote, c.want)
		}
	}
}

// TestLastSeenSQLNeverSetsUpdatedAt pins the statement itself.
func TestLastSeenSQLNeverSetsUpdatedAt(t *testing.T) {
	set := regexp.MustCompile(`(?is)SET\s+(.*?)\s+WHERE`).FindStringSubmatch(admin.TouchLastSeenSQL)
	if set == nil || strings.Contains(set[1], `"updatedAt"`) || !strings.Contains(set[1], `"lastSeenAt"`) {
		t.Fatalf("TouchLastSeenSQL must set lastSeenAt and never updatedAt: %q", admin.TouchLastSeenSQL)
	}
}

// TestVersionConflictsHaveTwoSources: the two version-conflict errors are
// returned only by lockVersions and assertVersion, which compare updatedAt.
// Another source would need its own proof in
// TestLastSeenNeverCausesAVersionConflict.
func TestVersionConflictsHaveTwoSources(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	funcRe := regexp.MustCompile(`(?m)^func (?:\([^)]*\) )?(\w+)`)
	uses := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, name := range []string{"errConcurrentChange", "errAccountChanged"} {
			for _, loc := range regexp.MustCompile(`\breturn\b[^\n]*\b`+name+`\b`).FindAllStringIndex(src, -1) {
				fn := funcRe.FindAllStringSubmatch(src[:loc[0]], -1)
				in := "?"
				if len(fn) > 0 {
					in = fn[len(fn)-1][1]
				}
				uses[name] = append(uses[name], in)
			}
		}
	}
	want := map[string]string{"errConcurrentChange": "lockVersions", "errAccountChanged": "assertVersion"}
	for name, fn := range want {
		if got := uses[name]; len(got) != 1 || got[0] != fn {
			t.Errorf("%s is returned from %v, want only %s", name, got, fn)
		}
	}
}
