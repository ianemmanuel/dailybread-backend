// Package appeals is the formal appeal against a rejected application, a
// platform suspension or a ban (merchant PLAN 2.6), logged by an admin on the
// business's behalf:
//
//	OPEN ──claim──▶ UNDER_REVIEW ──▶ UPHELD | OVERTURNED
//	  └──(5 days)──▶ ESCALATED ──claim──▶ UNDER_REVIEW
//
// UPHELD: the decision stands. OVERTURNED has an effect, never a rewrite of
// history: a rejection stays rejected and allows one new, linked application;
// a suspension is lifted in the same transaction; a ban stays terminal, and the
// business may apply again with its own login, email and phone
// (merchants.ReleaseIdentity).
package appeals

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/merchants"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve the ERP's appeal routes, on Express's paths.
type Handlers struct {
	Store  *store.Store
	Admins review.Admins
	Now    func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

const (
	open      = "OPEN"
	reviewing = "UNDER_REVIEW"
	escalated = "ESCALATED"
	upheld    = "UPHELD"
	overturn  = "OVERTURNED"

	rejection  = "APPLICATION_REJECTION"
	suspension = "ACCOUNT_SUSPENSION"
	ban        = "ACCOUNT_BAN"

	maxText = 2000
	// minJustification is what must be written to resolve the appeal of one's
	// own decision, or of a decision nobody is recorded as having taken.
	minJustification = 20
)

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errNotFound     = refuse(404, "NOT_FOUND", "Appeal not found")
	errResolved     = refuse(400, "ALREADY_RESOLVED", "This appeal is already resolved")
	errClaimed      = refuse(409, "ALREADY_CLAIMED", "Appeal is already claimed")
	errClaimedNow   = refuse(409, "ALREADY_CLAIMED", "Appeal was claimed by another admin just now")
	errChanged      = refuse(409, "APPEAL_CHANGED", "This appeal changed while you were working on it. Reload and try again.")
	errByYou        = refuse(403, "ESCALATED_BY_YOU", "You escalated this appeal and can no longer act on it")
	errReceiverOnly = refuse(403, "ESCALATION_RECEIVER_ONLY", "This appeal was escalated and is only actionable by admins who receive escalations")
	errGlobalClaim  = refuse(403, "GLOBAL_CANNOT_CLAIM_ESCALATION", "Escalated appeals can only be claimed by country-scoped admins for that country")
	errTerminal     = refuse(403, "TERMINAL_ESCALATION", "This appeal reached you via escalation — it must be resolved directly, not escalated again")
	errEscalateHeld = refuse(403, "NOT_CLAIMED", "Claim this appeal before you can escalate it")
	errResolveHeld  = refuse(403, "NOT_CLAIMED", "Claim this appeal before you can resolve it")
	errNoReceiver   = refuse(400, "NO_ESCALATION_RECEIVER", "No admin can currently receive escalations for this country — reassign this appeal directly to a specific admin instead, or ask a supervisor to grant the receive-escalation permission to someone in this country.")
	errReason       = refuse(400, "MISSING_FIELDS", "reason is required")
	errAlreadyOpen  = refuse(409, "APPEAL_ALREADY_OPEN", "An appeal of this decision is already open")
	errAlreadyWon   = refuse(409, "ALREADY_OVERTURNED", "This decision was already overturned on appeal")
	errReinstate    = refuse(403, "REINSTATE_NOT_ALLOWED", "Overturning a suspension reinstates the merchant, which you do not have permission to do. Reassign the appeal to an admin who can.")
	errOwnDecision  = refuse(400, "SAME_REVIEWER_JUSTIFICATION_REQUIRED", "You took the decision under appeal. Reassign the appeal, or explain in at least 20 characters why you are the one resolving it.")
	errNoDecider    = refuse(400, "ORIGINAL_DECIDER_UNKNOWN", "Nobody is recorded as having taken the decision under appeal, so it may have been you. Explain in at least 20 characters why you are the one resolving it.")
)

