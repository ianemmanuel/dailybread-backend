package readiness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestLabelsMatchRepoTypes holds Labels equal to
// FINANCIAL_READINESS_REASON_LABELS when the DailyBread repository is beside
// this one (as TestFixtureIsTheExpressCopy holds the rule's fixture).
func TestLabelsMatchRepoTypes(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "..", "..", "DailyBread", "packages", "types", "src", "enums", "finance.ts")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skip("the DailyBread repository is not beside this one")
	}
	src := string(b)
	start := strings.Index(src, "FINANCIAL_READINESS_REASON_LABELS")
	if start < 0 {
		t.Fatal("FINANCIAL_READINESS_REASON_LABELS not found in finance.ts")
	}
	block := src[start:]
	block = block[:strings.Index(block, "}")]
	entry := regexp.MustCompile(`(?m)^\s*([A-Z_]+):\s*"([^"]*)",?\s*$`)
	ts := map[string]string{}
	for _, m := range entry.FindAllStringSubmatch(block, -1) {
		ts[m[1]] = m[2]
	}
	if len(ts) == 0 {
		t.Fatal("parsed no labels from finance.ts")
	}
	for k, v := range ts {
		if Labels[k] != v {
			t.Errorf("%s: Go %q, TypeScript %q", k, Labels[k], v)
		}
	}
	for k := range Labels {
		if _, ok := ts[k]; !ok {
			t.Errorf("%s: in Go, not in TypeScript", k)
		}
	}
}

func TestDescribeKeepsOrderAndUnknownIsEmpty(t *testing.T) {
	got := Describe([]string{"PAYOUTS_DISABLED", "NOPE", "CURRENCY_INACTIVE"})
	want := []string{"merchant payouts disabled", "", "configured currency is inactive"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}
