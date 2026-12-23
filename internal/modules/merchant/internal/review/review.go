// Package review is the one review engine behind merchant and outlet
// applications (merchant PLAN 2.2-2.4): who holds a case, what may be decided
// and by whom, and the append-only record of every submission, decision,
// revision item and assignment.
//
//	SUBMITTED ──claim/start──▶ UNDER_REVIEW ──▶ APPROVED | REJECTED
//	    ▲                            └──▶ NEEDS_REVISION ──resubmit──┐
//	    └───────────────────────────────────────────────────────────┘
//
// What a decision does to the application (and what an approval creates) is
// the subject's: a Kind. Authority is permission + scope + assignment + case
// state; no role is ever named. Everything a decision changes commits in one
// transaction, under a lock on the application row.
package review

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The application statuses both kinds share.
const (
	Draft         = "DRAFT"
	Submitted     = "SUBMITTED"
	UnderReview   = "UNDER_REVIEW"
	Approved      = "APPROVED"
	Rejected      = "REJECTED"
	NeedsRevision = "NEEDS_REVISION"
	Withdrawn     = "WITHDRAWN"
)

// Terminal reports whether nothing can follow the status.
func Terminal(s string) bool { return s == Approved || s == Rejected || s == Withdrawn }

// Editable reports whether the applicant may change the application.
func Editable(s string) bool { return s == Draft || s == NeedsRevision }

// Perms are the permission keys of one kind of application.
type Perms struct {
	Read, Review, Approve, Reject, Claim, Reassign, Escalate, Receive, HighRisk, Override iam.PermissionKey
}

// Names are how one kind of application is written down.
type Names struct {
	Entity string // the audited entity, "MerchantApplication"
	Verb   string // the audit and reason prefix, "merchant_application"
	Perms  Perms
	// Fields a revision item may point at.
	Fields []string
}

// App is the application row the engine decides on.
type App struct {
	ID, CountryID, Status string
	// SubmittedAt is the current submission's time.
	SubmittedAt time.Time
}

// Decision is what a subject writes on its own row.
type Decision struct {
	To         string
	AdminID    string
	ReasonCode string
	Message    string
	At         time.Time
}

// Override is one unmet requirement an approver accepted.
type Override struct {
	Code          string `json:"code"`
	Detail        string `json:"detail"`
	Justification string `json:"justification"`
}

// Finding is something that stands in the way of an approval.
type Finding struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Overridable bool   `json:"overridable"`
	// Refuse, when set, is the refusal's own code; otherwise Code is used.
	Refuse string `json:"-"`
}

// Assessment is the state of an application against the approval rules now.
type Assessment struct {
	Findings []Finding
	// RiskReasons found now (codes); any makes the case HIGH.
	RiskReasons []string
}

// Kind is one kind of application.
type Kind interface {
	Names() Names
	// Lock reads the application FOR UPDATE; pgx.ErrNoRows when missing.
	Lock(ctx context.Context, tx *store.Tx, id string) (App, error)
	// Peek reads it without a lock.
	Peek(ctx context.Context, id string) (App, error)
	// Case reads the application's review case.
	Case(ctx context.Context, q *sqlc.Queries, id string) (sqlc.ReviewCase, error)
	// Move records a decision (or the start of a review) on the row.
	Move(ctx context.Context, tx *store.Tx, id string, d Decision) error
	// Assess applies the approval rules to the live data.
	Assess(ctx context.Context, tx *store.Tx, id string, now time.Time) (Assessment, error)
	// Approve creates what an approval creates, in the same transaction.
	// after runs once it has committed.
	Approve(ctx context.Context, tx *store.Tx, id, adminID string, now time.Time) (result any, after func(context.Context), err error)
	// Present is the application as the ERP reads it.
	Present(ctx context.Context, id string, scope iam.Scope) (map[string]any, error)
	// Notify queues the applicant's notification of an event.
	Notify(ctx context.Context, tx *store.Tx, id, event string) error
}

// Admins answers who can be handed review work (IAM).
type Admins interface {
	AdminsHolding(ctx context.Context, key iam.PermissionKey, countryID string) ([]iam.AdminRef, error)
	AdminStandingFor(ctx context.Context, adminID string, key iam.PermissionKey, countryID string) (iam.AdminRef, iam.AdminStanding, error)
	AdminNames(ctx context.Context, ids []string) (map[string]string, error)
}

