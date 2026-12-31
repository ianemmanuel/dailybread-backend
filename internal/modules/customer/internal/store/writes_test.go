package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The columns of "ConsumerAccount" this module writes (docs/table-ownership.md).
// The identity, the email and deletion are IAM's; "countryId" is Express's until
// Part 2; "fullName" is nobody's.
var ours = []string{"firstName", "lastName", "phone", "status", "suspendedAt", "suspensionReason", "suspendedEmail", "suspendedEmailVerified", "recreatedFromId", "updatedAt"}

var (
	comment = regexp.MustCompile(`--[^\n]*`)
	update  = regexp.MustCompile(`(?s)UPDATE "(\w+)" SET (.*?)\s+WHERE`)
	other   = regexp.MustCompile(`(?:INSERT INTO|DELETE FROM) "(\w+)"`)
	column  = regexp.MustCompile(`(?:^|,)\s*"(\w+)" = `)
	toState = regexp.MustCompile(`"status" = '(\w+)'`)
)

func TestWritesOnlyItsColumns(t *testing.T) {
	files, err := filepath.Glob("queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no queries")
	}
	seen := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := comment.ReplaceAllString(string(b), "")
		for _, m := range other.FindAllStringSubmatch(src, -1) {
			if !strings.HasPrefix(m[0], "INSERT") || m[1] != "AuditLog" {
				t.Errorf("%s: %s: this module only adds AuditLog rows, and removes nothing", f, m[0])
			}
		}
		for _, m := range update.FindAllStringSubmatch(src, -1) {
			if m[1] != "ConsumerAccount" {
				t.Errorf("%s writes %s", f, m[1])
			}
			columns := []string{}
			for _, c := range column.FindAllStringSubmatch(m[2], -1) {
				columns = append(columns, c[1])
				if seen++; !slices.Contains(ours, c[1]) {
					t.Errorf("%s writes %q, another writer's column", f, c[1])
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
	if seen < len(ours) {
		t.Fatalf("parsed %d columns: the test would pass vacuously", seen)
	}
}
