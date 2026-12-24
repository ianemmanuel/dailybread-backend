// Package applications is Compliance's answer about applications (merchant
// PLAN Parts 2 and 3): which documents a merchant or outlet application needs,
// where each stands, the immutable copy of those requirements it is judged by
// once submitted, and handing an approved application's documents to the
// merchant or outlet. Merchant Management's calls run in its own transaction,
// so an approval and its documents commit together.
//
// An approved application is not a cleared outlet: clearance is package
// state's, from the outlet's own documents.
package applications

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Requirement is one document type an application is asked for.
type Requirement struct {
	rules.Requirement
	// Standing is the document's: MISSING, PENDING_REVIEW, APPROVED, EXPIRED,
	// REJECTED, INVALIDATED.
	Standing string
	Document *store.Document
}

// Reasons a requirement set was written (RequirementSetReason).
const (
	reasonSubmission   = "SUBMISSION"
	reasonScopeChanged = "SCOPE_CHANGED"
	reasonReevaluation = "REEVALUATION"
	reasonBackfill     = "BACKFILL"
)

// Set is one ApplicationRequirementSet.
type Set struct {
	ID           string
	Revision     int
	Reason       string
	Facts        rules.Facts
	Requirements []rules.Requirement
	ResolvedAt   time.Time
	// AdminID and Justification are a re-evaluation's.
	AdminID, Justification *string
}

func toSet(r sqlc.ApplicationRequirementSet) (*Set, error) {
	s := &Set{ID: r.ID, Revision: int(r.Revision), Reason: string(r.Reason), ResolvedAt: r.ResolvedAt.Time, AdminID: store.Ptr(r.CreatedByAdminId), Justification: store.Ptr(r.Justification),
		Facts: rules.Facts{CountryID: r.CountryId, CityID: r.CityId.String, MerchantTypeID: r.MerchantTypeId, OperatingFormatID: r.OperatingFormatId.String}}
	return s, json.Unmarshal(r.Requirements, &s.Requirements)
}

// Latest is the set an application is judged by; nil before its first
// submission.
func Latest(ctx context.Context, q *sqlc.Queries, kind store.Kind, id string) (*Set, error) {
	m, o := kind.SetOwner(id)
	r, err := q.LatestRequirementSet(ctx, sqlc.LatestRequirementSetParams{MerchantApplicationID: m, OutletApplicationID: o})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toSet(r)
}

