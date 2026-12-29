package library

import (
	"regexp"
	"strconv"
	"strings"
)

const mostCode = 60

var between = regexp.MustCompile(`[^A-Z0-9]+`)

// codeOf makes a reason's code from its first name: "Photo doesn't show it" is
// PHOTO_DOESN_T_SHOW_IT. The audit trail keeps codes, so one is never edited.
func codeOf(label string) string {
	c := between.ReplaceAllString(strings.ToUpper(label), "_")
	if c = strings.Trim(c, "_"); len(c) > mostCode {
		c = strings.TrimRight(c[:mostCode], "_")
	}
	if c == "" {
		return "REASON"
	}
	return c
}

// free is the first code from base that nobody has, in any country: a new reason
// never becomes another's version by accident.
func free(base string, taken map[string]bool) string {
	code := base
	for n := 2; taken[code] || code == Other; n++ {
		end := "_" + strconv.Itoa(n)
		code = base[:min(len(base), mostCode-len(end))] + end
	}
	return code
}
