package clearance

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestOnlyComplianceWritesClearance holds the single-writer rule for
// Outlet.clearanceStatus and clearanceUpdatedAt: no query outside Compliance's
// own may assign them (an INSERT that omits them takes the fail-closed column
// default, PENDING_DOCUMENTS). Express's side is held by the DailyBread guard.
func TestOnlyComplianceWritesClearance(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..") // internal/
	assign := regexp.MustCompile(`(?is)(UPDATE\s+"Outlet"\s+SET[^;]*"clearance(Status|UpdatedAt)"\s*=|INSERT\s+INTO\s+"Outlet"\s*\([^)]*"clearance(Status|UpdatedAt)")`)
	n := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".sql") || strings.Contains(p, string(filepath.Separator)+"sqlc"+string(filepath.Separator)) {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n++
		if assign.Match(b) && !strings.Contains(filepath.ToSlash(p), "modules/compliance/internal/store/queries/") {
			t.Errorf("%s assigns Outlet.clearanceStatus or clearanceUpdatedAt: only Compliance writes them", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("scanned only %d query files: the guard is looking in the wrong place", n)
	}
}
