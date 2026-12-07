package identity

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// W3 PUT /users/{id}/permissions (ordinary delegation) and W4 PUT
// /users/{id}/permissions/recovery (8F plan §1.2): one write path, two
// authorities. The route decides the mode, never the body
// (admin.user.controller.ts permissionsHandler → updateAdminUserPermissions).
// The request REPLACES the target's grants.

var (
	errExpectedGrants   = badRequest("INVALID_EXPECTED_GRANTS", "expectedGrants must be an array of permission keys")
	errDeactivatedGrant = badRequest("INVALID_STATUS", "Cannot grant permissions to a deactivated administrator")
	errSuspendedGrant   = badRequest("INVALID_STATUS", "Cannot change the permissions of a suspended administrator — reinstate them first")
	errSetupCompleted   = httpx.NewError(http.StatusConflict, "PERMISSION_SETUP_COMPLETED",
		"Someone else has already set up this administrator's permissions — reload to see them")
	errPermissionsChanged = httpx.NewError(http.StatusConflict, "PERMISSIONS_CHANGED",
		"This administrator's permissions changed after you opened them — reload and try again")
)

// UpdatePermissions is W3 (ModeDelegation) or W4 (ModeRecovery).
func (h *Writes) UpdatePermissions(mode Mode) httpx.HandlerFunc {
	message := "Permissions updated"
	if mode == ModeRecovery {
		message = "Permissions recovered"
	}
	return func(w http.ResponseWriter, r *http.Request) error {
		b, err := readBody(r)
		if err != nil {
			return err
		}
		// Controller: refuseFields runs on the raw body (nothing to refuse
		// when there is none); then `req.body ?? {}`.
		if err := b.refuseFields("roleId", "scopes", "mode"); err != nil {
			return err
		}
		rawKeys, hasKeys := b.get("permissionKeys")
		if _, isArray := rawKeys.([]any); !hasKeys || !isArray {
			return errPermissionKeys // the service's Array.isArray check, before parsing
		}
		keys, err := parsePermissionKeys(rawKeys, hasKeys)
		if err != nil {
			return err
		}
		rawExpected, hasExpected := b.get("expectedGrants")
		var expected []string // nil = not sent (undefined); JSON null is sent, and refused
		if hasExpected {
			if expected, err = parseExpectedGrants(rawExpected); err != nil {
				return err
			}
		}
		me, targetID := actorID(r), r.PathValue("id")

		var after []string
		err = h.inTx(r.Context(), func(tx pgx.Tx) error {
			ctx := r.Context()
			actor, actorRow, err := loadActorRow(ctx, tx, me)
			if err != nil {
				return err
			}
			target, err := loadSubject(ctx, tx, targetID)
			if err != nil {
				return err
			}
			if target == nil {
				return errUserNotFound
			}
			current := target.grantKeys()
			added, removed, err := assertCanAssignPermissions(actor, target.target(), target.g.poolOf(target.u),
				asKeys(keys), asKeys(current), mode)
			if err != nil {
				return err
			}
			// After the policy check, so the code depends on the order (§8 #7).
			// A suspended account's grants are frozen until it is reinstated
			// (§8 #7, recon 05 PR A; Express accepted the edit).
			switch target.u.Status {
			case statusDeactivated:
				return errDeactivatedGrant
			case statusSuspended:
				return errSuspendedGrant
			}
			if expected != nil {
				if err := assertGrantsUnchanged(ctx, tx, targetID, expected, current); err != nil {
					return err
				}
			}
			perms, err := permissionsByKey(ctx, tx, keys)
			if err != nil {
				return err
			}
			usable := map[string]bool{}
			for _, p := range perms {
				if p.active {
					usable[p.key] = true
				}
			}
			var unknown []string
			for _, k := range keys {
				if !usable[k] {
					unknown = append(unknown, k)
				}
			}
			if len(unknown) > 0 {
				return badRequest("UNKNOWN_PERMISSION", "Unknown or inactive permissions: "+strings.Join(unknown, ", "))
			}

			if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
				return err
			}
			if err := clearGrants(ctx, tx, targetID); err != nil {
				return err
			}
			if err := insertGrants(ctx, tx, targetID, me, perms); err != nil {
				return err
			}
			if after, err = grantKeysAfter(ctx, tx, targetID, perms); err != nil {
				return err
			}
			if len(after) > 0 {
				if err := completeSetup(ctx, tx, targetID, me); err != nil {
					return err
				}
			}
			return h.auditTx(ctx, tx, me, "admin_user.permissions_updated", targetID,
				map[string]any{"before": map[string]any{"permissions": current}, "after": map[string]any{"permissions": after}},
				map[string]any{"added": keyStrings(added), "removed": keyStrings(removed), "mode": string(mode)})
		})
		if err != nil {
			return err
		}
		return httpx.Success(w, http.StatusOK, message, map[string]int{"updated": len(after)})
	}
}