// Engine serves the review actions of one Kind.
type Engine struct {
	Store  *store.Store
	Kind   Kind
	Admins Admins
	// Documents names document types and says which are a country's.
	Documents Documents
	Now       func() time.Time
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

// Actor is the admin making a request.
type Actor struct {
	ID    string
	Scope iam.Scope
	Perms iam.PermissionSet
}

// ActorOf reads the request's admin.
func ActorOf(r *http.Request) Actor {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	return Actor{ID: a.ID, Scope: au.Scope, Perms: au.Permissions}
}

// Covers reports whether the actor reaches a country's applications. An
// application has no point, so a MARKET scope reaches none (404).
func (a Actor) Covers(countryID string) bool {
	return a.Scope.IsCountryWide() && a.Scope.Covers(countryID, "")
}

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

// Refusals (the Express backend's codes where it had one).
var (
	ErrNotFound        = refuse(404, "NOT_FOUND", "Application not found")
	errForbidden       = refuse(403, "FORBIDDEN", "You do not have permission to do this")
	errEscalatedByYou  = refuse(403, "ESCALATED_BY_YOU", "You escalated this application and can no longer act on it")
	errRecommendedBy   = refuse(403, "RECOMMENDED_BY_YOU", "You recommended this approval; another authorised admin must decide it")
	errReceiverOnly    = refuse(403, "ESCALATION_RECEIVER_ONLY", "This application was escalated and is only actionable by admins who receive escalations")
	errSeniorOnly      = refuse(403, "SENIOR_APPROVER_ONLY", "This application awaits a second approval and is only actionable by admins who can approve high-risk applications")
	errGlobalClaim     = refuse(403, "GLOBAL_CANNOT_CLAIM_ESCALATION", "Escalated applications can only be claimed by country-scoped admins for that country")
	errClaimed         = refuse(409, "ALREADY_CLAIMED", "Application is already claimed")
	errClaimedJustNow  = refuse(409, "ALREADY_CLAIMED", "Application was claimed by another reviewer just now")
	errUnavailable     = refuse(403, "REVIEWER_UNAVAILABLE", "You are unavailable and cannot claim new applications")
	errNotClaimed      = refuse(403, "NOT_CLAIMED", "Claim this application before you act on it")
	errNotYours        = refuse(403, "NOT_ASSIGNED_REVIEWER", "This application is assigned to another reviewer")
	errNoChange        = refuse(400, "NO_CHANGE", "Application is already assigned to this reviewer")
	errToEscalator     = refuse(400, "TARGET_IS_ESCALATOR", "Cannot reassign to the admin who escalated this application")
	errToRecommender   = refuse(400, "TARGET_IS_RECOMMENDER", "Cannot assign to the admin who recommended this approval")
	errToSelf          = refuse(400, "TARGET_IS_SELF", "Cannot escalate to yourself")
	errEscalated       = refuse(409, "ALREADY_ESCALATED", "Application is already escalated")
	errAwaitingSenior  = refuse(409, "AWAITING_SECOND_APPROVAL", "This application already awaits a second approval")
	errNoReceiver      = refuse(400, "NO_ESCALATION_RECEIVER", "No admin can currently receive escalations for this country — reassign it directly to a specific reviewer instead, or ask a supervisor to grant the receive-escalation permission to someone in this country.")
	errNoSenior        = refuse(409, "NO_SENIOR_APPROVER", "This is a high-risk application and no other admin can currently give the second approval in this country. Ask a supervisor to grant the high-risk approval permission.")
	errNoSubmission    = refuse(409, "NO_SUBMISSION", "This application has no recorded submission to decide on")
	errNoSubmissionID  = refuse(400, "MISSING_FIELDS", "submissionId is required: the submission you reviewed")
	errStale           = refuse(409, "APPLICATION_CHANGED", "This application changed while you were reviewing it. Reload and try again.")
	errReasonRequired  = refuse(400, "MISSING_FIELDS", "reason is required")
	errUnknownReason   = refuse(400, "INVALID_REASON_CODE", "Unknown or inactive reason code")
	errOtherNeedsWords = refuse(400, "OTHER_NEEDS_EXPLANATION", "\"Other\" needs an explanation for the applicant")
)

// unchanged turns a conditional write that matched nothing into a conflict.
func unchanged(n int64, err error) error {
	if errors.Is(store.Stale(n, err), store.ErrStale) {
		return errStale
	}
	return err
}

func badStatus(verb, status string) error {
	return refuse(400, "INVALID_STATUS", "Cannot "+verb+" an application with status: "+status)
}

// current is an application and its case, locked, with the facts every rule reads.
type current struct {
	App
	Case sqlc.ReviewCase
	// Submission is the latest one ("" when there is none).
	Submission string
	// Recommender recommended approving the current submission ("" if nobody).
	Recommender string
}

func (c current) assignee() string { return c.Case.AssignedReviewerId.String }

// pool is why an unassigned case waits: a second approval, an escalation, or nothing special.
func (c current) awaitingSenior() bool { return c.Recommender != "" }
func (c current) openEscalation() bool {
	return !c.awaitingSenior() && c.Case.EscalatedByAdminId.Valid && c.assignee() == ""
}

func (e *Engine) load(ctx context.Context, q *sqlc.Queries, app App) (current, error) {
	cur := current{App: app}
	var err error
	if cur.Case, err = e.Kind.Case(ctx, q, app.ID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return cur, ErrNotFound // never submitted
		}
		return cur, err
	}
	subs, err := q.CaseSubmissions(ctx, cur.Case.ID)
	if err != nil {
		return cur, err
	}
	if len(subs) > 0 {
		cur.Submission = subs[len(subs)-1].ID
	}
	ds, err := q.CaseDecisions(ctx, cur.Case.ID)
	if err != nil {
		return cur, err
	}
	for _, d := range ds {
		if d.Kind == sqlc.ReviewDecisionKindAPPROVALRECOMMENDED && d.SubmissionId.String == cur.Submission {
			cur.Recommender = d.DecidedByAdminId.String
		}
	}
	return cur, nil
}

// lock reads and locks the application for a review action. A draft, a
// missing one and one out of scope are the same 404.
func (e *Engine) lock(ctx context.Context, tx *store.Tx, a Actor, id string) (current, error) {
	app, err := e.Kind.Lock(ctx, tx, id)
	if err := e.visible(a, app, err); err != nil {
		return current{}, err
	}
	return e.load(ctx, tx.Q, app)
}

