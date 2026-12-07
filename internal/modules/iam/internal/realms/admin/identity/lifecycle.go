package identity

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The lifecycle writes with Clerk (8F plan §1.2 W2, W9-W12), ported from
// admin.user.service.ts sendAdminInvitation, suspendAdminUser,
// reinstateAdminUser, reactivateAdminUser and deactivateAdminUser in their
// order, including what §8 #6, #10 and #11 record:
//   - invite's Clerk call comes BEFORE the conditional status transition, so
//     a 409 STATUS_CHANGED leaves Clerk ahead of the database, as there;
//   - since recon 05 PR B, suspend and deactivate commit the database change
//     first (effective on the admin's next request) and send the Clerk side
//     through the outbox (revocation.go): a Clerk outage no longer blocks a
//     suspension, and a failed delete is retried instead of dropped;
//     deactivate also revokes the address's pending invitations. Reinstate
//     unbans inside its own transaction, so a failed unban changes nothing;
//   - authorization for invite, suspend, reinstate and deactivate reads the
//     actor and target outside any transaction, with no actor lock; only
//     reactivate runs in one transaction with lockVersions;
//   - reactivate never revokes invitations;
//   - Express writes their audit rows fire-and-forget after the change; Go
//     writes each in the change's own transaction (auditTx), so a failed
//     audit fails the write. The stored rows are the same.

const invitationExpiryDays = 30

var (
	errInviteNotConfigured = httpx.NewError(http.StatusInternalServerError, "INVITE_NOT_CONFIGURED", "Admin invitations are not configured on this environment")
	errInviteRaced         = httpx.NewError(http.StatusConflict, "STATUS_CHANGED", "This administrator's account changed while the invitation was being sent — reload to see its current status")
	errStatusChanged       = httpx.NewError(http.StatusConflict, "STATUS_CHANGED", "This administrator's status changed just now — reload and try again")
	errReasonRequired      = badRequest("MISSING_FIELDS", "reason is required")
)

// authorizeTargetAction: the actor (re-read, outside a transaction), the
// required key, the target and the target-management rule.
func authorizeTargetAction(ctx context.Context, db store.DB, actorID, targetID string, key admin.PermissionKey) (*subject, error) {
	actor, _, err := loadActorRow(ctx, db, actorID)
	if err != nil {
		return nil, err
	}
	if err := assertActorHolds(actor, key); err != nil {
		return nil, err
	}
	target, err := loadSubject(ctx, db, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errUserNotFound
	}
	if err := assertCanManageTarget(actor, target.target()); err != nil {
		return nil, err
	}
	return target, nil
}

// transitionStatus is the conditional status move: zero rows → 409. set is
// the columns besides "updatedAt" (Prisma's @updatedAt), as SQL with $3...
func transitionStatus(ctx context.Context, db store.DB, id string, from []string, set string, args ...any) error {
	tag, err := db.Exec(ctx, `UPDATE "AdminUser" SET `+set+`, "updatedAt" = $2
		WHERE "id" = $1 AND "status"::text = ANY($3)`, append([]any{id, now(), from}, args...)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errStatusChanged
	}
	return nil
}

// reasonOf is the suspend/deactivate controllers' `const { reason } =
// req.body; if (!reason) …`. A truthy non-string reason passes here and is
// refused by Prisma at the write (stringReason).
func reasonOf(b jsBody) (any, error) {
	if !b.present {
		return nil, errBodyUndefined
	}
	v, ok := b.get("reason")
	if !truthy(v, ok) {
		return nil, errReasonRequired
	}
	return v, nil
}

// stringReason is Prisma's check of a String column input.
func stringReason(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", errPrismaValidation
	}
	return s, nil
}

