package readiness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// testdata/cases.json is a copy of the Express backend's
// finance.readiness.cases.json: generated inputs with the EXPECTED answer
// computed by the TypeScript rule, which stays the authority until Finance
// moves to Go. Regenerate it there (finance.readiness.cases.test.ts), copy it
// here in the same piece of work.

type fixtureCase struct {
	Name       string    `json:"name"`
	Production bool      `json:"production"`
	Inputs     Inputs    `json:"inputs"`
	Expected   Readiness `json:"expected"`
}

func loadCases(t *testing.T) []fixtureCase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []fixtureCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 100 {
		t.Fatalf("only %d cases", len(cases))
	}
	return cases
}

// normal makes nil and empty reason lists equal (TypeScript always has []).
func normal(r Readiness) Readiness {
	for _, p := range []*[]string{&r.Reasons, &r.Collection.Reasons, &r.Payout.Reasons, &r.BankVerification.Reasons} {
		if *p == nil {
			*p = []string{}
		}
	}
	return r
}

func TestComputeMatchesTheTypeScriptRule(t *testing.T) {
	for _, c := range loadCases(t) {
		got := normal(Compute("country-1", c.Inputs, c.Production))
		if want := normal(c.Expected); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.Name, got, want)
		}
	}
}

// TestFixtureIsTheExpressCopy compares with the Express backend's file when
// the workspace has it beside this repository (CI has only this one).
func TestFixtureIsTheExpressCopy(t *testing.T) {
	express := filepath.Join("..", "..", "..", "..", "..", "..", "DailyBread", "apps", "backend", "src",
		"modules", "finance", "services", "finance.readiness.cases.json")
	theirs, err := os.ReadFile(express)
	if os.IsNotExist(err) {
		t.Skip("the DailyBread repository is not beside this one")
	}
	if err != nil {
		t.Fatal(err)
	}
	ours, err := os.ReadFile(filepath.Join("testdata", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	crlf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	if !bytes.Equal(crlf(ours), crlf(theirs)) {
		t.Fatal("testdata/cases.json differs from the Express backend's finance.readiness.cases.json: copy it over")
	}
}
