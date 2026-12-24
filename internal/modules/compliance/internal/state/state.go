// Package state is where a merchant or an outlet stands with its documents:
// read live (Merchant, Outlet), and settled (Settle…), which records what
// follows from it: expiry, the outlet's clearance, COMPLIANCE suspensions,
// compliance cases, reminders. The rules themselves are package rules'.
package state

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

var (
	// ErrMerchantNotFound: no such merchant (or it is deleted).
	ErrMerchantNotFound = ports.ErrMerchantNotFound
	// ErrOutletNotFound: no such outlet (or it is deleted).
	ErrOutletNotFound = ports.ErrOutletNotFound
)

// The overall statuses.
const (
	// Compliant: nothing is missing, expired or about to be.
	Compliant = "COMPLIANT"
	// ActionNeeded: something is, and it does not stop trading (yet).
	ActionNeeded = "ACTION_NEEDED"
	// Blocked: an enforcement action applies.
	Blocked = "BLOCKED"
)

// Clearance statuses of an outlet (OutletClearanceStatus).
const (
	Cleared          = "CLEARED"
	PendingDocuments = "PENDING_DOCUMENTS"
)

// Item is one requirement of a subject, judged, with its documents.
type Item struct {
	rules.Item
	Current, Pending *store.Document
	// WaiverID is the active waiver's.
	WaiverID string
}

// Coming is a harder demand on the subject that is not in force yet.
type Coming struct {
	rules.Change
	// Now is its document today, as one nobody has to have; Then is the demand
	// judged on its first day, with the documents there are now.
	Now, Then Item
}

// Inspection is what an outlet's inspections say.
type Inspection struct {
	// Policy is the country's (NONE, MEAL_PLAN_ONLY, ALL).
	Policy string
	// Valid: the latest completed inspection passed or was waived, and has not
	// lapsed.
	Valid      bool
	Status     string // the latest outcome, "" when there is none
	ValidUntil *time.Time
}

// State is one subject's compliance at an instant.
type State struct {
	Kind         store.Kind
	MerchantID   string
	MerchantName string
	OutletID     string
	OutletName   string
	CountryID    string
	// Lifecycle is the merchant's or outlet's own status.
	Lifecycle string
	Zone      *time.Location
	Status    string
	Items     []Item
	// Coming changes nothing about where the subject stands now.
	Coming []Coming
	// Merchant is an outlet's merchant: its enforced requirements stop the
	// outlet too.
	Merchant *State
	// Inspection is an outlet's; nil for a merchant.
	Inspection  *Inspection
	EvaluatedAt time.Time
	// NextChange is when time alone can next change it.
	NextChange *time.Time

	stored string // an outlet's stored clearance
}

// ID is the subject's own id.
func (s *State) ID() string {
	if s.Kind == store.Outlet {
		return s.OutletID
	}
	return s.MerchantID
}

// Gates reports whether an enforced requirement of the subject's own (not its
// merchant's) stops trading.
func (s *State) Gates() bool {
	return slices.ContainsFunc(s.Items, func(i Item) bool { return i.Gates() })
}

// Clearance is an outlet's: CLEARED when no enforced requirement, its own or
// its merchant's, stops it. The protection of a document waiting for review
// lets a trading outlet go on; it never opens one that is not trading yet.
func (s *State) Clearance() string {
	if s.Gates() || s.Merchant != nil && s.Merchant.Gates() || s.Lifecycle == "PENDING_ACTIVATION" && s.held() {
		return PendingDocuments
	}
	return Cleared
}

func (s *State) held() bool {
	return slices.ContainsFunc(s.Items, func(i Item) bool { return i.Protected && i.Requirement.Action != rules.Warn })
}

// Suspends are the items whose applied action is the subject's suspension.
func (s *State) Suspends() []Item {
	want := rules.SuspendMerchant
	if s.Kind == store.Outlet {
		want = rules.SuspendOutlet
	}
	var out []Item
	for _, i := range s.Items {
		if i.Enforced && i.Requirement.Action == want {
			out = append(out, i)
		}
	}
	return out
}

// suspends returns the names of the requirements whose applied action is the
// subject's suspension.
func (s *State) suspends() []string {
	var out []string
	for _, i := range s.Suspends() {
		out = append(out, i.Requirement.Name)
	}
	return out
}

func (s *State) finish() {
	s.Status = Compliant
	for _, i := range s.Items {
		// One waiting for its first review raises no issue, and is not in order.
		unverified := i.Requirement.Required && i.Standing == rules.PendingReview
		if i.Gates() {
			s.Status = Blocked
		} else if (i.Issue != "" || unverified) && s.Status == Compliant {
			s.Status = ActionNeeded
		}
		if i.NextChange != nil && (s.NextChange == nil || i.NextChange.Before(*s.NextChange)) {
			s.NextChange = i.NextChange
		}
	}
	if s.Merchant != nil {
		if s.Merchant.Gates() {
			s.Status = Blocked
		}
		if n := s.Merchant.NextChange; n != nil && (s.NextChange == nil || n.Before(*s.NextChange)) {
			s.NextChange = n
		}
	}
}

