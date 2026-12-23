package review

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The case as the ERP reads it: who holds it, every submission, decision and
// assignment, the clocks, and what the caller may do next. The ERP shows the
// capabilities; the actions re-check them.

// Match is something an application has in common with a merchant or
// application that was refused or closed. It asks for a review, and decides
// nothing by itself (except a proven ban, see the subject's Assess).
type Match struct {
	Kind      string   `json:"kind"` // BANNED_MERCHANT, SUSPENDED_MERCHANT, REJECTED_APPLICATION; DECOMMISSIONED_OUTLET, REJECTED_OUTLET_APPLICATION
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	CountryID string   `json:"countryId"`
	On        []string `json:"on"` // REGISTRATION_NUMBER, TAX_NUMBER, EMAIL, PHONE, LOGIN; LOCATION, ADDRESS, NAME
	// Strong: the same registered business or the same place, not just a
	// shared contact, address line or name.
	Strong bool `json:"strong"`
	// BanOverturned: the ban was overturned on appeal, which lifts its block.
	BanOverturned bool `json:"banOverturned"`
	// Hidden: outside the caller's countries, so unnamed.
	Hidden bool `json:"hidden,omitempty"`
}

// Mask hides the matches outside the scope: that one exists matters to the
// review, whose it is belongs to another country's admins.
func Mask(ms []Match, scope iam.Scope) []Match {
	out := make([]Match, len(ms))
	for i, m := range ms {
		if !scope.Covers(m.CountryID, "") {
			m.ID, m.Name, m.CountryID, m.Hidden = "", "", "", true
		}
		out[i] = m
	}
	return out
}

