package rules

import (
	"slices"
	"strings"
	"time"
)

// Content review statuses.
const (
	AutoApproved     = "AUTO_APPROVED"
	Flagged          = "FLAGGED"
	ManuallyApproved = "MANUALLY_APPROVED"
	ManuallyRejected = "MANUALLY_REJECTED"
)

// Why something is held.
const (
	FlagName        = "INAPPROPRIATE_NAME"
	FlagDescription = "INAPPROPRIATE_DESCRIPTION"
	FlagPortion     = "INAPPROPRIATE_PORTION"
	FlagIngredients = "INAPPROPRIATE_INGREDIENTS"
	FlagOption      = "INAPPROPRIATE_OPTION" // a choice of a group, or a part of a combo
	// FlagGroup is on an item while one of its groups is not cleared, so that the
	// item shows in the review queue.
	FlagGroup = "INAPPROPRIATE_MODIFIER"
	// FlagCopy: the words are those of something an admin has not cleared, so the
	// hold is inherited: copying a send-back does not undo it.
	FlagCopy = "MATCHES_UNRESOLVED_GROUP"
)

// ItemFlags are the reasons an item may carry; the admin list filters on them.
var ItemFlags = []string{FlagName, FlagDescription, FlagPortion, FlagIngredients, FlagOption, FlagGroup}

// Visible reports whether content with this review status is shown to customers.
// A group that is not takes its items with it: sold without it, a compulsory
// choice would silently be missing.
func Visible(status string) bool { return status == AutoApproved || status == ManuallyApproved }

// The headings customers read over what is on sale while its own words are held.
const (
	NeutralMenu    = "Menu"
	NeutralSection = "Other items"
	// Unsectioned is what is in no section.
	Unsectioned = "More"
)

// MenuHeading is what customers read for a menu's name: never words that were
// not cleared.
func MenuHeading(name, review string) string { return heading(name, NeutralMenu, review) }

// SectionHeading is as MenuHeading, for a section.
func SectionHeading(name, review string) string { return heading(name, NeutralSection, review) }

func heading(name, neutral, review string) string {
	if Visible(review) {
		return name
	}
	return neutral
}

// Review is an item's content review.
type Review struct {
	Status string
	Flags  []string
	// SentBack: a send-back message is still on it. On a FLAGGED item that means
	// "answered through its groups, waiting for an admin".
	SentBack bool
}

// GroupChange is what happened to the groups of an item.
type GroupChange struct {
	Blocked    bool // a live group on it is not visible
	Rescreened bool // the merchant changed a group's words: an answer to a send-back
}

// NextReview is an item's review after its groups changed, and whether it moved.
//
// Automatic statuses follow the reasons, except that an item answered after a
// send-back waits for an admin. An admin's approval gives way to a group that now
// blocks; an admin's send-back is answered by fixing the group it was about, and
// then goes back to the queue, never straight to approved.
func NextReview(r Review, c GroupChange) (Review, bool) {
	carried := slices.Contains(r.Flags, FlagGroup)
	next := Review{Status: r.Status, SentBack: r.SentBack, Flags: slices.Clone(r.Flags)}
	if c.Blocked && !carried {
		next.Flags = append(next.Flags, FlagGroup)
	}
	if !c.Blocked {
		next.Flags = slices.DeleteFunc(next.Flags, func(f string) bool { return f == FlagGroup })
	}
	switch r.Status {
	case AutoApproved, Flagged:
		next.Status = AutoApproved
		if (r.Status == Flagged && r.SentBack) || len(next.Flags) > 0 {
			next.Status = Flagged
		}
	case ManuallyApproved:
		if c.Blocked {
			next.Status = Flagged
		}
	case ManuallyRejected:
		if carried && (!c.Blocked || c.Rescreened) {
			next.Status = Flagged
		}
	}
	return next, next.Status != r.Status || !slices.Equal(next.Flags, r.Flags)
}

// Approvable refuses an item while a group of it is unresolved: the verdict on
// a group is the group's, which other items may use too.
func Approvable(unresolved []string) error {
	if len(unresolved) == 0 {
		return nil
	}
	q := make([]string, len(unresolved))
	for i, n := range unresolved {
		q[i] = `"` + n + `"`
	}
	return conflict("MODIFIER_GROUP_UNRESOLVED", "Resolve %s before approving this item.", strings.Join(q, ", "))
}

// Merchant statuses of an item.
const (
	Draft    = "DRAFT"
	Active   = "ACTIVE"
	Archived = "ARCHIVED"
)

// MerchantTransition checks a change of an item's status by its merchant.
func MerchantTransition(from, to string) error {
	switch {
	case from == to:
		return bad("ALREADY_IN_STATE", "This item is already %s.", strings.ToLower(to))
	case (from == Draft && to == Active) || (from == Active && to == Archived) || (from == Archived && to == Active):
		return nil
	case to != Active && to != Archived:
		return bad("INVALID_STATUS_TRANSITION", "An item can only be put on the menu or archived.")
	}
	return conflict("INVALID_STATUS_TRANSITION", "A %s item can't be made %s.", strings.ToLower(from), strings.ToLower(to))
}

