package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

// The manifest lists everything a run created, saved after every addition,
// so `dualrun cleanup -manifest FILE` can finish a run that died.
type manifest struct {
	path      string
	mu        sync.Mutex
	Marker    string     `json:"marker"`
	Started   time.Time  `json:"started"`
	Clerk     []string   `json:"clerkUsers"` // admin instance user ids
	Rows      []rowEntry `json:"rows"`       // dev database fixture rows, in creation order
	Databases []string   `json:"databases"`  // dualrun_* databases, recorded before CREATE
	Cleaned   bool       `json:"cleaned"`
}

type rowEntry struct {
	Table string `json:"table"`
	ID    string `json:"id"`
}

func (m *manifest) save() error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func (m *manifest) add(fn func()) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn()
	return m.save()
}

func loadManifest(path string) (*manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &manifest{path: path}
	return m, json.Unmarshal(b, m)
}

// fixtureTables are the only dev-database tables a run may write.
var fixtureTables = map[string]bool{
	"Country": true, "City": true, "MarketplaceArea": true, "AdminUser": true, "AdminUserScope": true,
	"AdminUserPermission": true, "AdminPermissionSetup": true,
	"AuditLog": true, // only the admin_user.activated rows of the run's own actors
	// 8F-2d: open applications assigned to fixture reviewers (A3's caseload).
	"MerchantApplication": true,
	// Geography slice 4: the countries' launch checklist and live merchants.
	"MerchantAccount": true, "MerchantTypeCountry": true, "DocumentTypeConfig": true,
	"CountryProviderAccount": true, "CountryPaymentMethod": true, "CountryFinancialConfig": true,
}

func keyColumn(table string) string {
	if table == "AdminPermissionSetup" {
		return "adminUserId"
	}
	return "id"
}

var dualrunDB = regexp.MustCompile(`^dualrun_(seed|a|b)_[a-z0-9]+$`)

func isDualrunDB(name string) bool { return dualrunDB.MatchString(name) }

// cleanup drops the run's databases, deletes its fixture rows (newest first)
// and Clerk users, then verifies by count. It never stops at the first
// failure.
func cleanup(ctx context.Context, dev *devDB, clerk *harness.Clerk, m *manifest, logf func(string, ...any)) error {
	var failures []string
	fail := func(format string, a ...any) {
		failures = append(failures, fmt.Sprintf(format, a...))
		logf("  cleanup: "+format, a...)
	}
	for _, db := range m.Databases {
		if !isDualrunDB(db) || !strings.HasSuffix(db, "_"+m.Marker) {
			fail("refused to drop %q: not this run's dualrun database", db)
			continue
		}
		if _, err := dev.pool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, db)); err != nil {
			fail("drop %s: %v", db, err)
		}
	}
	deleted := 0
	for i := len(m.Rows) - 1; i >= 0; i-- {
		r := m.Rows[i]
		if !fixtureTables[r.Table] {
			fail("skipped %s (not a fixture table)", r.Table)
			continue
		}
		tag, err := dev.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %q WHERE %q = $1`, r.Table, keyColumn(r.Table)), r.ID)
		if err != nil {
			fail("delete %s %s: %v", r.Table, r.ID, err)
			continue
		}
		deleted += int(tag.RowsAffected())
	}
	logf("  cleanup: %d of %d fixture rows deleted (the rest went with their parents)", deleted, len(m.Rows))
	for _, id := range m.Clerk {
		if err := clerk.DeleteUser(id); err != nil {
			fail("delete clerk user: %v", err)
		}
	}
	if extra, err := clerk.UsersMatching(m.Marker); err != nil {
		fail("list clerk users: %v", err)
	} else {
		for _, id := range extra {
			if err := clerk.DeleteUser(id); err != nil {
				fail("delete clerk user: %v", err)
			}
		}
	}

	// Verify by count.
	left := 0
	for _, r := range m.Rows {
		var n int
		if err := dev.pool.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %q WHERE %q = $1`, r.Table, keyColumn(r.Table)), r.ID).Scan(&n); err != nil {
			fail("count %s: %v", r.Table, err)
		}
		left += n
	}
	var marked int
	if err := dev.pool.QueryRow(ctx, `SELECT count(*) FROM "AdminUser" WHERE "email" LIKE $1`, "%"+m.Marker+"%").Scan(&marked); err != nil {
		fail("count AdminUser: %v", err)
	}
	left += marked
	strays, err := harness.StraysFor(ctx, dev.pool, m.Marker)
	if err != nil {
		fail("count stray audit rows: %v", err)
	}
	left += strays
	var dbs int
	if err := dev.pool.QueryRow(ctx, `SELECT count(*) FROM pg_database WHERE datname LIKE $1`, "dualrun\\_%\\_"+m.Marker).Scan(&dbs); err != nil {
		fail("count databases: %v", err)
	}
	clerkLeft := 0
	if ids, err := clerk.UsersMatching(m.Marker); err != nil {
		fail("count clerk users: %v", err)
	} else {
		clerkLeft = len(ids)
	}
	logf("  verify: %d fixture row(s) (incl. %d webhook audit row(s)), %d Clerk user(s), %d dualrun database(s) remain", left, strays, clerkLeft, dbs)
	if left > 0 || clerkLeft > 0 || dbs > 0 {
		failures = append(failures, "something remains")
	}
	if len(failures) > 0 {
		return fmt.Errorf("cleanup incomplete (%d problem(s)); rerun: dualrun cleanup -manifest %s", len(failures), m.path)
	}
	m.mu.Lock()
	m.Cleaned = true
	err = m.save()
	m.mu.Unlock()
	return err
}