// parseExpectedGrants: the editor's baseline (an array of at most 500 strings).
func parseExpectedGrants(raw any) ([]string, error) {
	arr, ok := raw.([]any)
	if !ok || len(arr) > maxPermissionKeysLen {
		return nil, errExpectedGrants
	}
	out := make([]string, 0, len(arr))
	for _, k := range arr {
		s, ok := k.(string)
		if !ok {
			return nil, errExpectedGrants
		}
		out = append(out, s)
	}
	return out, nil
}

// assertGrantsUnchanged is Express's comparison exactly: the baseline's
// LENGTH against the current set's size, and every baseline key held — so a
// baseline with a duplicate can match a set with one more key, as there.
func assertGrantsUnchanged(ctx context.Context, db store.DB, adminUserID string, expected, current []string) error {
	cur := map[string]bool{}
	for _, k := range current {
		cur[k] = true
	}
	same := len(expected) == len(cur)
	for _, k := range expected {
		if !cur[k] {
			same = false
		}
	}
	if same {
		return nil
	}
	var status string
	err := db.QueryRow(ctx, `SELECT "status"::text FROM "AdminPermissionSetup" WHERE "adminUserId" = $1`, adminUserID).Scan(&status)
	if err != nil && !isNoRows(err) {
		return err
	}
	if status == "COMPLETED" && len(expected) == 0 {
		return errSetupCompleted
	}
	return errPermissionsChanged
}

type permDef struct {
	id, key string
	active  bool
}

// permissionsByKey is `adminPermission.findMany({ where: { key: { in } } })`:
// no ORDER BY, like Prisma's, so the grants are inserted in the same order.
func permissionsByKey(ctx context.Context, db store.DB, keys []string) ([]permDef, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `SELECT "id", "key", "isActive" FROM "AdminPermission" WHERE "key" = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []permDef
	for rows.Next() {
		var p permDef
		if err := rows.Scan(&p.id, &p.key, &p.active); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// insertGrants is createMany: one INSERT, rows in perms order.
func insertGrants(ctx context.Context, db store.DB, adminUserID, grantedByID string, perms []permDef) error {
	if len(perms) == 0 {
		return nil
	}
	ids := make([]string, len(perms))
	for i, p := range perms {
		ids[i] = p.id
	}
	_, err := db.Exec(ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById", "grantedAt")
		SELECT $1, p, $2, $3 FROM unnest($4::text[]) WITH ORDINALITY AS t(p, n) ORDER BY n`, adminUserID, grantedByID, now(), ids)
	return err
}

// grantKeysAfter re-reads the target's grants as Express does (findMany by
// adminUserId, no ORDER BY), mapping each to its key.
func grantKeysAfter(ctx context.Context, db store.DB, adminUserID string, perms []permDef) ([]string, error) {
	keyOf := map[string]string{}
	for _, p := range perms {
		keyOf[p.id] = p.key
	}
	rows, err := db.Query(ctx, `SELECT "permissionId" FROM "AdminUserPermission" WHERE "adminUserId" = $1`, adminUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, keyOf[id])
	}
	return out, rows.Err()
}

func asKeys(ks []string) []admin.PermissionKey {
	out := make([]admin.PermissionKey, len(ks))
	for i, k := range ks {
		out[i] = admin.PermissionKey(k)
	}
	return out
}

// keyStrings keeps an empty list a JSON [] (never null), as in Express.
func keyStrings(ks []admin.PermissionKey) []string {
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = string(k)
	}
	return out
}
