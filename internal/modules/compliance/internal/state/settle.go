package state

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/notices"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

// Lock order, everywhere: application, merchant, outlets by id, documents,
// cases. A settlement holds its subject's row, so two of the same subject run
// one after the other and the later one sees the earlier one's writes.

// LockMerchant and LockOutlet serialise changes to one subject's documents.
func LockMerchant(ctx context.Context, q *sqlc.Queries, id string) error {
	_, err := q.LockMerchantSubject(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMerchantNotFound
	}
	return err
}

// LockOutlet: see LockMerchant.
func LockOutlet(ctx context.Context, q *sqlc.Queries, id string) error {
	_, err := q.ShareOutletMerchant(ctx, id)
	if err == nil {
		_, err = q.LockOutletSubject(ctx, id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOutletNotFound
	}
	return err
}

// Lock locks the subject of a kind.
func Lock(ctx context.Context, q *sqlc.Queries, kind store.Kind, id string) error {
	if kind == store.Outlet {
		return LockOutlet(ctx, q, id)
	}
	return LockMerchant(ctx, q, id)
}

// Settle settles a merchant and all its outlets, or one outlet, in the
// caller's transaction, after a change by actor.
func (v *Service) Settle(ctx context.Context, tx *store.Tx, kind store.Kind, id string, actor store.Actor, now time.Time) (*State, error) {
	if kind == store.Outlet {
		return v.settleOutlet(ctx, tx, id, actor, now)
	}
	s, err := v.settleMerchant(ctx, tx, id, actor, now)
	if err != nil {
		return nil, err
	}
	ids, err := tx.Q.OutletIDsOfMerchant(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, o := range ids {
		if _, err := v.settleOutlet(ctx, tx, o, actor, now); err != nil && !errors.Is(err, ErrOutletNotFound) {
			return nil, err
		}
	}
	return s, nil
}

func (v *Service) settleMerchant(ctx context.Context, tx *store.Tx, id string, actor store.Actor, now time.Time) (*State, error) {
	if err := LockMerchant(ctx, tx.Q, id); err != nil {
		return nil, err
	}
	s, docs, err := merchant(ctx, tx.Q, id, now)
	if err != nil {
		return nil, err
	}
	if s.Lifecycle == "BANNED" {
		return s, s.close(ctx, tx, now)
	}
	return s, v.record(ctx, tx, s, docs, actor)
}

func (v *Service) settleOutlet(ctx context.Context, tx *store.Tx, id string, actor store.Actor, now time.Time) (*State, error) {
	if err := LockOutlet(ctx, tx.Q, id); err != nil {
		return nil, err
	}
	s, docs, err := v.outlet(ctx, tx.Tx, id, now)
	if err != nil {
		return nil, err
	}
	if s.Lifecycle == "DECOMMISSIONED" || s.Merchant.Lifecycle == "BANNED" {
		return s, s.close(ctx, tx, now)
	}
	if c := s.Clearance(); c != s.stored {
		if err := tx.Q.SetOutletClearance(ctx, sqlc.SetOutletClearanceParams{OutletID: id, Status: sqlc.OutletClearanceStatus(c), Now: store.TS(now)}); err != nil {
			return nil, err
		}
		if err := tx.Audit(ctx, actor, "outlet.clearance_changed", "Outlet", id,
			map[string]any{"before": map[string]any{"clearanceStatus": s.stored}, "after": map[string]any{"clearanceStatus": c}}, nil, now); err != nil {
			return nil, err
		}
		if err := tx.Enqueue(ctx, events.TopicOutletClearanceChanged, id, events.OutletClearanceChanged{OutletID: id, From: s.stored, To: c}); err != nil {
			return nil, err
		}
		s.stored = c
	}
	return s, v.record(ctx, tx, s, docs, actor)
}

// record writes what follows from the state, except the clearance.
func (v *Service) record(ctx context.Context, tx *store.Tx, s *State, docs []store.Document, actor store.Actor) error {
	if err := s.expire(ctx, tx, docs); err != nil {
		return err
	}
	if err := s.remind(ctx, tx); err != nil {
		return err
	}
	if err := s.announce(ctx, tx); err != nil {
		return err
	}
	if err := s.cases(ctx, tx); err != nil {
		return err
	}
	if err := v.escalate(ctx, tx, s); err != nil {
		return err
	}
	return v.suspend(ctx, tx, s, actor)
}

// page is where the merchant app shows the subject's documents.
func (s *State) page() string {
	if s.Kind == store.Outlet {
		return "/outlets/" + s.OutletID
	}
	return "/settings/documents"
}

func (s *State) subject() string {
	if s.Kind == store.Outlet {
		return s.OutletName
	}
	return s.MerchantName
}

func (s *State) notice(typ, title, msg string, meta map[string]any) notices.Notice {
	return notices.Notice{Type: typ, MerchantID: s.MerchantID, OutletID: s.OutletID, Title: title, Message: msg, Path: s.page(), Metadata: meta}
}

func (s *State) date(t time.Time) string { return t.In(s.Zone).Format("2 January 2006") }

func (s *State) item(typeID string) *Item {
	for i := range s.Items {
		if s.Items[i].Requirement.DocumentTypeID == typeID {
			return &s.Items[i]
		}
	}
	return nil
}

// expire records the approved documents whose last day is over: the status
// follows the date, never the other way round.
func (s *State) expire(ctx context.Context, tx *store.Tx, docs []store.Document) error {
	for i := range docs {
		d := &docs[i]
		if d.Status != store.Approved || rules.Standing(ruleDoc(d), s.EvaluatedAt, s.Zone) != rules.Expired {
			continue
		}
		if err := s.Kind.Expire(ctx, tx.Q, d.ID, s.EvaluatedAt); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.System, "document.expired", s.Kind.Entity(), d.ID,
			map[string]any{"before": map[string]any{"status": store.Approved}, "after": map[string]any{"status": store.Expired}},
			map[string]any{"expiryDate": d.ExpiryDate, "version": d.Version}, s.EvaluatedAt); err != nil {
			return err
		}
		if err := tx.Enqueue(ctx, events.TopicDocumentChanged, d.ID, events.DocumentChanged{Kind: string(s.Kind), DocumentID: d.ID, Action: "expired"}); err != nil {
			return err
		}
		it := s.item(d.TypeID)
		if it == nil || !it.Requirement.Required {
			continue
		}
		msg := fmt.Sprintf("%s for %s has expired. Upload a current version now.", d.TypeName, s.subject())
		if it.ConsequenceAt != nil && !it.Enforced && it.Requirement.Action != rules.Warn {
			msg = fmt.Sprintf("%s for %s has expired. Upload a current version before %s to keep trading.", d.TypeName, s.subject(), s.date(*it.ConsequenceAt))
		}
		if err := notices.Send(ctx, tx, s.notice("COMPLIANCE_EXPIRED_DOCUMENT", d.TypeName+" has expired", msg, map[string]any{"documentTypeId": d.TypeID, "documentId": d.ID}), s.EvaluatedAt); err != nil {
			return err
		}
	}
	return nil
}

// remind sends the expiry reminder that is due, once per step. A document
// whose replacement is already waiting for us gets none.
func (s *State) remind(ctx context.Context, tx *store.Tx) error {
	for i := range s.Items {
		it := &s.Items[i]
		if it.Current == nil || it.ReplacementPending {
			continue
		}
		days, due := rules.ReminderDue(*ruleDoc(it.Current), s.EvaluatedAt, s.Zone)
		if !due {
			continue
		}
		if err := s.Kind.Remind(ctx, tx.Q, it.Current.ID, days, s.EvaluatedAt); err != nil {
			return err
		}
		when := "today"
		if left := *it.DaysLeft; left == 1 {
			when = "tomorrow"
		} else if left > 1 {
			when = fmt.Sprintf("in %d days", left)
		}
		typ := "COMPLIANCE_EXPIRING_DOCUMENT"
		if s.Kind == store.Outlet {
			typ = "OUTLET_DOCUMENT_EXPIRING"
		}
		name := it.Requirement.Name
		// The stored date is the stated day at UTC midnight: print it as it is.
		msg := fmt.Sprintf("%s for %s expires %s (%s). Upload the new version now; the current one stays valid until then.", name, s.subject(), when,
			it.Current.ExpiryDate.UTC().Format("2 January 2006"))
		if err := notices.Send(ctx, tx, s.notice(typ, name+" expires "+when, msg, map[string]any{"documentTypeId": it.Requirement.DocumentTypeID,
			"documentId": it.Current.ID, "daysLeft": *it.DaysLeft}), s.EvaluatedAt); err != nil {
			return err
		}
	}
	return nil
}

// close ends the cases of a subject that no longer trades.
func (s *State) close(ctx context.Context, tx *store.Tx, now time.Time) error {
	rows, err := tx.Q.UnresolvedCases(ctx, sqlc.UnresolvedCasesParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID)})
	if err != nil {
		return err
	}
	for _, c := range rows {
		if err := resolve(ctx, tx, c.ID, c.Status, "No longer trading", now); err != nil {
			return err
		}
	}
	return nil
}

