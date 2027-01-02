package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// iamColumns are the principal columns the Go backend may write during the
// IAM transition (ADR-0004 §2 exception, Go ADR-0002 §3.2,
// docs/table-ownership.md). The Customer module and Express write the others. Of
// ConsumerAccount, IAM sets the names and phone only at creation, and never the
// status: closing an account is the Customer module's, which then erases the rest.
var iamColumns = map[string][]string{
	"MerchantUser":    {"externalAuthId", "email", "isDeleted", "clerkUpdatedAt", "updatedAt"},
	"ConsumerAccount": {"externalAuthId", "email", "emailVerified", "firstName", "lastName", "phone", "clerkUpdatedAt", "createdAt", "updatedAt"},
	// Append-only system entries; never an UPDATE (TestAuditLogIsAppendOnly).
	"AuditLog": {"adminUserId", "action", "entityType", "entityId", "changes", "metadata"},
	// IAM's own table.
	"ClerkWebhookEvent": {"svixId", "realm", "type", "clerkUserId", "eventAt", "payload", "status", "attempts", "lastError", "processedAt", "updatedAt"},
}

var (
	insertRe = regexp.MustCompile(`(?is)INSERT\s+INTO\s+"(\w+)"\s*\(([^)]*)\)`)
	updateRe = regexp.MustCompile(`(?is)UPDATE\s+"(\w+)"\s+SET\s+(.*?)\s+WHERE`)
	setColRe = regexp.MustCompile(`"(\w+)"\s*=`)
	colRe    = regexp.MustCompile(`"(\w+)"`)
	deleteRe = regexp.MustCompile(`(?i)DELETE\s+FROM\s+"(\w+)"`) // "WHERE" inside a SET would end updateRe early; IAM's never has one
)

func writesIn(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no query files: %v", err)
	}
	got := map[string][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := stripComments(string(b))
		for _, m := range insertRe.FindAllStringSubmatch(src, -1) {
			for _, c := range colRe.FindAllStringSubmatch(m[2], -1) {
				got[m[1]] = append(got[m[1]], c[1])
			}
		}
		for _, m := range updateRe.FindAllStringSubmatch(src, -1) {
			for _, c := range setColRe.FindAllStringSubmatch(m[2], -1) {
				got[m[1]] = append(got[m[1]], c[1])
			}
		}
		if m := deleteRe.FindStringSubmatch(src); m != nil {
			t.Errorf("%s: DELETE FROM %s — IAM never removes rows", f, m[1])
		}
	}
	return got
}

func stripComments(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if i := strings.Index(l, "--"); i >= 0 {
			l = l[:i]
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// TestGoWritesOnlyItsColumns: every column IAM's SQL writes is one IAM owns.
func TestGoWritesOnlyItsColumns(t *testing.T) {
	got := writesIn(t)
	if len(got["MerchantUser"]) == 0 || len(got["ConsumerAccount"]) == 0 || len(got["ClerkWebhookEvent"]) == 0 {
		t.Fatalf("parsed too little (%v): the test would pass vacuously", got)
	}
	for table, cols := range got {
		allowed, ok := iamColumns[table]
		if !ok {
			t.Errorf("IAM writes %s, which it does not own", table)
			continue
		}
		for _, c := range cols {
			if !slices.Contains(allowed, c) {
				t.Errorf("IAM writes %s.%s, another writer's column (docs/table-ownership.md)", table, c)
			}
		}
	}
}

// The two shared-row rules that a column list cannot express.
func TestConsumerAccountSharedRules(t *testing.T) {
	b, err := os.ReadFile("queries/customer.sql")
	if err != nil {
		t.Fatal(err)
	}
	src := stripComments(string(b))
	for _, m := range updateRe.FindAllStringSubmatch(src, -1) {
		if m[1] != "ConsumerAccount" {
			continue
		}
		set := m[2]
		// Name and phone: at creation only (the Customer module owns them after).
		for _, c := range []string{"firstName", "lastName", "fullName", "phone"} {
			if strings.Contains(set, `"`+c+`"`) {
				t.Errorf("an UPDATE writes ConsumerAccount.%s: %s", c, set)
			}
		}
		// A closed account is never written to again: its email would come back.
		if rest, _, _ := strings.Cut(src[strings.Index(src, m[0]):], ";"); !strings.Contains(rest, `"status" <> 'DELETED'`) {
			t.Errorf("an UPDATE of ConsumerAccount does not leave closed accounts alone: %s", m[0])
		}
	}
	// Stored events may only be emptied, and only a customer's.
	if !regexp.MustCompile(`UPDATE "ClerkWebhookEvent" SET "payload" = '\{\}', "updatedAt" = CURRENT_TIMESTAMP\s+WHERE "realm" = 'customer'`).MatchString(src) {
		t.Error("the customer's stored events are not emptied")
	}
}

// A guard on the guard: a forbidden column is caught.
func TestColumnParserCatchesAForbiddenWrite(t *testing.T) {
	src := `UPDATE "MerchantUser" SET "isActive" = false, "updatedAt" = CURRENT_TIMESTAMP WHERE "id" = $1;`
	m := updateRe.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("no match")
	}
	var cols []string
	for _, c := range setColRe.FindAllStringSubmatch(m[2], -1) {
		cols = append(cols, c[1])
	}
	if !slices.Contains(cols, "isActive") || slices.Contains(iamColumns["MerchantUser"], "isActive") {
		t.Fatalf("parser missed isActive: %v", cols)
	}
}

// IAM only appends to AuditLog, never changes an entry, never names an admin.
func TestAuditLogIsAppendOnly(t *testing.T) {
	files, _ := filepath.Glob("queries/*.sql")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		src := stripComments(string(b))
		for _, m := range updateRe.FindAllStringSubmatch(src, -1) {
			if m[1] == "AuditLog" {
				t.Errorf("%s: UPDATE on AuditLog", f)
			}
		}
	}
	// System entries only: adminUserId is always the seeded system user.
	b, _ := os.ReadFile("queries/inbox.sql")
	if !strings.Contains(string(b), `(SELECT "id" FROM "AdminUser" WHERE "id" = '00000000-0000-0000-0000-000000000001')`) {
		t.Error("IAM's AuditLog entries must name the system user (SYSTEM_USER_ID), never an admin")
	}
}
