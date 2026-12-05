package identity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Webhook is the admin realm's Clerk webhook processing (8F plan §1.4),
// ported from admin.clerk.webhook.service.ts. It runs inside the 8E inbox
// transaction (core/webhook), so a redelivery of a processed event is a
// no-op: a deliberate difference from Express, which has no inbox and relies
// on its conditional updates (every handler below keeps them).
//
// Like every admin-identity write, its audit rows are written in the same
// transaction as the change (Express: fire-and-forget).
//
// One declared fix-during-port (§9, §8 #20): the user.deleted audit row is
// written with adminUserId = the system user (NULL where unseeded) and
// entityId = the deactivated row's id. Express writes the Clerk user id into
// the AdminUser foreign key, so its row is never stored.
type Webhook struct{ W *Writes }

// systemUserID is SYSTEM_USER_ID (@repo/db constants): the actor of entries
// no admin made.
const systemUserID = "00000000-0000-0000-0000-000000000001"

// Process implements webhook.Processor.
func (h *Webhook) Process(ctx context.Context, tx pgx.Tx, typ string, u *clerkapi.User) (provision.Outcome, error) {
	switch typ {
	case "user.created":
		return h.userCreated(ctx, tx, u)
	case "user.deleted":
		return h.userDeleted(ctx, tx, u.ID)
	default:
		return "ignored: event type not handled", nil
	}
}

func (h *Webhook) userCreated(ctx context.Context, tx pgx.Tx, u *clerkapi.User) (provision.Outcome, error) {
	clerkUserID, email := u.ID, u.PrimaryEmail()
	if clerkUserID == "" || email == "" {
		// Express throws (400, Svix retries); retrying cannot add the field.
		return "", &provision.Permanent{Err: errors.New("user.created payload missing id or primary email")}
	}
	row, err := queryUsers(ctx, tx, `SELECT `+userColumns+` FROM "AdminUser" WHERE "email" = $1`, email)
	if err != nil {
		return "", err
	}
	refuse := func(action string, meta map[string]any) (provision.Outcome, error) {
		meta["trigger"], meta["event"], meta["clerkUserId"], meta["email"], meta["outcome"] =
			"clerk_webhook", "user.created", clerkUserID, email, "clerk_user_deleted"
		if err := securityAudit(ctx, tx, action, meta); err != nil {
			return "", err
		}
		h.deleteClerkUser(ctx, clerkUserID)
		return provision.Outcome("refused: " + action), nil
	}
	if len(row) == 0 {
		return refuse("security.unauthorized_admin_signup", map[string]any{})
	}
	a := row[0]
	if a.Status == statusActive {
		return "ignored: already active", nil
	}
	if a.Status != statusInvited {
		return refuse("security.ineligible_activation_attempt", map[string]any{"adminUserId": a.ID, "status": a.Status})
	}
	if a.InvitationExpiresAt != nil && time.Time(*a.InvitationExpiresAt).Before(time.Now()) {
		return refuse("security.expired_invitation_activation_attempt", map[string]any{"adminUserId": a.ID, "expiresAt": a.InvitationExpiresAt})
	}
	if !u.PrimaryEmailVerified() {
		return refuse("security.unverified_email_activation_attempt", map[string]any{"adminUserId": a.ID})
	}

	tag, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "externalAuthId" = $2, "status" = 'active', "isActive" = true, "updatedAt" = $3
		WHERE "id" = $1 AND "status" = 'invited' AND "externalAuthId" IS NULL`, a.ID, clerkUserID, now())
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "ignored: concurrent activation", nil
	}
	// The account's own sign-up activated it: it is its own actor.
	err = h.W.auditTx(ctx, tx, a.ID, "admin_user.activated", a.ID,
		map[string]any{
			"before": map[string]any{"status": "invited", "isActive": false, "externalAuthId": nil},
			"after":  map[string]any{"status": "active", "isActive": true, "externalAuthId": clerkUserID},
		},
		map[string]any{"trigger": "clerk_webhook", "event": "user.created"})
	if err != nil {
		return "", err
	}
	return "activated", nil
}

func (h *Webhook) userDeleted(ctx context.Context, tx pgx.Tx, clerkUserID string) (provision.Outcome, error) {
	if clerkUserID == "" {
		return "ignored: no Clerk user id", nil
	}
	rows, err := tx.Query(ctx, `UPDATE "AdminUser" SET "externalAuthId" = NULL, "status" = 'deactivated', "isActive" = false,
		"deactivatedAt" = $2, "deactivationReason" = 'clerk_user_deleted', "updatedAt" = $2
		WHERE "externalAuthId" = $1 AND "status" IN ('active', 'suspended') RETURNING "id"`, clerkUserID, now())
	if err != nil {
		return "", err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "ignored: no eligible row", nil
	}
	for _, id := range ids { // externalAuthId is unique: one row
		err := insertAudit(ctx, tx, "AdminUser", &id, map[string]any{
			"before": map[string]any{"clerkUserId": clerkUserID},
			"after":  map[string]any{"status": "deactivated", "clerkUserId": nil},
		}, map[string]any{"trigger": "clerk_webhook", "event": "user.deleted"}, "admin_user.deactivated")
		if err != nil {
			return "", err
		}
	}
	return "deactivated", nil
}

// deleteClerkUser is safeDeleteClerkUser: best-effort; a failure is logged
// (Express's "cron will clean up" has no job behind it, §8 #21).
func (h *Webhook) deleteClerkUser(ctx context.Context, clerkUserID string) {
	if err := h.W.Clerk.DeleteUser(ctx, clerkUserID); err != nil {
		logger.FromContext(ctx).Error("Failed to delete Clerk user", slog.String("clerkUserId", clerkUserID), slog.Any("err", err))
	}
}

// securityAudit is auditService.security: a SecurityEvent entry by the
// system user, no entity.
func securityAudit(ctx context.Context, db store.DB, action string, metadata map[string]any) error {
	return insertAudit(ctx, db, "SecurityEvent", nil, nil, metadata, action)
}

// insertAudit writes a system entry: adminUserId is the seeded system user,
// NULL where it is not seeded (as 8E's InsertSystemAuditLog), never an FK
// failure.
func insertAudit(ctx context.Context, db store.DB, entityType string, entityID *string, changes, metadata any, action string) error {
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
		VALUES ((SELECT "id" FROM "AdminUser" WHERE "id" = $1), $2, $3, $4, $5, $6, $7)`,
		systemUserID, action, entityType, entityID, c, m, now())
	return err
}