func resolve(ctx context.Context, tx *store.Tx, id, was, note string, now time.Time) error {
	if err := tx.Q.ResolveCase(ctx, sqlc.ResolveCaseParams{ID: id, Note: note, Now: store.TS(now)}); err != nil {
		return err
	}
	return tx.Audit(ctx, store.System, "compliance_case.resolved", "MerchantComplianceCase", id,
		map[string]any{"before": map[string]any{"status": was}, "after": map[string]any{"status": "RESOLVED"}}, map[string]any{"note": note}, now)
}

// cases keeps one unresolved case per issue: opened when there is something
// to chase, following the issue as it changes, resolved when it is gone.
// While a replacement waits for review the ball is ours: none is opened, and
// one already open stays.
func (s *State) cases(ctx context.Context, tx *store.Tx) error {
	now := s.EvaluatedAt
	rows, err := tx.Q.UnresolvedCases(ctx, sqlc.UnresolvedCasesParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID)})
	if err != nil {
		return err
	}
	open := map[string]sqlc.UnresolvedCasesRow{}
	for _, c := range rows {
		open[c.DocumentTypeId] = c
	}
	for i := range s.Items {
		it := &s.Items[i]
		r := it.Requirement
		c, exists := open[r.DocumentTypeID]
		delete(open, r.DocumentTypeID)
		// One without the expiry date it needs is not ours to review yet.
		waiting := it.Pending != nil && it.Pending.Status == store.Pending && (it.Pending.ExpiryDate != nil || !r.RequiresExpiry)
		if it.Issue == "" {
			if exists && (!waiting || it.Standing == rules.Approved || !r.Required) {
				note := "Now in order"
				if !r.Required {
					note = "No longer required"
				}
				if err := resolve(ctx, tx, c.ID, c.Status, note, now); err != nil {
					return err
				}
			}
			continue
		}
		if !exists {
			if waiting {
				continue
			}
			status := "OPEN"
			if it.Waived {
				status = "WAIVED"
			}
			id, err := tx.Q.InsertCase(ctx, sqlc.InsertCaseParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID), DocumentTypeID: r.DocumentTypeID,
				IssueType: it.Issue, Severity: r.Severity, Status: status, Now: store.TS(now)})
			if err != nil {
				return err
			}
			if err := tx.Audit(ctx, store.System, "compliance_case.opened", "MerchantComplianceCase", id,
				map[string]any{"after": map[string]any{"status": status, "issueType": it.Issue, "severity": r.Severity}},
				map[string]any{"merchantId": s.MerchantID, "outletId": nilIfEmpty(s.OutletID), "documentTypeId": r.DocumentTypeID}, now); err != nil {
				return err
			}
			continue
		}
		status := c.Status
		switch {
		case it.Waived:
			status = "WAIVED"
		case status != "WAIVED":
		case c.AssignedReviewerId.Valid:
			status = "CLAIMED" // the waiver ended: back to whoever had it
		default:
			status = "OPEN"
		}
		if status == c.Status && it.Issue == c.IssueType && r.Severity == c.Severity {
			continue
		}
		if err := tx.Q.UpdateCaseIssue(ctx, sqlc.UpdateCaseIssueParams{ID: c.ID, IssueType: it.Issue, Severity: r.Severity, Status: status, Now: store.TS(now)}); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.System, "compliance_case.updated", "MerchantComplianceCase", c.ID,
			map[string]any{"before": map[string]any{"status": c.Status, "issueType": c.IssueType, "severity": c.Severity},
				"after": map[string]any{"status": status, "issueType": it.Issue, "severity": r.Severity}}, nil, now); err != nil {
			return err
		}
	}
	for _, c := range open { // no requirement asks for it any more
		if err := resolve(ctx, tx, c.ID, c.Status, "No longer required", now); err != nil {
			return err
		}
	}
	return nil
}

