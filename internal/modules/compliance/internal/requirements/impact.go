package requirements

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Impact is what a change to who is asked for a document, and on what terms,
// does to the merchants and outlets there are, and what it takes to make it.
// Every route that makes one answers it, without making the change, when asked
// with ?preview=true: the preview is the change itself, stopped before its
// first write, so the two cannot disagree.
type Impact struct {
	Reach
	// LoosensLaw: the law asked for more. Tightens: somebody can be stopped who
	// could not, or sooner. Either needs Reach acknowledged and a justification.
	LoosensLaw bool `json:"loosensLaw"`
	Tightens   bool `json:"tightens"`
	// LegalPolicy: it needs the legal policy permission.
	LegalPolicy bool `json:"legalPolicy"`
	// EffectiveFrom is when it takes effect as asked, Earliest the soonest it can.
	EffectiveFrom       httpx.Time `json:"effectiveFrom"`
	Earliest            httpx.Time `json:"earliestEffectiveFrom"`
	JustificationLength int        `json:"justificationLength"`

	from, earliest time.Time
	late           error // the notice it does not give
}

// serious reports whether it takes more than the write permission and a reason.
func (i Impact) serious() bool { return i.LoosensLaw || i.Tightens }

// previewed ends a transaction that was only asked what it would do.
type previewed struct{ Impact }

func (previewed) Error() string { return "previewed" }

// answered is the response to a preview; false when err is something else.
func answered(w http.ResponseWriter, err error) (bool, error) {
	var p previewed
	if !errors.As(err, &p) {
		return false, err
	}
	return true, httpx.Success(w, 200, "Impact fetched", p.Impact)
}

// reach counts the live merchants and outlets that have the facts.
func (h *Handlers) reach(ctx context.Context, db store.DB, scope string, f rules.Facts) (Reach, error) {
	if h.Merchants == nil {
		return Reach{}, errors.New("compliance: no Merchants to count what a requirement reaches")
	}
	m, o, err := h.Merchants.CountReached(ctx, db, store.Kind(scope), f)
	return Reach{m, o}, err
}

// proposal is a change to one document type's rules, before it is made.
type proposal struct {
	// before are all versions of the type, after what they would be with the
	// change taking effect at at. ruleID is the rule changed; "" when it is all.
	before []rules.Version
	after  func(at time.Time) []rules.Version
	ruleID string
	facts  rules.Facts // whom it reaches
	from   *time.Time  // when it is asked to take effect; nil: as soon as it may
}

func versions(ctx context.Context, tx *store.Tx, typeID string) ([]rules.Version, error) {
	rows, err := tx.Q.RulesOfTypes(ctx, []string{typeID})
	out := make([]rules.Version, len(rows))
	for i, r := range rows {
		out[i] = version(r)
	}
	return out, err
}

func ofRule(vs []rules.Version, id string) (own, others []rules.Version) {
	for _, v := range vs {
		if v.RuleID == id {
			own = append(own, v)
		} else {
			others = append(others, v)
		}
	}
	return own, others
}

// oneRule proposes ending a rule, or following its last version by next.
func oneRule(vs []rules.Version, ruleID string, next *rules.Version, now time.Time) func(time.Time) []rules.Version {
	own, others := ofRule(vs, ruleID)
	return func(at time.Time) []rules.Version { return slices.Concat(others, changed(own, at, next, now)) }
}

// judge is what the proposal does when it takes effect at at.
func (p proposal) judge(at, now time.Time, n Reach, zone *time.Location) Impact {
	i := Impact{Reach: n, JustificationLength: JustificationLen, from: at, earliest: now}
	vs := p.after(at)
	needs := func(when time.Time, notice time.Time, err error) {
		if notice.After(i.earliest) {
			i.earliest = notice
		}
		if when.Before(notice) {
			i.late = err
		}
	}
	was, _ := ofRule(p.before, p.ruleID)
	is, _ := ofRule(vs, p.ruleID)
	if when, lost := rules.LegalLoss(was, is, now); lost {
		i.LoosensLaw, i.LegalPolicy = true, true
		needs(when, now.Add(LegalNotice), errNotice)
	}
	// Whom nobody has yet cannot be caught unawares.
	if n != (Reach{}) {
		t := rules.Tightens(p.before, vs, now)
		if t.ByLaw != nil {
			i.Tightens, i.LegalPolicy = true, true
			needs(*t.ByLaw, now.Add(LegalNotice), errNotice)
		}
		if t.Ordinary != nil {
			i.Tightens = true
			needs(*t.Ordinary, rules.AddDays(now, TighteningNoticeDays, zone), errTooSoon)
		}
	}
	i.EffectiveFrom, i.Earliest = httpx.Time(i.from), httpx.Time(i.earliest)
	return i
}

// weigh is the proposal's impact, on the caller's transaction. Without a day to
// take effect, it does on the first it may.
func (h *Handlers) weigh(ctx context.Context, tx *store.Tx, d sqlc.DocumentTypeConfig, p proposal, now time.Time) (Impact, error) {
	n, err := h.reach(ctx, tx.Tx, string(d.Scope), p.facts)
	if err != nil {
		return Impact{}, err
	}
	c, err := tx.Q.CountryName(ctx, d.CountryId)
	if err != nil {
		return Impact{}, err
	}
	zone, err := time.LoadLocation(c.Zone)
	if err != nil {
		zone = time.UTC
	}
	if p.from != nil {
		return p.judge(*p.from, now, n, zone), nil
	}
	i := p.judge(now, now, n, zone)
	if i.earliest.After(now) {
		earliest := i.earliest.UTC().Truncate(time.Millisecond).Add(time.Millisecond) // the database keeps milliseconds: never a moment short
		i = p.judge(earliest, now, n, zone)
	}
	return i, nil
}

// authorised checks who makes a serious change, and why.
func authorised(a ports.Admin, legal bool, justification string) error {
	switch {
	case legal && !a.Perms.Has(iam.PermSettingsDocumentsLegalPolicy):
		return errLegalPolicy
	case len([]rune(justification)) < JustificationLen:
		return errJustify
	}
	return nil
}

// admit lets a change through, or says what it lacks, and adds to its audit
// record what was acknowledged. A preview goes no further than this.
func (i Impact) admit(a ports.Admin, preview bool, justification string, seen *Reach, meta map[string]any) error {
	if preview {
		return previewed{i}
	}
	if !i.serious() {
		return nil
	}
	if err := authorised(a, i.LegalPolicy, justification); err != nil {
		return err
	}
	if seen == nil || *seen != i.Reach {
		return errImpact
	}
	if i.late != nil {
		return i.late
	}
	meta["impact"], meta["legalPolicyChange"], meta["tightens"], meta["effectiveFrom"] = i.Reach, i.LegalPolicy, i.Tightens, i.from
	return nil
}

func previewing(r *http.Request) bool { return r.URL.Query().Get("preview") == "true" }
