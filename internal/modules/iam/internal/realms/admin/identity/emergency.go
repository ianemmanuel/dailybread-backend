package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Break-glass (recon 05 PR B): `task superadmin -- -lock <email>` and
// `-unlock <email>`. The API can never suspend a super admin
// (SUPER_ADMIN_PROTECTED), so an operator with database and Clerk-secret
// access locks any admin from the command line:
//
//   - lock: any status but deactivated becomes suspended (an already
//     suspended account is locked again, which re-sends the Clerk side). The
//     row change, its audit (admin_user.emergency_locked, via cli, no actor)
//     and the outbox messages (ban when linked, revoke pending invitations)
//     commit together; the Clerk side is delivered at once, else by the
//     server's outbox worker. Effective on the admin's next request.
//   - unlock: a suspended account becomes active again when it is linked to
//     a Clerk user (unbanned inside the transaction: a failed unban changes
//     nothing), or pending when it never signed in (its invitations were
//     revoked by the lock; re-invite it). Audited admin_user.emergency_unlocked.

// Emergency-lock refusals.
var (
	ErrNoSuchAdmin        = errors.New("no administrator has this email")
	ErrLockDeactivated    = errors.New("the account is deactivated: it cannot sign in, there is nothing to lock")
	ErrUnlockNotSuspended = errors.New("the account is not suspended: there is nothing to unlock")
)

// LockResult is what a lock or unlock did.
type LockResult struct {
	AdminUserID    string
	PreviousStatus string
	Status         string
	Pending        []PendingRevocation // Clerk calls left to the outbox worker
}

// Lock is the emergency lock.
func (s *SuperAdmins) Lock(ctx context.Context, email, reason string) (*LockResult, error) {
	email = NormalizeEmail(email)
	var res LockResult
	var ids []string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ext *string
		err := tx.QueryRow(ctx, `SELECT "id", "status"::text, "externalAuthId" FROM "AdminUser" WHERE "email" = $1 FOR UPDATE`, email).
			Scan(&res.AdminUserID, &res.PreviousStatus, &ext)
		if isNoRows(err) {
			return ErrNoSuchAdmin
		}
		if err != nil {
			return err
		}
		if res.PreviousStatus == statusDeactivated {
			return ErrLockDeactivated
		}
		t := now()
		if _, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "status" = 'suspended', "isActive" = false,
			"deactivationReason" = $2, "updatedAt" = $3 WHERE "id" = $1`, res.AdminUserID, "Emergency lock: "+reason, t); err != nil {
			return err
		}
		res.Status = statusSuspended
		if err := auditAs(ctx, tx, nil, "admin_user.emergency_locked", res.AdminUserID,
			map[string]any{"before": map[string]any{"status": res.PreviousStatus}, "after": map[string]any{"status": statusSuspended}},
			map[string]any{"via": "cli", "reason": reason, "email": email}); err != nil {
			return err
		}
		ids, err = revocation{adminUserID: res.AdminUserID, clerkUserID: deref(ext), email: email,
			ban: true, invitations: true}.enqueue(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	res.Pending = dispatchRevocation(ctx, s.outbox(), s.DB, nil, res.AdminUserID, ids)
	return &res, nil
}

// Unlock reverses a lock (or any suspension), for every role.
func (s *SuperAdmins) Unlock(ctx context.Context, email, reason string) (*LockResult, error) {
	email = NormalizeEmail(email)
	var res LockResult
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var ext *string
		err := tx.QueryRow(ctx, `SELECT "id", "status"::text, "externalAuthId" FROM "AdminUser" WHERE "email" = $1 FOR UPDATE`, email).
			Scan(&res.AdminUserID, &res.PreviousStatus, &ext)
		if isNoRows(err) {
			return ErrNoSuchAdmin
		}
		if err != nil {
			return err
		}
		if res.PreviousStatus != statusSuspended {
			return ErrUnlockNotSuspended
		}
		linked := deref(ext) != ""
		active := false
		res.Status = statusPending
		if linked {
			res.Status, active = statusActive, true
		}
		if _, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "status" = $2::text::"AdminUserStatus", "isActive" = $3,
			"deactivationReason" = NULL, "updatedAt" = $4 WHERE "id" = $1`, res.AdminUserID, res.Status, active, now()); err != nil {
			return err
		}
		if err := auditAs(ctx, tx, nil, "admin_user.emergency_unlocked", res.AdminUserID,
			map[string]any{"before": map[string]any{"status": statusSuspended}, "after": map[string]any{"status": res.Status}},
			map[string]any{"via": "cli", "reason": reason, "email": email}); err != nil {
			return err
		}
		if linked {
			if err := s.Clerk.UnbanUser(ctx, *ext); err != nil && !clerkapi.IsNotFound(err) {
				return httpx.NewError(http.StatusBadGateway, "CLERK_ERROR", "Clerk unban failed: "+clerkapi.SDKMessage(err))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// outbox is the CLI's own deliverer: the same handlers as the server's, run
// once now; what fails stays pending for the server's worker.
func (s *SuperAdmins) outbox() *outbox.Outbox {
	if s.Outbox != nil {
		return s.Outbox
	}
	o := outbox.New(s.DB, nil)
	RegisterRevocation(o, s.Clerk)
	s.Outbox = o
	return o
}
