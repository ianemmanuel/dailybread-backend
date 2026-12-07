package identity

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// SuperAdmins is the super-admin bootstrap (cmd/superadmin), ported from
// packages/database/src/commands/create-super-admin.ts (8F plan §1.5, §5).
// The command owns flags, prompts and printing; this owns the rows and the
// Clerk call, step by step in the script's order.
//
// Three declared fixes during the port (§9):
//   - #25 the email is trimmed and lower-cased, as the app's create does, so
//     the webhook (which looks it up normalised) can activate the account;
//   - #26 the invitation expires like the app's: 30 days, invitationExpiresAt
//     set, the address's other pending invitations revoked (clerkapi's
//     CreateInvitation, shared with W2);
//   - #27 a resend applies only to pending and invited accounts: a suspended
//     or deactivated one is refused (ResendAllowed), so its grants are never
//     revived outside reinstate/reactivate.
type SuperAdmins struct {
	DB        store.TxDB
	Clerk     *clerkapi.Client
	InviteURL string
	// Outbox delivers the emergency lock's Clerk side (emergency.go); nil
	// builds one over DB with the admin realm's handlers.
	Outbox *outbox.Outbox
}

// Bootstrap errors the command reports (each exits 1).
var (
	ErrNoSuperAdminRole = errors.New("super_admin role not found")
	ErrEmptyPool        = errors.New("super_admin role exists but has no permissions attached")
)

// ClerkFailure is a failed invitation; Reason is what the script prints
// (longMessage ?? message ?? the error).
type ClerkFailure struct{ Reason string }

func (e *ClerkFailure) Error() string { return "Clerk invitation failed: " + e.Reason }

// Candidate is an existing AdminUser for the email (findUnique include role).
type Candidate struct {
	ID, Email, Status     string
	FirstName, LastName   string
	MiddleName            *string
	RoleName, RoleDisplay *string
}

// NormalizeEmail is the app's create normalisation (§8 #25).
func NormalizeEmail(s string) string { return jsTrim(jsLower(s)) }

// ResendAllowed is fix #27: only an account that never activated may be
// re-invited by the command.
func ResendAllowed(status string) bool { return status == statusPending || status == statusInvited }

// PoolSize checks the role (step 1, 1b) and returns its pool size.
func (s *SuperAdmins) PoolSize(ctx context.Context) (int, error) {
	var id string
	var n int
	err := s.DB.QueryRow(ctx, `SELECT r."id", (SELECT count(*) FROM "AdminRolePermission" rp WHERE rp."roleId" = r."id")
		FROM "AdminRole" r WHERE r."name" = 'super_admin'`).Scan(&id, &n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoSuperAdminRole
	}
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, ErrEmptyPool
	}
	return n, nil
}

