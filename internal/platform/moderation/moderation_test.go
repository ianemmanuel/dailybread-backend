package moderation

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type golden struct {
	Screen []struct {
		Input string `json:"input"`
		Flags []Flag `json:"flags"`
	} `json:"screen"`
	Impersonation []struct {
		Input string `json:"input"`
		Flag  *Flag  `json:"flag"`
	} `json:"impersonation"`
}

// TestParityWithExpress replays what the Express code (bad-words 4.0.0 and
// lib/moderation) answered for each input: same flags, same order.
func TestParityWithExpress(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Screen) < 300 || len(g.Impersonation) < 40 {
		t.Fatalf("golden file is too small: %d, %d", len(g.Screen), len(g.Impersonation))
	}
	flagged := 0
	for _, c := range g.Screen {
		got := ScreenText(Field{"name", c.Input}, Field{"bio", c.Input + " "})
		want := c.Flags
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		flagged++
		if !reflect.DeepEqual(got, want) {
			t.Errorf("screen %q:\n got %v\nwant %v", c.Input, got, want)
		}
	}
	if flagged < 100 {
		t.Fatalf("only %d inputs were flagged: the fixture does not exercise the filter", flagged)
	}
	hits := 0
	for _, c := range g.Impersonation {
		got := CheckImpersonation(c.Input)
		if !reflect.DeepEqual(got, c.Flag) {
			t.Errorf("impersonation %q: got %v want %v", c.Input, got, c.Flag)
		}
		if c.Flag != nil {
			hits++
		}
	}
	if hits < 10 {
		t.Fatalf("only %d impersonation hits in the fixture", hits)
	}
}

func TestListIsTheBadWordsList(t *testing.T) {
	n := 0
	for _, w := range strings.Split(wordsFile, "\n") {
		if w != "" {
			n++
		}
	}
	if n != 749 {
		t.Fatalf("words.txt has %d words, bad-words 4.0.0 has 749 unique", n)
	}
}

func TestEmptyAndCleanInputsAreNotFlagged(t *testing.T) {
	if f := ScreenText(Field{"name", ""}, Field{"bio", "Fresh bread daily"}); len(f) != 0 {
		t.Fatalf("flags: %v", f)
	}
	if CheckImpersonation("ab") != nil {
		t.Fatal("two characters never match")
	}
}