func str(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func tm(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func done(s sqlc.AppealStatus) bool { return s == upheld || s == overturn }

// find reads an appeal in the actor's scope. Its subject never changes, so
// the country read here still holds under a later lock.
func (h *Handlers) find(ctx context.Context, a review.Actor, id string) (sqlc.AppealByIDRow, error) {
	p, err := h.Store.Q.AppealByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.Covers(p.CountryId)) {
		return p, errNotFound
	}
	return p, err
}

type capabilities struct {
	CanClaim    bool `json:"canClaim"`
	CanEscalate bool `json:"canEscalate"`
	CanReassign bool `json:"canReassign"`
	CanResolve  bool `json:"canResolve"`
	// NeedsJustification: the caller took the appealed decision, or nobody
	// knows who did (originalDecisionByAdminId is null).
	NeedsJustification bool `json:"needsJustification"`
	// CanOverturn is false when overturning would need a permission the caller lacks.
	CanOverturn bool `json:"canOverturn"`
}

func can(a review.Actor, p sqlc.MerchantAppeal) capabilities {
	if done(p.Status) {
		return capabilities{}
	}
	held := p.AssignedReviewerId.Valid && p.AssignedReviewerId.String == a.ID
	return capabilities{CanClaim: a.Perms.Has(iam.PermMerchantsAppealsClaim) && claimable(a, p) == nil,
		CanEscalate: a.Perms.Has(iam.PermMerchantsAppealsEscalate) && escalatable(a, p) == nil,
		CanReassign: a.Perms.Has(iam.PermMerchantsAppealsReassign), CanResolve: held && a.Perms.Has(iam.PermMerchantsAppealsManage),
		NeedsJustification: justify(a, p) != nil,
		CanOverturn:        p.SubjectType != suspension || a.Perms.Has(iam.PermMerchantsAccountsReinstate)}
}

// justify is why a may not resolve p without a justification: the decision
// under appeal is their own, or its author was never recorded, so nothing
// shows that it is not (PLAN I-9).
func justify(a review.Actor, p sqlc.MerchantAppeal) error {
	switch {
	case !p.OriginalDecisionByAdminId.Valid:
		return errNoDecider
	case p.OriginalDecisionByAdminId.String == a.ID:
		return errOwnDecision
	}
	return nil
}

type names func(pgtype.Text) *string

func present(a review.Actor, p sqlc.MerchantAppeal, subject, country string, name names) map[string]any {
	out := map[string]any{"id": p.ID, "subjectType": string(p.SubjectType), "applicationId": str(p.ApplicationId), "merchantId": str(p.MerchantId),
		"subjectName": subject, "countryId": country, "reason": p.Reason, "status": string(p.Status), "assignedReviewerId": str(p.AssignedReviewerId),
		"assignedAt": tm(p.AssignedAt), "resolvedAt": tm(p.ResolvedAt), "resolvedByAdminId": str(p.ResolvedByAdminId), "resolutionNote": str(p.ResolutionNote),
		"createdByAdminId": p.CreatedByAdminId, "createdAt": httpx.Time(p.CreatedAt.Time), "updatedAt": httpx.Time(p.UpdatedAt.Time),
		"escalatedByAdminId": str(p.EscalatedByAdminId), "escalatedAt": tm(p.EscalatedAt), "escalationReason": str(p.EscalationReason),
		"claimedFromEscalation": p.ClaimedFromEscalation, "originalDecisionByAdminId": str(p.OriginalDecisionByAdminId),
		"sameReviewerJustification": str(p.SameReviewerJustification), "assignedReviewerName": name(p.AssignedReviewerId),
		"resolvedByAdminName": name(p.ResolvedByAdminId), "createdByAdminName": name(store.Text(p.CreatedByAdminId)),
		"escalatedByAdminName": name(p.EscalatedByAdminId), "originalDecisionByAdminName": name(p.OriginalDecisionByAdminId),
		"application": nil, "merchant": nil, "capabilities": can(a, p)}
	about := map[string]any{"legalBusinessName": subject, "countryId": country}
	if p.ApplicationId.Valid {
		about["id"] = p.ApplicationId.String
		out["application"] = about
	} else {
		about["id"] = p.MerchantId.String
		out["merchant"] = about
	}
	return out
}

func people(ps ...sqlc.MerchantAppeal) []pgtype.Text {
	var ids []pgtype.Text
	for _, p := range ps {
		ids = append(ids, p.AssignedReviewerId, p.ResolvedByAdminId, store.Text(p.CreatedByAdminId), p.EscalatedByAdminId, p.OriginalDecisionByAdminId)
	}
	return ids
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, status int, msg, id string) error {
	ctx, a := r.Context(), review.ActorOf(r)
	p, err := h.find(ctx, a, id)
	if err != nil {
		return err
	}
	name, err := review.NamesOf(ctx, h.Admins, people(p.MerchantAppeal)...)
	if err != nil {
		return err
	}
	out := present(a, p.MerchantAppeal, p.SubjectName, p.CountryId, name)
	rows, err := h.Store.Q.AppealAssignments(ctx, id)
	if err != nil {
		return err
	}
	if out["assignments"], err = review.Assignments(ctx, h.Admins, rows); err != nil {
		return err
	}
	return httpx.Success(w, status, msg, out)
}

// Get: GET /api/admin/v1/merchants/appeals/{id}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.respond(w, r, 200, "Appeal fetched", r.PathValue("id"))
}

