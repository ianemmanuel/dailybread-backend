package geo

import (
	"testing"
)

// TestLocaleCompare: every expected value was printed by Node 22's
// String.prototype.localeCompare (ICU, en-US), the runtime Express uses.
func TestLocaleCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"a", "b", -1}, {"B", "a", 1}, {"a", "A", -1}, {"A", "a", 1}, {"a", "a", 0},
		{"Mombasa", "Nairobi", -1}, {"nairobi", "Nakuru", -1}, {"ab", "aB", -1}, {"a", "ab", -1},
		{"1", "a", -1}, {"-", "1", -1}, {" ", "-", -1}, {"Zone 2", "Zone-2", -1},
		{"2026-01-02T00:00:00.000Z", "2026-01-10T00:00:00.000Z", -1}, {"", "2026", -1},
		{"Karen-Langata", "Karen Langata", 1}, {"_a", "-a", -1}, {"a-b", "ab", -1}, {"ab", "a-c", 1},
		{"co-op", "coop", -1}, {"Zone10", "Zone9", -1}, {"x(y)", "x y", 1}, {"$5", "5", -1}, {"a~", "a|", 1},
	} {
		if got := LocaleCompare(c.a, c.b); got != c.want {
			t.Errorf("LocaleCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