func zone(name string) *time.Location {
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.UTC
}

// Resolved is what applies to facts now.
func Resolved(ctx context.Context, q *sqlc.Queries, kind store.Kind, f rules.Facts, now time.Time) ([]rules.Requirement, error) {
	vs, err := versions(ctx, q, kind, f.CountryID, now)
	if err != nil {
		return nil, err
	}
	return rules.Resolve(vs, f, now), nil
}

// versions are those a country and scope have had, begun by until.
func versions(ctx context.Context, q *sqlc.Queries, kind store.Kind, countryID string, until time.Time) ([]rules.Version, error) {
	rows, err := q.RequirementVersions(ctx, sqlc.RequirementVersionsParams{CountryID: countryID, Scope: string(kind), At: store.TS(until)})
	if err != nil {
		return nil, err
	}
	vs := make([]rules.Version, len(rows))
	for i, r := range rows {
		vs[i] = rules.Version{ID: r.ID, RuleID: r.RuleId, Version: int(r.Version), DocumentTypeID: r.DocumentTypeId, Name: r.Name, Description: r.Description.String,
			Instructions: r.Instructions.String, SampleURL: r.SampleUrl.String, CityID: r.CityId.String, MerchantTypeID: r.MerchantTypeId.String,
			OperatingFormatID: r.OperatingFormatId.String, Required: r.IsRequired, LegallyMandatory: r.LegallyMandatory, RequiresExpiry: r.RequiresExpiry,
			VerificationMethod: r.VerificationMethod, Severity: r.Severity, Action: r.EnforcementAction, WarningDays: int(r.ExpiryWarningDays),
			GraceDays: int(r.GracePeriodDays), From: r.EffectiveFrom.Time, To: store.Time(r.EffectiveTo), RecordedAt: r.CreatedAt.Time,
			TypeActiveSince: store.Time(r.ActivatedAt)}
	}
	return vs, nil
}

func ruleDoc(d *store.Document) *rules.Doc {
	if d == nil {
		return nil
	}
	return &rules.Doc{ID: d.ID, Status: d.Status, Expiry: d.ExpiryDate, SubmittedAt: d.UploadedAt, InvalidatedAt: d.InvalidatedAt, LastReminder: d.LastReminder}
}

// origin is what brought a subject into being: when it was approved, and what
// its application was judged by then (nil: not recorded).
type origin struct {
	since time.Time
	asked map[string]rules.Requirement
}

// from reads the requirements frozen for an approved application.
func from(ctx context.Context, q *sqlc.Queries, kind store.Kind, applicationID string, since time.Time) (origin, error) {
	o := origin{since: since}
	if applicationID == "" {
		return o, nil
	}
	m, a := kind.SetOwner(applicationID)
	set, err := q.LatestRequirementSet(ctx, sqlc.LatestRequirementSetParams{MerchantApplicationID: m, OutletApplicationID: a})
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	var rs []rules.Requirement
	if err := json.Unmarshal(set.Requirements, &rs); err != nil {
		return o, err
	}
	o.asked = map[string]rules.Requirement{}
	for _, r := range rs {
		o.asked[r.DocumentTypeID] = r
	}
	return o, nil
}

// input is what one requirement of the subject is judged from.
func (o origin) input(r rules.Requirement, current, pending *store.Document, zone *time.Location) rules.Input {
	was := o.asked[r.DocumentTypeID]
	return rules.Input{Requirement: r, Current: ruleDoc(current), Pending: ruleDoc(pending), SubjectSince: o.since, Zone: zone,
		Asked: was.Required, AskedExpiry: was.Required && was.RequiresExpiry}
}

// judge fills the items: the requirements against the documents and waivers.
func (s *State) judge(ctx context.Context, q *sqlc.Queries, f rules.Facts, o origin, docs []store.Document) error {
	vs, err := versions(ctx, q, s.Kind, f.CountryID, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)) // the scheduled ones too
	if err != nil {
		return err
	}
	reqs := rules.Resolve(vs, f, s.EvaluatedAt)
	ws, err := q.ActiveWaivers(ctx, sqlc.ActiveWaiversParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID), Now: store.TS(s.EvaluatedAt)})
	if err != nil {
		return err
	}
	waivers := map[string]sqlc.ActiveWaiversRow{} // the last to end wins
	for _, w := range ws {
		waivers[w.DocumentTypeId] = w
	}
	current, pending := store.Slots(docs)
	judged := func(r rules.Requirement, at time.Time) Item {
		it := Item{Current: current[r.DocumentTypeID], Pending: pending[r.DocumentTypeID]}
		in := o.input(r, it.Current, it.Pending, s.Zone)
		if w, ok := waivers[r.DocumentTypeID]; ok {
			in.WaivedUntil, it.WaiverID = store.Time(w.ExpiresAt), w.ID
		}
		it.Item = rules.Judge(in, at)
		return it
	}
	s.Items = make([]Item, len(reqs))
	for i, r := range reqs {
		s.Items[i] = judged(r, s.EvaluatedAt)
	}
	for _, c := range rules.Coming(vs, f, s.EvaluatedAt) {
		optional := c.Is
		optional.Required, optional.LegallyMandatory = false, false
		s.Coming = append(s.Coming, Coming{Change: c, Now: judged(optional, s.EvaluatedAt), Then: judged(c.Is, c.From)})
	}
	return nil
}