// Invite is W2 POST /users/{id}/invite (a send and a resend).
func (h *Writes) Invite(w http.ResponseWriter, r *http.Request) error {
	if h.InviteURL == "" {
		return errInviteNotConfigured
	}
	ctx, me := r.Context(), actorID(r)
	target, err := authorizeTargetAction(ctx, h.DB, me, r.PathValue("id"), admin.PermAdminUsersInvitationsSend)
	if err != nil {
		return err
	}
	u := target.u
	if u.Status != statusPending && u.Status != statusInvited {
		return badRequest("INVALID_STATUS", "Cannot send invitation to a user with status: "+u.Status)
	}
	role := target.g.role(u)
	meta := map[string]any{"adminUserId": u.ID, "role": "", "roleDisplayName": "",
		"displayName":   formatDisplayName(&u.FirstName, u.MiddleName, &u.LastName),
		"inviteMessage": "You've been invited to join the DailyBread ERP."}
	if role != nil {
		meta["role"], meta["roleDisplayName"] = role.Name, role.DisplayName
		meta["inviteMessage"] = "You've been invited to join the DailyBread ERP as " + role.DisplayName + "."
	}
	if _, err := h.Clerk.CreateInvitation(ctx, clerkapi.InvitationParams{
		EmailAddress: u.Email, RedirectURL: h.InviteURL, PublicMetadata: meta, ExpiresInDays: invitationExpiryDays,
	}); err != nil {
		slog.Default().Error("Clerk invitation failed", slog.String("adminUserId", u.ID), slog.Any("err", err))
		return httpx.NewError(http.StatusBadGateway, "CLERK_ERROR", "The invitation could not be sent: "+clerkapi.Reason(err))
	}
	expires := now().Add(invitationExpiryDays * 24 * time.Hour)

	err = h.inTx(ctx, func(tx pgx.Tx) error {
		t := now()
		tag, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "status" = 'invited', "invitationSentAt" = $2,
			"invitationSentById" = $3, "invitationExpiresAt" = $4, "invitationSentCount" = "invitationSentCount" + 1,
			"updatedAt" = $2 WHERE "id" = $1 AND "status" IN ('pending', 'invited')`, u.ID, t, me, expires)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errInviteRaced
		}
		if err := openSetup(ctx, tx, u.ID); err != nil {
			return err
		}
		metadata := map[string]any{"invitationSentCount": u.InvitationSentCount + 1}
		if role != nil {
			metadata["role"] = role.Name // undefined (dropped) without a role
		}
		return h.auditTx(ctx, tx, me, "admin_user.invited", u.ID,
			map[string]any{"before": map[string]any{"status": u.Status}, "after": map[string]any{"status": "invited"}}, metadata)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Invitation sent", map[string]bool{"success": true})
}

// Suspend is W9 POST /users/{id}/suspend.
func (h *Writes) Suspend(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	reason, err := reasonOf(b)
	if err != nil {
		return err
	}
	ctx, me := r.Context(), actorID(r)
	target, err := authorizeTargetAction(ctx, h.DB, me, r.PathValue("id"), admin.PermAdminUsersAccountsSuspend)
	if err != nil {
		return err
	}
	u := target.u
	switch u.Status {
	case statusSuspended:
		return badRequest("ALREADY_SUSPENDED", "Already suspended")
	case statusDeactivated:
		return badRequest("INVALID_STATUS", "Cannot suspend deactivated user")
	case statusPending, statusInvited:
		return badRequest("INVALID_STATUS", "Cannot suspend a user who has not activated their account")
	}
	s, err := stringReason(reason)
	if err != nil {
		return err
	}
	// Grants are kept and frozen: not active = no effective permissions.
	// The ban follows the commit through the outbox (revocation.go).
	var ids []string
	err = h.inTx(ctx, func(tx pgx.Tx) error {
		if err := transitionStatus(ctx, tx, u.ID, []string{statusActive},
			`"status" = 'suspended', "isActive" = false, "deactivationReason" = $4`, s); err != nil {
			return err
		}
		if err := h.auditTx(ctx, tx, me, "admin_user.suspended", u.ID,
			map[string]any{"before": map[string]any{"status": u.Status}, "after": map[string]any{"status": "suspended"}},
			map[string]any{"reason": s}); err != nil {
			return err
		}
		ids, err = revocation{adminUserID: u.ID, clerkUserID: deref(u.ExternalAuthID), ban: true}.enqueue(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	dispatchRevocation(ctx, h.Outbox, h.DB, &me, u.ID, ids)
	return httpx.Success(w, http.StatusOK, "User suspended", map[string]bool{"success": true})
}

// Reinstate is W10 POST /users/{id}/reinstate.
func (h *Writes) Reinstate(w http.ResponseWriter, r *http.Request) error {
	ctx, me := r.Context(), actorID(r)
	target, err := authorizeTargetAction(ctx, h.DB, me, r.PathValue("id"), admin.PermAdminUsersAccountsReinstate)
	if err != nil {
		return err
	}
	u := target.u
	if u.Status != statusSuspended {
		return badRequest("INVALID_STATUS", "Only suspended users can be reinstated")
	}
	// The transition takes the row lock, the outbox's ban handler waits on
	// it, and the unban runs before the commit: a ban still pending finds the
	// admin active and does nothing; one in flight finishes before the unban.
	// A failed unban rolls everything back (fail closed, as before).
	err = h.inTx(ctx, func(tx pgx.Tx) error {
		if err := transitionStatus(ctx, tx, u.ID, []string{statusSuspended},
			`"status" = 'active', "isActive" = true, "deactivationReason" = NULL`); err != nil {
			return err
		}
		if err := h.auditTx(ctx, tx, me, "admin_user.reinstated", u.ID,
			map[string]any{"before": map[string]any{"status": "suspended"}, "after": map[string]any{"status": "active"}}, nil); err != nil {
			return err
		}
		if u.ExternalAuthID != nil && *u.ExternalAuthID != "" {
			if err := h.Clerk.UnbanUser(ctx, *u.ExternalAuthID); err != nil && !clerkapi.IsNotFound(err) {
				return httpx.NewError(http.StatusBadGateway, "CLERK_ERROR", "Clerk unban failed: "+clerkapi.SDKMessage(err))
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "User reinstated", map[string]bool{"success": true})
}

// Reactivate is W11 POST /users/{id}/reactivate: the same record back to
// pending, with no grants and no identity link; a new invitation follows.
func (h *Writes) Reactivate(w http.ResponseWriter, r *http.Request) error {
	ctx, me, id := r.Context(), actorID(r), r.PathValue("id")
	err := h.inTx(ctx, func(tx pgx.Tx) error {
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		if err := assertActorHolds(actor, admin.PermAdminUsersAccountsReinstate); err != nil {
			return err
		}
		target, err := loadSubject(ctx, tx, id)
		if err != nil {
			return err
		}
		if target == nil {
			return errUserNotFound
		}
		if err := assertCanManageTarget(actor, target.target()); err != nil {
			return err
		}
		if target.u.Status != statusDeactivated {
			return badRequest("INVALID_STATUS", "Only deactivated administrators can be reactivated")
		}
		if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
			return err
		}
		if err := transitionStatus(ctx, tx, id, []string{statusDeactivated},
			`"status" = 'pending', "isActive" = false, "deactivatedAt" = NULL, "deactivationReason" = NULL,
			"externalAuthId" = NULL, "invitationSentAt" = NULL, "invitationSentById" = NULL, "invitationExpiresAt" = NULL`); err != nil {
			return err
		}
		if err := clearGrants(ctx, tx, id); err != nil {
			return err
		}
		if err := resetSetup(ctx, tx, id); err != nil {
			return err
		}
		return h.auditTx(ctx, tx, me, "admin_user.reactivated", id,
			map[string]any{"before": map[string]any{"status": "deactivated"}, "after": map[string]any{"status": "pending", "permissions": []string{}}},
			map[string]any{"roleName": target.roleNameOrNil(), "note": "Reactivated with no permissions; a new invitation is required."})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "User reactivated", map[string]bool{"success": true})
}

// Deactivate is W12 POST /users/{id}/deactivate.
func (h *Writes) Deactivate(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	reason, err := reasonOf(b)
	if err != nil {
		return err
	}
	ctx, me := r.Context(), actorID(r)
	target, err := authorizeTargetAction(ctx, h.DB, me, r.PathValue("id"), admin.PermAdminUsersAccountsDeactivate)
	if err != nil {
		return err
	}
	u := target.u
	if u.Status == statusDeactivated {
		return badRequest("ALREADY_DEACTIVATED", "Already deactivated")
	}
	cleared := target.grantKeys()
	var ids []string
	err = h.inTx(ctx, func(tx pgx.Tx) error {
		s, err := stringReason(reason)
		if err != nil {
			return err
		}
		if err := transitionStatus(ctx, tx, u.ID, []string{u.Status},
			`"status" = 'deactivated', "isActive" = false, "deactivatedAt" = $2, "deactivationReason" = $4, "externalAuthId" = NULL`, s); err != nil {
			return err
		}
		// Offboarding, not deletion: the record stays, with no live grants.
		if err := clearGrants(ctx, tx, u.ID); err != nil {
			return err
		}
		if err := cancelSetup(ctx, tx, u.ID, me); err != nil {
			return err
		}
		if err := h.auditTx(ctx, tx, me, "admin_user.deactivated", u.ID,
			map[string]any{
				"before": map[string]any{"status": u.Status, "externalAuthId": u.ExternalAuthID, "permissions": cleared},
				"after":  map[string]any{"status": "deactivated", "externalAuthId": nil, "permissions": []string{}},
			},
			map[string]any{"reason": s, "permissionsCleared": len(cleared)}); err != nil {
			return err
		}
		// The Clerk user is deleted and the address's pending invitations
		// revoked after the commit, retried until done (§8 #11).
		ids, err = revocation{adminUserID: u.ID, clerkUserID: deref(u.ExternalAuthID), email: u.Email,
			del: true, invitations: true}.enqueue(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	dispatchRevocation(ctx, h.Outbox, h.DB, &me, u.ID, ids)
	return httpx.Success(w, http.StatusOK, "User deactivated", map[string]bool{"success": true})
}
