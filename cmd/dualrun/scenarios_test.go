package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The 8F-2 cutover's third attempt: its DailyBread PR deletes
// create-super-admin.ts, and §8.2's dual run reported the CLI scenario as a
// difference (Express "made 0 Clerk calls"). With the file gone the scenario
// is retired, not compared; with it present it runs.
func TestCLIScenarioRetiresWithTheExpressCommand(t *testing.T) {
	root := t.TempDir()
	expressDir := filepath.Join(root, "apps", "backend")
	if err := os.MkdirAll(expressDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := cliRetired(expressDir); !strings.HasPrefix(got, "retired:") {
		t.Fatalf("without create-super-admin.ts: %q, want retired", got)
	}
	cmd := filepath.Join(expressDir, filepath.FromSlash(expressSuperadminCLI))
	if err := os.MkdirAll(filepath.Dir(cmd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cmd, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := cliRetired(expressDir); got != "" {
		t.Fatalf("with create-super-admin.ts: %q, want it run", got)
	}
	r := &runner{expressDir: expressDir}
	var found bool
	for _, sc := range r.scenarios() {
		if sc.name == cliScenario {
			found = true
			if why := r.retired(sc); why != "" {
				t.Fatalf("scenario retired with the command present: %q", why)
			}
		}
	}
	if !found {
		t.Fatal("no CLI scenario")
	}
	// Only the CLI scenario can retire, whatever the directory holds.
	_ = os.Remove(cmd)
	for _, sc := range r.scenarios() {
		if why := r.retired(sc); why != "" && sc.name != cliScenario {
			t.Errorf("%s retired: only the CLI scenario may be", sc.name)
		}
	}
}
