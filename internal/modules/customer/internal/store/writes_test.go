package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The columns this module writes (docs/table-ownership.md). Of "ConsumerAccount" the
// identity is IAM's, and so is the email while the account is open; the other two
// tables are this module's alone.
var ours = map[string][]string{
	"ConsumerAccount": {"email", "emailVerified", "fullName", "deletedAt", "firstName", "lastName", "phone", "status", "suspendedAt", "suspensionReason", "suspendedEmail", "suspendedEmailVerified", "recreatedFromId", "updatedAt"},
	"ConsumerAddress": {"label", "addressLine1", "addressLine2", "city", "postalCode", "countryId", "latitude", "longitude", "deliveryInstructions", "updatedAt"},
	"ConsumerMarket":  {"isDefault", "defaultAddressId", "lastSelectedAt", "chosenAt", "updatedAt"},
}

// onClosure are written only to erase them, and only by the query that closes an account.
var onClosure = []string{"email", "emailVerified", "fullName", "deletedAt"}

const eraser = `"status" = 'DELETED', "deletedAt" = CURRENT_TIMESTAMP, "email" = NULL, "emailVerified" = false,
  "firstName" = NULL, "lastName" = NULL, "fullName" = NULL, "phone" = NULL,
  "suspendedEmail" = CASE WHEN "suspendedEmailVerified" THEN "suspendedEmail" END,`

// inserted and removed are the tables it adds rows to and deletes them from.
var (
	inserted = []string{"AuditLog", "ConsumerAddress", "ConsumerMarket"}
	removed  = []string{"ConsumerAddress", "ConsumerMarket"}
)

var (
	comment = regexp.MustCompile(`--[^\n]*`)
	update  = regexp.MustCompile(`(?s)UPDATE "(\w+)" SET (.*?)\s+WHERE`)
	upsert  = regexp.MustCompile(`(?s)INSERT INTO "(\w+)"[^;]*?DO UPDATE SET (.*?)(?:\s+RETURNING|;)`)
	other   = regexp.MustCompile(`(INSERT INTO|DELETE FROM) "(\w+)"`)
	column  = regexp.MustCompile(`(?:^|,)\s*"(\w+)" = `)
	toState = regexp.MustCompile(`"status" = '(\w+)'`)
)

func TestWritesOnlyItsColumns(t *testing.T) {
	files, err := filepath.Glob("queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no queries")
	}
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := comment.ReplaceAllString(string(b), "")
		for _, m := range other.FindAllStringSubmatch(src, -1) {
			if may := map[string][]string{"INSERT INTO": inserted, "DELETE FROM": removed}[m[1]]; !slices.Contains(may, m[2]) {
				t.Errorf("%s: %s: not this module's to do", f, m[0])
			}
		}
		for _, m := range append(update.FindAllStringSubmatch(src, -1), upsert.FindAllStringSubmatch(src, -1)...) {
			columns := []string{}
			for _, c := range column.FindAllStringSubmatch(m[2], -1) {
				columns = append(columns, c[1])
				if seen[m[1]+"."+c[1]] = true; !slices.Contains(ours[m[1]], c[1]) {
					t.Errorf("%s writes %s.%s, another writer's column", f, m[1], c[1])
				}
			}
			if !slices.Contains(columns, "updatedAt") {
				t.Errorf("%s: an UPDATE leaves updatedAt: %v", f, columns)
			}
			closes := strings.HasPrefix(strings.ReplaceAll(m[2], "\r", ""), eraser)
			if s := toState.FindStringSubmatch(m[2]); s != nil && s[1] == "DELETED" && !closes {
				t.Errorf("%s closes an account without erasing it: %s", f, m[2])
			}
			for _, c := range columns {
				if m[1] == "ConsumerAccount" && slices.Contains(onClosure, c) && !closes {
					t.Errorf("%s writes %s on an open account", f, c)
				}
			}
		}
	}
	for table, columns := range ours {
		for _, c := range columns {
			if !seen[table+"."+c] {
				t.Errorf("no query writes %s.%s: the list is wrong, or the test reads too little", table, c)
			}
		}
	}
}
