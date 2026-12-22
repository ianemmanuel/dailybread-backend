package main

import (
	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The manifest lists everything a run created, written to disk after every
// creation, so that `sessiondiff cleanup -manifest <file>` can finish the job
// if a run dies. Rows are deleted in reverse order of creation (children were
// created after their parents), then the Clerk users.

type manifest struct {
	path    string
	mu      sync.Mutex
	Marker  string       `json:"marker"`
	Started time.Time    `json:"started"`
	Clerk   []clerkEntry `json:"clerkUsers"`
	Rows    []rowEntry   `json:"rows"`
	Cleaned bool         `json:"cleaned"`
}

type clerkEntry struct {
	Realm harness.Realm `json:"realm"`
	ID    string        `json:"id"`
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

func (m *manifest) addClerk(r harness.Realm, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Clerk = append(m.Clerk, clerkEntry{r, id})
	return m.save()
}

func (m *manifest) addRow(table, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Rows = append(m.Rows, rowEntry{table, id})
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

// fixtureTables are the only tables a run may write. Anything else is a bug.
var fixtureTables = map[string]bool{
	"Country": true, "City": true,
	// Geography slice 10: the customer's market, its zones and a restriction.
	"MarketplaceArea": true, "OperationalZone": true, "GeographicRestriction": true,
	"AdminUser": true, "AdminUserScope": true, "AdminUserPermission": true,
	"AdminPermissionSetup": true, "AdminPermission": true,
	"MerchantUser": true, "MerchantApplication": true, "MerchantAccount": true, "MerchantMember": true, "MerchantProfile": true,
	"Outlet": true, "CountryPaymentMethod": true, "MerchantPayoutAccount": true,
	"MerchantComplianceCase": true, "MerchantAppeal": true, "MenuItem": true,
	"ConsumerAccount": true, "ConsumerAddress": true, "ConsumerMarket": true,
	// Geography slice 3 (countries.go): catalogue rows, launch checklist and finance readiness.
	"MerchantType": true, "MerchantTypeCountry": true, "DocumentTypeConfig": true, "Currency": true,
	"PaymentProvider": true, "CountryProviderAccount": true, "CountryFinancialConfig": true,
}

// keyColumn is a fixture table's primary key: "id" but where named here.
func keyColumn(table string) string {
	switch table {
	case "AdminPermissionSetup":
		return "adminUserId"
	case "Currency":
		return "code"
	}
	return "id"
}

// principalTables are written by the Express webhooks too, keyed by
// externalAuthId; they are swept by the run's Clerk ids and email marker.
var principalTables = []string{"AdminUser", "MerchantUser", "ConsumerAccount"}

type fixtures struct {
	db *pgxpool.Pool
	m  *manifest
}

// openDevDB connects to DATABASE_URL, which must be the local dev database.
func openDevDB(ctx context.Context) (*pgxpool.Pool, error) {
	raw := os.Getenv("DATABASE_URL")
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return nil, errors.New("DATABASE_URL is not set (run through `task session-diff`, which loads .env)")
	}
	if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
		return nil, fmt.Errorf("DATABASE_URL points at %q, not the local dev database: refusing to write fixtures", h)
	}
	return pgxpool.New(ctx, raw)
}

// insert adds one row and records it before returning its id.
func (f *fixtures) insert(ctx context.Context, table string, cols []string, vals ...any) (string, error) {
	if !fixtureTables[table] {
		return "", fmt.Errorf("refusing to write table %s", table)
	}
	ph := make([]string, len(cols))
	q := make([]string, len(cols))
	for i, c := range cols {
		ph[i] = fmt.Sprintf("$%d", i+1)
		q[i] = `"` + c + `"`
	}
	var id string
	sql := fmt.Sprintf(`INSERT INTO %q (%s) VALUES (%s) RETURNING %q`, table, strings.Join(q, ", "), strings.Join(ph, ", "), keyColumn(table))
	if err := f.db.QueryRow(ctx, sql, vals...).Scan(&id); err != nil {
		return "", fmt.Errorf("insert %s: %w", table, err)
	}
	return id, f.m.addRow(table, id)
}

// principal returns the MerchantUser or ConsumerAccount row for a Clerk user,
// creating it if the Express webhook has not yet (its upsert is then a no-op).
func (f *fixtures) principal(ctx context.Context, table, externalAuthID, email string) (string, error) {
	if table != "MerchantUser" && table != "ConsumerAccount" {
		return "", fmt.Errorf("not a webhook-provisioned table: %s", table)
	}
	_, err := f.db.Exec(ctx, fmt.Sprintf(`INSERT INTO %q ("externalAuthId", "email") VALUES ($1, $2) ON CONFLICT DO NOTHING`, table),
		externalAuthID, email)
	if err != nil {
		return "", fmt.Errorf("insert %s: %w", table, err)
	}
	var id string
	if err := f.db.QueryRow(ctx, fmt.Sprintf(`SELECT "id" FROM %q WHERE "externalAuthId" = $1`, table), externalAuthID).Scan(&id); err != nil {
		return "", fmt.Errorf("find %s: %w", table, err)
	}
	return id, f.m.addRow(table, id)
}

// update changes a fixture row; every UPDATE sets updatedAt.
func (f *fixtures) update(ctx context.Context, table, id, set string, vals ...any) error {
	if !fixtureTables[table] {
		return fmt.Errorf("refusing to write table %s", table)
	}
	if !f.owns(table, id) {
		return fmt.Errorf("refusing to update %s %s: not created by this run", table, id)
	}
	args := append([]any{id}, vals...)
	_, err := f.db.Exec(ctx, fmt.Sprintf(`UPDATE %q SET %s, "updatedAt" = CURRENT_TIMESTAMP WHERE "id" = $1`, table, set), args...)
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	return nil
}

func (f *fixtures) owns(table, id string) bool {
	f.m.mu.Lock()
	defer f.m.mu.Unlock()
	for _, r := range f.m.Rows {
		if r.Table == table && r.ID == id {
			return true
		}
	}
	return false
}

// cleanup deletes every row in the manifest (newest first), then any principal
// row a late webhook created for one of the run's Clerk users, then the Clerk
// users, then sweeps once more. It never stops at the first failure.
func cleanup(ctx context.Context, db *pgxpool.Pool, clerk map[harness.Realm]*harness.Clerk, m *manifest, logf func(string, ...any)) error {
	var failures []string
	fail := func(format string, a ...any) {
		failures = append(failures, fmt.Sprintf(format, a...))
		logf("  cleanup: "+format, a...)
	}
	// Merchant Part 1: Go's provisioning gives each merchant's owner a
	// MerchantMember row (and invitations may follow). They belong to the
	// run's merchants and users, so they go first (their children cascade).
	dropMembers := func() {
		var accounts, users []string
		for _, r := range m.Rows {
			switch r.Table {
			case "MerchantAccount":
				accounts = append(accounts, r.ID)
			case "MerchantUser":
				users = append(users, r.ID)
			}
		}
		for _, t := range []string{"MerchantInvitation", "MerchantMember"} {
			if _, err := db.Exec(ctx, fmt.Sprintf(`DELETE FROM %q WHERE "merchantId" = ANY($1)`, t), accounts); err != nil {
				fail("delete %s of the run's merchants: %v", t, err)
			}
		}
		if _, err := db.Exec(ctx, `DELETE FROM "MerchantMember" WHERE "merchantUserId" IN
			(SELECT "id" FROM "MerchantUser" WHERE "id" = ANY($1) OR "email" LIKE $2)`, users, "%"+m.Marker+"%"); err != nil {
			fail("delete MerchantMember of the run's users: %v", err)
		}
	}
	dropMembers()
	deleted := 0
	for i := len(m.Rows) - 1; i >= 0; i-- {
		r := m.Rows[i]
		if !fixtureTables[r.Table] {
			fail("skipped %s (not a fixture table)", r.Table)
			continue
		}
		tag, err := db.Exec(ctx, fmt.Sprintf(`DELETE FROM %q WHERE %q = $1`, r.Table, keyColumn(r.Table)), r.ID)
		if err != nil {
			fail("delete %s %s: %v", r.Table, r.ID, err)
			continue
		}
		deleted += int(tag.RowsAffected())
	}
	logf("  cleanup: %d of %d fixture rows deleted (the rest were already gone)", deleted, len(m.Rows))

	sweep := func() {
		dropMembers()
		ids := make([]string, 0, len(m.Clerk))
		for _, c := range m.Clerk {
			ids = append(ids, c.ID)
		}
		for _, t := range principalTables {
			tag, err := db.Exec(ctx, fmt.Sprintf(`DELETE FROM %q WHERE "externalAuthId" = ANY($1) OR "email" LIKE $2`, t),
				ids, "%"+m.Marker+"%")
			if err != nil {
				fail("sweep %s: %v", t, err)
			} else if n := tag.RowsAffected(); n > 0 {
				logf("  cleanup: swept %d %s row(s) a webhook created", n, t)
			}
		}
		// The Go backend's webhook inbox (8E) records every delivery for the run's users.
		if tag, err := db.Exec(ctx, `DELETE FROM "ClerkWebhookEvent" WHERE "clerkUserId" = ANY($1)`, ids); err != nil {
			fail("sweep ClerkWebhookEvent: %v", err)
		} else if n := tag.RowsAffected(); n > 0 {
			logf("  cleanup: swept %d inbox row(s)", n)
		}
	}
	sweep()

	for _, c := range m.Clerk {
		if err := clerk[c.Realm].DeleteUser(c.ID); err != nil {
			fail("delete clerk user (%s): %v", c.Realm, err)
		}
	}
	// A user the manifest missed (a crash between create and record).
	for _, r := range harness.Realms {
		extra, err := clerk[r].UsersMatching(m.Marker)
		if err != nil {
			fail("list clerk users (%s): %v", r, err)
			continue
		}
		for _, id := range extra {
			if err := clerk[r].DeleteUser(id); err != nil {
				fail("delete clerk user (%s): %v", r, err)
			}
		}
	}
	logf("  cleanup: %d Clerk user(s) deleted; waiting for their webhooks to settle", len(m.Clerk))
	time.Sleep(10 * time.Second)
	sweep()

	// Verify by count.
	left := 0
	for _, r := range m.Rows {
		var n int
		if err := db.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %q WHERE %q = $1`, r.Table, keyColumn(r.Table)), r.ID).Scan(&n); err != nil {
			fail("count %s: %v", r.Table, err)
		}
		left += n
	}
	for _, t := range principalTables {
		var n int
		if err := db.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %q WHERE "email" LIKE $1`, t), "%"+m.Marker+"%").Scan(&n); err != nil {
			fail("count %s: %v", t, err)
		}
		left += n
	}
	clerkIDs := make([]string, 0, len(m.Clerk))
	for _, c := range m.Clerk {
		clerkIDs = append(clerkIDs, c.ID)
	}
	var inboxLeft int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM "ClerkWebhookEvent" WHERE "clerkUserId" = ANY($1)`, clerkIDs).Scan(&inboxLeft); err != nil {
		fail("count ClerkWebhookEvent: %v", err)
	}
	left += inboxLeft
	clerkLeft := 0
	for _, r := range harness.Realms {
		ids, err := clerk[r].UsersMatching(m.Marker)
		if err != nil {
			fail("count clerk users (%s): %v", r, err)
		}
		clerkLeft += len(ids)
	}
	logf("  verify: %d fixture row(s) remain in the database, %d Clerk user(s) remain", left, clerkLeft)
	if left > 0 || clerkLeft > 0 {
		failures = append(failures, "fixtures remain")
	}
	if len(failures) > 0 {
		return fmt.Errorf("cleanup incomplete (%d problem(s)); rerun: sessiondiff cleanup -manifest %s", len(failures), m.path)
	}
	m.mu.Lock()
	m.Cleaned = true
	err := m.save()
	m.mu.Unlock()
	return err
}