func (h *Handlers) query(r *http.Request) (review.Query, sqlc.ListAppealsParams, error) {
	a := review.ActorOf(r)
	q, err := review.ParseQuery(r, []string{open, reviewing, escalated, upheld, overturn}, []string{"mine", "unclaimed", "escalated", "escalated_unclaimed"})
	if err != nil {
		return q, sqlc.ListAppealsParams{}, err
	}
	subject := r.URL.Query().Get("subjectType")
	if subject != "" && !slices.Contains([]string{rejection, suspension, ban}, subject) {
		return q, sqlc.ListAppealsParams{}, httpx.Validation(httpx.FieldError{Field: "subjectType", Message: "unknown subject type"})
	}
	scope := review.Countries(a.Scope)
	country, err := q.Country(r.Context(), h.Store.Q, scope)
	p := sqlc.ListAppealsParams{CountryIds: scope, CountryID: country, Status: store.Text(q.Status), SubjectType: store.Text(subject), Queue: q.Queue,
		ActorID: a.ID, Search: store.Text(q.Search)}
	p.RowLimit, p.RowOffset = q.Limits()
	return q, p, err
}

// List: GET /api/admin/v1/merchants/appeals
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), review.ActorOf(r)
	q, p, err := h.query(r)
	if err != nil {
		return err
	}
	total, err := h.Store.Q.CountAppeals(ctx, sqlc.CountAppealsParams{CountryIds: p.CountryIds, CountryID: p.CountryID, Status: p.Status,
		SubjectType: p.SubjectType, Queue: p.Queue, ActorID: p.ActorID, Search: p.Search})
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.ListAppeals(ctx, p)
	if err != nil {
		return err
	}
	all := make([]sqlc.MerchantAppeal, len(rows))
	for i, x := range rows {
		all[i] = x.MerchantAppeal
	}
	name, err := review.NamesOf(ctx, h.Admins, people(all...)...)
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(rows))
	for i, x := range rows {
		out[i] = present(a, x.MerchantAppeal, x.SubjectName, x.CountryId, name)
	}
	return httpx.Success(w, 200, "Appeals fetched", q.Paged("appeals", out, total))
}

