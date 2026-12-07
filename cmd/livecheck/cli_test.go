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

// W3's stale cases follow assertGrantsUnchanged (Go: TestStaleGrantsConflict):
// after W4 completes the setup, an empty baseline is PERMISSION_SETUP_COMPLETED.
func TestStaleGrantCasesFollowTheConflictRule(t *testing.T) {
	for _, c := range staleGrantCases("k1", "k2") {
		want := "PERMISSIONS_CHANGED"
		if len(c.expected) == 0 {
			want = "PERMISSION_SETUP_COMPLETED"
		}
		if c.code != want {
			t.Errorf("expected %v: %q, want %q", c.expected, c.code, want)
		}
	}
}

// The 8F-2 rehearsal: A3's check decoded "id", but every entry is keyed
// "adminUserId", so it never found the admins it had just made unavailable.
func TestUnavailableIDsReadsA3Shape(t *testing.T) {
	src, err := os.ReadFile("../../internal/modules/iam/internal/realms/admin/identity/reviewers.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "`json:\"adminUserId\"`") {
		t.Fatal(`Go's A3 entry no longer has json:"adminUserId": update unavailableIDs`)
	}
	ids, err := unavailableIDs([]byte(`[{"adminUserId":"a1","firstName":"A","unavailableReason":"x","assignedApplicationCount":0},{"adminUserId":"a2"}]`))
	if err != nil || len(ids) != 2 || ids[0] != "a1" || ids[1] != "a2" {
		t.Fatalf("unavailableIDs = %v, %v", ids, err)
	}
	if _, err := unavailableIDs([]byte(`[{"id":"a1"}]`)); err == nil {
		t.Fatal(`an entry keyed "id" must be refused, not read as empty`)
	}
}
