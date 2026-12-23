// Package outlets is the outlet in Merchant Management (merchant PLAN 1.8;
// architecture §2.3). This file is its lifecycle in the ERP:
//
//	PENDING_ACTIVATION ──activate──▶ ACTIVE ⇄ SUSPENDED
//	        any ──decommission──▶ DECOMMISSIONED (reopened only by an
//	        approved reassessment application, applications.go)
//
// SUSPENDED is derived from open OutletSuspension records (the platform's and
// Compliance's), as a merchant's is. Decommissioning never deletes: the outlet, its listings, dishes and
// meal plans stay, hidden by status. An outlet never changes merchant.
//
// Not here: availability (the merchant's deactivate / temporary closure,
// still Express's), and deciding a compliance suspension: Compliance does, and
// asks for the record through package custody.
package outlets

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var (
	errNotFound       = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
	errDecommissioned = httpx.NewError(http.StatusBadRequest, "OUTLET_DECOMMISSIONED", "This outlet is decommissioned")
	errAlreadySusp    = httpx.NewError(http.StatusBadRequest, "ALREADY_SUSPENDED", "This outlet is already suspended")
	errNotSuspended   = httpx.NewError(http.StatusBadRequest, "NOT_SUSPENDED", "Only a suspended outlet can be reinstated")
	errAlreadyActive  = httpx.NewError(http.StatusBadRequest, "NOT_PENDING_ACTIVATION", "Only an outlet pending activation can be activated")
	errComplianceHeld = httpx.NewError(http.StatusConflict, "COMPLIANCE_SUSPENSION_OPEN",
		"Compliance has suspended this outlet; it is lifted when its documents are in order.")
	errTerminal       = httpx.NewError(http.StatusConflict, "DECOMMISSION_IS_TERMINAL", "A decommissioned outlet cannot be restored directly; the merchant can apply for its reassessment.")
	errGeoUnavailable = httpx.NewError(http.StatusServiceUnavailable, "GEOGRAPHY_UNAVAILABLE", "Outlet locations can't be checked right now. Please try again in a moment.")
	errClearanceDown  = httpx.NewError(http.StatusServiceUnavailable, "CLEARANCE_UNAVAILABLE", "Document clearance can't be checked right now. Please try again in a moment.")
	errAlreadyDecomm  = httpx.NewError(http.StatusBadRequest, "ALREADY_DECOMMISSIONED", "This outlet is already decommissioned")
	errReasonRequired = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "reason is required")
	errUntilPast      = httpx.Validation(httpx.FieldError{Field: "suspendUntil", Message: "suspendUntil must be in the future"})
)

// Geography answers whether ordering is permitted at a point (Geography's
// point policy, wired by internal/app); reasons are Geography's codes. An
// error means it could not be asked. It reads on tx, as Clearance does: who
// holds a connection never waits for another.
type Geography interface {
	OrderingAt(ctx context.Context, tx store.PgTx, latitude, longitude float64, at time.Time) (allowed bool, reasons []string, err error)
}

// Lifecycle serves the ERP's outlet lifecycle routes.
type Lifecycle struct {
	Store     *store.Store
	Geography Geography
	// Clearance is Compliance's LIVE verdict: activation never trusts the
	// stored value (a stale CLEARED must not open an outlet).
	Clearance Clearance
	// Inspections is Compliance's answer about physical inspections, asked
	// where the country requires one for every outlet.
	Inspections Inspections
	Now         func() time.Time
}

// Inspections answers whether an outlet holds a valid inspection.
type Inspections interface {
	InspectionValid(ctx context.Context, tx store.PgTx, outletID string, at time.Time) (bool, error)
}

func (h *Lifecycle) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// State is what a lifecycle action answers.
type State struct {
	ID          string `json:"id"`
	MerchantID  string `json:"merchantId"`
	Status      string `json:"status"`
	AdminStatus string `json:"adminStatus"`
}

type admin struct {
	id    string
	scope iam.Scope
}

func adminOf(r *http.Request) admin {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	return admin{id: a.ID, scope: au.Scope}
}

