package requirements

import (
	"context"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// Two kinds of change are more than an edit. Both need a justification and the
// acknowledgement of whom they reach, and take effect with notice (impact.go):
//
//   - taking away, loosening or newly imposing what the law requires is a
//     decision about legal policy. It needs its own permission and a day's
//     notice, during which adding a requirement back leaves no gap;
//   - asking more of merchants already trading, in a way that can stop them,
//     takes two weeks' notice.
//
// A document type is not deactivated, nor its scope changed, over a legal
// requirement that still stands: that is loosened one rule at a time.

const (
	// LegalNotice is the least notice of a change to legal policy.
	LegalNotice = 24 * time.Hour
	// TighteningNoticeDays is the least notice, in the country's calendar days,
	// of a requirement of our own that comes to act on merchants harder or sooner.
	TighteningNoticeDays = 14
	// JustificationLen is the least a justification is written in.
	JustificationLen = 20
)

var (
	errLegalPolicy = refuse(403, "LEGAL_POLICY_PERMISSION_REQUIRED", "Changing what the law requires of merchants needs the legal policy permission.")
	errJustify     = refuse(400, "JUSTIFICATION_REQUIRED", "Justify this change in at least 20 characters")
	errImpact      = refuse(409, "IMPACT_NOT_ACKNOWLEDGED", "Review how many merchants and outlets this reaches and confirm it. The numbers may have changed since you looked.")
	errNotice      = refuse(400, "LEGAL_NOTICE_REQUIRED", "A change to what the law requires takes effect from 24 hours ahead at the earliest")
	errTooSoon     = refuse(400, "NOTICE_REQUIRED", "This can stop merchants who trade today, so it takes effect from 14 days ahead at the earliest")
	errLegalStands = refuse(409, "LEGAL_REQUIREMENT_IN_FORCE", "The law requires this document. End its legal requirements first, each with its own justification.")
)

// Reach is how many live merchants and outlets a requirement reaches.
type Reach struct {
	Merchants int `json:"merchants"`
	Outlets   int `json:"outlets"`
}

func version(r sqlc.RulesOfTypesRow) rules.Version {
	return rules.Version{ID: r.ID, RuleID: r.RuleId, Version: int(r.Version), CityID: r.CityId.String, MerchantTypeID: r.MerchantTypeId.String,
		OperatingFormatID: r.OperatingFormatId.String, Required: r.IsRequired, LegallyMandatory: r.LegallyMandatory, RequiresExpiry: r.RequiresExpiry,
		VerificationMethod: r.VerificationMethod, Severity: r.Severity, Action: r.EnforcementAction, GraceDays: int(r.GracePeriodDays), From: r.EffectiveFrom.Time, To: store.Time(r.EffectiveTo)}
}

// changed is a rule's versions as closing the last one at at, and following it
// by next (nil: by nothing), would leave them: what end, EndRule and the insert
// do. A rule without versions is a new one.
func changed(vs []rules.Version, at time.Time, next *rules.Version, now time.Time) []rules.Version {
	if len(vs) == 0 {
		n := *next
		n.From, n.To = at, nil
		return []rules.Version{n}
	}
	out := slices.Clone(vs)
	last := &out[len(out)-1]
	to := at
	if start := last.From; start.After(now) && (next != nil || !start.Before(at)) {
		for i := range out[:len(out)-1] {
			if v := &out[i]; v.To != nil && v.To.Equal(start) && v.From.Before(start) {
				v.To = &at
			}
		}
		to = start
	}
	last.To = &to
	if next != nil {
		n := *next
		n.From, n.To = at, nil
		out = append(out, n)
	}
	return out
}

// noLegal refuses while a legal requirement of the type is in force or
// scheduled.
func noLegal(ctx context.Context, tx *store.Tx, d sqlc.DocumentTypeConfig, now time.Time) error {
	rows, err := tx.Q.RulesOfTypes(ctx, []string{d.ID})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if standing(version(r), now) {
			return errLegalStands
		}
	}
	return nil
}

// standing reports whether a legally mandatory version is in force or to come.
func standing(v rules.Version, now time.Time) bool {
	return v.LegallyMandatory && (v.To == nil || v.To.After(now) && v.To.After(v.From))
}