// Export: GET /api/admin/v1/merchants/appeals/export
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) error {
	_, p, err := h.query(r)
	if err != nil {
		return err
	}
	p.RowLimit, p.RowOffset = review.ExportLimit, 0
	rows, err := h.Store.Q.ListAppeals(r.Context(), p)
	if err != nil {
		return err
	}
	out := make([][]string, len(rows))
	for i, x := range rows {
		m := x.MerchantAppeal
		out[i] = []string{x.SubjectName, string(m.SubjectType), string(m.Status), m.Reason, m.ResolutionNote.String, review.Day(m.CreatedAt), review.Day(m.ResolvedAt)}
	}
	return review.WriteCSV(w, "merchant-appeals", h.now(), []string{"Subject", "Subject Type", "Status", "Reason", "Resolution Note", "Logged", "Resolved"}, out)
}

type logBody struct {
	SubjectType   string `json:"subjectType"`
	ApplicationID string `json:"applicationId"`
	MerchantID    string `json:"merchantId"`
	Reason        string `json:"reason"`
}

// subject checks, under its lock, that the decision appealed stands, and
// finds who took it (invalid: not recorded).
func subject(ctx context.Context, tx *store.Tx, a review.Actor, b logBody) (by pgtype.Text, err error) {
	if b.SubjectType == rejection {
		app, err := tx.Q.ApplicationForUpdate(ctx, b.ApplicationID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (app.Status == review.Draft || !a.Covers(app.CountryId))) {
			return by, refuse(404, "NOT_FOUND", "Application not found")
		}
		if err != nil {
			return by, err
		}
		if app.Status != review.Rejected {
			return by, refuse(400, "INVALID_STATUS", "This application was not rejected — nothing to appeal")
		}
		by, err = tx.Q.RejectedBy(ctx, app.ID)
		return by, none(err)
	}
	m, err := tx.Q.AccountForAdminUpdate(ctx, b.MerchantID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.Covers(m.CountryId)) {
		return by, refuse(404, "NOT_FOUND", "Merchant account not found")
	}
	if err != nil {
		return by, err
	}
	if b.SubjectType == ban {
		if m.Status != "BANNED" {
			return by, refuse(400, "INVALID_STATUS", "This merchant is not banned — nothing to appeal")
		}
		by, err = tx.Q.BannedBy(ctx, m.ID)
		return by, none(err)
	}
	by, err = tx.Q.SuspendedBy(ctx, m.ID)
	if m.Status != "SUSPENDED" || errors.Is(err, pgx.ErrNoRows) {
		// A compliance suspension is lifted by complying, not by an appeal.
		return by, refuse(400, "INVALID_STATUS", "This merchant account is not suspended by the platform — nothing to appeal")
	}
	return by, err
}

func none(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// Log: POST /api/admin/v1/merchants/appeals
func (h *Handlers) Log(w http.ResponseWriter, r *http.Request) error {
	var b logBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.Reason = strings.TrimSpace(b.Reason)
	id := b.MerchantID
	switch {
	case !slices.Contains([]string{rejection, suspension, ban}, b.SubjectType):
		return refuse(400, "MISSING_FIELDS", "subjectType is required")
	case b.Reason == "":
		return errReason
	case len(b.Reason) > maxText:
		return httpx.Validation(httpx.FieldError{Field: "reason", Message: "is too long"})
	case b.SubjectType == rejection:
		if id = b.ApplicationID; id == "" {
			return refuse(400, "MISSING_FIELDS", "applicationId is required")
		}
	case id == "":
		return refuse(400, "MISSING_FIELDS", "merchantId is required")
	}
	ctx, a, now := r.Context(), review.ActorOf(r), h.now()
	var out sqlc.MerchantAppeal
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		by, err := subject(ctx, tx, a, b)
		if err != nil {
			return err
		}
		if b.SubjectType != suspension { // a rejection and a ban are decided once; each suspension is its own
			last, err := tx.Q.LatestAppealStatus(ctx, sqlc.LatestAppealStatusParams{SubjectType: sqlc.AppealSubjectType(b.SubjectType), SubjectID: id})
			if none(err) != nil {
				return err
			}
			if last == overturn {
				return errAlreadyWon
			}
		}
		p := sqlc.InsertAppealParams{SubjectType: sqlc.AppealSubjectType(b.SubjectType), Reason: b.Reason, AdminID: a.ID, OriginalDecisionBy: by, Now: store.TS(now)}
		if b.SubjectType == rejection {
			p.ApplicationID = store.Text(id)
		} else {
			p.MerchantID = store.Text(id)
		}
		if out, err = tx.Q.InsertAppeal(ctx, p); err != nil {
			return err
		}
		return audit(ctx, tx, store.Admin(a.ID), "logged", out.ID, map[string]any{"after": map[string]any{"subjectType": b.SubjectType,
			"applicationId": str(out.ApplicationId), "merchantId": str(out.MerchantId)}}, map[string]any{"originalDecisionByAdminId": str(by)}, now)
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.ConstraintName == "MerchantAppeal_applicationId_open_key" || pg.ConstraintName == "MerchantAppeal_merchantId_subjectType_open_key") {
		return errAlreadyOpen
	}
	if err != nil {
		return err
	}
	return h.respond(w, r, 201, "Appeal logged", out.ID)
}