// escalate puts a review whose protection is about to end in front of those who
// can finish it, once: its case (opened here when nobody was to be chased) is
// marked escalated, and the country's document reviewers are told. Whoever has
// taken the case keeps it.
func (v *Service) escalate(ctx context.Context, tx *store.Tx, s *State) error {
	now := s.EvaluatedAt
	due := map[string]*Item{}
	for i := range s.Items {
		if it := &s.Items[i]; it.ReviewDue && !it.Waived {
			due[it.Requirement.DocumentTypeID] = it
		}
	}
	if len(due) == 0 {
		return nil
	}
	rows, err := tx.Q.UnresolvedCases(ctx, sqlc.UnresolvedCasesParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID)})
	if err != nil {
		return err
	}
	open := map[string]sqlc.UnresolvedCasesRow{}
	for _, c := range rows {
		open[c.DocumentTypeId] = c
	}
	for i := range s.Items { // in the items' order: a map has none
		typ := s.Items[i].Requirement.DocumentTypeID
		it := due[typ]
		c, exists := open[typ]
		if it == nil || exists && c.EscalatedAt.Valid {
			continue
		}
		r, issue := it.Requirement, it.Issue
		if issue == "" {
			issue = rules.IssueMissing // nothing verified is there
		}
		if !exists {
			c.Status = "OPEN"
			if c.ID, err = tx.Q.InsertCase(ctx, sqlc.InsertCaseParams{MerchantID: s.MerchantID, OutletID: store.Text(s.OutletID), DocumentTypeID: r.DocumentTypeID,
				IssueType: issue, Severity: r.Severity, Status: c.Status, Now: store.TS(now)}); err != nil {
				return err
			}
			if err := tx.Audit(ctx, store.System, "compliance_case.opened", "MerchantComplianceCase", c.ID,
				map[string]any{"after": map[string]any{"status": c.Status, "issueType": issue, "severity": r.Severity}},
				map[string]any{"merchantId": s.MerchantID, "outletId": nilIfEmpty(s.OutletID), "documentTypeId": r.DocumentTypeID}, now); err != nil {
				return err
			}
		}
		why := fmt.Sprintf("Waiting for our review since %s. Its protection ends %s", s.date(it.Pending.UploadedAt), s.date(*it.ReviewBy))
		n, err := tx.Q.EscalateOverdueCase(ctx, sqlc.EscalateOverdueCaseParams{ID: c.ID, Reason: why, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return store.ErrStale
		}
		to := "ESCALATED"
		if c.AssignedReviewerId.Valid {
			to = "CLAIMED"
		}
		if err := tx.Audit(ctx, store.System, "compliance_case.escalated", "MerchantComplianceCase", c.ID,
			map[string]any{"before": map[string]any{"status": c.Status}, "after": map[string]any{"status": to}},
			map[string]any{"reason": why, "documentId": it.Pending.ID, "protectionEndsAt": *it.ReviewBy}, now); err != nil {
			return err
		}
		if err := v.tell(ctx, tx, s, iam.PermMerchantsDocumentsReview, "COMPLIANCE_CASE_STALE", "Review due: "+r.Name+" for "+s.subject(), why+".",
			map[string]any{"caseId": c.ID, "documentId": it.Pending.ID}); err != nil {
			return err
		}
	}
	return nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// suspend applies or lifts the subject's COMPLIANCE suspension. An outlet that
// was never activated has nothing to suspend: its clearance holds it.
func (v *Service) suspend(ctx context.Context, tx *store.Tx, s *State, actor store.Actor) error {
	if v.Suspensions == nil {
		return errors.New("compliance: no suspensions port")
	}
	names := s.suspends()
	if s.Kind == store.Outlet && s.Lifecycle == "PENDING_ACTIVATION" {
		names = nil
	}
	now := s.EvaluatedAt
	if len(names) == 0 {
		lifted, err := v.Suspensions.Lift(ctx, tx.Tx, s.Kind, s.ID(), "Required documents are in order", actor, now)
		if err != nil || !lifted {
			return err
		}
		return notices.Send(ctx, tx, s.notice(typeFor(s.Kind, "COMPLIANCE_CASE_RESOLVED", "OUTLET_COMPLIANCE_RESOLVED"), "Document suspension lifted",
			fmt.Sprintf("The suspension of %s over its documents has been lifted.", s.subject()), nil), now)
	}
	list := strings.Join(names, ", ")
	applied, err := v.Suspensions.Apply(ctx, tx.Tx, s.Kind, s.ID(), "Required documents are not in order: "+list, actor, now)
	if err != nil || !applied {
		return err
	}
	if err := notices.Send(ctx, tx, s.notice(typeFor(s.Kind, "MERCHANT_SUSPENDED_COMPLIANCE", "OUTLET_SUSPENDED_COMPLIANCE"), s.subject()+" is suspended",
		fmt.Sprintf("%s is suspended because required documents are not in order: %s. Upload current versions to have the suspension lifted once they are verified.", s.subject(), list), nil), now); err != nil {
		return err
	}
	return v.tellAdmins(ctx, tx, s, list)
}

func typeFor(k store.Kind, merchant, outlet string) string {
	if k == store.Outlet {
		return outlet
	}
	return merchant
}

// tellAdmins puts an automatic suspension in front of the country's
// compliance managers.
func (v *Service) tellAdmins(ctx context.Context, tx *store.Tx, s *State, list string) error {
	return v.tell(ctx, tx, s, permManage, "OUTLET_AUTO_SUSPENDED", s.subject()+" was suspended over its documents", list, map[string]any{})
}

// tell notifies the country's own holders of a permission about the subject.
func (v *Service) tell(ctx context.Context, tx *store.Tx, s *State, key iam.PermissionKey, typ, title, msg string, meta map[string]any) error {
	if v.Admins == nil {
		return nil
	}
	meta["merchantId"], meta["outletId"] = s.MerchantID, nilIfEmpty(s.OutletID)
	refs, err := v.Admins.AdminsHoldingIn(ctx, tx.Tx, key, s.CountryID)
	if err != nil {
		return err
	}
	for _, a := range refs {
		if a.Global {
			continue // every country's alerts would drown them
		}
		if err := AdminNotice(ctx, tx, a.ID, typ, title, msg, meta, s.EvaluatedAt); err != nil {
			return err
		}
	}
	return nil
}

// jobName is the advisory lock: one process settles on schedule at a time.
const jobName = "job:compliance-outlet-clearance"

const pageSize = 100

// SettleAll settles every live merchant, then every live outlet: what time
// alone changes (expiry, the end of a grace period or a waiver, a requirement
// coming into force, a reminder's day). Each subject is its own transaction,
// so one that fails is reported and never holds up the rest. It returns how
// many it settled.
func (v *Service) SettleAll(ctx context.Context, now func() time.Time, log *slog.Logger) (int, error) {
	done := 0
	var failed error
	pass := func(page func(ctx context.Context, after string) ([]string, error), settle func(ctx context.Context, tx *store.Tx, id string) error) (bool, error) {
		after := ""
		for {
			ids, err := page(ctx, after)
			if err != nil {
				return false, err
			}
			for _, id := range ids {
				after = id
				busy := false
				err := v.Store.Write(ctx, func(tx *store.Tx) error {
					ok, err := tx.Q.TryJobLock(ctx, jobName)
					if err != nil || !ok {
						busy = !ok
						return err
					}
					return settle(ctx, tx, id)
				})
				switch {
				case ctx.Err() != nil:
					return false, ctx.Err()
				case busy:
					return false, nil // another process is at it
				case errors.Is(err, ErrMerchantNotFound) || errors.Is(err, ErrOutletNotFound):
				case err != nil:
					failed = err
					log.Error("compliance settlement failed", "subject", id, "err", err.Error())
				default:
					done++
				}
			}
			if len(ids) < pageSize {
				return true, nil
			}
		}
	}
	more, err := pass(func(ctx context.Context, after string) ([]string, error) {
		return v.Store.Q.MerchantSubjectPage(ctx, sqlc.MerchantSubjectPageParams{AfterID: after, PageSize: pageSize})
	}, func(ctx context.Context, tx *store.Tx, id string) error {
		_, err := v.settleMerchant(ctx, tx, id, store.System, now().UTC())
		return err
	})
	if err != nil || !more {
		return done, err
	}
	if _, err = pass(func(ctx context.Context, after string) ([]string, error) {
		return v.Store.Q.OutletSubjectPage(ctx, sqlc.OutletSubjectPageParams{AfterID: after, PageSize: pageSize})
	}, func(ctx context.Context, tx *store.Tx, id string) error {
		_, err := v.settleOutlet(ctx, tx, id, store.System, now().UTC())
		return err
	}); err != nil {
		return done, err
	}
	return done, failed
}

// Run settles everything, now and then every interval, until ctx ends.
func (v *Service) Run(ctx context.Context, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		start := time.Now()
		if n, err := v.SettleAll(ctx, func() time.Time { return time.Now().UTC() }, log); err != nil && ctx.Err() == nil {
			log.Error("compliance settlement failed", slog.Int("settled", n), slog.Any("err", err))
		} else if n > 0 {
			log.Debug("compliance settled", slog.Int("settled", n), slog.Int64("durationMs", time.Since(start).Milliseconds()))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
