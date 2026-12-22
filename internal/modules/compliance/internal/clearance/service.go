package clearance

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// ErrOutletNotFound: no such outlet (or it is deleted).
var ErrOutletNotFound = errors.New("compliance: outlet not found")

// HoldLease is how long a hold keeps the reconciler from raising the outlet
// back to CLEARED. A document workflow holds, changes its document, then asks
// for a recompute; the lease covers the seconds between, so a reconciliation
// pass can never undo the hold before the change commits.
const HoldLease = 15 * time.Minute

const reconcileJob = "job:compliance-outlet-clearance"

// Dispatcher delivers an enqueued outbox message right after its commit.
type Dispatcher interface {
	Dispatch(ctx context.Context, id string) (outbox.Outcome, error)
}

// TxDB is a pool or a transaction (a nested call becomes a savepoint).
type TxDB interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Service decides and records outlet clearance. Clearance is Compliance's;
// it is the only writer of Outlet.clearanceStatus and clearanceUpdatedAt.
type Service struct {
	DB  TxDB
	Out Dispatcher // nil: messages wait for the outbox worker
}

func ts(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t.UTC(), Valid: true} }

type outletRow struct {
	ID, CityID, CountryID, MerchantTypeID, Stored string
	StoredAt                                      *time.Time
}

func requirements(ctx context.Context, q *sqlc.Queries, o outletRow) ([]Requirement, error) {
	rows, err := q.OutletRequirements(ctx, sqlc.OutletRequirementsParams{CountryID: o.CountryID, CityID: pgtype.Text{String: o.CityID, Valid: true}, MerchantTypeID: o.MerchantTypeID})
	if err != nil {
		return nil, err
	}
	out := make([]Requirement, len(rows))
	for i, r := range rows {
		out[i] = Requirement{ID: r.ID, Name: r.Name, Required: r.IsRequired, Severity: r.Severity}
		if r.EnforcedFrom.Valid {
			t := r.EnforcedFrom.Time
			out[i].EnforcedFrom = &t
		}
		if r.LinkRequired.Valid {
			b := r.LinkRequired.Bool
			out[i].LinkRequired = &b
		}
	}
	return out, nil
}

// decide is the verdict for an outlet at now. reqs may be passed to reuse a
// lookup across outlets in the same country, city and merchant type.
func decide(ctx context.Context, q *sqlc.Queries, o outletRow, reqs []Requirement, now time.Time) (Verdict, error) {
	critical := EnforcedCritical(reqs, now)
	if len(critical) == 0 {
		return Evaluate(reqs, nil, now), nil
	}
	ids := make([]string, len(critical))
	for i, r := range critical {
		ids[i] = r.ID
	}
	rows, err := q.OutletCurrentDocuments(ctx, sqlc.OutletCurrentDocumentsParams{OutletID: o.ID, TypeIds: ids})
	if err != nil {
		return Verdict{}, err
	}
	docs := make([]Doc, len(rows))
	for i, r := range rows {
		docs[i] = Doc{TypeID: r.DocumentTypeId, Status: r.Status}
		if r.ExpiryDate.Valid {
			t := r.ExpiryDate.Time
			docs[i].Expiry = &t
		}
	}
	return Evaluate(reqs, docs, now), nil
}

func lockOutlet(ctx context.Context, q *sqlc.Queries, id string) (outletRow, error) {
	r, err := q.OutletForClearance(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return outletRow{}, ErrOutletNotFound
	}
	if err != nil {
		return outletRow{}, err
	}
	o := outletRow{ID: r.ID, CityID: r.CityId, CountryID: r.CountryId, MerchantTypeID: r.MerchantTypeId, Stored: r.ClearanceStatus}
	if r.ClearanceUpdatedAt.Valid {
		t := r.ClearanceUpdatedAt.Time
		o.StoredAt = &t
	}
	return o, nil
}

// Check is the live verdict now, from the documents, whatever is stored. It
// writes nothing and takes no lock: activation asks it while holding the
// outlet's row in its own transaction, and the stored value may be stale.
func (s *Service) Check(ctx context.Context, outletID string, now time.Time) (Verdict, error) {
	q := sqlc.New(s.DB)
	r, err := q.OutletFacts(ctx, outletID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Verdict{}, ErrOutletNotFound
	}
	if err != nil {
		return Verdict{}, err
	}
	o := outletRow{ID: r.ID, CityID: r.CityId, CountryID: r.CountryId, MerchantTypeID: r.MerchantTypeId}
	reqs, err := requirements(ctx, q, o)
	if err != nil {
		return Verdict{}, err
	}
	return decide(ctx, q, o, reqs, now)
}

func audit(ctx context.Context, q *sqlc.Queries, action, outletID string, changes, metadata any, at time.Time) error {
	c, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	m, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	return q.InsertAudit(ctx, sqlc.InsertAuditParams{Action: action, EntityType: "Outlet",
		EntityID: pgtype.Text{String: outletID, Valid: true}, Changes: c, Metadata: m, CreatedAt: ts(at)})
}

// write records a change in the transaction: the column, the audit row and the
// outbox message together.
func write(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, o outletRow, to, action string, now time.Time, sent *[]string) error {
	if err := q.SetOutletClearance(ctx, sqlc.SetOutletClearanceParams{OutletID: o.ID, Status: sqlc.OutletClearanceStatus(to), Now: ts(now)}); err != nil {
		return err
	}
	auditAction := "outlet.clearance_changed"
	if action == "held" {
		auditAction = "outlet.clearance_held"
	}
	if err := audit(ctx, q, auditAction, o.ID,
		map[string]any{"before": map[string]any{"clearanceStatus": o.Stored}, "after": map[string]any{"clearanceStatus": to}},
		map[string]any{"source": action}, now); err != nil {
		return err
	}
	id, err := outbox.Enqueue(ctx, tx, outbox.Message{Topic: events.TopicOutletClearanceChanged, Key: o.ID,
		Payload: events.OutletClearanceChanged{OutletID: o.ID, From: o.Stored, To: to, Action: action}})
	if err != nil {
		return err
	}
	*sent = append(*sent, id)
	return nil
}