// Zone is where a country's days end.
func (v *Service) Zone(ctx context.Context, db store.DB, countryID string) (*time.Location, error) {
	c, err := v.Countries.Country(ctx, db, countryID)
	return zone(c.Timezone), err
}

func (v *Service) merchant(ctx context.Context, db store.DB, m ports.Merchant, now time.Time) (*State, []store.Document, error) {
	q := sqlc.New(db)
	z, err := v.Zone(ctx, db, m.CountryID)
	if err != nil {
		return nil, nil, err
	}
	docs, err := store.Merchant.Documents(ctx, q, m.ID)
	if err != nil {
		return nil, nil, err
	}
	s := &State{Kind: store.Merchant, MerchantID: m.ID, MerchantName: m.Name, CountryID: m.CountryID, Lifecycle: m.Status, Zone: z, EvaluatedAt: now}
	since, err := from(ctx, q, store.Merchant, m.ApplicationID, m.CreatedAt)
	if err != nil {
		return nil, nil, err
	}
	if err := s.judge(ctx, q, rules.Facts{CountryID: m.CountryID, MerchantTypeID: m.TypeID}, since, docs); err != nil {
		return nil, nil, err
	}
	s.finish()
	return s, docs, nil
}

func (v *Service) outlet(ctx context.Context, db store.DB, o ports.Outlet, now time.Time) (*State, []store.Document, error) {
	q, m := sqlc.New(db), o.Merchant
	c, err := v.Countries.Country(ctx, db, m.CountryID)
	if err != nil {
		return nil, nil, err
	}
	stored, err := q.OutletClearance(ctx, o.ID)
	if err != nil {
		return nil, nil, err
	}
	docs, err := store.Outlet.Documents(ctx, q, o.ID)
	if err != nil {
		return nil, nil, err
	}
	s := &State{Kind: store.Outlet, MerchantID: m.ID, MerchantName: m.Name, OutletID: o.ID, OutletName: o.Name, CountryID: m.CountryID,
		Lifecycle: o.Status, Zone: zone(c.Timezone), EvaluatedAt: now, stored: stored}
	// A reopened outlet is older than the approval it trades by.
	since := o.CreatedAt
	app, at, err := v.Merchants.OutletApproval(ctx, db, o.ID)
	if err != nil {
		return nil, nil, err
	}
	if at.After(since) {
		since = at
	}
	by, err := from(ctx, q, store.Outlet, app, since)
	if err != nil {
		return nil, nil, err
	}
	if err := s.judge(ctx, q, rules.Facts{CountryID: m.CountryID, CityID: o.CityID, MerchantTypeID: m.TypeID, OperatingFormatID: o.FormatID}, by, docs); err != nil {
		return nil, nil, err
	}
	if s.Merchant, _, err = v.merchant(ctx, db, m, now); err != nil {
		return nil, nil, err
	}
	if s.Inspection, err = Inspected(ctx, q, o.ID, c.InspectionPolicy, now); err != nil {
		return nil, nil, err
	}
	s.finish()
	return s, docs, nil
}

// Inspected applies the one validity rule: the latest completed inspection
// passed or was waived, and has not lapsed.
func Inspected(ctx context.Context, q *sqlc.Queries, outletID, policy string, now time.Time) (*Inspection, error) {
	out := &Inspection{Policy: policy}
	r, err := q.LatestOutcome(ctx, outletID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Status, out.ValidUntil = r.Status, store.Time(r.ValidUntil)
	out.Valid = r.Status != "FAILED" && (out.ValidUntil == nil || now.Before(*out.ValidUntil))
	return out, nil
}

// InspectionValid says whether an outlet's inspection stands now, read on db.
func InspectionValid(ctx context.Context, db store.DB, outletID string, now time.Time) (bool, error) {
	i, err := Inspected(ctx, sqlc.New(db), outletID, "", now)
	if err != nil {
		return false, err
	}
	return i.Valid, nil
}

// Service reads and settles.
type Service struct {
	Store       *store.Store
	Merchants   ports.Merchants
	Countries   ports.Countries
	Suspensions ports.Suspensions
	Admins      ports.Admins
}

// Merchant is a merchant's state now, from its documents. It writes nothing
// and takes no lock.
func (v *Service) Merchant(ctx context.Context, db store.DB, id string, now time.Time) (*State, error) {
	m, err := v.Merchants.Merchant(ctx, db, id)
	if err != nil {
		return nil, err
	}
	s, _, err := v.merchant(ctx, db, m, now)
	return s, err
}

// Outlet is an outlet's state now, whatever is stored: activation asks it
// while holding the outlet's row in its own transaction.
func (v *Service) Outlet(ctx context.Context, db store.DB, id string, now time.Time) (*State, error) {
	o, err := v.Merchants.Outlet(ctx, db, id)
	if err != nil {
		return nil, err
	}
	s, _, err := v.outlet(ctx, db, o, now)
	return s, err
}
