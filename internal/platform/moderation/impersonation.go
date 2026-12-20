package moderation

import (
	"regexp"
	"strings"
)

var knownBrands = []string{
	"McDonald's", "KFC", "Burger King", "Subway", "Starbucks", "Domino's Pizza",
	"Pizza Hut", "Taco Bell", "Wendy's", "Dunkin'", "Chipotle", "Popeyes",
	"Chick-fil-A", "Five Guys", "Nando's", "Papa John's", "Little Caesars",
	"Krispy Kreme", "Baskin-Robbins", "Costa Coffee", "Tim Hortons",
	"Shake Shack", "Carl's Jr", "Hardee's", "Jollibee", "Cinnabon",
	"Auntie Anne's", "Panda Express", "IHOP", "Denny's", "Olive Garden",
	"TGI Fridays", "Applebee's", "Wimpy", "Debonairs Pizza", "Steers",
	"Chicken Licken", "Galito's", "Java House", "Cold Stone Creamery",
}

const (
	editTolerance = 2
	// A substring match only counts for brand names of at least this many
	// normalised characters, so "Java" is not flagged for sitting in "Java House".
	minContainLen = 5
)

var (
	nonAlnum = regexp.MustCompile(`[^a-z0-9]`)
	accents  = strings.NewReplacer(
		"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a",
		"è", "e", "é", "e", "ê", "e", "ë", "e",
		"ì", "i", "í", "i", "î", "i", "ï", "i",
		"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o",
		"ù", "u", "ú", "u", "û", "u", "ü", "u",
	)
	leet1 = strings.NewReplacer("@", "a", "4", "a", "€", "e", "3", "e", "1", "i", "!", "i", "|", "i", "0", "o", "5", "s", "$", "s", "7", "t")
)

// normalise is the Express chain: lower-case, accents, common leetspeak, then
// anything but a-z0-9 removed.
func normalise(s string) string {
	return nonAlnum.ReplaceAllString(leet1.Replace(accents.Replace(strings.ToLower(s))), "")
}

type brand struct{ label, norm string }

var brands = func() []brand {
	out := make([]brand, len(knownBrands))
	for i, b := range knownBrands {
		out[i] = brand{b, normalise(b)}
	}
	return out
}()

func levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return len(b)
	}
	if b == "" {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr := make([]int, len(b)+1)
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(curr[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev = curr
	}
	return prev[len(b)]
}

// CheckImpersonation flags a display name that looks like a well-known food
// brand, or returns nil. The field is always displayName.
func CheckImpersonation(displayName string) *Flag {
	name := normalise(displayName)
	if len(name) < 3 {
		return nil
	}
	flag := func(label string) *Flag {
		return &Flag{Field: "displayName", Reason: ReasonImpersonation, Match: label}
	}
	for _, b := range brands {
		if name == b.norm {
			return flag(b.label)
		}
		if len(b.norm) >= minContainLen && (strings.Contains(name, b.norm) || strings.Contains(b.norm, name)) {
			return flag(b.label)
		}
		tol := editTolerance
		if len(b.norm) <= 4 {
			tol = 1 // "kfc" must not match every three-letter word
		}
		if d := len(name) - len(b.norm); d >= -tol && d <= tol && levenshtein(name, b.norm) <= tol {
			return flag(b.label)
		}
	}
	return nil
}
