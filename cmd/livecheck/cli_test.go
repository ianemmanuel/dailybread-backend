package main

import (
	"os"
	"strings"
	"testing"
)

// The 8F-2 cutover's second live run failed here: the check looked for
// "already active", but cmd/superadmin says "An active admin user already
// exists for …". The CLI was right; the check had never been run against it.
func TestCLIRefusalMatchesSuperadmin(t *testing.T) {
	src, err := os.ReadFile("../superadmin/main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), cliActiveRefusal) {
		t.Fatalf("cmd/superadmin no longer prints %q: update cliActiveRefusal to its refusal text", cliActiveRefusal)
	}
}
