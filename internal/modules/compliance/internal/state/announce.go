package state

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/notices"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// announced is what a notice of a coming change keeps in its metadata: the
// notices themselves say what a subject has been told.
type announced struct {
	TypeID string    `json:"documentTypeId"`
	Name   string    `json:"documentName"`
	From   time.Time `json:"effectiveFrom"`
	// Change names the demand and its day; "" on a notice that calls one off.
	Change string `json:"change,omitempty"`
	// Replaces are the changes announced before that no longer come.
	Replaces []string `json:"replaces,omitempty"`
}

// name tells one coming change from another: a new day or new terms are news.
func (c Coming) name() string {
	r := c.Is
	return fmt.Sprintf("%s/%s/%s/%d/%t/%t", r.DocumentTypeID, c.From.UTC().Format(time.RFC3339Nano), r.Action, r.GraceDays, r.RequiresExpiry, r.LegallyMandatory)
}

// announce tells the merchant, once each, of the harder demands that are
// decided and not in force yet, and of announced ones that no longer come. It
// decides nothing: the demand takes effect on its day, told or not.
func (s *State) announce(ctx context.Context, tx *store.Tx) error {
	rows, err := tx.Q.AnnouncedChanges(ctx, sqlc.AnnouncedChangesParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID)})
	if err != nil {
		return err
	}
	told := map[string]announced{}
	for _, m := range rows {
		var a announced
		if err := json.Unmarshal(m, &a); err != nil {
			return err
		}
		for _, name := range a.Replaces {
			delete(told, name)
		}
		if a.Change != "" && a.From.After(s.EvaluatedAt) {
			told[a.Change] = a
		}
	}
	var fresh []Coming
	for _, c := range s.Coming {
		if _, known := told[c.name()]; known {
			delete(told, c.name())
		} else {
			fresh = append(fresh, c)
		}
	}
	send := func(a announced, title, msg string) error {
		return notices.Send(ctx, tx, s.notice("COMPLIANCE_REQUIREMENT_CHANGED", title, msg, map[string]any{"documentTypeId": a.TypeID, "documentName": a.Name,
			"effectiveFrom": a.From, "change": a.Change, "replaces": a.Replaces}), s.EvaluatedAt)
	}
	for _, c := range fresh {
		a := announced{TypeID: c.Is.DocumentTypeID, Name: c.Is.Name, From: c.From, Change: c.name()}
		title, msg := s.words(c)
		for name, was := range told { // told what is left: it no longer comes
			if was.TypeID == a.TypeID {
				a.Replaces = append(a.Replaces, name)
				delete(told, name)
			}
		}
		if len(a.Replaces) > 0 {
			msg += " This replaces what we told you before."
		}
		if err := send(a, title, msg); err != nil {
			return err
		}
	}
	for name, a := range told {
		day := s.moment(a.From)
		a.Change, a.Replaces = "", []string{name}
		if err := send(a, a.Name+": no change on "+day, fmt.Sprintf("The change to %s for %s that we announced for %s no longer applies. You do not need to do anything for it.",
			a.Name, s.subject(), day)); err != nil {
			return err
		}
	}
	return nil
}

// moment is an instant in the subject's zone; at midnight, the day alone.
func (s *State) moment(t time.Time) string {
	if l := t.In(s.Zone); l.Hour() != 0 || l.Minute() != 0 {
		return l.Format("2 January 2006 at 15:04")
	}
	return s.date(t)
}

// words say what changes, from when, what it takes, and what follows.
func (s *State) words(c Coming) (title, msg string) {
	r, day := c.Is, s.moment(c.From)
	title = r.Name + " is required from " + day
	say := []string{fmt.Sprintf("%s is required for %s from %s.", r.Name, s.subject(), day)}
	if c.Was.Required {
		title = r.Name + ": stricter rules from " + day
		say[0] = fmt.Sprintf("The rules on %s for %s get stricter from %s.", r.Name, s.subject(), day)
	}
	if r.LegallyMandatory && !c.Was.LegallyMandatory {
		say = append(say, "It is then required by law.")
	}
	if r.RequiresExpiry && (!c.Was.Required || !c.Was.RequiresExpiry) {
		say = append(say, "The document needs an expiry date.")
	}
	switch then := c.Then; {
	case then.Standing == rules.Approved:
		say = append(say, "The document we approved meets this: there is nothing to do now.")
	case then.Waived:
		say = append(say, "Your waiver still covers it on that day.")
	default:
		if then.Standing == rules.PendingReview {
			say = append(say, "The document you sent is waiting for our review.")
		} else {
			say = append(say, "Upload it now, so that we can review it in time.")
		}
		by := c.From
		if at := then.ConsequenceAt; at != nil && at.After(by) {
			by = *at
		}
		if then.Standing != rules.PendingReview || r.LegallyMandatory {
			need := "is not in order"
			if r.LegallyMandatory {
				need = "is not approved" // our review holds nothing off
			}
			say = append(say, fmt.Sprintf("If it %s by %s, %s.", need, s.moment(by), s.consequence(r.Action)))
		}
	}
	return title, strings.Join(say, " ")
}

func (s *State) consequence(action string) string {
	switch {
	case action == rules.SuspendMerchant:
		return "your account is suspended"
	case action == rules.SuspendOutlet:
		return "the outlet is suspended"
	case s.Kind == store.Outlet:
		return "the outlet stops taking orders"
	}
	return "your outlets stop taking orders"
}

// ComingFor is the next harder demand for a document type; nil: none.
func (s *State) ComingFor(typeID string) *Coming {
	if i := slices.IndexFunc(s.Coming, func(c Coming) bool { return c.Is.DocumentTypeID == typeID }); i >= 0 {
		return &s.Coming[i]
	}
	return nil
}