func (e *Engine) visible(a Actor, app App, err error) error {
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (app.Status == Draft || !a.Covers(app.CountryID))) {
		return ErrNotFound
	}
	return err
}

func (e *Engine) peek(ctx context.Context, a Actor, id string) (current, error) {
	app, err := e.Kind.Peek(ctx, id)
	if err := e.visible(a, app, err); err != nil {
		return current{}, err
	}
	return e.load(ctx, e.Store.Q, app)
}

// barred are the permanent lock-outs: an escalator never acts again, and a
// recommender never decides the submission it recommended.
func (c current) barred(a Actor) error {
	if c.Case.EscalatedByAdminId.String == a.ID {
		return errEscalatedByYou
	}
	if c.Recommender == a.ID {
		return errRecommendedBy
	}
	return nil
}

// holds requires the actor to be the assigned reviewer.
func (c current) holds(a Actor) error {
	if err := c.barred(a); err != nil {
		return err
	}
	switch c.assignee() {
	case a.ID:
		return nil
	case "":
		return errNotClaimed
	}
	return errNotYours
}

// claimable says whether the actor may take the case, by who it waits for.
func (e *Engine) claimable(a Actor, c current) error {
	p := e.Kind.Names().Perms
	if c.assignee() != "" {
		return errClaimed
	}
	if err := c.barred(a); err != nil {
		return err
	}
	if !a.Perms.Has(p.Claim) || !a.Perms.Has(p.Review) {
		return errForbidden
	}
	switch {
	case c.awaitingSenior():
		if !a.Perms.Has(p.HighRisk) || !a.Perms.Has(p.Approve) {
			return errSeniorOnly
		}
	case c.openEscalation():
		if !a.Perms.Has(p.Receive) {
			return errReceiverOnly
		}
		if a.Scope.IsGlobal() {
			return errGlobalClaim
		}
	}
	if Terminal(c.Status) || c.Status == NeedsRevision && !c.openEscalation() {
		return badStatus("claim", c.Status)
	}
	return nil
}

func (e *Engine) audit(ctx context.Context, tx *store.Tx, a Actor, verb, id string, changes, meta any, now time.Time) error {
	n := e.Kind.Names()
	return tx.Audit(ctx, store.Admin(a.ID), n.Verb+"."+verb, n.Entity, id, changes, meta, now)
}

func diff(field string, before, after any) map[string]any {
	return map[string]any{"before": map[string]any{field: before}, "after": map[string]any{field: after}}
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func recordAssignment(ctx context.Context, tx *store.Tx, caseID string, action sqlc.ReviewAssignmentAction, from, to, by, reason string, now time.Time) error {
	return tx.Q.InsertReviewAssignment(ctx, sqlc.InsertReviewAssignmentParams{CaseID: store.Text(caseID), Action: action,
		FromAdmin: store.Text(from), ToAdmin: store.Text(to), ByAdmin: store.Text(by), Reason: store.Text(reason), Now: store.TS(now)})
}

func (e *Engine) start(ctx context.Context, tx *store.Tx, a Actor, c current, now time.Time) error {
	if c.Status != Submitted {
		return nil
	}
	if err := e.Kind.Move(ctx, tx, c.ID, Decision{To: UnderReview, AdminID: a.ID, At: now}); err != nil {
		return err
	}
	return e.audit(ctx, tx, a, "under_review", c.ID, diff("status", Submitted, UnderReview), nil, now)
}

// Claim takes an unassigned case and starts the review.
// POST …/{id}/claim
func (e *Engine) Claim(w http.ResponseWriter, r *http.Request) error {
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	c, err := e.peek(ctx, a, id)
	if err != nil {
		return err
	}
	if _, st, err := e.Admins.AdminStandingFor(ctx, a.ID, e.Kind.Names().Perms.Claim, c.CountryID); err != nil {
		return err
	} else if st == iam.AdminUnavailable {
		return errUnavailable
	}
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := e.claimable(a, c); err != nil {
			return err
		}
		n, err := tx.Q.AssignCase(ctx, sqlc.AssignCaseParams{ID: c.Case.ID, ToAdmin: store.Text(a.ID), AssignedAt: store.TS(now), Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errClaimedJustNow
		}
		if err := recordAssignment(ctx, tx, c.Case.ID, sqlc.ReviewAssignmentActionCLAIMED, "", a.ID, a.ID, "", now); err != nil {
			return err
		}
		if err := e.audit(ctx, tx, a, "claimed", c.ID, map[string]any{"after": map[string]any{"assignedReviewerId": a.ID}}, nil, now); err != nil {
			return err
		}
		return e.start(ctx, tx, a, c, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application claimed", map[string]any{"id": id, "assignedReviewerId": a.ID, "assignedAt": httpx.Time(now)})
}

// Start is the assigned reviewer picking up a resubmission or a reassigned case.
// POST …/{id}/review
func (e *Engine) Start(w http.ResponseWriter, r *http.Request) error {
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := c.holds(a); err != nil {
			return err
		}
		if c.Status != Submitted {
			return refuse(400, "INVALID_STATUS", "Only submitted applications can be marked under review")
		}
		return e.start(ctx, tx, a, c, now)
	})
	if err != nil {
		return err
	}
	return e.respond(w, r, a, id, "Application marked under review")
}

func (e *Engine) respond(w http.ResponseWriter, r *http.Request, a Actor, id, msg string) error {
	out, err := e.Detail(r.Context(), a, id)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, msg, out)
}

