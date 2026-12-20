// Package moderation is the platform's content screening for merchant
// profiles and outlets (merchant PLAN 1.7): a wordlist screen, a brand
// impersonation check and the flag type they share. It is a Go port of the
// Express backend's lib/moderation (bad-words provider and impersonation),
// held equal by testdata/golden.json, which was produced by running the
// Express code. Meals still screens in Express; this copy goes when it moves.
//
// words.txt is the blocklist of bad-words 4.0.0 (its own list plus
// badwords-list 2.0.1), both MIT-licensed, one word per line.
package moderation

import (
	_ "embed"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Reasons a check objects with.
const (
	ReasonInappropriate = "INAPPROPRIATE_CONTENT"
	ReasonImpersonation = "POSSIBLE_IMPERSONATION"
	ReasonDuplicateName = "DUPLICATE_DISPLAY_NAME"
)

// Flag is one thing a check objected to. Match is the offending token or
// brand when known.
type Flag struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
	Match  string `json:"match,omitempty"`
}

// Field is one free-text field to screen. Order is kept: flags come out in
// the order the fields went in.
type Field struct{ Name, Value string }

// maxScreenLength bounds a screen, in UTF-16 units as Express's slice does.
const maxScreenLength = 4000

//go:embed words.txt
var wordsFile string

// profane is the blocklist as one alternation. bad-words tests each word as
// \bword\b, case-insensitively, over the string; "any word matches" is the
// same question as one alternation matching, so a single pass answers it.
var profane = func() *regexp.Regexp {
	var alts []string
	for _, w := range strings.Split(wordsFile, "\n") {
		if w = strings.TrimSpace(w); w != "" {
			alts = append(alts, regexp.QuoteMeta(w))
		}
	}
	return regexp.MustCompile(`(?i)\b(?:` + strings.Join(alts, "|") + `)\b`)
}()

var tokenSplit = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func isProfane(s string) bool { return profane.MatchString(s) }

func truncate(s string) string {
	if u := utf16.Encode([]rune(s)); len(u) > maxScreenLength {
		return string(utf16.Decode(u[:maxScreenLength]))
	}
	return s
}

func offendingTokens(input string) []string {
	text := truncate(input)
	var hits []string
	seen := map[string]bool{}
	for _, tok := range tokenSplit.Split(text, -1) {
		if tok == "" || !isProfane(tok) {
			continue
		}
		if l := strings.ToLower(tok); !seen[l] {
			seen[l] = true
			hits = append(hits, l)
		}
	}
	// Multi-token and spacing-evasion cases the per-token pass misses.
	if len(hits) == 0 && isProfane(text) {
		hits = append(hits, "(obscured term)")
	}
	return hits
}

// ScreenText screens each field and returns an INAPPROPRIATE_CONTENT flag per
// offending token. An empty value is skipped. It never refuses anything: a
// caller records the flags and sends the content to review.
func ScreenText(fields ...Field) []Flag {
	var flags []Flag
	for _, f := range fields {
		if f.Value == "" {
			continue
		}
		for _, m := range offendingTokens(f.Value) {
			flags = append(flags, Flag{Field: f.Name, Reason: ReasonInappropriate, Match: m})
		}
	}
	return flags
}