func audit(ctx context.Context, tx *store.Tx, by store.Actor, verb, id string, changes, meta any, now time.Time) error {
	return tx.Audit(ctx, by, "merchant_appeal."+verb, "MerchantAppeal", id, changes, meta, now)
}

// act locks an unresolved appeal in scope and runs fn.
func (h *Handlers) act(ctx context.Context, a review.Actor, id string, fn func(tx *store.Tx, p sqlc.MerchantAppeal, seen sqlc.AppealByIDRow) error) error {
	seen, err := h.find(ctx, a, id)
	if err != nil {
		return err
	}
	return h.Store.Write(ctx, func(tx *store.Tx) error {
		p, err := tx.Q.AppealForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if done(p.Status) {
			return errResolved
		}
		return fn(tx, p, seen)
	})
}

func claimable(a review.Actor, p sqlc.MerchantAppeal) error {
	switch {
	case p.AssignedReviewerId.Valid:
		return errClaimed
	case p.EscalatedByAdminId.String == a.ID:
		return errByYou
	case p.Status == escalated && !a.Perms.Has(iam.PermMerchantsAppealsReceiveEscalation):
		return errReceiverOnly
	case p.Status == escalated && a.Scope.IsGlobal():
		return errGlobalClaim
	}
	return nil
}

func record(ctx context.Context, tx *store.Tx, id string, action sqlc.ReviewAssignmentAction, from pgtype.Text, to, by, reason string, now time.Time) error {
	return tx.Q.InsertReviewAssignment(ctx, sqlc.InsertReviewAssignmentParams{AppealID: store.Text(id), Action: action, FromAdmin: from,
		ToAdmin: store.Text(to), ByAdmin: store.Text(by), Reason: store.Text(reason), Now: store.TS(now)})
}

