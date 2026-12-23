package requirements

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
)

// Creating, adding and editing a rule all validate the same body.
func TestTheLawTakesNoGraceFromAnyInput(t *testing.T) {
	days := func(n int) *int { return &n }
	has := func(b ruleBody) bool {
		for _, e := range b.Validate() {
			if e.Field == "gracePeriodDays" {
				return true
			}
		}
		return false
	}
	if !has(ruleBody{LegallyMandatory: true, GraceDays: days(1)}) {
		t.Error("a legal requirement was given a grace period")
	}
	b := ruleBody{LegallyMandatory: true}
	if has(b) || has(ruleBody{LegallyMandatory: true, GraceDays: days(0)}) || has(ruleBody{GraceDays: days(30)}) {
		t.Error("refused where nothing is wrong")
	}
	if !(func() bool {
		for _, e := range (&typeBody{Rule: &ruleBody{LegallyMandatory: true, GraceDays: days(5)}}).Validate() {
			if e.Field == "gracePeriodDays" {
				return true
			}
		}
		return false
	})() {
		t.Error("given with a new document type")
	}
}

func TestWhoLoosensTheLaw(t *testing.T) {
	why := strings.Repeat("because ", 4)
	writer := ports.Admin{Perms: admintest.PermissionSet(iam.PermSettingsDocumentsWrite)}
	policy := ports.Admin{Perms: admintest.PermissionSet(iam.PermSettingsDocumentsWrite, iam.PermSettingsDocumentsLegalPolicy)}
	if err := authorised(writer, true, why); !errors.Is(err, errLegalPolicy) {
		t.Errorf("document settings write is enough: %v", err)
	}
	if err := authorised(policy, true, "short"); !errors.Is(err, errJustify) {
		t.Errorf("five characters are enough: %v", err)
	}
	if err := authorised(policy, true, why); err != nil {
		t.Error(err)
	}
	// A requirement of our own needs no legal permission, and the same words.
	if err := authorised(writer, false, why); err != nil {
		t.Error(err)
	}
	if err := authorised(writer, false, "short"); !errors.Is(err, errJustify) {
		t.Errorf("five characters are enough: %v", err)
	}
}

func TestChangedVersions(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return now.AddDate(0, 0, n) }
	to := day(10)
	law := rules.Version{Version: 1, Required: true, LegallyMandatory: true, Severity: "MEDIUM", Action: rules.Warn, VerificationMethod: "MANUAL", From: day(-100)}
	softer := law
	softer.LegallyMandatory = false

	// In force, ended now.
	if at, lost := rules.LegalLoss([]rules.Version{law}, changed([]rules.Version{law}, now, nil, now), now); !lost || !at.Equal(now) {
		t.Errorf("ended: %v at %s", lost, at)
	}
	// In force until day 10, when an agreed softer version follows. Bringing that
	// forward takes the law away earlier; ending it takes away what still is.
	first, second := law, softer
	first.To, second.Version, second.From = &to, 2, to
	vs := []rules.Version{first, second}
	if at, lost := rules.LegalLoss(vs, changed(vs, day(3), &softer, now), now); !lost || !at.Equal(day(3)) {
		t.Errorf("brought forward: %v at %s", lost, at)
	}
	if _, lost := rules.LegalLoss(vs, changed(vs, day(20), &softer, now), now); lost {
		t.Error("putting the softer one off loses nothing")
	}
	if at, lost := rules.LegalLoss(vs, changed(vs, now, nil, now), now); !lost || !at.Equal(now) {
		t.Errorf("the scheduled one ended, and the legal one in force with it: %v at %s", lost, at)
	}
	if vs[0].To != &to || vs[1].To != nil {
		t.Error("the versions read were changed")
	}
	if !standing(law, now) || !standing(first, now) || standing(softer, now) || standing(first, day(10)) {
		t.Error("which legal requirement still stands")
	}
}