// lock reads the outlet FOR UPDATE. Scope is the merchant's country, as
// Express's lifecycle actions had it: a MARKET admin reaches no outlet
// lifecycle action (404), and nothing widens through a country id.
func lock(ctx context.Context, tx *store.Tx, a admin, id string) (sqlc.OutletForAdminUpdateRow, error) {
	o, err := tx.Q.OutletForAdminUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!a.scope.IsCountryWide() || !a.scope.Covers(o.CountryId, ""))) {
		return o, errNotFound
	}
	return o, err
}

func (h *Lifecycle) finish(ctx context.Context, tx *store.Tx, a admin, o sqlc.OutletForAdminUpdateRow, action string, changes, meta any, now time.Time) (State, error) {
	st, err := tx.Q.OutletForAdminUpdate(ctx, o.ID)
	if err != nil {
		return State{}, err
	}
	if err := tx.Audit(ctx, store.Admin(a.id), "outlet."+action, "Outlet", o.ID, changes, meta, now); err != nil {
		return State{}, err
	}
	if err := tx.Enqueue(ctx, events.TopicOutletChanged, o.ID, events.OutletChanged{OutletID: o.ID, MerchantID: o.MerchantId, Action: action}); err != nil {
		return State{}, err
	}
	return State{ID: o.ID, MerchantID: o.MerchantId, Status: st.Status, AdminStatus: st.AdminStatus}, nil
}

type suspendBody struct {
	Reason       string     `json:"reason"`
	SuspendUntil *time.Time `json:"suspendUntil"`
}

func change(before, after string) map[string]any {
	return map[string]any{"before": map[string]any{"status": before}, "after": map[string]any{"status": after}}
}

