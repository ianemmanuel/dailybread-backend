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

// The route manifest snapshot decides which route scenarios still have an
// Express side: IAM's since the 8F-2 cutover, the country writes' after
// geography slice 4. Without a snapshot nothing retires.
func TestRouteScenariosRetireWithTheirExpressRoutes(t *testing.T) {
	expressDir := t.TempDir()
	if iamRetired(expressDir) != "" || countryRetired(expressDir) != "" {
		t.Fatal("retired without a snapshot")
	}
	snap := filepath.Join(expressDir, filepath.FromSlash(routeSnapshotFile))
	if err := os.MkdirAll(filepath.Dir(snap), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(snap, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("  \"GET /users  admin_users:profiles:read\",\n  \"PATCH /countries/:countryRef/activate  settings:geography:write\",\n")
	if iamRetired(expressDir) != "" || countryRetired(expressDir) != "" {
		t.Fatal("retired with both route sets present")
	}
	write("  \"PATCH /countries/:countryRef/activate  settings:geography:write\",\n")
	if !strings.HasPrefix(iamRetired(expressDir), "retired:") || countryRetired(expressDir) != "" {
		t.Fatal("IAM should retire, the country writes should run")
	}
	write("  \"GET /countries/:countryRef/cities  settings:geography:read\",\n")
	if !strings.HasPrefix(countryRetired(expressDir), "retired:") {
		t.Fatal("the country writes should retire")
	}
}