func (s *Service) dispatch(ctx context.Context, sent []string) {
	if s.Out == nil {
		return
	}
	for _, id := range sent {
		if _, err := s.Out.Dispatch(context.WithoutCancel(ctx), id); err != nil {
			logger.FromContext(ctx).Warn("clearance event not delivered yet; the outbox will retry", "outboxId", id, "err", err.Error())
		}
	}
}

// Recompute decides the outlet's clearance from its documents now and stores
// it when it changed. It is the authority: a document workflow calls it after
// its change, and Merchant after registering an outlet.
func (s *Service) Recompute(ctx context.Context, outletID string, now time.Time) (Verdict, error) {
	var v Verdict
	var sent []string
	err := database.WithTx(ctx, s.DB, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		o, err := lockOutlet(ctx, q, outletID)
		if err != nil {
			return err
		}
		reqs, err := requirements(ctx, q, o)
		if err != nil {
			return err
		}
		if v, err = decide(ctx, q, o, reqs, now); err != nil {
			return err
		}
		if v.Status == o.Stored {
			return nil
		}
		return write(ctx, tx, q, o, v.Status, "recomputed", now, &sent)
	})
	if err != nil {
		return Verdict{}, err
	}
	s.dispatch(ctx, sent)
	return v, nil
}

// Hold stores PENDING_DOCUMENTS whatever the documents say, and renews the
// lease. A document workflow calls it BEFORE it changes a document in the
// direction that can only reduce clearance (a replacement, a rejection), so a
// failure after the document write can leave the outlet blocked but never
// wrongly cleared. Recompute then settles the true value.
func (s *Service) Hold(ctx context.Context, outletID string, now time.Time) error {
	var sent []string
	err := database.WithTx(ctx, s.DB, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		o, err := lockOutlet(ctx, q, outletID)
		if err != nil {
			return err
		}
		return write(ctx, tx, q, o, PendingDocuments, "held", now, &sent)
	})
	if err != nil {
		return err
	}
	s.dispatch(ctx, sent)
	return nil
}

// ReconcileBatch is how many outlets one transaction decides.
const ReconcileBatch = 200

// Reconcile re-decides every live outlet from its documents and repairs a
// stored value that no longer matches: expiry that passed, a requirement that
// came into force, a recompute that never arrived. A CLEARED outlet that
// should not be is blocked at once; a blocked one is raised only when its
// last write is older than HoldLease. It returns how many it changed. Only
// one process runs it at a time (advisory lock).
func (s *Service) Reconcile(ctx context.Context, now time.Time) (int, error) {
	changed, after := 0, ""
	for {
		var sent []string
		n, last, done := 0, "", false
		err := database.WithTx(ctx, s.DB, func(tx pgx.Tx) error {
			q := sqlc.New(tx)
			if ok, err := q.TryJobLock(ctx, reconcileJob); err != nil || !ok {
				done = true
				return err
			}
			rows, err := q.OutletsForReconcile(ctx, sqlc.OutletsForReconcileParams{AfterID: after, PageSize: ReconcileBatch})
			if err != nil {
				return err
			}
			if len(rows) < ReconcileBatch {
				done = true
			}
			cache := map[[3]string][]Requirement{}
			for _, r := range rows {
				last = r.ID
				// Lock the row and re-read it: it may have changed since the page.
				o, err := lockOutlet(ctx, q, r.ID)
				if errors.Is(err, ErrOutletNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				key := [3]string{o.CountryID, o.CityID, o.MerchantTypeID}
				reqs, ok := cache[key]
				if !ok {
					if reqs, err = requirements(ctx, q, o); err != nil {
						return err
					}
					cache[key] = reqs
				}
				v, err := decide(ctx, q, o, reqs, now)
				if err != nil {
					return err
				}
				if v.Status == o.Stored {
					continue
				}
				if v.Status == Cleared && o.StoredAt != nil && now.Sub(*o.StoredAt) < HoldLease {
					continue // a hold is recent: its workflow settles it
				}
				if err := write(ctx, tx, q, o, v.Status, "reconciled", now, &sent); err != nil {
					return err
				}
				n++
			}
			return nil
		})
		if err != nil {
			return changed, err
		}
		s.dispatch(ctx, sent)
		changed += n
		if done {
			return changed, nil
		}
		after = last
	}
}

// RunReconcile runs Reconcile every interval until ctx ends. A failed pass is
// logged and tried again next time; nothing else depends on it, because the
// stored value fails closed and activation checks live.
func RunReconcile(ctx context.Context, s *Service, now func() time.Time, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := s.Reconcile(ctx, now().UTC())
			if err != nil {
				log.Error("outlet clearance reconciliation failed", "err", err.Error())
			} else if n > 0 {
				log.Info("outlet clearance reconciled", "changed", n)
			}
		}
	}
}

// InspectionValid reports whether the outlet's latest completed inspection
// passed or was waived and has not lapsed.
func (s *Service) InspectionValid(ctx context.Context, outletID string, now time.Time) (bool, error) {
	return sqlc.New(s.DB).OutletInspectionValid(ctx, sqlc.OutletInspectionValidParams{OutletID: outletID, Now: pgtype.Timestamp{Time: now.UTC(), Valid: true}})
}
