package compliance_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestComplianceReadsNobodyElsesTables: a merchant's, an outlet's, a country's
// or a city's facts come from the module that owns them (ports.Merchants,
// ports.Countries), on the caller's transaction. The one exception is
// Compliance's own two columns on Outlet, in subjects.sql.
func TestComplianceReadsNobodyElsesTables(t *testing.T) {
	files, err := filepath.Glob("internal/store/queries/*.sql")
	if err != nil || len(files) < 6 {
		t.Fatalf("%d query files (%v): this looks in the wrong place", len(files), err)
	}
	comment := regexp.MustCompile(`(?m)--.*$`)
	foreign := regexp.MustCompile(`(?i)(?:FROM|JOIN|INTO|UPDATE|,)\s+"(MerchantAccount|MerchantApplication|MerchantMember|MerchantProfile|MerchantType|MerchantTypeCountry|Outlet|OutletApplication|OutletProfile|OperatingFormat|OperatingFormatCountry|OutletSuspension|MerchantSuspension|Country|City|MarketplaceArea|OperationalZone)"`)
	inGo := regexp.MustCompile(strings.Replace(foreign.String(), "|,", "", 1))
	own := []string{`SELECT "clearanceStatus"::text FROM "Outlet" WHERE "id" = @outlet_id;`,
		`UPDATE "Outlet"
SET "clearanceStatus" = @status::"OutletClearanceStatus", "clearanceUpdatedAt" = @now, "updatedAt" = @now
WHERE "id" = @outlet_id;`}
	seen := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.ReplaceAll(string(b), "\r\n", "\n")
		for _, o := range own {
			if strings.Contains(sql, o) {
				seen++
				sql = strings.ReplaceAll(sql, o, "")
			}
		}
		for _, m := range foreign.FindAllStringSubmatch(comment.ReplaceAllString(sql, ""), -1) {
			t.Errorf("%s reads %q: ask the module that owns it", f, m[1])
		}
	}
	if seen != len(own) {
		t.Errorf("found %d of Compliance's own %d statements on Outlet: update this test with them", seen, len(own))
	}
	// SQL in Go source would escape the scan above.
	err = filepath.WalkDir("internal", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.Contains(filepath.ToSlash(p), "/sqlc/") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err == nil && inGo.Match(b) {
			t.Errorf("%s names another module's table in SQL", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