func standingErr(st iam.AdminStanding) error {
	switch st {
	case iam.AdminEligible:
		return nil
	case iam.AdminNotFound:
		return refuse(404, "TARGET_NOT_FOUND", "Target reviewer not found")
	case iam.AdminInactive:
		return refuse(400, "TARGET_INACTIVE", "Target reviewer is not an active admin")
	case iam.AdminUnavailable:
		return refuse(400, "TARGET_UNAVAILABLE", "Target reviewer is unavailable")
	case iam.AdminOutOfScope:
		return refuse(400, "TARGET_OUT_OF_SCOPE", "Target reviewer does not have scope covering this application's country")
	}
	return refuse(400, "TARGET_NOT_CAPABLE", "Target reviewer does not have the required capability")
}

// needs are the keys an admin must hold to be handed the case as it stands.
func (e *Engine) needs(c current) []iam.PermissionKey {
	p := e.Kind.Names().Perms
	switch {
	case c.awaitingSenior():
		return []iam.PermissionKey{p.HighRisk, p.Approve, p.Review}
	case c.openEscalation():
		return []iam.PermissionKey{p.Receive, p.Review}
	}
	return []iam.PermissionKey{p.Review}
}

func (e *Engine) eligible(ctx context.Context, adminID string, keys []iam.PermissionKey, countryID string) error {
	for _, k := range keys {
		_, st, err := e.Admins.AdminStandingFor(ctx, adminID, k, countryID)
		if err != nil {
			return err
		}
		if err := standingErr(st); err != nil {
			return err
		}
	}
	return nil
}

// holders lists the admins eligible for every key, without the excluded ones.
func (e *Engine) holders(ctx context.Context, keys []iam.PermissionKey, countryID string, exclude ...string) ([]iam.AdminRef, error) {
	first, err := e.Admins.AdminsHolding(ctx, keys[0], countryID)
	if err != nil {
		return nil, err
	}
	out := []iam.AdminRef{}
	for _, ref := range first {
		if slices.Contains(exclude, ref.ID) {
			continue
		}
		ok := true
		for _, k := range keys[1:] {
			_, st, err := e.Admins.AdminStandingFor(ctx, ref.ID, k, countryID)
			if err != nil {
				return nil, err
			}
			ok = ok && st == iam.AdminEligible
		}
		if ok {
			out = append(out, ref)
		}
	}
	return out, nil
}

// Reviewers lists who the case can be handed to; ?for=escalate lists the
// escalation receivers instead.
// GET …/{id}/eligible-reviewers
func (e *Engine) Reviewers(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), ActorOf(r)
	c, err := e.peek(ctx, a, r.PathValue("id"))
	if err != nil {
		return err
	}
	keys, exclude := e.needs(c), []string{c.Case.EscalatedByAdminId.String, c.Recommender}
	if r.URL.Query().Get("for") == "escalate" {
		p := e.Kind.Names().Perms
		keys, exclude = []iam.PermissionKey{p.Receive, p.Review}, append(exclude, a.ID)
	}
	out, err := e.holders(ctx, keys, c.CountryID, exclude...)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Eligible reviewers fetched", out)
}

type handBody struct {
	TargetAdminID string `json:"targetAdminId"`
	Reason        string `json:"reason"`
}

func (b *handBody) Validate() []httpx.FieldError {
	b.TargetAdminID, b.Reason = strings.TrimSpace(b.TargetAdminID), strings.TrimSpace(b.Reason)
	if len(b.Reason) > maxText {
		return []httpx.FieldError{{Field: "reason", Message: "is too long"}}
	}
	return nil
}

const maxText = 2000

