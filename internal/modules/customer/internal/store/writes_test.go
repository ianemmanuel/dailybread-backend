package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// The columns this module writes (docs/table-ownership.md). Of "ConsumerAccount" the
// identity, the email and deletion are IAM's, and "fullName" is nobody's; the other two
// tables are this module's alone.
var ours = map[string][]string{
	"ConsumerAccount": {"firstName", "lastName", "phone", "status", "suspendedAt", "suspensionReason", "suspendedEmail", "suspendedEmailVerified", "recreatedFromId", "updatedAt"},
	"ConsumerAddress": {"label", "addressLine1", "addressLine2", "city", "postalCode", "countryId", "latitude", "longitude", "deliveryInstructions", "updatedAt"},
	"ConsumerMarket":  {"isDefault", "defaultAddressId", "lastSelectedAt", "chosenAt", "updatedAt"},
}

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
			if s := toState.FindStringSubmatch(m[2]); s != nil && s[1] == "DELETED" {
				t.Errorf("%s deletes an account: that is IAM's", f)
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