// Sets are every set of an application, newest first.
func Sets(ctx context.Context, q *sqlc.Queries, kind store.Kind, id string) ([]*Set, error) {
	m, o := kind.SetOwner(id)
	rows, err := q.RequirementSets(ctx, sqlc.RequirementSetsParams{MerchantApplicationID: m, OutletApplicationID: o})
	if err != nil {
		return nil, err
	}
	out := make([]*Set, len(rows))
	for i, r := range rows {
		if out[i], err = toSet(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// asked is what an application is asked for: its latest set while that still
// answers its facts, else what the rules say now (a draft, or one whose
// city or format changed since it was sent back).
func asked(ctx context.Context, q *sqlc.Queries, a ports.Application, now time.Time) ([]rules.Requirement, *Set, error) {
	set, err := Latest(ctx, q, a.Kind, a.ID)
	if err != nil {
		return nil, nil, err
	}
	if set != nil && set.Facts == a.Facts {
		return set.Requirements, set, nil
	}
	rs, err := state.Resolved(ctx, q, a.Kind, a.Facts, now)
	return rs, nil, err
}

// answer pairs requirements with the documents given for them. A
// reassessment's outlet answers with what it already has.
func answer(ctx context.Context, db store.DB, v *state.Service, a ports.Application, rs []rules.Requirement, now time.Time) ([]Requirement, error) {
	q := sqlc.New(db)
	docs, err := a.Kind.ApplicationDocuments(ctx, q, a.ID)
	if err != nil {
		return nil, err
	}
	have := map[string]*store.Document{}
	if a.Kind == store.Outlet && a.OutletID != "" {
		own, err := a.Kind.Documents(ctx, q, a.OutletID)
		if err != nil {
			return nil, err
		}
		current, pending := store.Slots(own)
		for t, d := range pending {
			have[t] = d
		}
		for t, d := range current {
			have[t] = d
		}
	}
	for i := range docs {
		have[docs[i].TypeID] = &docs[i]
	}
	zone, err := v.Zone(ctx, db, a.Facts.CountryID)
	if errors.Is(err, ports.ErrCountryNotFound) { // a draft that names none yet
		zone = time.UTC
	} else if err != nil {
		return nil, err
	}
	out := make([]Requirement, len(rs))
	for i, r := range rs {
		d := have[r.DocumentTypeID]
		out[i] = Requirement{Requirement: r, Document: d, Standing: rules.Missing}
		if d != nil {
			out[i].Standing = rules.StandingFor(r, &rules.Doc{Status: d.Status, Expiry: d.ExpiryDate}, now, zone)
		}
	}
	return out, nil
}

// AskedOf is one requirement an application is judged by; false when it is not
// asked for that document.
func AskedOf(ctx context.Context, q *sqlc.Queries, a ports.Application, documentTypeID string, now time.Time) (rules.Requirement, bool, error) {
	rs, _, err := asked(ctx, q, a, now)
	if err != nil {
		return rules.Requirement{}, false, err
	}
	i := slices.IndexFunc(rs, func(r rules.Requirement) bool { return r.DocumentTypeID == documentTypeID })
	if i < 0 {
		return rules.Requirement{}, false, nil
	}
	return rs[i], true, nil
}

// For is what an application needs and where each document stands.
func For(ctx context.Context, db store.DB, v *state.Service, a ports.Application, now time.Time) ([]Requirement, error) {
	rs, _, err := asked(ctx, sqlc.New(db), a, now)
	if err != nil {
		return nil, err
	}
	return answer(ctx, db, v, a, rs, now)
}

func insert(ctx context.Context, tx *store.Tx, a ports.Application, rs []rules.Requirement, reason, justification string, actor store.Actor, now time.Time) (string, error) {
	prev, err := Latest(ctx, tx.Q, a.Kind, a.ID)
	if err != nil {
		return "", err
	}
	rev := 1
	if prev != nil {
		rev = prev.Revision + 1
	}
	body, err := json.Marshal(rs)
	if err != nil {
		return "", err
	}
	m, o := a.Kind.SetOwner(a.ID)
	row, err := tx.Q.InsertRequirementSet(ctx, sqlc.InsertRequirementSetParams{MerchantApplicationID: m, OutletApplicationID: o, Revision: int32(rev), //nolint:gosec // a small count
		Reason: reason, CountryID: a.Facts.CountryID, CityID: store.Text(a.Facts.CityID), MerchantTypeID: a.Facts.MerchantTypeID,
		OperatingFormatID: store.Text(a.Facts.OperatingFormatID), Requirements: body, Now: store.TS(now), AdminID: store.Text(actor.AdminID),
		MerchantUserID: store.Text(actor.MerchantUserID), Justification: store.Text(justification)})
	if err != nil {
		return "", err
	}
	meta := map[string]any{"requirementSetId": row.ID, "revision": rev, "reason": reason, "requirements": len(rs)}
	if justification != "" {
		meta["justification"] = justification
	}
	if prev != nil {
		meta["previousRequirementSetId"] = prev.ID
	}
	return row.ID, tx.Audit(ctx, actor, "application.requirements_frozen", a.Kind.ApplicationEntity(), a.ID, nil, meta, now)
}

// Freeze fixes what a submission is judged by, in the submission's own
// transaction. A resubmission keeps the set it had, unless what it depends on
// (the city, the format) changed.
func Freeze(ctx context.Context, tx pgx.Tx, v *state.Service, a ports.Application, merchantUserID string, now time.Time) (string, []Requirement, error) {
	t := store.Join(tx)
	rs, set, err := asked(ctx, t.Q, a, now)
	if err != nil {
		return "", nil, err
	}
	id := ""
	if set != nil {
		id = set.ID
	} else {
		prev, err := Latest(ctx, t.Q, a.Kind, a.ID)
		if err != nil {
			return "", nil, err
		}
		reason := reasonSubmission
		if prev != nil {
			reason = reasonScopeChanged
		}
		if id, err = insert(ctx, t, a, rs, reason, "", store.MerchantUser(merchantUserID), now); err != nil {
			return "", nil, err
		}
	}
	out, err := answer(ctx, tx, v, a, rs, now)
	return id, out, err
}

// Approved hands an approved application's documents to its merchant or outlet
// and settles that one's compliance, in the approval's transaction: an outlet
// is born with the clearance its documents earn. Nothing is activated.
//
// What the rules ask of it from now on is judged apart from what the
// application was judged by: a requirement that came in since gets its grace
// from this approval. When it has none, the approval would suspend the merchant
// in the same breath, over something nobody told it: refused, so that the
// requirements are re-evaluated first.
func Approved(ctx context.Context, tx pgx.Tx, v *state.Service, a ports.Application, ownerID, adminID string, now time.Time) error {
	t := store.Join(tx)
	if err := a.Kind.Attach(ctx, t.Q, a.ID, ownerID, now); err != nil {
		return err
	}
	set, err := Latest(ctx, t.Q, a.Kind, a.ID)
	if err != nil {
		return err
	}
	if set != nil && a.Kind == store.Merchant { // a new outlet is not trading: nothing to suspend
		s, err := v.Merchant(ctx, tx, ownerID, now)
		if err != nil {
			return err
		}
		if names := unforeseen(s.Suspends(), set.Requirements); len(names) > 0 {
			return httpx.NewError(409, "REQUIREMENTS_CHANGED", "Since this application was submitted, "+strings.Join(names, ", ")+
				" became required without a grace period, and approving it now would suspend the merchant at once. Re-evaluate its requirements first.")
		}
	}
	_, err = v.Settle(ctx, t, a.Kind, ownerID, store.Admin(adminID), now)
	return err
}

// unforeseen names the items the application was never judged by.
func unforeseen(items []state.Item, asked []rules.Requirement) []string {
	var out []string
	for _, i := range items {
		if !slices.ContainsFunc(asked, func(r rules.Requirement) bool {
			return r.DocumentTypeID == i.Requirement.DocumentTypeID && r.Required && (r.RequiresExpiry || i.Standing != rules.ExpiryMissing)
		}) {
			out = append(out, i.Requirement.Name)
		}
	}
	return out
}

// Counts is how many documents each application holds; one with none is
// absent.
func Counts(ctx context.Context, db store.DB, ids []string) (map[string]int, error) {
	out := map[string]int{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).ApplicationDocumentCounts(ctx, ids)
	for _, r := range rows {
		out[r.ApplicationId] = int(r.Documents)
	}
	return out, err
}

// TypeInCountry reports whether a document type is one of the country's.
func TypeInCountry(ctx context.Context, db store.DB, id, countryID string) (bool, error) {
	return sqlc.New(db).DocumentTypeInCountry(ctx, sqlc.DocumentTypeInCountryParams{ID: id, CountryID: countryID})
}

// TypeNames names document types, retired ones too.
func TypeNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error) {
	out := map[string]string{}
	rows, err := sqlc.New(db).DocumentTypeNames(ctx, ids)
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// DiscardDraft deletes a never-submitted application's documents and returns
// their storage keys, for the caller to delete after its commit.
func DiscardDraft(ctx context.Context, db store.DB, applicationID string) ([]string, error) {
	return sqlc.New(db).DeleteDraftMerchantDocuments(ctx, applicationID)
}

// Change is one difference a re-evaluation makes.
type Change struct {
	DocumentTypeID string `json:"documentTypeId"`
	Name           string `json:"name"`
	// Kind is ADDED, REMOVED or CHANGED.
	Kind     string `json:"change"`
	Required bool   `json:"isRequired"`
}

// Diff is what differs between two sets of requirements, by name.
func Diff(before, after []rules.Requirement) []Change {
	out := []Change{}
	old := map[string]rules.Requirement{}
	for _, r := range before {
		old[r.DocumentTypeID] = r
	}
	for _, r := range after {
		was, ok := old[r.DocumentTypeID]
		delete(old, r.DocumentTypeID)
		switch {
		case !ok:
			out = append(out, Change{r.DocumentTypeID, r.Name, "ADDED", r.Required})
		case was.Required != r.Required || was.LegallyMandatory != r.LegallyMandatory || was.Severity != r.Severity || was.RequiresExpiry != r.RequiresExpiry ||
			was.Action != r.Action || was.GraceDays != r.GraceDays || was.WarningDays != r.WarningDays || was.VerificationMethod != r.VerificationMethod:
			out = append(out, Change{r.DocumentTypeID, r.Name, "CHANGED", r.Required})
		}
	}
	for _, r := range before {
		if _, gone := old[r.DocumentTypeID]; gone {
			out = append(out, Change{r.DocumentTypeID, r.Name, "REMOVED", r.Required})
		}
	}
	return out
}

// Now is what the rules ask of the application's facts today, whatever it is
// judged by.
func Now(ctx context.Context, db store.DB, a ports.Application, now time.Time) ([]rules.Requirement, error) {
	return state.Resolved(ctx, sqlc.New(db), a.Kind, a.Facts, now)
}

var errSame = httpx.NewError(409, "NO_CHANGE", "This application is already judged by the current requirements")

// Reevaluate writes a new set from the rules as they are now, with who asked
// and why. The set before it stays as it was.
func Reevaluate(ctx context.Context, tx *store.Tx, a ports.Application, actor store.Actor, justification string, now time.Time) (string, []Change, error) {
	set, err := Latest(ctx, tx.Q, a.Kind, a.ID)
	if err != nil {
		return "", nil, err
	}
	var before []rules.Requirement
	if set != nil {
		before = set.Requirements
	}
	rs, err := state.Resolved(ctx, tx.Q, a.Kind, a.Facts, now)
	if err != nil {
		return "", nil, err
	}
	changes := Diff(before, rs)
	if set != nil && len(changes) == 0 {
		return "", nil, errSame
	}
	id, err := insert(ctx, tx, a, rs, reasonReevaluation, justification, actor, now)
	return id, changes, err
}

// Backfill freezes the requirements of the applications already under way
// when snapshots were introduced. It resolves the rules as they are now (the
// only ones recorded), says so in the set's reason, and skips any application
// that has a set: running it again changes nothing.
func Backfill(ctx context.Context, s *store.Store, apps ports.Applications, now time.Time) (made, kept int, err error) {
	for _, kind := range []store.Kind{store.Merchant, store.Outlet} {
		after := ""
		for {
			page, err := apps.Open(ctx, s.DB(), kind, after, 100)
			if err != nil {
				return made, kept, err
			}
			for _, a := range page {
				after = a.ID
				err := s.Write(ctx, func(tx *store.Tx) error {
					set, err := Latest(ctx, tx.Q, kind, a.ID)
					if err != nil || set != nil {
						if set != nil {
							kept++
						}
						return err
					}
					rs, err := state.Resolved(ctx, tx.Q, kind, a.Facts, now)
					if err != nil {
						return err
					}
					made++
					_, err = insert(ctx, tx, a, rs, reasonBackfill, "", store.System, now)
					return err
				})
				if err != nil {
					return made, kept, err
				}
			}
			if len(page) < 100 {
				break
			}
		}
	}
	return made, kept, nil
}
