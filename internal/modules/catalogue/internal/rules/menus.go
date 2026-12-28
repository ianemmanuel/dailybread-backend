package rules

import (
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Limits of a menu; the first three as the Express backend had them. The last
// two are no business rule: they bound one save.
const (
	MaxMenuName        = 60
	MaxMenuDescription = 300
	MaxMenuItems       = 300
	MaxMenuWindows     = 70
	MaxMenuDates       = 100
)

// Statuses of a menu.
const (
	Published = "PUBLISHED"
	Retired   = "RETIRED"
)

// MenuTransition checks a change of a menu's status by its merchant. Nothing
// returns to a draft, and nothing is deleted: a retired menu can be published again.
func MenuTransition(from, to string) error {
	switch {
	case to != Published && to != Retired:
		return bad("INVALID_STATUS_TRANSITION", "A menu can only be published or retired.")
	case from == to:
		return bad("ALREADY_IN_STATE", "This menu is already %s.", strings.ToLower(to))
	}
	return nil
}

// MenuReady checks a menu that is about to be published, or is: something on it,
// somewhere to be served, and a time. idle are the outlets that would never serve it.
func MenuReady(items, outlets int, idle []string) error {
	var missing []httpx.FieldError
	if items == 0 {
		missing = append(missing, httpx.FieldError{Field: "itemIds", Message: "Add at least one item that is on sale."})
	}
	if outlets == 0 {
		missing = append(missing, httpx.FieldError{Field: "outlets", Message: "Choose at least one outlet."})
	}
	if len(idle) > 0 {
		missing = append(missing, httpx.FieldError{Field: "schedule", Message: "Say when it is served at " + strings.Join(idle, ", ") + "."})
	}
	if len(missing) == 0 {
		return nil
	}
	e := bad("MENU_INCOMPLETE", "This menu isn't ready to be published yet.")
	e.Fields = missing
	return e
}