// Claim: POST /api/admin/v1/merchants/appeals/{id}/claim
func (h *Handlers) Claim(w http.ResponseWriter, r *http.Request) error {
	ctx, a, id, now := r.Context(), review.ActorOf(r), r.PathValue("id"), h.now()
	err := h.act(ctx, a, id, func(tx *store.Tx, p sqlc.MerchantAppeal, _ sqlc.AppealByIDRow) error {
		if err := claimable(a, p); err != nil {
			return err
		}
		pool := p.Status == escalated
		n, err := tx.Q.AssignAppeal(ctx, sqlc.AssignAppealParams{ID: id, ToAdmin: a.ID, FromEscalation: pool, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errClaimedNow
		}
		if err := record(ctx, tx, id, sqlc.ReviewAssignmentActionCLAIMED, pgtype.Text{}, a.ID, a.ID, "", now); err != nil {
			return err
		}
		return audit(ctx, tx, store.Admin(a.ID), "claimed", id, map[string]any{"after": map[string]any{"assignedReviewerId": a.ID, "claimedFromEscalation": pool}}, nil, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Appeal claimed", map[string]any{"id": id, "assignedReviewerId": a.ID, "assignedAt": httpx.Time(now)})
}

func escalatable(a review.Actor, p sqlc.MerchantAppeal) error {
	switch {
	case p.ClaimedFromEscalation:
		return errTerminal
	case p.EscalatedByAdminId.String == a.ID:
		return errByYou
	case p.AssignedReviewerId.String != a.ID:
		return errEscalateHeld
	}
	return nil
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

// Escalate hands the appeal to the country's open escalation pool.
// POST /api/admin/v1/merchants/appeals/{id}/escalate
func (h *Handlers) Escalate(w http.ResponseWriter, r *http.Request) error {
	var b handBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Reason == "" {
		return errReason
	}
	ctx, a, id, now := r.Context(), review.ActorOf(r), r.PathValue("id"), h.now()
	seen, err := h.find(ctx, a, id)
	if err != nil {
		return err
	}
	receivers, err := h.Admins.AdminsHolding(ctx, iam.PermMerchantsAppealsReceiveEscalation, seen.CountryId)
	if err != nil {
		return err
	}
	err = h.act(ctx, a, id, func(tx *store.Tx, p sqlc.MerchantAppeal, _ sqlc.AppealByIDRow) error {
		if err := escalatable(a, p); err != nil {
			return err
		}
		if !slices.ContainsFunc(receivers, func(x iam.AdminRef) bool { return !x.Global && x.ID != a.ID }) {
			return errNoReceiver // nobody could ever claim it from the pool
		}
		return escalate(ctx, tx, p, store.Admin(a.ID), a.ID, b.Reason, seen.CountryId, seen.SubjectName, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, 200, "Appeal escalated", id)
}

// escalate moves an appeal to the pool: by its holder, or by the system
// (actor System, byAdmin the system user's id).
func escalate(ctx context.Context, tx *store.Tx, p sqlc.MerchantAppeal, actor store.Actor, byAdmin, reason, country, name string, now time.Time) error {
	n, err := tx.Q.EscalateAppeal(ctx, sqlc.EscalateAppealParams{ID: p.ID, ByAdmin: byAdmin, Reason: reason, FromAdmin: p.AssignedReviewerId, Now: store.TS(now)})
	if err != nil {
		return err
	}
	if n == 0 {
		return errChanged
	}
	if err := record(ctx, tx, p.ID, sqlc.ReviewAssignmentActionESCALATED, p.AssignedReviewerId, "", actor.AdminID, reason, now); err != nil {
		return err
	}
	verb := "escalated"
	if actor == store.System {
		verb = "auto_escalated"
	}
	if err := audit(ctx, tx, actor, verb, p.ID, map[string]any{"before": map[string]any{"status": string(p.Status), "assignedReviewerId": str(p.AssignedReviewerId)},
		"after": map[string]any{"status": escalated, "escalatedByAdminId": byAdmin}}, map[string]any{"reason": reason}, now); err != nil {
		return err
	}
	return tx.Enqueue(ctx, events.TopicAppealNotice, p.ID, events.AppealNotice{AppealID: p.ID, Event: "escalated", CountryID: country, SubjectName: name})
}

// target is the key a new holder needs: the pool only goes to receivers.
func target(p sqlc.MerchantAppeal) iam.PermissionKey {
	if p.Status == escalated && !p.AssignedReviewerId.Valid {
		return iam.PermMerchantsAppealsReceiveEscalation
	}
	return iam.PermMerchantsAppealsClaim
}

// Targets lists who the appeal can be handed to (?for=escalate: who receives escalations).
// GET /api/admin/v1/merchants/appeals/eligible-targets?appealId=
func (h *Handlers) Targets(w http.ResponseWriter, r *http.Request) error {
	id := r.URL.Query().Get("appealId")
	if id == "" {
		return refuse(400, "MISSING_FIELDS", "appealId is required")
	}
	p, err := h.find(r.Context(), review.ActorOf(r), id)
	if err != nil {
		return err
	}
	key := target(p.MerchantAppeal)
	if r.URL.Query().Get("for") == "escalate" {
		key = iam.PermMerchantsAppealsReceiveEscalation
	}
	all, err := h.Admins.AdminsHolding(r.Context(), key, p.CountryId)
	if err != nil {
		return err
	}
	out := []iam.AdminRef{}
	for _, x := range all {
		if x.ID != p.MerchantAppeal.EscalatedByAdminId.String {
			out = append(out, x)
		}
	}
	return httpx.Success(w, 200, "Eligible targets fetched", out)
}

// Reassign is the supervisory hand-off.
// POST /api/admin/v1/merchants/appeals/{id}/reassign
func (h *Handlers) Reassign(w http.ResponseWriter, r *http.Request) error {
	var b handBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.TargetAdminID == "" {
		return refuse(400, "MISSING_FIELDS", "targetAdminId is required")
	}
	ctx, a, id, now := r.Context(), review.ActorOf(r), r.PathValue("id"), h.now()
	seen, err := h.find(ctx, a, id)
	if err != nil {
		return err
	}
	allowed := func(p sqlc.MerchantAppeal) error {
		switch {
		case done(p.Status):
			return errResolved
		case b.TargetAdminID == p.AssignedReviewerId.String:
			return refuse(400, "NO_CHANGE", "Appeal is already assigned to this admin")
		case b.TargetAdminID == p.EscalatedByAdminId.String:
			return refuse(400, "TARGET_IS_ESCALATOR", "Cannot reassign to the admin who escalated this appeal")
		}
		return nil
	}
	if err := allowed(seen.MerchantAppeal); err != nil {
		return err
	}
	key := target(seen.MerchantAppeal)
	if _, st, err := h.Admins.AdminStandingFor(ctx, b.TargetAdminID, key, seen.CountryId); err != nil {
		return err
	} else if err := standing(st); err != nil {
		return err
	}
	err = h.act(ctx, a, id, func(tx *store.Tx, p sqlc.MerchantAppeal, _ sqlc.AppealByIDRow) error {
		if err := allowed(p); err != nil {
			return err
		}
		if target(p) != key {
			return errChanged // who it may go to changed since the target was checked
		}
		n, err := tx.Q.AssignAppeal(ctx, sqlc.AssignAppealParams{ID: id, ToAdmin: b.TargetAdminID, FromAdmin: p.AssignedReviewerId, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errChanged
		}
		if err := record(ctx, tx, id, sqlc.ReviewAssignmentActionREASSIGNED, p.AssignedReviewerId, b.TargetAdminID, a.ID, b.Reason, now); err != nil {
			return err
		}
		return audit(ctx, tx, store.Admin(a.ID), "reassigned", id,
			map[string]any{"before": map[string]any{"assignedReviewerId": str(p.AssignedReviewerId)}, "after": map[string]any{"assignedReviewerId": b.TargetAdminID}},
			map[string]any{"previousReviewerId": str(p.AssignedReviewerId), "newReviewerId": b.TargetAdminID, "reason": b.Reason}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, 200, "Appeal reassigned", id)
}

func standing(st iam.AdminStanding) error {
	switch st {
	case iam.AdminEligible:
		return nil
	case iam.AdminNotFound:
		return refuse(404, "TARGET_NOT_FOUND", "Target admin not found")
	case iam.AdminInactive:
		return refuse(400, "TARGET_INACTIVE", "Target admin is not an active admin")
	case iam.AdminUnavailable:
		return refuse(400, "TARGET_UNAVAILABLE", "Target admin is unavailable")
	case iam.AdminOutOfScope:
		return refuse(400, "TARGET_OUT_OF_SCOPE", "Target admin does not have scope over this appeal's country")
	}
	return refuse(400, "TARGET_NOT_CAPABLE", "Target admin does not have the required capability")
}

// Resolve: PATCH /api/admin/v1/merchants/appeals/{id}/resolve
func (h *Handlers) Resolve(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Outcome                   string `json:"outcome"`
		ResolutionNote            string `json:"resolutionNote"`
		SameReviewerJustification string `json:"sameReviewerJustification"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.ResolutionNote, b.SameReviewerJustification = strings.TrimSpace(b.ResolutionNote), strings.TrimSpace(b.SameReviewerJustification)
	if b.Outcome != upheld && b.Outcome != overturn {
		return refuse(400, "INVALID_OUTCOME", "outcome must be UPHELD or OVERTURNED")
	}
	if len(b.ResolutionNote) > maxText || len(b.SameReviewerJustification) > maxText {
		return httpx.Validation(httpx.FieldError{Field: "resolutionNote", Message: "is too long"})
	}
	ctx, a, id, now := r.Context(), review.ActorOf(r), r.PathValue("id"), h.now()
	err := h.act(ctx, a, id, func(tx *store.Tx, p sqlc.MerchantAppeal, seen sqlc.AppealByIDRow) error {
		if p.AssignedReviewerId.String != a.ID {
			return errResolveHeld
		}
		why := ""
		if need := justify(a, p); need != nil {
			if why = b.SameReviewerJustification; len([]rune(why)) < minJustification {
				return need
			}
		}
		effect := map[string]any{}
		if b.Outcome == overturn && p.SubjectType == suspension {
			if !a.Perms.Has(iam.PermMerchantsAccountsReinstate) {
				return errReinstate
			}
			status, err := h.lift(ctx, tx, a, p, now)
			if err != nil {
				return err
			}
			effect["merchantStatus"] = status
		}
		if b.Outcome == overturn && p.SubjectType == ban {
			acc, err := tx.Q.AccountForAdminUpdate(ctx, p.MerchantId.String)
			if err != nil {
				return err
			}
			ended, released, err := merchants.ReleaseIdentity(ctx, tx, acc, a.ID, id, now)
			if err != nil {
				return err
			}
			effect["identityReleased"], effect["membershipsEnded"] = released, ended
		}
		n, err := tx.Q.ResolveAppeal(ctx, sqlc.ResolveAppealParams{ID: id, Outcome: sqlc.AppealStatus(b.Outcome), AdminID: a.ID,
			Note: store.Text(b.ResolutionNote), Justification: store.Text(why), Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errChanged
		}
		if err := audit(ctx, tx, store.Admin(a.ID), "resolved", id, map[string]any{"before": map[string]any{"status": string(p.Status)},
			"after": map[string]any{"status": b.Outcome, "resolutionNote": b.ResolutionNote}},
			map[string]any{"sameReviewer": p.OriginalDecisionByAdminId.String == a.ID, "originalDeciderKnown": p.OriginalDecisionByAdminId.Valid, "effect": effect}, now); err != nil {
			return err
		}
		if p.CreatedByAdminId == a.ID {
			return nil
		}
		return tx.Enqueue(ctx, events.TopicAppealNotice, id, events.AppealNotice{AppealID: id, Event: "resolved", CountryID: seen.CountryId,
			SubjectName: seen.SubjectName, Outcome: b.Outcome, RecipientAdminID: p.CreatedByAdminId})
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, 200, "Appeal resolved", id)
}

// lift ends the platform suspension under appeal. One that ended meanwhile
// (expired, reinstated) needs nothing: the appeal still records its outcome.
func (h *Handlers) lift(ctx context.Context, tx *store.Tx, a review.Actor, p sqlc.MerchantAppeal, now time.Time) (string, error) {
	acc, err := tx.Q.AccountForAdminUpdate(ctx, p.MerchantId.String)
	if err != nil {
		return "", err
	}
	if _, err := tx.Q.SuspendedBy(ctx, acc.ID); errors.Is(err, pgx.ErrNoRows) {
		return acc.Status, nil
	} else if err != nil {
		return "", err
	}
	return merchants.LiftPlatform(ctx, tx, acc, a.ID, "overturned on appeal", map[string]any{"appealId": p.ID}, now)
}
