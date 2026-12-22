// Package merchants is the merchant lifecycle in the ERP (merchant PLAN 1.6;
// architecture §2.1, §2.2): platform suspension and reinstatement, the
// terminal ban, the expiry of timed suspensions, and legal entities.
//
// MerchantAccount.status is derived from its inputs: BANNED is terminal;
// otherwise SUSPENDED while any MerchantSuspension is open (PLATFORM or
// COMPLIANCE), else ACTIVE. Lifting the platform suspension of a merchant
// that Compliance also suspended leaves it SUSPENDED.
//
// Nothing here writes Finance's data (payout accounts) or the person
// (MerchantUser, Clerk): a ban closes the merchant, not the login (G-5).
package merchants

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
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

const (
	maxReason = 1000
	// ExpiryJob is the advisory-lock key of the timed-suspension expiry.
	ExpiryJob = "job:merchant-suspension-expiry"
)

var (
	errNotFound      = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Merchant account not found")
	errLegalNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Legal entity not found")
	errAlreadySusp   = httpx.NewError(http.StatusBadRequest, "ALREADY_SUSPENDED", "Merchant is already suspended")
	errNotSuspended  = httpx.NewError(http.StatusBadRequest, "INVALID_STATUS", "Only suspended merchants can be reinstated")
	errBanned        = httpx.NewError(http.StatusBadRequest, "INVALID_STATUS", "The merchant is banned; a ban is permanent")
	errAlreadyBanned = httpx.NewError(http.StatusBadRequest, "ALREADY_BANNED", "Merchant is already banned")
	errBanTerminal   = httpx.NewError(http.StatusConflict, "BAN_IS_TERMINAL",
		"A ban is permanent. The business may apply again, as a new merchant, only if the ban is overturned on appeal.")
	errComplianceHeld = httpx.NewError(http.StatusConflict, "COMPLIANCE_SUSPENSION_OPEN",
		"Compliance has suspended this merchant; only Compliance can lift its suspension.")
)

// Handlers serves the ERP's merchant lifecycle routes.
type Handlers struct {
	Store *store.Store
	// Sessions answers the go-live status the account page shows.
	Sessions *session.Contributor
	Now      func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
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

// lock reads the merchant FOR UPDATE; out of scope reads as missing.
func lock(ctx context.Context, tx *store.Tx, a admin, id string) (sqlc.AccountForAdminUpdateRow, error) {
	acc, err := tx.Q.AccountForAdminUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.scope.Covers(acc.CountryId, "")) {
		return acc, errNotFound
	}
	return acc, err
}

type reasonBody struct {
	Reason string     `json:"reason"`
	Until  *time.Time `json:"until"`
}

func (b *reasonBody) Validate() []httpx.FieldError {
	b.Reason = strings.TrimSpace(b.Reason)
	var errs []httpx.FieldError
	if b.Reason == "" {
		errs = append(errs, httpx.FieldError{Field: "reason", Message: "reason is required"})
	} else if len(b.Reason) > maxReason {
		errs = append(errs, httpx.FieldError{Field: "reason", Message: "reason is too long"})
	}
	return errs
}

type result struct {
	Success bool   `json:"success"`
	Status  string `json:"status"`
}

func (h *Handlers) changed(ctx context.Context, tx *store.Tx, acc sqlc.AccountForAdminUpdateRow, action string) error {
	return tx.Enqueue(ctx, events.TopicMerchantChanged, acc.ID,
		events.MerchantChanged{MerchantID: acc.ID, CountryID: acc.CountryId, Action: action})
}

func statusOf(ctx context.Context, tx *store.Tx, id string) (string, error) {
	return tx.Q.MerchantStatusOf(ctx, id)
}