// Suspend: POST /api/admin/v1/merchants/outlets/{outletId}/suspend
func (h *Lifecycle) Suspend(w http.ResponseWriter, r *http.Request) error {
	var b suspendBody
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.Reason = strings.TrimSpace(b.Reason)
	now := h.now()
	if b.Reason == "" {
		return errReasonRequired
	}
	if b.SuspendUntil != nil && !b.SuspendUntil.After(now) {
		return errUntilPast
	}
	a := adminOf(r)
	var out State
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		o, err := lock(r.Context(), tx, a, r.PathValue("outletId"))
		if err != nil {
			return err
		}
		if o.Status == "DECOMMISSIONED" {
			return errDecommissioned
		}
		open, err := tx.Q.OpenOutletSuspensions(r.Context(), o.ID)
		if err != nil {
			return err
		}
		for _, s := range open {
			if s.Source == "PLATFORM" {
				return errAlreadySusp
			}
		}
		sid, err := tx.Q.InsertOutletSuspension(r.Context(), sqlc.InsertOutletSuspensionParams{
			OutletID: o.ID, MerchantID: o.MerchantId, Source: sqlc.SuspensionSourcePLATFORM, Reason: b.Reason,
			Now: store.TS(now), EndsAt: store.TSPtr(b.SuspendUntil), AdminID: store.Text(a.id),
		})
		if err != nil {
			return err
		}
		if _, err := tx.Q.RecomputeOutletStatus(r.Context(), sqlc.RecomputeOutletStatusParams{ID: o.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		out, err = h.finish(r.Context(), tx, a, o, "suspended", nil,
			map[string]any{"reason": b.Reason, "suspendUntil": b.SuspendUntil, "suspensionId": sid}, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet suspended", out)
}

// Reinstate lifts the platform suspension:
// POST /api/admin/v1/merchants/outlets/{outletId}/reinstate
func (h *Lifecycle) Reinstate(w http.ResponseWriter, r *http.Request) error {
	a, now := adminOf(r), h.now()
	var out State
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		o, err := lock(r.Context(), tx, a, r.PathValue("outletId"))
		if err != nil {
			return err
		}
		if o.Status == "DECOMMISSIONED" {
			return errDecommissioned
		}
		open, err := tx.Q.OpenOutletSuspensions(r.Context(), o.ID)
		if err != nil {
			return err
		}
		var lifted []string
		compliance := false
		for _, s := range open {
			if s.Source != "PLATFORM" {
				compliance = true
				continue
			}
			if _, err := tx.Q.LiftOutletSuspension(r.Context(), sqlc.LiftOutletSuspensionParams{
				ID: s.ID, Now: store.TS(now), AdminID: store.Text(a.id), LiftReason: store.Text("reinstated"),
			}); err != nil {
				return err
			}
			lifted = append(lifted, s.ID)
		}
		if len(lifted) == 0 {
			if compliance {
				return errComplianceHeld
			}
			return errNotSuspended
		}
		if _, err := tx.Q.RecomputeOutletStatus(r.Context(), sqlc.RecomputeOutletStatusParams{ID: o.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		out, err = h.finish(r.Context(), tx, a, o, "reinstated", nil, map[string]any{"liftedSuspensionIds": lifted, "complianceSuspensionOpen": compliance}, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet reinstated", out)
}

// Decommission ends the outlet permanently:
// POST /api/admin/v1/merchants/outlets/{outletId}/decommission, and
// POST …/ban (the ERP's existing call; a ban is now a decommission).
func (h *Lifecycle) Decommission(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	b.Reason = strings.TrimSpace(b.Reason)
	if b.Reason == "" {
		return errReasonRequired
	}
	a, now := adminOf(r), h.now()
	var out State
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		o, err := lock(r.Context(), tx, a, r.PathValue("outletId"))
		if err != nil {
			return err
		}
		if o.Status == "DECOMMISSIONED" {
			return errAlreadyDecomm
		}
		closed, err := tx.Q.LiftAllOutletSuspensions(r.Context(), sqlc.LiftAllOutletSuspensionsParams{OutletID: o.ID, Now: store.TS(now), AdminID: store.Text(a.id)})
		if err != nil {
			return err
		}
		if err := store.Stale(tx.Q.DecommissionOutlet(r.Context(), sqlc.DecommissionOutletParams{
			ID: o.ID, Now: store.TS(now), Reason: store.Text(b.Reason), AdminID: store.Text(a.id),
		})); err != nil {
			return err
		}
		out, err = h.finish(r.Context(), tx, a, o, "decommissioned", change(o.Status, "DECOMMISSIONED"),
			map[string]any{"reason": b.Reason, "suspensionsClosed": closed}, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet decommissioned", out)
}

// Unban is refused: decommissioning is terminal.
// POST /api/admin/v1/merchants/outlets/{outletId}/unban
func (h *Lifecycle) Unban(_ http.ResponseWriter, r *http.Request) error {
	a := adminOf(r)
	return h.Store.Write(r.Context(), func(tx *store.Tx) error {
		if _, err := lock(r.Context(), tx, a, r.PathValue("outletId")); err != nil {
			return err
		}
		return errTerminal
	})
}

// Blockers is the interim activation readiness (PLAN 1.8, until Part 4's
// readiness): Express's outlet go-live blockers that are about the outlet,
// not its day-to-day availability, plus the merchant's state and what
// Geography permits at the outlet's point.
func (h *Lifecycle) Blockers(ctx context.Context, tx *store.Tx, o sqlc.OutletForAdminUpdateRow, now time.Time) ([]string, error) {
	var b []string
	if h.Clearance == nil {
		return nil, errClearanceDown
	}
	cs, err := h.Clearance.Status(ctx, tx.Tx, o.ID, now)
	if err != nil {
		slog.WarnContext(ctx, "outlet activation: clearance unavailable", slog.Any("err", err))
		return nil, errClearanceDown
	}
	if cs != "CLEARED" {
		b = append(b, "PENDING_DOCUMENTS")
	}
	if o.ReviewStatus == "MANUALLY_REJECTED" {
		b = append(b, "REVIEW_REJECTED")
	}
	policy, err := tx.Q.InspectionPolicyOf(ctx, o.CountryId)
	if err != nil {
		return nil, err
	}
	if policy == "ALL" { // the other policies ask for an inspection of meal plans, not of trading
		if h.Inspections == nil {
			return nil, errClearanceDown
		}
		ok, err := h.Inspections.InspectionValid(ctx, tx.Tx, o.ID, now)
		if err != nil {
			slog.WarnContext(ctx, "outlet activation: inspections unavailable", slog.Any("err", err))
			return nil, errClearanceDown
		}
		if !ok {
			b = append(b, "INSPECTION_REQUIRED")
		}
	}
	ms, err := tx.Q.MerchantStatusOf(ctx, o.MerchantId)
	if err != nil {
		return nil, err
	}
	if ms != "ACTIVE" {
		b = append(b, "MERCHANT_NOT_ACTIVE")
	}
	if h.Geography == nil {
		return nil, errGeoUnavailable
	}
	ok, reasons, err := h.Geography.OrderingAt(ctx, tx.Tx, o.Latitude, o.Longitude, now)
	if err != nil {
		slog.WarnContext(ctx, "outlet activation: geography unavailable", slog.Any("err", err))
		return nil, errGeoUnavailable
	}
	if !ok {
		b = append(b, reasons...)
	}
	return b, nil
}

// Activate is the manual activation, PENDING_ACTIVATION → ACTIVE:
// POST /api/admin/v1/merchants/outlets/{outletId}/activate. Refused with
// 409 OUTLET_NOT_READY and the blockers while any remains.
func (h *Lifecycle) Activate(w http.ResponseWriter, r *http.Request) error {
	a, now := adminOf(r), h.now()
	var out State
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		o, err := lock(r.Context(), tx, a, r.PathValue("outletId"))
		if err != nil {
			return err
		}
		if o.Status != "PENDING_ACTIVATION" {
			return errAlreadyActive
		}
		blockers, err := h.Blockers(r.Context(), tx, o, now)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			fe := make([]httpx.FieldError, len(blockers))
			for i, c := range blockers {
				fe[i] = httpx.FieldError{Field: "readiness", Message: c}
			}
			return &httpx.Error{Status: http.StatusConflict, Code: "OUTLET_NOT_READY", Message: "The outlet is not ready to activate", Fields: fe}
		}
		if err := store.Stale(tx.Q.ActivateOutlet(r.Context(), sqlc.ActivateOutletParams{ID: o.ID, Now: store.TS(now), AdminID: store.Text(a.id)})); err != nil {
			return err
		}
		out, err = h.finish(r.Context(), tx, a, o, "activated", nil, nil, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Outlet activated", out)
}

// ExpireDue lifts the outlet suspensions whose end has passed, as the
// system; it runs inside the module's expiry job (one advisory lock).
func ExpireDue(ctx context.Context, tx *store.Tx, now time.Time) (int, error) {
	due, err := tx.Q.DueOutletSuspensions(ctx, store.TS(now))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range due {
		if _, err := tx.Q.OutletForAdminUpdate(ctx, d.OutletId); err != nil {
			return n, err
		}
		lifted, err := tx.Q.LiftOutletSuspension(ctx, sqlc.LiftOutletSuspensionParams{ID: d.ID, Now: d.EndsAt, LiftReason: store.Text("expired")})
		if err != nil || lifted == 0 {
			if err != nil {
				return n, err
			}
			continue
		}
		if _, err := tx.Q.RecomputeOutletStatus(ctx, sqlc.RecomputeOutletStatusParams{ID: d.OutletId, Now: store.TS(now)}); err != nil {
			return n, err
		}
		if err := tx.Audit(ctx, store.System, "outlet.suspension_expired", "Outlet", d.OutletId, nil,
			map[string]any{"suspensionId": d.ID, "endsAt": d.EndsAt.Time}, now); err != nil {
			return n, err
		}
		if err := tx.Enqueue(ctx, events.TopicOutletChanged, d.OutletId,
			events.OutletChanged{OutletID: d.OutletId, MerchantID: d.MerchantId, Action: "suspension_expired"}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