// Reassign is the supervisory hand-off.
// POST …/{id}/reassign
func (e *Engine) Reassign(w http.ResponseWriter, r *http.Request) error {
	var b handBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.TargetAdminID == "" {
		return refuse(400, "MISSING_FIELDS", "targetAdminId is required")
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	seen, err := e.peek(ctx, a, id)
	if err != nil {
		return err
	}
	if err := reassignable(seen, b.TargetAdminID); err != nil {
		return err
	}
	needs := e.needs(seen)
	if err := e.eligible(ctx, b.TargetAdminID, needs, seen.CountryID); err != nil {
		return err
	}
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := reassignable(c, b.TargetAdminID); err != nil {
			return err
		}
		if !slices.Equal(e.needs(c), needs) {
			return errStale // who it may go to changed since the target was checked
		}
		if err := unchanged(tx.Q.AssignCase(ctx, sqlc.AssignCaseParams{ID: c.Case.ID, ToAdmin: store.Text(b.TargetAdminID),
			FromAdmin: c.Case.AssignedReviewerId, AssignedAt: store.TS(now), Now: store.TS(now)})); err != nil {
			return err
		}
		if err := recordAssignment(ctx, tx, c.Case.ID, sqlc.ReviewAssignmentActionREASSIGNED, c.assignee(), b.TargetAdminID, a.ID, b.Reason, now); err != nil {
			return err
		}
		return e.audit(ctx, tx, a, "reassigned", c.ID, diff("assignedReviewerId", orNil(c.assignee()), b.TargetAdminID),
			map[string]any{"previousReviewerId": orNil(c.assignee()), "newReviewerId": b.TargetAdminID, "reason": orNil(b.Reason)}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application reassigned", map[string]any{"id": id, "assignedReviewerId": b.TargetAdminID, "assignedAt": httpx.Time(now)})
}

func reassignable(c current, target string) error {
	switch {
	case Terminal(c.Status):
		return badStatus("reassign", c.Status)
	case target == c.assignee():
		return errNoChange
	case target == c.Case.EscalatedByAdminId.String:
		return errToEscalator
	case target == c.Recommender:
		return errToRecommender
	}
	return nil
}

// Escalate hands the case up: to a named receiver, or to the country's open
// pool. The escalator can never act on it again.
// POST …/{id}/escalate
func (e *Engine) Escalate(w http.ResponseWriter, r *http.Request) error {
	var b handBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Reason == "" {
		return errReasonRequired
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	seen, err := e.peek(ctx, a, id)
	if err != nil {
		return err
	}
	if err := escalatable(seen, a); err != nil {
		return err
	}
	p := e.Kind.Names().Perms
	if b.TargetAdminID == a.ID {
		return errToSelf
	}
	keys := []iam.PermissionKey{p.Receive, p.Review}
	if b.TargetAdminID != "" {
		if err := e.eligible(ctx, b.TargetAdminID, keys, seen.CountryID); err != nil {
			return err
		}
	} else {
		// The open pool: a country-scoped receiver must exist, or it is a dead end.
		hs, err := e.holders(ctx, keys, seen.CountryID, a.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(hs, func(h iam.AdminRef) bool { return !h.Global }) {
			return errNoReceiver
		}
	}
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := escalatable(c, a); err != nil {
			return err
		}
		var assignedAt pgtype.Timestamp
		if b.TargetAdminID != "" {
			assignedAt = store.TS(now)
		}
		if err := unchanged(tx.Q.EscalateCase(ctx, sqlc.EscalateCaseParams{ID: c.Case.ID, ToAdmin: store.Text(b.TargetAdminID), AssignedAt: assignedAt,
			FromAdmin: c.Case.AssignedReviewerId, ByAdmin: a.ID, Reason: b.Reason, Now: store.TS(now)})); err != nil {
			return err
		}
		if err := recordAssignment(ctx, tx, c.Case.ID, sqlc.ReviewAssignmentActionESCALATED, c.assignee(), b.TargetAdminID, a.ID, b.Reason, now); err != nil {
			return err
		}
		return e.audit(ctx, tx, a, "escalated", c.ID, diff("assignedReviewerId", orNil(c.assignee()), orNil(b.TargetAdminID)),
			map[string]any{"reason": b.Reason, "countryId": c.CountryID, "targetAdminId": orNil(b.TargetAdminID), "openPool": b.TargetAdminID == ""}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Application escalated", map[string]any{"id": id, "escalatedByAdminId": a.ID,
		"escalatedAt": httpx.Time(now), "assignedReviewerId": orNil(b.TargetAdminID)})
}

func escalatable(c current, a Actor) error {
	if err := c.holds(a); err != nil {
		return err
	}
	switch {
	case c.awaitingSenior():
		return errAwaitingSenior
	case c.Case.EscalatedByAdminId.Valid:
		return errEscalated
	case Terminal(c.Status):
		return badStatus("escalate", c.Status)
	}
	return nil
}

// FlagRisk marks the case high-risk: its approval then needs two people.
// Risk is never lowered.
// POST …/{id}/flag-risk
func (e *Engine) FlagRisk(w http.ResponseWriter, r *http.Request) error {
	var b handBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Reason == "" {
		return errReasonRequired
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.lock(ctx, tx, a, id)
		if err != nil {
			return err
		}
		if err := c.holds(a); err != nil {
			return err
		}
		if Terminal(c.Status) {
			return badStatus("flag", c.Status)
		}
		return e.raise(ctx, tx, a, &c, []string{RiskReviewer}, b.Reason, now)
	})
	if err != nil {
		return err
	}
	return e.respond(w, r, a, id, "Application flagged as high risk")
}

// RiskReviewer: a reviewer judged the application high-risk.
const RiskReviewer = "REVIEWER_FLAGGED"

// raise adds risk reasons, and with the first makes the case HIGH.
func (e *Engine) raise(ctx context.Context, tx *store.Tx, a Actor, c *current, reasons []string, note string, now time.Time) error {
	all := slices.Clone(c.Case.RiskReasons)
	for _, x := range reasons {
		if !slices.Contains(all, x) {
			all = append(all, x)
		}
	}
	if len(all) == len(c.Case.RiskReasons) && note == "" {
		return nil
	}
	by := ""
	if note != "" {
		by = a.ID
	}
	if err := tx.Q.SetCaseRisk(ctx, sqlc.SetCaseRiskParams{ID: c.Case.ID, Reasons: all, ByAdmin: store.Text(by), Note: store.Text(note), Now: store.TS(now)}); err != nil {
		return err
	}
	before := string(c.Case.RiskLevel)
	c.Case.RiskLevel, c.Case.RiskReasons = sqlc.ReviewRiskLevelHIGH, all
	return e.audit(ctx, tx, a, "risk_raised", c.ID, diff("riskLevel", before, "HIGH"), map[string]any{"reasons": reasons, "note": orNil(note)}, now)
}

type overrideInput struct {
	Code          string `json:"code"`
	Justification string `json:"justification"`
}

type itemInput struct {
	Target         string `json:"target"`
	Field          string `json:"field"`
	DocumentTypeID string `json:"documentTypeId"`
	Message        string `json:"message"`
}

type decisionBody struct {
	ReasonCode string `json:"reasonCode"`
	// The applicant's explanation: rejectionReason or revisionNotes, as the
	// ERP names them.
	RejectionReason string          `json:"rejectionReason"`
	RevisionNotes   string          `json:"revisionNotes"`
	InternalNote    string          `json:"internalNote"`
	Items           []itemInput     `json:"items"`
	Overrides       []overrideInput `json:"overrides"`
	// SubmissionID is the submission the reviewer was looking at (required).
	SubmissionID string `json:"submissionId"`
}

func (b *decisionBody) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	for _, f := range []struct {
		n string
		v *string
	}{{"reasonCode", &b.ReasonCode}, {"rejectionReason", &b.RejectionReason}, {"revisionNotes", &b.RevisionNotes}, {"internalNote", &b.InternalNote}} {
		if *f.v = strings.TrimSpace(*f.v); len(*f.v) > maxText {
			errs = append(errs, httpx.FieldError{Field: f.n, Message: "is too long"})
		}
	}
	if len(b.Items) > 50 {
		errs = append(errs, httpx.FieldError{Field: "items", Message: "at most 50 items"})
	}
	for i := range b.Items {
		it := &b.Items[i]
		if it.Message = strings.TrimSpace(it.Message); it.Message == "" || len(it.Message) > maxText {
			errs = append(errs, httpx.FieldError{Field: "items", Message: "every item needs a message"})
			break
		}
	}
	for i := range b.Overrides {
		o := &b.Overrides[i]
		if o.Justification = strings.TrimSpace(o.Justification); len(o.Justification) < 10 || len(o.Justification) > maxText {
			errs = append(errs, httpx.FieldError{Field: "overrides", Message: "every override needs a justification of at least 10 characters"})
			break
		}
	}
	return errs
}

// deciding locks the case for a decision by its reviewer on its current submission.
func (e *Engine) deciding(ctx context.Context, tx *store.Tx, a Actor, id, verb, submission string) (current, error) {
	c, err := e.lock(ctx, tx, a, id)
	if err != nil {
		return c, err
	}
	if !a.Perms.Has(e.Kind.Names().Perms.Review) {
		return c, errForbidden
	}
	if c.Status != UnderReview {
		return c, badStatus(verb, c.Status)
	}
	if err := c.holds(a); err != nil {
		return c, err
	}
	if c.Submission == "" {
		return c, errNoSubmission
	}
	if submission == "" {
		return c, errNoSubmissionID
	}
	if submission != c.Submission {
		return c, errStale
	}
	return c, nil
}

// DecidingDocument locks an application for a decision on one of its
// documents: the same scope, permission, stage and custody as a decision on
// the application itself.
func (e *Engine) DecidingDocument(ctx context.Context, tx *store.Tx, a Actor, id string) error {
	c, err := e.lock(ctx, tx, a, id)
	if err != nil {
		return err
	}
	if !a.Perms.Has(e.Kind.Names().Perms.Review) {
		return errForbidden
	}
	if c.Status != UnderReview {
		return badStatus("decide a document of", c.Status)
	}
	return c.holds(a)
}

// Visible refuses an application the admin cannot see: missing, a draft, out
// of scope (404), or without the permission to read its kind (403).
func (e *Engine) Visible(a Actor, app App, err error) error {
	if err := e.visible(a, app, err); err != nil {
		return err
	}
	if !a.Perms.Has(e.Kind.Names().Perms.Read) {
		return errForbidden
	}
	return nil
}

var errNoDocuments = errors.New("merchant: no documents source")

// other is the reserved reason that carries only the admin's own words.
const other = "OTHER"

// reason resolves a controlled reason; the applicant is told the reviewer's
// words, or the reason's own when there are none.
func (e *Engine) reason(ctx context.Context, tx *store.Tx, action, countryID, code, words string) (string, string, error) {
	if code == "" {
		return "", "", refuse(400, "MISSING_FIELDS", "reasonCode is required")
	}
	if code == other {
		if len([]rune(words)) < 20 {
			return "", "", errOtherNeedsWords
		}
		return code, words, nil
	}
	row, err := tx.Q.ActionReasonByCode(ctx, sqlc.ActionReasonByCodeParams{Code: code, CountryID: countryID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errUnknownReason
	}
	if err != nil {
		return "", "", err
	}
	if !slices.Contains(row.AppliesTo, action) {
		return "", "", refuse(400, "REASON_NOT_APPLICABLE", "\""+row.Label+"\" is not a reason for this action")
	}
	if words == "" {
		words = strings.TrimSpace(row.Description.String)
	}
	if words == "" {
		words = row.Label
	}
	return row.Code, words, nil
}

func (e *Engine) decide(ctx context.Context, tx *store.Tx, c current, kind sqlc.ReviewDecisionKind, a Actor, code, msg, note, first string, overrides []Override, now time.Time) (string, error) {
	if overrides == nil {
		overrides = []Override{}
	}
	ov, err := json.Marshal(overrides)
	if err != nil {
		return "", err
	}
	return tx.Q.InsertReviewDecision(ctx, sqlc.InsertReviewDecisionParams{CaseID: c.Case.ID, SubmissionID: store.Text(c.Submission), Kind: kind,
		AdminID: store.Text(a.ID), Now: store.TS(now), ReasonCode: store.Text(code), Message: store.Text(msg), InternalNote: store.Text(note),
		RiskLevel: c.Case.RiskLevel, FirstApprover: store.Text(first), Overrides: ov})
}

// Reject ends the application. POST …/{id}/reject
func (e *Engine) Reject(w http.ResponseWriter, r *http.Request) error {
	var b decisionBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	words := b.RejectionReason
	if words == "" {
		words = b.RevisionNotes
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.deciding(ctx, tx, a, id, "reject", b.SubmissionID)
		if err != nil {
			return err
		}
		code, msg, err := e.reason(ctx, tx, e.Kind.Names().Verb+".rejected", c.CountryID, b.ReasonCode, words)
		if err != nil {
			return err
		}
		if _, err := e.decide(ctx, tx, c, sqlc.ReviewDecisionKindREJECTED, a, code, msg, b.InternalNote, "", nil, now); err != nil {
			return err
		}
		if err := e.Kind.Move(ctx, tx, c.ID, Decision{To: Rejected, AdminID: a.ID, ReasonCode: code, Message: msg, At: now}); err != nil {
			return err
		}
		if err := e.audit(ctx, tx, a, "rejected", c.ID, map[string]any{"before": map[string]any{"status": c.Status},
			"after": map[string]any{"status": Rejected, "reasonCode": code}}, map[string]any{"reasonCode": code, "submissionId": c.Submission}, now); err != nil {
			return err
		}
		return e.Kind.Notify(ctx, tx, c.ID, EventRejected)
	})
	if err != nil {
		return err
	}
	return e.respond(w, r, a, id, "Application rejected")
}

// The applicant's notifications.
const (
	EventSubmitted = "submitted"
	EventRevision  = "revision_requested"
	EventApproved  = "approved"
	EventRejected  = "rejected"
)

// RequestRevision sends the application back with what must change. The
// reviewer keeps the case. POST …/{id}/needs-revision
func (e *Engine) RequestRevision(w http.ResponseWriter, r *http.Request) error {
	var b decisionBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	words := b.RevisionNotes
	if words == "" {
		words = b.RejectionReason
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	names := e.Kind.Names()
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.deciding(ctx, tx, a, id, "request revision on", b.SubmissionID)
		if err != nil {
			return err
		}
		code, msg, err := e.reason(ctx, tx, names.Verb+".needs_revision", c.CountryID, b.ReasonCode, words)
		if err != nil {
			return err
		}
		did, err := e.decide(ctx, tx, c, sqlc.ReviewDecisionKindREVISIONREQUESTED, a, code, msg, b.InternalNote, "", nil, now)
		if err != nil {
			return err
		}
		items := b.Items
		if len(items) == 0 {
			items = []itemInput{{Target: "GENERAL", Message: msg}}
		}
		for i, it := range items {
			if err := e.checkItem(ctx, tx, names, c.CountryID, it); err != nil {
				return err
			}
			if err := tx.Q.InsertRevisionItem(ctx, sqlc.InsertRevisionItemParams{DecisionID: did, Position: int32(i + 1), //nolint:gosec // at most 50
				Target: sqlc.ReviewItemTarget(it.Target), Field: store.Text(it.Field), DocumentTypeID: store.Text(it.DocumentTypeID),
				Message: it.Message, Now: store.TS(now)}); err != nil {
				return err
			}
		}
		if err := e.Kind.Move(ctx, tx, c.ID, Decision{To: NeedsRevision, AdminID: a.ID, ReasonCode: code, Message: msg, At: now}); err != nil {
			return err
		}
		if err := e.audit(ctx, tx, a, "needs_revision", c.ID, map[string]any{"before": map[string]any{"status": c.Status},
			"after": map[string]any{"status": NeedsRevision, "reasonCode": code}},
			map[string]any{"reasonCode": code, "submissionId": c.Submission, "items": len(items)}, now); err != nil {
			return err
		}
		return e.Kind.Notify(ctx, tx, c.ID, EventRevision)
	})
	if err != nil {
		return err
	}
	return e.respond(w, r, a, id, "Revision requested")
}

