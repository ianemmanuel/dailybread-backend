// Package rules is Catalogue's pure rules (docs/menu, architecture §§5-8): what
// an item, a group, an add-on and an offering may be, what a shared change
// touches, and how reviews and sanctions move. No I/O. Most are ports of the
// Express backend's modules/meals/lib, with their unit cases.
package rules

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Limits. The merchant app reads them from the catalogue context.
const (
	MaxName             = 80
	MaxDescription      = 500
	MaxPortion          = 60
	MaxIngredients      = 1000
	MaxCuisines         = 3
	MaxDietaryTags      = 6
	MaxDishTypes        = 3 // the database holds it too
	MaxImages           = 6
	MaxPrepMinutes      = 240
	MaxGroupsPerItem    = 10
	MaxChoicesPerGroup  = 30
	MaxGroupName        = 60
	MaxGroupDescription = 200
	MaxChoiceName       = 60
	MaxAddOnName        = 60
	MaxAddOnDescription = 200
	MaxSectionName      = 60
	// MaxPriceMinor is no business rule: it stops a typo from becoming a price.
	MaxPriceMinor = 100_000_000
)

func bad(code, format string, args ...any) *httpx.Error {
	return httpx.NewError(http.StatusBadRequest, code, fmt.Sprintf(format, args...))
}

func conflict(code, format string, args ...any) *httpx.Error {
	return httpx.NewError(http.StatusConflict, code, fmt.Sprintf(format, args...))
}

// Name trims a required name of at most max characters. what names its owner in the message.
func Name(v, what string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", bad("MISSING_FIELDS", "%s needs a name.", what)
	}
	if utf8.RuneCountInString(v) > max {
		return "", bad("INVALID_NAME", "That name is too long. Keep it to %d characters.", max)
	}
	return v, nil
}

// Text trims an optional text; blank is none.
func Text(v *string, what string, max int) (*string, error) {
	if v == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(s) > max {
		return nil, bad("INVALID_FIELD", "%s is too long. Keep it to %d characters.", what, max)
	}
	return &s, nil
}

// Price checks an item's or an outlet's price, in minor units.
func Price(v *int) (int, error) {
	switch {
	case v == nil:
		return 0, bad("INVALID_PRICE", "A menu item needs a price.")
	case *v <= 0:
		return 0, bad("INVALID_PRICE", "A menu item needs a price above zero.")
	case *v > MaxPriceMinor:
		return 0, bad("INVALID_PRICE", "That price looks wrong. Please check it.")
	}
	return *v, nil
}

// ExtraPrice checks an add-on's price, its own or a group's: zero is a price.
func ExtraPrice(v *int) (int, error) {
	if v == nil || *v < 0 {
		return 0, bad("INVALID_PRICE", "An add-on needs a price of zero or more.")
	}
	if *v > MaxPriceMinor {
		return 0, bad("INVALID_PRICE", "That price looks wrong. Please check it.")
	}
	return *v, nil
}

// Difference checks what one of a group's own choices adds to an item's price; it
// may take something off.
func Difference(v *int) (int, error) {
	if v == nil {
		return 0, bad("INVALID_PRICE", "Each choice needs a price difference, zero if it costs nothing extra.")
	}
	if *v > MaxPriceMinor || *v < -MaxPriceMinor {
		return 0, bad("INVALID_PRICE", "That price looks wrong. Please check it.")
	}
	return *v, nil
}

// PrepMinutes checks an item's optional preparation time.
func PrepMinutes(v *int) error {
	if v != nil && (*v < 1 || *v > MaxPrepMinutes) {
		return bad("INVALID_PREP_TIME", "Preparation time is between 1 and %d minutes. Leave it empty to say nothing.", MaxPrepMinutes)
	}
	return nil
}

// Tags removes repeats from a selection of at most max.
func Tags(ids []string, max int, what string) ([]string, error) {
	out := Unique(ids)
	if len(out) > max {
		return nil, bad("TOO_MANY_TAGS", "You can pick up to %d %s.", max, what)
	}
	return out, nil
}

// Unique keeps the first of each id, in order; never nil.
func Unique(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Fold is how names are compared: without case or surrounding space.
func Fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

var spaces = regexp.MustCompile(`\s+`)

// normal is text as moderation compares it: also blind to repeated spaces.
func normal(s string) string { return spaces.ReplaceAllString(Fold(s), " ") }

// Ordering checks that submitted is the whole list in a new order: a partial
// one would leave the rest in no defined place.
func Ordering(submitted, expected []string) error {
	if len(Unique(submitted)) != len(submitted) {
		return bad("DUPLICATE_IN_ORDER", "The same entry appears twice in that order.")
	}
	for _, id := range submitted {
		if !slices.Contains(expected, id) {
			return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "One of those entries doesn't exist")
		}
	}
	if len(submitted) != len(expected) {
		return bad("INCOMPLETE_ORDER", "Send the whole list in its new order, not just the parts that moved.")
	}
	return nil
}
