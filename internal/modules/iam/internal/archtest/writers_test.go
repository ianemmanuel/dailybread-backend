package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// adminTables are the tables Go has written alone since the 8F-2 cutover:
// the admin identity tables and the permission catalog
// (docs/table-ownership.md, "Go only").
var adminTables = []string{
	"AdminUser", "AdminUserScope", "AdminUserPermission", "AdminPermissionSetup",
	"AdminPermission", "AdminRole", "AdminRolePermission",
}

// adminWriteRe matches a SQL write to one of adminTables, quoted as in Go
// source (`"AdminUser"` inside a raw string, or \"AdminUser\" in an
// interpreted one). The closing quote keeps AdminUser from matching
// AdminUserScope.
var adminWriteRe = regexp.MustCompile(`(?i)(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+\\?"(` +
	strings.Join(adminTables, "|") + `)\\?"`)

// writerRoot (relative to the repository's internal/) is the one place allowed to write adminTables.
const writerRoot = "modules/iam/internal/realms/admin/"

// TestGoIsTheSoleWriterOf: within the Go backend, only IAM's admin realm
// writes the admin identity tables and the catalog. With DailyBread's guard
// test (no Express or packages/database write), that makes Go, and in Go
// the admin realm, their one writer. Test files are exempt (their writes
// roll back); harness fixtures live under cmd/, outside this walk.
func TestGoIsTheSoleWriterOf(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(internalDir(t)))) // iam/internal → the repository's internal/
	writers := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(path, "_test.go") || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		for _, m := range adminWriteRe.FindAllStringSubmatch(string(b), -1) {
			if !strings.HasPrefix(rel, writerRoot) {
				t.Errorf("%s: %s %q outside %s (docs/table-ownership.md: Go only, the admin realm)", rel, m[1], m[2], writerRoot)
				continue
			}
			writers[m[2]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Every table has its writer here; otherwise the walk or the pattern is wrong.
	for _, tbl := range adminTables {
		if !writers[tbl] {
			t.Errorf("found no write to %s under %s: the test would pass vacuously", tbl, writerRoot)
		}
	}
}

// A guard on the guard: the pattern sees both quoting styles and no prefix match.
func TestAdminWritePattern(t *testing.T) {
	for src, want := range map[string]string{
		`UPDATE "AdminUser" SET "status" = $1`:                    "AdminUser",
		`INSERT INTO \"AdminUserScope\" (\"id\")`:                 "AdminUserScope",
		"delete from \"AdminRolePermission\" WHERE \"roleId\"=$1": "AdminRolePermission",
		`SELECT * FROM "AdminUser"`:                               "",
		`UPDATE "AdminUserX" SET`:                                 "",
	} {
		got := ""
		if m := adminWriteRe.FindStringSubmatch(src); m != nil {
			got = m[2]
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
}