func (e *Engine) checkItem(ctx context.Context, tx *store.Tx, n Names, countryID string, it itemInput) error {
	bad := func(m string) error { return httpx.Validation(httpx.FieldError{Field: "items", Message: m}) }
	switch it.Target {
	case "GENERAL":
		if it.Field != "" || it.DocumentTypeID != "" {
			return bad("a general item names no field or document")
		}
	case "FIELD":
		if it.DocumentTypeID != "" || !slices.Contains(n.Fields, it.Field) {
			return bad("unknown field: " + it.Field)
		}
	case "DOCUMENT":
		if it.Field != "" {
			return bad("a document item names no field")
		}
		if e.Documents == nil {
			return errNoDocuments
		}
		ok, err := e.Documents.TypeInCountry(ctx, tx.Tx, it.DocumentTypeID, countryID)
		if err != nil {
			return err
		}
		if !ok {
			return bad("unknown document type")
		}
	default:
		return bad("target must be FIELD, DOCUMENT or GENERAL")
	}
	return nil
}

// settle checks the findings against the overrides given: every finding must
// be gone or overridden by an admin allowed to, with a justification.
func settle(findings []Finding, in []overrideInput, mayOverride bool) ([]Override, error) {
	var out []Override
	for _, f := range findings {
		code := f.Code
		if f.Refuse != "" {
			code = f.Refuse
		}
		i := slices.IndexFunc(in, func(o overrideInput) bool { return o.Code == f.Code })
		if !f.Overridable || i < 0 {
			status := http.StatusConflict
			if code == "DOCUMENTS_NOT_APPROVED" || code == "APPLICATION_INCOMPLETE" {
				status = http.StatusBadRequest // Express's status for these two
			}
			return nil, refuse(status, code, f.Message)
		}
		if !mayOverride {
			return nil, refuse(403, "OVERRIDE_NOT_ALLOWED", "You are not allowed to approve over an unmet requirement")
		}
		out = append(out, Override{Code: f.Code, Detail: f.Message, Justification: in[i].Justification})
	}
	return out, nil
}