// Existing is step 2's lookup by email; nil when there is none.
func (s *SuperAdmins) Existing(ctx context.Context, email string) (*Candidate, error) {
	var c Candidate
	err := s.DB.QueryRow(ctx, `SELECT u."id", u."email", u."status"::text, u."firstName", u."middleName", u."lastName", r."name", r."displayName"
		FROM "AdminUser" u LEFT JOIN "AdminRole" r ON r."id" = u."roleId" WHERE u."email" = $1`, email).
		Scan(&c.ID, &c.Email, &c.Status, &c.FirstName, &c.MiddleName, &c.LastName, &c.RoleName, &c.RoleDisplay)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// DisplayName is formatDisplayName.
func (c *Candidate) DisplayName() string {
	return formatDisplayName(&c.FirstName, c.MiddleName, &c.LastName)
}

// Resend is resendExistingInvitation: a new invitation, then the status.
// The caller has checked ResendAllowed (#27).
func (s *SuperAdmins) Resend(ctx context.Context, c *Candidate) (string, error) {
	role, roleDisplay := "super_admin", "Super Admin"
	if c.RoleName != nil {
		role, roleDisplay = *c.RoleName, *c.RoleDisplay
	}
	inv, err := s.Clerk.CreateInvitation(ctx, clerkapi.InvitationParams{
		EmailAddress: c.Email, RedirectURL: s.InviteURL, ExpiresInDays: invitationExpiryDays,
		PublicMetadata: map[string]any{
			"adminUserId": c.ID, "role": role, "roleDisplayName": roleDisplay, "displayName": c.DisplayName(),
			"inviteMessage": "You've been invited to join the DailyBread ERP as " + roleDisplay + ".",
		},
	})
	if err != nil {
		return "", &ClerkFailure{Reason: clerkapi.Reason(err)}
	}
	t := now()
	_, err = s.DB.Exec(ctx, `UPDATE "AdminUser" SET "status" = 'invited', "invitationSentAt" = $2, "invitationSentById" = NULL,
		"invitationSentCount" = "invitationSentCount" + 1, "invitationExpiresAt" = $3, "updatedAt" = $2
		WHERE "id" = $1 AND "status" IN ('pending', 'invited')`, c.ID, t, expiry(t))
	return inv.ID, err
}

// Create is steps 4-5: the account, its GLOBAL scope, the whole pool
// self-granted and the bootstrap audit row in one transaction; then the
// invitation; on a Clerk failure the audit row and the account are deleted
// (the scope and grants cascade), as the script does.
func (s *SuperAdmins) Create(ctx context.Context, email, first string, middle *string, last string) (id string, granted int, invitationID string, err error) {
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		t := now()
		if err := tx.QueryRow(ctx, `INSERT INTO "AdminUser" ("email", "firstName", "middleName", "lastName", "roleId",
				"status", "isActive", "createdById", "createdAt", "updatedAt")
			SELECT $1, $2, $3, $4, r."id", 'pending', false, NULL, $5, $5 FROM "AdminRole" r WHERE r."name" = 'super_admin'
			RETURNING "id"`, email, first, middle, last, t).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO "AdminUserScope" ("adminUserId", "scopeType") VALUES ($1, 'GLOBAL')`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById", "grantedAt")
			SELECT $1, rp."permissionId", $1, $2 FROM "AdminRolePermission" rp JOIN "AdminRole" r ON r."id" = rp."roleId"
			WHERE r."name" = 'super_admin'`, id, t)
		if err != nil {
			return err
		}
		granted = int(tag.RowsAffected())
		meta, err := json.Marshal(map[string]any{"role": "super_admin", "scope": "GLOBAL", "via": "create-super-admin script", "createdEmail": email})
		if err != nil {
			return err
		}
		// adminUserId NULL: no admin performed it (the script's own reasoning).
		_, err = tx.Exec(ctx, `INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "metadata", "createdAt")
			VALUES (NULL, 'admin_user.bootstrap_created', 'AdminUser', $1, $2, $3)`, id, meta, t)
		return err
	})
	if err != nil {
		return "", 0, "", err
	}

	inv, err := s.Clerk.CreateInvitation(ctx, clerkapi.InvitationParams{
		EmailAddress: email, RedirectURL: s.InviteURL, ExpiresInDays: invitationExpiryDays,
		PublicMetadata: map[string]any{
			"adminUserId": id, "role": "super_admin", "roleDisplayName": "Super Admin",
			"displayName":   formatDisplayName(&first, middle, &last),
			"inviteMessage": "You've been invited to join the DailyBread ERP as Super Admin.",
		},
	})
	if err != nil {
		cf := &ClerkFailure{Reason: clerkapi.Reason(err)}
		if _, derr := s.DB.Exec(ctx, `DELETE FROM "AuditLog" WHERE "entityType" = 'AdminUser' AND "entityId" = $1`, id); derr != nil {
			return id, granted, "", errors.Join(cf, derr)
		}
		if _, derr := s.DB.Exec(ctx, `DELETE FROM "AdminUser" WHERE "id" = $1`, id); derr != nil {
			return id, granted, "", errors.Join(cf, derr)
		}
		return "", granted, "", cf
	}
	t := now()
	_, err = s.DB.Exec(ctx, `UPDATE "AdminUser" SET "status" = 'invited', "invitationSentCount" = 1, "invitationSentAt" = $2,
		"invitationExpiresAt" = $3, "updatedAt" = $2 WHERE "id" = $1`, id, t, expiry(t))
	return id, granted, inv.ID, err
}

func expiry(t time.Time) time.Time { return t.Add(invitationExpiryDays * 24 * time.Hour) }
