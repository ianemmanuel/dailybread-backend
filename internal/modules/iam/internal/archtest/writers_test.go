package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// soleWriters are the tables Go writes alone, each with the one place in
// Go allowed to write it (relative to the repository's internal/;
// docs/table-ownership.md, "Go only"): the admin identity tables and the
// permission catalog since the 8F-2 cutover, Country since geography slice 4,
// MarketplaceArea and GeographyRevision since slice 5, OperationalZone since slice 6, GeographicRestriction since slice 7, City since slice 11;
// Merchant Management's Part 1 tables (merchant PLAN 1.10).
var soleWriters = []struct {
	tables []string
	root   string
}{
	{[]string{"AdminUser", "AdminUserScope", "AdminUserPermission", "AdminPermissionSetup",
		"AdminPermission", "AdminRole", "AdminRolePermission"}, "modules/iam/internal/realms/admin/"},
	{[]string{"Country", "City", "MarketplaceArea", "GeographyRevision", "OperationalZone", "GeographicRestriction"}, "modules/geography/internal/store/"},
	{[]string{"MerchantMember", "MerchantMemberOutlet", "MerchantInvitation", "MerchantInvitationOutlet",
		"MerchantSuspension", "OutletSuspension", "LegalEntity",
		"OutletProfile", "OutletProfileBusinessCategory", "OutletProfileCuisine"}, "modules/merchant/internal/store/"},
}

// writeRe matches a SQL write to one of tables, quoted as in Go source
// (`"AdminUser"` inside a raw string, or \"AdminUser\" in an interpreted
// one). The closing quote keeps AdminUser from matching AdminUserScope.
func writeRe(tables []string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+\\?"(` + strings.Join(tables, "|") + `)\\?"`)
}

// TestGoIsTheSoleWriterOf: within the Go backend, only each table's root
// writes it. With DailyBread's guard tests (no Express or packages/database
// write), that makes Go, and in Go that one package, the table's one
// writer. Test files are exempt (their writes roll back); harness fixtures
// live under cmd/, outside this walk.
func TestGoIsTheSoleWriterOf(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(internalDir(t)))) // iam/internal → the repository's internal/
	for _, sw := range soleWriters {
		re := writeRe(sw.tables)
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
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				if !strings.HasPrefix(rel, sw.root) {
					t.Errorf("%s: %s %q outside %s (docs/table-ownership.md: Go only)", rel, m[1], m[2], sw.root)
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
		for _, tbl := range sw.tables {
			if !writers[tbl] {
				t.Errorf("found no write to %s under %s: the test would pass vacuously", tbl, sw.root)
			}
		}
	}
}

// A guard on the guard: the pattern sees both quoting styles and no prefix match.
func TestAdminWritePattern(t *testing.T) {
	adminWriteRe := writeRe(soleWriters[0].tables)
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

// TestGeographyRevisionIsAppendOnly: the history table is only ever inserted
// into (Go ADR-0003 §2.7). No UPDATE or DELETE of it exists anywhere in Go,
// test files included.
func TestGeographyRevisionIsAppendOnly(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(internalDir(t))))
	re := regexp.MustCompile(`(?i)(UPDATE|DELETE\s+FROM)\s+\\?"GeographyRevision\\?"`)
	inserts := 0
	insertRe := writeRe([]string{"GeographyRevision"})
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) {
			return err
		}
		if strings.HasSuffix(path, "writers_test.go") {
			return nil // this file names the pattern
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllString(string(b), -1) {
			t.Errorf("%s: %s: GeographyRevision is append-only", path, m)
		}
		inserts += len(insertRe.FindAllString(string(b), -1))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if inserts == 0 {
		t.Error("found no INSERT INTO GeographyRevision: the test would pass vacuously")
	}
}

// TestGeographicRestrictionsAreNeverDeleted: restrictions are kept for
// history (Go ADR-0003 §4.3). No DELETE of the table exists anywhere in Go.
func TestGeographicRestrictionsAreNeverDeleted(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(internalDir(t))))
	re := regexp.MustCompile(`(?i)DELETE\s+FROM\s+\\?"GeographicRestriction\\?"`)
	insertRe := writeRe([]string{"GeographicRestriction"})
	inserts := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) {
			return err
		}
		if strings.HasSuffix(path, "writers_test.go") {
			return nil // this file names the pattern
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllString(string(b), -1) {
			t.Errorf("%s: %s: GeographicRestriction rows are never deleted", path, m)
		}
		inserts += len(insertRe.FindAllString(string(b), -1))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if inserts == 0 {
		t.Error("found no INSERT INTO GeographicRestriction: the test would pass vacuously")
	}
}

// TestCitiesAreNeverDeleted: a City is referenced by outlets, document types,
// admin scopes and the legacy zone tables (several ON DELETE CASCADE), so Go
// offers no delete (geography slice 11, decision D5). No DELETE of the table
// exists anywhere in Go.
func TestCitiesAreNeverDeleted(t *testing.T) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(internalDir(t))))
	re := regexp.MustCompile(`(?i)DELETE\s+FROM\s+\\?"City\\?"`)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql")) {
			return err
		}
		if strings.HasSuffix(path, "writers_test.go") {
			return nil // this file names the pattern
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllString(string(b), -1) {
			t.Errorf("%s: %s: City rows are never deleted by Go", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