// Approve approves the application, or, for a high-risk one nobody has
// recommended yet, records this approver's recommendation and hands the case
// to a second, different admin who may approve high-risk applications.
// POST …/{id}/approve
func (e *Engine) Approve(w http.ResponseWriter, r *http.Request) error {
	var b decisionBody
	if r.ContentLength != 0 {
		if err := httpx.DecodeValid(w, r, &b); err != nil {
			return err
		}
	}
	ctx, a, id, now := r.Context(), ActorOf(r), r.PathValue("id"), e.now()
	p := e.Kind.Names().Perms
	seen, err := e.peek(ctx, a, id)
	if err != nil {
		return err
	}
	// Asked before the transaction: IAM reads on its own connection.
	seniors, err := e.holders(ctx, []iam.PermissionKey{p.HighRisk, p.Approve, p.Review, p.Claim}, seen.CountryID, a.ID, seen.Case.EscalatedByAdminId.String)
	if err != nil {
		return err
	}
	var result any
	var after func(context.Context)
	recommended := false
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		c, err := e.deciding(ctx, tx, a, id, "approve", b.SubmissionID)
		if err != nil {
			return err
		}
		as, err := e.Kind.Assess(ctx, tx, c.ID, now)
		if err != nil {
			return err
		}
		if err := e.raise(ctx, tx, a, &c, as.RiskReasons, "", now); err != nil {
			return err
		}
		overrides, err := settle(as.Findings, b.Overrides, a.Perms.Has(p.Override))
		if err != nil {
			return err
		}
		high := c.Case.RiskLevel == sqlc.ReviewRiskLevelHIGH
		if high && !c.awaitingSenior() {
			if len(seniors) == 0 {
				return errNoSenior
			}
			recommended = true
			return e.recommend(ctx, tx, a, c, b.InternalNote, overrides, now)
		}
		if high && !a.Perms.Has(p.HighRisk) {
			return errSeniorOnly
		}
		first := ""
		if high {
			first = c.Recommender
		}
		if _, err := e.decide(ctx, tx, c, sqlc.ReviewDecisionKindAPPROVED, a, "", "", b.InternalNote, first, overrides, now); err != nil {
			return err
		}
		if result, after, err = e.Kind.Approve(ctx, tx, c.ID, a.ID, now); err != nil {
			return err
		}
		if err := e.audit(ctx, tx, a, "approved", c.ID, diff("status", c.Status, Approved),
			map[string]any{"submissionId": c.Submission, "riskLevel": string(c.Case.RiskLevel), "firstApproverAdminId": orNil(first), "overrides": overrides}, now); err != nil {
			return err
		}
		return e.Kind.Notify(ctx, tx, c.ID, EventApproved)
	})
	if err != nil {
		return err
	}
	if after != nil {
		after(ctx)
	}
	app, err := e.Detail(ctx, a, id)
	if err != nil {
		return err
	}
	if recommended {
		return httpx.Success(w, 200, "Approval recommended; a second admin must confirm it", map[string]any{"application": app, "recommended": true})
	}
	return httpx.Success(w, 200, "Application approved", map[string]any{"application": app, "recommended": false, "created": result})
}

func (e *Engine) recommend(ctx context.Context, tx *store.Tx, a Actor, c current, note string, overrides []Override, now time.Time) error {
	if _, err := e.decide(ctx, tx, c, sqlc.ReviewDecisionKindAPPROVALRECOMMENDED, a, "", "", note, "", overrides, now); err != nil {
		return err
	}
	if err := unchanged(tx.Q.AssignCase(ctx, sqlc.AssignCaseParams{ID: c.Case.ID, FromAdmin: store.Text(a.ID), Now: store.TS(now)})); err != nil {
		return err
	}
	if err := recordAssignment(ctx, tx, c.Case.ID, sqlc.ReviewAssignmentActionRECOMMENDED, a.ID, "", a.ID, "", now); err != nil {
		return err
	}
	return e.audit(ctx, tx, a, "approval_recommended", c.ID, diff("assignedReviewerId", a.ID, nil),
		map[string]any{"submissionId": c.Submission, "overrides": overrides}, now)
}