// Suspend opens a PLATFORM suspension, optionally timed (`until`).
// POST /api/admin/v1/merchants/accounts/{id}/suspend
func (h *Handlers) Suspend(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := adminOf(r), h.now()
	if b.Until != nil && !b.Until.After(now) {
		return httpx.Validation(httpx.FieldError{Field: "until", Message: "until must be in the future"})
	}
	var status string
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		if acc.Status == "BANNED" {
			return errBanned
		}
		open, err := tx.Q.OpenMerchantSuspensions(r.Context(), acc.ID)
		if err != nil {
			return err
		}
		for _, s := range open {
			if s.Source == "PLATFORM" {
				return errAlreadySusp
			}
		}
		sid, err := tx.Q.InsertMerchantSuspension(r.Context(), sqlc.InsertMerchantSuspensionParams{
			MerchantID: acc.ID, Source: sqlc.SuspensionSourcePLATFORM, Reason: b.Reason,
			Now: store.TS(now), EndsAt: store.TSPtr(b.Until), AdminID: store.Text(a.id),
		})
		if err != nil {
			return err
		}
		if _, err := tx.Q.RecomputeMerchantStatus(r.Context(), sqlc.RecomputeMerchantStatusParams{ID: acc.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		if status, err = statusOf(r.Context(), tx, acc.ID); err != nil {
			return err
		}
		if err := tx.Audit(r.Context(), store.Admin(a.id), "merchant_account.suspended", "MerchantAccount", acc.ID,
			map[string]any{"before": map[string]any{"status": acc.Status}, "after": map[string]any{"status": status}},
			map[string]any{"reason": b.Reason, "until": b.Until, "suspensionId": sid, "source": "PLATFORM"}, now); err != nil {
			return err
		}
		return h.changed(r.Context(), tx, acc, "suspended")
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Merchant suspended", result{true, status})
}

// Reinstate lifts the open PLATFORM suspension. A COMPLIANCE suspension
// stays, and with it SUSPENDED.
// POST /api/admin/v1/merchants/accounts/{id}/reinstate
func (h *Handlers) Reinstate(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	a, now := adminOf(r), h.now()
	var status string
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		if acc.Status == "BANNED" {
			return errBanned
		}
		status, err = LiftPlatform(r.Context(), tx, acc, a.id, strings.TrimSpace(b.Reason), nil, now)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Merchant reinstated", result{true, status})
}

// LiftPlatform lifts the merchant's open PLATFORM suspension inside the
// caller's transaction (which holds the account's lock) and answers its new
// status: still SUSPENDED while Compliance's stands. Reinstatement and an
// overturned suspension appeal both end here.
func LiftPlatform(ctx context.Context, tx *store.Tx, acc sqlc.AccountForAdminUpdateRow, adminID, reason string, meta map[string]any, now time.Time) (string, error) {
	open, err := tx.Q.OpenMerchantSuspensions(ctx, acc.ID)
	if err != nil {
		return "", err
	}
	var lifted []string
	compliance := false
	for _, s := range open {
		if s.Source != "PLATFORM" {
			compliance = true
			continue
		}
		if _, err := tx.Q.LiftMerchantSuspension(ctx, sqlc.LiftMerchantSuspensionParams{
			ID: s.ID, Now: store.TS(now), AdminID: store.Text(adminID), LiftReason: store.Text(reason),
		}); err != nil {
			return "", err
		}
		lifted = append(lifted, s.ID)
	}
	if len(lifted) == 0 {
		if compliance {
			return "", errComplianceHeld
		}
		return "", errNotSuspended
	}
	if _, err := tx.Q.RecomputeMerchantStatus(ctx, sqlc.RecomputeMerchantStatusParams{ID: acc.ID, Now: store.TS(now)}); err != nil {
		return "", err
	}
	status, err := statusOf(ctx, tx, acc.ID)
	if err != nil {
		return "", err
	}
	m := map[string]any{"liftedSuspensionIds": lifted, "complianceSuspensionOpen": compliance}
	for k, v := range meta {
		m[k] = v
	}
	if err := tx.Audit(ctx, store.Admin(adminID), "merchant_account.reinstated", "MerchantAccount", acc.ID,
		map[string]any{"before": map[string]any{"status": acc.Status}, "after": map[string]any{"status": status}}, m, now); err != nil {
		return "", err
	}
	return status, tx.Enqueue(ctx, events.TopicMerchantChanged, acc.ID, events.MerchantChanged{MerchantID: acc.ID, CountryID: acc.CountryId, Action: "reinstated"})
}

// Ban closes the merchant permanently. Open suspensions are closed as
// superseded. Outlets, dishes and meal plans are kept (no cascade); the
// merchant's members lose access through the state gate.
// POST /api/admin/v1/merchants/accounts/{id}/ban
func (h *Handlers) Ban(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a, now := adminOf(r), h.now()
	err := h.Store.Write(r.Context(), func(tx *store.Tx) error {
		acc, err := lock(r.Context(), tx, a, r.PathValue("id"))
		if err != nil {
			return err
		}
		if acc.Status == "BANNED" {
			return errAlreadyBanned
		}
		closed, err := tx.Q.LiftAllMerchantSuspensions(r.Context(), sqlc.LiftAllMerchantSuspensionsParams{
			MerchantID: acc.ID, Now: store.TS(now), AdminID: store.Text(a.id),
		})
		if err != nil {
			return err
		}
		if err := store.Stale(tx.Q.BanMerchant(r.Context(), sqlc.BanMerchantParams{ID: acc.ID, Now: store.TS(now), Reason: store.Text(b.Reason)})); err != nil {
			return err
		}
		if err := tx.Audit(r.Context(), store.Admin(a.id), "merchant_account.banned", "MerchantAccount", acc.ID,
			map[string]any{"before": map[string]any{"status": acc.Status}, "after": map[string]any{"status": "BANNED"}},
			map[string]any{"reason": b.Reason, "suspensionsClosed": closed}, now); err != nil {
			return err
		}
		return h.changed(r.Context(), tx, acc, "banned")
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Merchant banned", result{true, "BANNED"})
}

// Unban is refused: a ban is terminal (architecture §2.1). The route stays
// so the ERP's existing call gets an explanation, not Express's old write.
// POST /api/admin/v1/merchants/accounts/{id}/unban
func (h *Handlers) Unban(_ http.ResponseWriter, r *http.Request) error {
	a := adminOf(r)
	return h.Store.Write(r.Context(), func(tx *store.Tx) error {
		if _, err := lock(r.Context(), tx, a, r.PathValue("id")); err != nil {
			return err
		}
		return errBanTerminal
	})
}

// ReleaseIdentity is what an overturned ban appeal does, inside the caller's
// transaction (which holds the account's lock): the merchant stays BANNED, but
// its login, email and phone may be used to apply again, and its people stop
// being its members, so they are free to. There is no other way to it, and no
// way back. ended is how many memberships it ended; ok is false for a merchant
// that is not BANNED (a ban recorded on the login before merchant bans existed).
func ReleaseIdentity(ctx context.Context, tx *store.Tx, acc sqlc.AccountForAdminUpdateRow, adminID, appealID string, now time.Time) (ended int, ok bool, err error) {
	n, err := tx.Q.ReleaseMerchantIdentity(ctx, sqlc.ReleaseMerchantIdentityParams{ID: acc.ID, Now: store.TS(now)})
	if err != nil || n == 0 {
		return 0, false, err
	}
	ms, err := tx.Q.EndMembershipsOf(ctx, sqlc.EndMembershipsOfParams{MerchantID: acc.ID, AdminID: adminID, Now: store.TS(now)})
	if err != nil {
		return 0, false, err
	}
	meta := map[string]any{"merchantId": acc.ID, "appealId": appealID, "reason": "ban overturned on appeal"}
	for _, m := range ms {
		if err := tx.Audit(ctx, store.Admin(adminID), "merchant_member.removed", "MerchantMember", m.ID,
			map[string]any{"before": map[string]any{"status": "ACTIVE", "role": m.Role}, "after": map[string]any{"status": "REMOVED"}}, meta, now); err != nil {
			return 0, false, err
		}
		if err := tx.Enqueue(ctx, events.TopicMemberChanged, m.ID, events.MemberChanged{MemberID: m.ID, MerchantID: acc.ID, Action: "removed"}); err != nil {
			return 0, false, err
		}
	}
	return len(ms), true, tx.Audit(ctx, store.Admin(adminID), "merchant_account.identity_released", "MerchantAccount", acc.ID, nil,
		map[string]any{"appealId": appealID, "membershipsEnded": len(ms), "status": acc.Status}, now)
}

// Expirer lifts other timed suspensions (the outlets') inside the same job.
type Expirer func(ctx context.Context, tx *store.Tx, now time.Time) (int, error)

// ExpireDue lifts every timed suspension whose end has passed, as the
// system, one merchant at a time, then runs more; it returns how many it
// lifted. Only one process runs it at a time (advisory lock ExpiryJob).
func ExpireDue(ctx context.Context, st *store.Store, now time.Time, more ...Expirer) (int, error) {
	n := 0
	err := st.Write(ctx, func(tx *store.Tx) error {
		ok, err := tx.Q.TryJobLock(ctx, ExpiryJob)
		if err != nil || !ok {
			return err
		}
		due, err := tx.Q.DueMerchantSuspensions(ctx, store.TS(now))
		if err != nil {
			return err
		}
		for _, d := range due {
			acc, err := tx.Q.AccountForAdminUpdate(ctx, d.MerchantId)
			if err != nil {
				return err
			}
			lifted, err := tx.Q.LiftMerchantSuspension(ctx, sqlc.LiftMerchantSuspensionParams{
				ID: d.ID, Now: d.EndsAt, LiftReason: store.Text("expired"),
			})
			if err != nil {
				return err
			}
			if lifted == 0 {
				continue
			}
			if _, err := tx.Q.RecomputeMerchantStatus(ctx, sqlc.RecomputeMerchantStatusParams{ID: acc.ID, Now: store.TS(now)}); err != nil {
				return err
			}
			status, err := tx.Q.MerchantStatusOf(ctx, acc.ID)
			if err != nil {
				return err
			}
			if err := tx.Audit(ctx, store.System, "merchant_account.suspension_expired", "MerchantAccount", acc.ID,
				map[string]any{"before": map[string]any{"status": acc.Status}, "after": map[string]any{"status": status}},
				map[string]any{"suspensionId": d.ID, "endsAt": d.EndsAt.Time}, now); err != nil {
				return err
			}
			if err := tx.Enqueue(ctx, events.TopicMerchantChanged, acc.ID,
				events.MerchantChanged{MerchantID: acc.ID, CountryID: acc.CountryId, Action: "suspension_expired"}); err != nil {
				return err
			}
			n++
		}
		for _, e := range more {
			k, err := e(ctx, tx, now)
			if err != nil {
				return err
			}
			n += k
		}
		return nil
	})
	return n, err
}

// RunExpiry runs ExpireDue every interval until ctx ends.
func RunExpiry(ctx context.Context, st *store.Store, now func() time.Time, every time.Duration, log *slog.Logger, more ...Expirer) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := ExpireDue(ctx, st, now(), more...); err != nil && ctx.Err() == nil {
			log.Error("merchant suspension expiry failed", slog.Any("err", err))
		} else if n > 0 {
			log.Info("merchant suspensions expired", slog.Int("count", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
