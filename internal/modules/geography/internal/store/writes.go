package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// TxDB is a pool or a transaction: what the country writes run through
// (a nested call becomes a savepoint).
type TxDB interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ErrStale: the country changed after the request read it (the conditional
// UPDATE matched no row, Go ADR-0003 §2).
var ErrStale = errors.New("country changed since it was read")

// CountryTx is one country write's transaction.
type CountryTx struct {
	Tx pgx.Tx // for outbox.Enqueue
	q  *sqlc.Queries
}

// Write runs fn in one transaction: the Country update, its AuditLog row
// and its outbox message commit or roll back together.
func (c *Countries) Write(ctx context.Context, fn func(tx *CountryTx) error) error {
	if c.tx == nil {
		return errors.New("geography: the country store was built without a transaction-capable DB")
	}
	return database.WithTx(ctx, c.tx, func(tx pgx.Tx) error {
		return fn(&CountryTx{Tx: tx, q: sqlc.New(tx)})
	})
}

// Version is the "updatedAt" an update is conditional on.
type Version = pgtype.Timestamp

func ts(t time.Time) pgtype.Timestamp { return pgtype.Timestamp{Time: t, Valid: true} }

func stale(n int64, err error) error {
	if err == nil && n == 0 {
		return ErrStale
	}
	return err
}

// Activate sets status ACTIVE.
func (t *CountryTx) Activate(ctx context.Context, id string, expected Version, now time.Time) error {
	return stale(t.q.ActivateCountry(ctx, sqlc.ActivateCountryParams{ID: id, Expected: expected, Now: ts(now)}))
}

// Deactivate sets status INACTIVE and clears both readiness milestones.
func (t *CountryTx) Deactivate(ctx context.Context, id string, expected Version, now time.Time) error {
	return stale(t.q.DeactivateCountry(ctx, sqlc.DeactivateCountryParams{ID: id, Expected: expected, Now: ts(now)}))
}

// Readiness is one go-live milestone's new state: at and by are set when
// ready, NULL otherwise.
type Readiness struct {
	Ready bool
	At    time.Time
	By    string
}

func (r Readiness) params() (pgtype.Timestamp, pgtype.Text) {
	if !r.Ready {
		return pgtype.Timestamp{}, pgtype.Text{}
	}
	return ts(r.At), pgtype.Text{String: r.By, Valid: true}
}

// SetMerchantOnboarding writes the merchant-onboarding milestone.
func (t *CountryTx) SetMerchantOnboarding(ctx context.Context, id string, expected Version, now time.Time, r Readiness) error {
	at, by := r.params()
	return stale(t.q.SetMerchantOnboardingReadiness(ctx, sqlc.SetMerchantOnboardingReadinessParams{
		ID: id, Expected: expected, Now: ts(now), Ready: r.Ready, ReadyAt: at, ReadyByID: by}))
}

// SetCustomerOperations writes the customer-operations milestone.
func (t *CountryTx) SetCustomerOperations(ctx context.Context, id string, expected Version, now time.Time, r Readiness) error {
	at, by := r.params()
	return stale(t.q.SetCustomerOperationsReadiness(ctx, sqlc.SetCustomerOperationsReadinessParams{
		ID: id, Expected: expected, Now: ts(now), Ready: r.Ready, ReadyAt: at, ReadyByID: by}))
}

// SetInspectionPolicy writes outletInspectionPolicy (NONE, MEAL_PLAN_ONLY or ALL).
func (t *CountryTx) SetInspectionPolicy(ctx context.Context, id string, expected Version, now time.Time, policy string) error {
	return stale(t.q.SetOutletInspectionPolicy(ctx, sqlc.SetOutletInspectionPolicyParams{
		ID: id, Expected: expected, Now: ts(now), Policy: policy}))
}

// Audit is the write's AuditLog row (entityType Country). changes and
// metadata are JSON values; nil leaves the column NULL, as Express's
// auditService.log does for an absent one.
func (t *CountryTx) Audit(ctx context.Context, actorID, action, countryID string, changes, metadata any, at time.Time) error {
	enc := func(v any) ([]byte, error) {
		if v == nil {
			return nil, nil
		}
		return json.Marshal(v)
	}
	c, err := enc(changes)
	if err != nil {
		return err
	}
	m, err := enc(metadata)
	if err != nil {
		return err
	}
	return t.q.InsertCountryAudit(ctx, sqlc.InsertCountryAuditParams{
		AdminUserID: pgtype.Text{String: actorID, Valid: true}, Action: action,
		EntityID: pgtype.Text{String: countryID, Valid: true}, Changes: c, Metadata: m, CreatedAt: ts(at)})
}
