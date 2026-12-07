package identity

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Revocation in Clerk (recon 05 PR B). Suspend, deactivate and the emergency
// lock commit the database change first: it takes effect on the admin's next
// request, because every request re-reads AdminUser.status. The Clerk side
// (ban, delete, revoke pending invitations) is an outbox message written in
// the same transaction, delivered at once after the commit and retried by the
// outbox worker until it succeeds, so an unreachable Clerk can no longer
// block, nor silently drop, a revocation.
//
// The handlers re-read the admin under its row lock before acting. Reinstate
// changes the row and unbans inside one transaction, so the two serialise:
// a ban delivered late finds the admin active again and does nothing.

// Outbox topics of the admin realm.
const (
	TopicClerkBan               = "iam.admin.clerk_ban"
	TopicClerkDelete            = "iam.admin.clerk_delete"
	TopicClerkRevokeInvitations = "iam.admin.clerk_revoke_invitations"
)

// clerkUserMessage is the payload of a ban or a delete.
type clerkUserMessage struct {
	AdminUserID string `json:"adminUserId"`
	ClerkUserID string `json:"clerkUserId"`
}

// invitationsMessage is the payload of a revoke.
type invitationsMessage struct {
	AdminUserID string `json:"adminUserId"`
	Email       string `json:"email"`
}

// RegisterRevocation registers the admin realm's outbox handlers, which call
// Clerk with clerk.
func RegisterRevocation(o *outbox.Outbox, clerk *clerkapi.Client) {
	o.Handle(TopicClerkBan, func(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
		var m clerkUserMessage
		if err := json.Unmarshal(d.Payload, &m); err != nil {
			return outbox.Permanent(err)
		}
		status, err := lockedStatus(ctx, tx, m.AdminUserID)
		if err != nil {
			return err
		}
		if status != statusSuspended { // reinstated (or deactivated) since: nothing to ban
			return nil
		}
		if err := clerk.BanUser(ctx, m.ClerkUserID); err != nil && !clerkapi.IsNotFound(err) {
			return err
		}
		return nil
	})
	o.Handle(TopicClerkDelete, func(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
		var m clerkUserMessage
		if err := json.Unmarshal(d.Payload, &m); err != nil {
			return outbox.Permanent(err)
		}
		// The identity was unlinked by the deactivation; whatever the row
		// became since, this Clerk user must go.
		if err := clerk.DeleteUser(ctx, m.ClerkUserID); err != nil && !clerkapi.IsNotFound(err) {
			return err
		}
		return nil
	})
	o.Handle(TopicClerkRevokeInvitations, func(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
		var m invitationsMessage
		if err := json.Unmarshal(d.Payload, &m); err != nil {
			return outbox.Permanent(err)
		}
		status, err := lockedStatus(ctx, tx, m.AdminUserID)
		if err != nil {
			return err
		}
		// Reactivated and re-invited since: the new invitation must live
		// (sending it already revoked the older ones).
		if status != statusDeactivated && status != statusSuspended {
			return nil
		}
		_, err = clerk.RevokePendingInvitations(ctx, m.Email)
		return err
	})
}

// lockedStatus reads the admin's status under its row lock; "" when the row
// is gone.
func lockedStatus(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	var s string
	err := tx.QueryRow(ctx, `SELECT "status"::text FROM "AdminUser" WHERE "id" = $1 FOR UPDATE`, id).Scan(&s)
	if isNoRows(err) {
		return "", nil
	}
	return s, err
}

// revocation is the Clerk side of a status change, enqueued in its
// transaction.
type revocation struct {
	adminUserID, clerkUserID, email string
	ban, del, invitations           bool
}

// enqueue writes the messages; returns their ids.
func (rv revocation) enqueue(ctx context.Context, db store.DB) ([]string, error) {
	var ids []string
	add := func(topic string, payload any) error {
		id, err := outbox.Enqueue(ctx, db, outbox.Message{Topic: topic, Key: rv.adminUserID, Payload: payload})
		ids = append(ids, id)
		return err
	}
	linked := rv.clerkUserID != ""
	if rv.ban && linked {
		if err := add(TopicClerkBan, clerkUserMessage{rv.adminUserID, rv.clerkUserID}); err != nil {
			return nil, err
		}
	}
	if rv.del && linked {
		if err := add(TopicClerkDelete, clerkUserMessage{rv.adminUserID, rv.clerkUserID}); err != nil {
			return nil, err
		}
	}
	if rv.invitations && rv.email != "" {
		if err := add(TopicClerkRevokeInvitations, invitationsMessage{rv.adminUserID, rv.email}); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// PendingRevocation is a Clerk call that failed at once and is left to the
// outbox worker.
type PendingRevocation struct {
	OutboxID string
	Error    string
}

// dispatchRevocation delivers the committed messages now. A message that
// fails stays pending for the worker, and is audited as a security event
// (security.clerk_revocation_pending, by actorID, on the admin) so the gap
// between the database and Clerk is on the record. ob nil (tests): the worker
// delivers everything.
func dispatchRevocation(ctx context.Context, ob *outbox.Outbox, db store.TxDB, actorID *string, adminUserID string, ids []string) []PendingRevocation {
	if ob == nil {
		return nil
	}
	log := logger.FromContext(ctx)
	var pending []PendingRevocation
	for _, id := range ids {
		outcome, err := ob.Dispatch(context.WithoutCancel(ctx), id)
		if outcome != outbox.Retrying && outcome != outbox.DeadLettered {
			continue
		}
		msg := "unknown"
		if err != nil {
			msg = err.Error()
		}
		pending = append(pending, PendingRevocation{OutboxID: id, Error: msg})
		log.Error("Clerk revocation failed — the database change stands; the outbox will retry",
			slog.String("adminUserId", adminUserID), slog.String("outboxId", id), slog.String("err", msg))
		aerr := inTxOn(ctx, db, func(tx pgx.Tx) error {
			return auditAs(ctx, tx, actorID, "security.clerk_revocation_pending", adminUserID, nil,
				map[string]any{"outboxId": id, "error": msg})
		})
		if aerr != nil {
			log.Error("security audit of a pending revocation failed", slog.String("err", aerr.Error()))
		}
	}
	return pending
}

// inTxOn runs fn in a transaction of db.
func inTxOn(ctx context.Context, db store.TxDB, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db, fn)
}

// auditAs is auditInTx with an optional actor (the CLI has none).
func auditAs(ctx context.Context, db store.DB, actorID *string, action, entityID string, changes, metadata any) error {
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
	_, err = db.Exec(ctx, `INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata", "createdAt")
		VALUES ($1, $2, 'AdminUser', $3, $4, $5, $6)`, actorID, action, entityID, c, m, now())
	return err
}