func tm(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func sp(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

type submissionView struct {
	ID           string           `json:"id"`
	Round        int32            `json:"round"`
	SubmittedAt  httpx.Time       `json:"submittedAt"`
	Snapshot     json.RawMessage  `json:"snapshot"`
	Documents    []map[string]any `json:"documents"`
	RiskMatches  []Match          `json:"riskMatches"`
	TermsVersion *string          `json:"termsVersion"`
	// RequirementSetID is the frozen requirements it was sent under.
	RequirementSetID *string `json:"requirementSetId"`
	Migrated         bool    `json:"migrated"`
}

// ItemView is one thing a revision asked for.
type ItemView struct {
	Target           string  `json:"target"`
	Field            *string `json:"field"`
	DocumentTypeID   *string `json:"documentTypeId"`
	DocumentTypeName *string `json:"documentTypeName"`
	Message          string  `json:"message"`
}

type decisionView struct {
	ID                string          `json:"id"`
	SubmissionID      *string         `json:"submissionId"`
	Kind              string          `json:"kind"`
	DecidedByAdminID  *string         `json:"decidedByAdminId"`
	DecidedByName     *string         `json:"decidedByName"`
	DecidedAt         httpx.Time      `json:"decidedAt"`
	ReasonCode        *string         `json:"reasonCode"`
	Message           *string         `json:"message"`
	InternalNote      *string         `json:"internalNote"`
	RiskLevel         string          `json:"riskLevel"`
	FirstApproverID   *string         `json:"firstApproverAdminId"`
	FirstApproverName *string         `json:"firstApproverName"`
	Overrides         json.RawMessage `json:"overrides"`
	Items             []ItemView      `json:"items"`
	Migrated          bool            `json:"migrated"`
}

// AssignmentView is one hand-over, for the case history.
type AssignmentView struct {
	Action    string     `json:"action"`
	FromName  *string    `json:"fromName"`
	ToName    *string    `json:"toName"`
	ByName    *string    `json:"byName"`
	Reason    *string    `json:"reason"`
	CreatedAt httpx.Time `json:"createdAt"`
}

// Capabilities are what the caller may do now, by the rules the actions apply.
type Capabilities struct {
	CanClaim           bool `json:"canClaim"`
	CanStartReview     bool `json:"canStartReview"`
	CanApprove         bool `json:"canApprove"`
	CanReject          bool `json:"canReject"`
	CanRequestRevision bool `json:"canRequestRevision"`
	CanReassign        bool `json:"canReassign"`
	CanEscalate        bool `json:"canEscalate"`
	CanFlagRisk        bool `json:"canFlagRisk"`
	CanOverride        bool `json:"canOverride"`
	// ApprovalStep: FINAL, RECOMMEND (first of two) or SECOND.
	ApprovalStep string `json:"approvalStep"`
	// Blocked is the code of what keeps the caller from deciding, "" if nothing.
	Blocked string `json:"blocked"`
}

type caseView struct {
	ID                   string           `json:"id"`
	AssignedReviewerID   *string          `json:"assignedReviewerId"`
	AssignedReviewerName *string          `json:"assignedReviewerName"`
	AssignedAt           *httpx.Time      `json:"assignedAt"`
	EscalatedAt          *httpx.Time      `json:"escalatedAt"`
	EscalatedByAdminID   *string          `json:"escalatedByAdminId"`
	EscalatedByAdminName *string          `json:"escalatedByAdminName"`
	EscalationReason     *string          `json:"escalationReason"`
	RiskLevel            string           `json:"riskLevel"`
	RiskReasons          []string         `json:"riskReasons"`
	RiskNote             *string          `json:"riskNote"`
	AwaitingSecond       bool             `json:"awaitingSecondApproval"`
	CurrentSubmissionID  *string          `json:"currentSubmissionId"`
	Submissions          []submissionView `json:"submissions"`
	Decisions            []decisionView   `json:"decisions"`
	Assignments          []AssignmentView `json:"assignments"`
	Clocks               Clocks           `json:"clocks"`
	Findings             []Finding        `json:"findings"`
	Capabilities         Capabilities     `json:"capabilities"`
}

func (e *Engine) capabilities(a Actor, c current) Capabilities {
	p := e.Kind.Names().Perms
	out := Capabilities{ApprovalStep: "FINAL", CanOverride: a.Perms.Has(p.Override)}
	if c.Case.RiskLevel == sqlc.ReviewRiskLevelHIGH {
		out.ApprovalStep = "RECOMMEND"
		if c.awaitingSenior() {
			out.ApprovalStep = "SECOND"
		}
	}
	hold := c.holds(a)
	if he, ok := hold.(*httpx.Error); ok { //nolint:errorlint // holds returns the value itself
		out.Blocked = he.Code
	}
	if Terminal(c.Status) {
		out.Blocked = "INVALID_STATUS"
		return out
	}
	mine := hold == nil && a.Perms.Has(p.Review)
	deciding := mine && c.Status == UnderReview && c.Submission != ""
	out.CanClaim = e.claimable(a, c) == nil
	out.CanStartReview = mine && c.Status == Submitted
	out.CanApprove = deciding && a.Perms.Has(p.Approve) && (out.ApprovalStep != "SECOND" || a.Perms.Has(p.HighRisk))
	out.CanReject = deciding && a.Perms.Has(p.Reject)
	out.CanRequestRevision = deciding
	out.CanReassign = a.Perms.Has(p.Reassign)
	out.CanEscalate = a.Perms.Has(p.Escalate) && escalatable(c, a) == nil
	out.CanFlagRisk = mine
	return out
}

// Names resolves admin display names; an id with none (a deleted admin) is nil.
func adminNames(ctx context.Context, admins Admins, ids map[string]bool) (func(pgtype.Text) *string, error) {
	list := make([]string, 0, len(ids))
	for id := range ids {
		if id != "" {
			list = append(list, id)
		}
	}
	names, err := admins.AdminNames(ctx, list)
	return func(t pgtype.Text) *string {
		if n, ok := names[t.String]; ok && t.Valid {
			return &n
		}
		return nil
	}, err
}

// Assignments renders hand-overs with names.
func Assignments(ctx context.Context, admins Admins, rows []sqlc.ReviewAssignment) ([]AssignmentView, error) {
	ids := map[string]bool{}
	for _, x := range rows {
		ids[x.FromAdminId.String], ids[x.ToAdminId.String], ids[x.ByAdminId.String] = true, true, true
	}
	name, err := adminNames(ctx, admins, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AssignmentView, 0, len(rows))
	for _, x := range rows {
		out = append(out, AssignmentView{Action: string(x.Action), FromName: name(x.FromAdminId), ToName: name(x.ToAdminId),
			ByName: name(x.ByAdminId), Reason: sp(x.Reason), CreatedAt: httpx.Time(x.CreatedAt.Time)})
	}
	return out, nil
}

// Items reads the revision items of a case by decision id.
func Items(ctx context.Context, st *store.Store, docs Documents, caseID string) (map[string][]ItemView, error) {
	rows, err := st.Q.CaseRevisionItems(ctx, caseID)
	if err != nil {
		return nil, err
	}
	var types []string
	for _, i := range rows {
		if i.DocumentTypeId.Valid {
			types = append(types, i.DocumentTypeId.String)
		}
	}
	names := map[string]string{}
	if len(types) > 0 {
		if docs == nil {
			return nil, errNoDocuments
		}
		if names, err = docs.TypeNames(ctx, st.DB(), types); err != nil {
			return nil, err
		}
	}
	out := map[string][]ItemView{}
	for _, i := range rows {
		var typeName *string
		if n, ok := names[i.DocumentTypeId.String]; ok {
			typeName = &n
		}
		out[i.DecisionId] = append(out[i.DecisionId], ItemView{Target: string(i.Target), Field: sp(i.Field),
			DocumentTypeID: sp(i.DocumentTypeId), DocumentTypeName: typeName, Message: i.Message})
	}
	return out, nil
}

// spans pairs each submission with its first pick-up and its outcome.
func spans(subs []sqlc.ReviewSubmission, ds []sqlc.ReviewDecision, as []sqlc.ReviewAssignment) []Span {
	out := make([]Span, len(subs))
	for i, s := range subs {
		out[i].SubmittedAt = s.SubmittedAt.Time
		for _, d := range ds {
			if d.SubmissionId.String == s.ID && d.Kind != sqlc.ReviewDecisionKindAPPROVALRECOMMENDED {
				at := d.DecidedAt.Time
				out[i].DecidedAt = &at
			}
		}
		// Picked up when somebody first held it: already at submission, or the
		// first hand-over to somebody before the next submission.
		held := false
		for _, x := range as {
			at := x.CreatedAt.Time
			if !at.After(s.SubmittedAt.Time) {
				held = x.ToAdminId.Valid
				continue
			}
			if held || i+1 < len(subs) && !at.Before(subs[i+1].SubmittedAt.Time) {
				break
			}
			if x.ToAdminId.Valid {
				out[i].PickedUpAt = &at
				break
			}
		}
		if held {
			at := s.SubmittedAt.Time
			out[i].PickedUpAt = &at
		}
	}
	return out
}

// Detail is the application with its review.
func (e *Engine) Detail(ctx context.Context, a Actor, id string) (map[string]any, error) {
	c, err := e.peek(ctx, a, id)
	if err != nil {
		return nil, err
	}
	out, err := e.Kind.Present(ctx, id, a.Scope)
	if err != nil {
		return nil, err
	}
	q := e.Store.Q
	subs, err := q.CaseSubmissions(ctx, c.Case.ID)
	if err != nil {
		return nil, err
	}
	ds, err := q.CaseDecisions(ctx, c.Case.ID)
	if err != nil {
		return nil, err
	}
	items, err := Items(ctx, e.Store, e.Documents, c.Case.ID)
	if err != nil {
		return nil, err
	}
	as, err := q.CaseAssignments(ctx, c.Case.ID)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{c.Case.AssignedReviewerId.String: true, c.Case.EscalatedByAdminId.String: true}
	for _, d := range ds {
		ids[d.DecidedByAdminId.String], ids[d.FirstApproverAdminId.String] = true, true
	}
	name, err := adminNames(ctx, e.Admins, ids)
	if err != nil {
		return nil, err
	}
	v := caseView{ID: c.Case.ID, AssignedReviewerID: sp(c.Case.AssignedReviewerId), AssignedReviewerName: name(c.Case.AssignedReviewerId),
		AssignedAt: tm(c.Case.AssignedAt), EscalatedAt: tm(c.Case.EscalatedAt), EscalatedByAdminID: sp(c.Case.EscalatedByAdminId),
		EscalatedByAdminName: name(c.Case.EscalatedByAdminId), EscalationReason: sp(c.Case.EscalationReason),
		RiskLevel: string(c.Case.RiskLevel), RiskReasons: c.Case.RiskReasons, RiskNote: sp(c.Case.RiskNote),
		AwaitingSecond: c.awaitingSenior() && !Terminal(c.Status), Submissions: []submissionView{}, Decisions: []decisionView{},
		Findings: []Finding{}, Capabilities: e.capabilities(a, c)}
	if c.Submission != "" {
		v.CurrentSubmissionID = &c.Submission
	}
	for _, s := range subs {
		sv := submissionView{ID: s.ID, Round: s.Round, SubmittedAt: httpx.Time(s.SubmittedAt.Time), Snapshot: s.Snapshot,
			TermsVersion: sp(s.TermsVersion), RequirementSetID: sp(s.RequirementSetId), Migrated: s.Migrated}
		if err := json.Unmarshal(s.Documents, &sv.Documents); err != nil {
			return nil, err
		}
		for _, d := range sv.Documents {
			delete(d, "storageKey") // a private object's key is never shown
		}
		var ms []Match
		if err := json.Unmarshal(s.RiskMatches, &ms); err != nil {
			return nil, err
		}
		sv.RiskMatches = Mask(ms, a.Scope)
		v.Submissions = append(v.Submissions, sv)
	}
	var closed *time.Time
	for _, d := range ds {
		if d.Kind == sqlc.ReviewDecisionKindAPPROVED || d.Kind == sqlc.ReviewDecisionKindREJECTED {
			at := d.DecidedAt.Time
			closed = &at
		}
		dv := decisionView{ID: d.ID, SubmissionID: sp(d.SubmissionId), Kind: string(d.Kind), DecidedByAdminID: sp(d.DecidedByAdminId),
			DecidedByName: name(d.DecidedByAdminId), DecidedAt: httpx.Time(d.DecidedAt.Time), ReasonCode: sp(d.ReasonCode), Message: sp(d.Message),
			InternalNote: sp(d.InternalNote), RiskLevel: string(d.RiskLevel), FirstApproverID: sp(d.FirstApproverAdminId),
			FirstApproverName: name(d.FirstApproverAdminId), Overrides: d.Overrides, Items: items[d.ID], Migrated: d.Migrated}
		if dv.Items == nil {
			dv.Items = []ItemView{}
		}
		v.Decisions = append(v.Decisions, dv)
	}
	if t, ok := out["withdrawnAt"].(*httpx.Time); ok && t != nil {
		at := time.Time(*t)
		closed = &at
	}
	if v.Assignments, err = Assignments(ctx, e.Admins, as); err != nil {
		return nil, err
	}
	now := e.now()
	v.Clocks = Measure(spans(subs, ds, as), closed, now)
	if fs, ok := out["findings"].([]Finding); ok {
		v.Findings = fs
		delete(out, "findings")
	}
	out["review"] = v
	return out, nil
}

// Get serves GET …/{id}.
func (e *Engine) Get(w http.ResponseWriter, r *http.Request) error {
	return e.respond(w, r, ActorOf(r), r.PathValue("id"), "Application fetched")
}