// Platform statuses.
const (
	Suspended = "SUSPENDED"
	Banned    = "BANNED"
)

// Sanction names a change of the platform's status of an item, or refuses it. A
// ban is lifted by its own act, never downgraded.
func Sanction(from, to string) (action string, err error) {
	if from == to {
		return "", bad("ALREADY_IN_STATE", "This item is already %s", strings.ToLower(to))
	}
	switch [2]string{from, to} {
	case [2]string{Active, Suspended}:
		return "suspend", nil
	case [2]string{Suspended, Active}:
		return "reinstate", nil
	case [2]string{Active, Banned}, [2]string{Suspended, Banned}:
		return "ban", nil
	case [2]string{Banned, Active}:
		return "unban", nil
	}
	if from == Banned {
		return "", conflict("INVALID_STATUS_TRANSITION", "A banned item can only be unbanned")
	}
	return "", bad("INVALID_STATUS_TRANSITION", "Choose ACTIVE, SUSPENDED or BANNED")
}

// Offering is the platform's hold on one item at one outlet: two independent
// controls, neither touching what the merchant set.
type Offering struct {
	Status      string // the platform's
	SuspendedAt *time.Time
	HiddenAt    *time.Time
	Removed     bool // the merchant no longer offers it there
}

// Control applies hide, unhide, suspend or reinstate. An offering the merchant
// withdrew is not taken down, but a control on it can be lifted: offering the
// item there again brings back the row with its controls.
func (o Offering) Control(action string, now time.Time) (Offering, error) {
	if (action == "hide" || action == "suspend") && o.Removed {
		return o, conflict("LISTING_REMOVED", "The merchant no longer offers this item here, so there is nothing to take down")
	}
	switch action {
	case "hide":
		if o.HiddenAt != nil {
			return o, bad("ALREADY_IN_STATE", "This offering is already hidden")
		}
		o.HiddenAt = &now
	case "unhide":
		if o.HiddenAt == nil {
			return o, bad("ALREADY_IN_STATE", "This offering is not hidden")
		}
		o.HiddenAt = nil
	case "suspend":
		if o.Status == Suspended {
			return o, bad("ALREADY_IN_STATE", "This offering is already suspended")
		}
		if o.Status != Active {
			return o, conflict("INVALID_STATUS_TRANSITION", "A %s offering cannot be suspended", strings.ToLower(o.Status))
		}
		o.Status, o.SuspendedAt = Suspended, &now
	case "reinstate":
		if o.Status != Suspended {
			return o, conflict("INVALID_STATUS_TRANSITION", "Only a suspended offering can be reinstated")
		}
		o.Status, o.SuspendedAt = Active, nil
	default:
		return o, bad("INVALID_FIELD", "Unknown action")
	}
	return o, nil
}

// Item is what an offering's visibility depends on, of its item.
type Item struct {
	Deleted       bool
	Status        string // the merchant's
	AdminStatus   string // the platform's
	Review        string
	GroupUnsolved bool
	// Incomplete: a combo one of whose compulsory parts has nothing its outlet sells.
	Incomplete bool
	// OffMenu: its outlet sells what is on its published menus, and none has it.
	OffMenu bool
	// SectionHidden: its outlet does not show the section it is in.
	SectionHidden bool
}

// Blockers explains why a customer cannot be shown an offering, clause by clause
// of the listable rule (store/queries/sellable.sql decides; a test holds the two
// equal). Sold out is not one: a sold-out item is still shown.
func (o Offering) Blockers(i Item) []string {
	out := []string{}
	add := func(when bool, why string) {
		if when {
			out = append(out, why)
		}
	}
	add(o.Removed, "LISTING_REMOVED")
	add(i.Deleted, "DISH_DELETED")
	add(i.Status == Draft, "DISH_DRAFT")
	add(i.Status == Archived, "DISH_ARCHIVED")
	add(i.AdminStatus == Suspended, "DISH_SUSPENDED")
	add(i.AdminStatus == Banned, "DISH_BANNED")
	add(i.Review == ManuallyRejected, "DISH_SENT_BACK")
	add(i.Review == Flagged, "DISH_UNDER_REVIEW")
	add(i.GroupUnsolved, "OPTIONS_UNRESOLVED")
	add(i.Incomplete, "COMBO_INCOMPLETE")
	add(o.Status != Active, "LISTING_SUSPENDED")
	add(o.HiddenAt != nil, "LISTING_HIDDEN")
	add(i.SectionHidden, "SECTION_HIDDEN")
	add(i.OffMenu, "NOT_ON_MENU")
	return out
}
