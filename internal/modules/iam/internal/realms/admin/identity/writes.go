package identity

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Writes serves the 8F-2 identity writes (8F plan §1.1). 8F-2a: provisioning
// and assignment — W1 create, W5 role, W6 scopes, W7 assignment, W8 profile,
// W13 availability. Each handler is its Express controller followed by its
// service function (admin.user.controller.ts, admin.user.service.ts), in the
// same order of checks, so the same request is refused with the same code
// and an accepted one writes the same rows. Merged unrouted: the gateway
// sends these paths to Express until the 8F-2 cutover.
type Writes struct {
	DB store.TxDB
	// Clerk is the admin realm's Backend API (invitations, bans, deletions:
	// the lifecycle writes, 8F-2c).
	Clerk *clerkapi.Client
	// InviteURL is CLERK_ADMIN_INVITE_REDIRECT_URL ("" = not configured).
	InviteURL string
	// Outbox delivers the Clerk side of suspend, deactivate and the
	// emergency lock (revocation.go). nil: enqueued only, the worker of a
	// running server delivers them (tests).
	Outbox *outbox.Outbox
	// audit replaces auditInTx in tests (nil = auditInTx).
	audit func(ctx context.Context, db store.DB, actorID, action, entityID string, changes, metadata any) error
}

// auditTx writes a write's audit row in the write's own transaction, so the
// change and its audit commit together or not at all: a failed audit insert
// fails the write (TestAuditFailureRollsBackTheWrite). Express writes these
// rows fire-and-forget after the change; the stored rows are the same.
func (h *Writes) auditTx(ctx context.Context, tx pgx.Tx, actorID, action, entityID string, changes, metadata any) error {
	if h.audit != nil {
		return h.audit(ctx, tx, actorID, action, entityID, changes, metadata)
	}
	return auditInTx(ctx, tx, actorID, action, entityID, changes, metadata)
}

func (h *Writes) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, h.DB, fn)
}

// actorID is the request's admin (the auth chain loaded and refused it already).
func actorID(r *http.Request) string {
	a, _ := core.ActorFrom(r.Context())
	if a == nil {
		return ""
	}
	return a.ID
}

const (
	nameMax       = 100
	employeeIDMax = 50
)

// formatDisplayName: [first, middle, last].filter(Boolean).join(" ").
func formatDisplayName(parts ...*string) string {
	var out []string
	for _, p := range parts {
		if p != nil && *p != "" {
			out = append(out, *p)
		}
	}
	return strings.Join(out, " ")
}

// optionalText is a Prisma String? input: undefined/null → NULL, a string, or
// a PrismaClientValidationError.
func optionalText(v any, present bool) (*string, error) {
	if !present || v == nil {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, errPrismaValidation
	}
	return &s, nil
}

// ---- W1: POST /users -----------------------------------------------------------

// Create provisions an admin: identity, role and scope, never permissions.
func (h *Writes) Create(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if !b.present {
		return errBodyUndefined // const { … } = req.body
	}
	first, hasFirst := b.get("firstName")
	middle, hasMiddle := b.get("middleName")
	last, hasLast := b.get("lastName")
	email, hasEmail := b.get("email")
	employee, hasEmployee := b.get("employeeId")
	roleID, hasRole := b.get("roleId")
	perms, hasPerms := b.get("permissionKeys")
	scopes, hasScopes := b.get("scopes")
	if !truthy(first, hasFirst) || !truthy(last, hasLast) || !truthy(email, hasEmail) || !truthy(roleID, hasRole) {
		return badRequest("MISSING_FIELDS", "firstName, lastName, email, and roleId are required")
	}
	keys, err := parsePermissionKeys(perms, hasPerms)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return httpx.NewError(http.StatusForbidden, "PERMISSIONS_NOT_GRANTABLE_AT_PROVISIONING",
			"Permissions are not granted when an administrator is created — assign them afterwards")
	}
	emailS, ok1 := email.(string)
	roleS, ok2 := roleID.(string)
	if !ok1 || !ok2 {
		return badRequest("MISSING_FIELDS", "email and roleId must be strings")
	}
	normalized := jsTrim(jsLower(emailS))
	me := actorID(r)

	var created *userRow
	err = h.inTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		actorScope, err := assertCanProvision(actor, admin.PermAdminUsersAccountsCreate)
		if err != nil {
			return err
		}
		role, err := roleByID(ctx, tx, roleS)
		if err != nil {
			return err
		}
		if role == nil {
			return errRoleNotFound
		}
		scope, err := resolveRequestedScope(ctx, tx, actorScope, scopes, hasScopes)
		if err != nil {
			return err
		}
		if err := assertAssignableRoleAndScope(role.Name, scope); err != nil {
			return err
		}
		if err := assertProvisioningScope(actorScope, scope); err != nil {
			return err
		}
		if taken, err := exists(ctx, tx, `SELECT 1 FROM "AdminUser" WHERE "email" = $1`, normalized); err != nil || taken {
			if err != nil {
				return err
			}
			return httpx.NewError(http.StatusConflict, "DUPLICATE_EMAIL", "An admin user with this email already exists")
		}
		if truthy(employee, hasEmployee) {
			id, ok := employee.(string)
			if !ok {
				return errPrismaValidation // findFirst({ where: { employeeId: <not a string> } })
			}
			if taken, err := exists(ctx, tx, `SELECT 1 FROM "AdminUser" WHERE "employeeId" = $1 LIMIT 1`, id); err != nil || taken {
				if err != nil {
					return err
				}
				return httpx.NewError(http.StatusConflict, "DUPLICATE_EMPLOYEE_ID", "An admin user with this employee ID already exists")
			}
		}
		if err := lockVersions(ctx, tx, actorRow.u); err != nil {
			return err
		}
		// adminUser.create: Prisma validates every value before it writes.
		firstS, okF := first.(string)
		lastS, okL := last.(string)
		middleS, errM := optionalText(middle, hasMiddle)
		employeeS, errE := optionalText(employee, hasEmployee)
		if !okF || !okL || errM != nil || errE != nil {
			return errPrismaValidation
		}
		t := now()
		us, err := queryUsers(ctx, tx, `INSERT INTO "AdminUser" ("firstName", "middleName", "lastName", "email", "employeeId", "roleId",
			"status", "isActive", "createdById", "createdAt", "updatedAt")
			VALUES ($1, $2, $3, $4, $5, $6, 'pending', false, $7, $8, $8) RETURNING `+userColumns,
			firstS, middleS, lastS, normalized, employeeS, role.ID, me, t)
		if err != nil {
			return err
		}
		created = us[0]
		if err := insertScope(ctx, tx, created.ID, scope); err != nil {
			return err
		}
		return h.auditTx(ctx, tx, me, "admin_user.created", created.ID, map[string]any{
			"after": map[string]any{
				"email":       normalized,
				"displayName": formatDisplayName(&firstS, middleS, &lastS),
				"roleId":      role.ID,
				"roleName":    role.Name,
				"status":      statusPending,
				"scope":       scopeForAudit(&scope),
				"permissions": []string{},
			},
		}, nil)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusCreated, "Admin user created", created)
}

// ---- W5: PATCH /users/{id}/role ----------------------------------------------------

// UpdateRole changes the role; every grant is cleared. The new role must be
// valid at the target's CURRENT scope.
func (h *Writes) UpdateRole(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := b.refuseFields("permissionKeys", "scopes"); err != nil {
		return err
	}
	roleID, hasRole := b.get("roleId")
	roleS, isString := roleID.(string)
	if !truthy(roleID, hasRole) || !isString {
		return badRequest("MISSING_FIELDS", "roleId is required")
	}
	me, targetID := actorID(r), r.PathValue("id")

	var cleared int
	err = h.inTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		if _, err := assertCanProvision(actor, admin.PermAdminUsersRolesAssign); err != nil {
			return err
		}
		target, err := loadSubject(ctx, tx, targetID)
		if err != nil {
			return err
		}
		if target == nil {
			return errUserNotFound
		}
		subj := target.target()
		if err := assertCanManageTarget(actor, subj); err != nil {
			return err
		}
		if target.u.Status == statusDeactivated { // as assignment and profile (§8 #8, recon 05 PR A)
			return errDeactivatedEdit
		}
		newRole, err := roleByID(ctx, tx, roleS)
		if err != nil {
			return err
		}
		if newRole == nil {
			return errRoleNotFound
		}
		if target.u.RoleID != nil && *target.u.RoleID == newRole.ID {
			return badRequest("NO_CHANGE", "The administrator already has this role")
		}
		if subj.Scope == nil {
			return badRequest("TARGET_SCOPE_INVALID", "This administrator has no valid scope — fix their scope before changing the role")
		}
		if err := assertAssignableRoleAndScope(newRole.Name, *subj.Scope); err != nil {
			if errCode(err) != "INVALID_SCOPE_FOR_ROLE" {
				return err
			}
			return badRequest("SCOPE_ROLE_MISMATCH", fmt.Sprintf(
				"This user's current scope is not compatible with the '%s' role. Update their scope first, then change the role.", newRole.DisplayName))
		}
		if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "roleId" = $2, "updatedAt" = $3 WHERE "id" = $1`, targetID, newRole.ID, now()); err != nil {
			return err
		}
		if err := clearGrants(ctx, tx, targetID); err != nil {
			return err
		}
		if err := reopenSetup(ctx, tx, targetID); err != nil {
			return err
		}
		before := target.grantKeys()
		cleared = len(before)
		return h.auditTx(ctx, tx, me, "admin_user.role_updated", targetID, map[string]any{
			"before": map[string]any{"roleId": target.u.RoleID, "roleName": target.roleNameOrNil(), "permissions": before},
			"after":  map[string]any{"roleId": newRole.ID, "roleName": newRole.Name, "permissions": []string{}},
		}, map[string]any{"note": "All permission grants cleared. Re-grant from new role pool."})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Role updated", clearedResult{
		Success: true, PermissionsCleaned: cleared,
		Note: "All permission grants were cleared. Permissions for the new role are assigned separately.",
	})
}

type clearedResult struct {
	Success            bool   `json:"success"`
	PermissionsCleaned int    `json:"permissionsCleaned"`
	Note               string `json:"note"`
}

// ---- W6: PATCH /users/{id}/scopes --------------------------------------------------

// UpdateScopes replaces the scope; every grant is cleared.
func (h *Writes) UpdateScopes(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := b.refuseFields("permissionKeys", "roleId"); err != nil {
		return err
	}
	scopes, hasScopes := b.get("scopes")
	if arr, ok := scopes.([]any); !ok || len(arr) == 0 {
		return badRequest("MISSING_FIELDS", "scopes array is required")
	}
	me, targetID := actorID(r), r.PathValue("id")

	var cleared int
	err = h.inTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		actorScope, err := assertCanProvision(actor, admin.PermAdminUsersRolesAssign)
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
		subj := target.target()
		if err := assertCanManageTarget(actor, subj); err != nil {
			return err
		}
		if target.u.Status == statusDeactivated {
			return errDeactivatedEdit
		}
		// A scope is only valid for a role (ROLE_SCOPE_RULES); a role-less
		// account gets both at once through assignment (§8 #9, recon 05 PR A;
		// Express accepted any scope here).
		if target.g.role(target.u) == nil {
			return errScopeWithoutRole
		}
		scope, err := resolveRequestedScope(ctx, tx, actorScope, scopes, hasScopes)
		if err != nil {
			return err
		}
		if err := assertProvisioningScope(actorScope, scope); err != nil {
			return err
		}
		if err := assertAssignableRoleAndScope(target.roleName(), scope); err != nil {
			return err
		}
		if subj.Scope != nil && sameScope(*subj.Scope, scope) {
			return badRequest("NO_CHANGE", "The administrator already has this scope")
		}
		if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
			return err
		}
		if err := replaceScope(ctx, tx, targetID, scope); err != nil {
			return err
		}
		if err := clearGrants(ctx, tx, targetID); err != nil {
			return err
		}
		if err := reopenSetup(ctx, tx, targetID); err != nil {
			return err
		}
		before := target.grantKeys()
		cleared = len(before)
		return h.auditTx(ctx, tx, me, "admin_user.scopes_updated", targetID, map[string]any{
			"before": map[string]any{"scopes": target.rawScopes(), "permissions": before},
			"after":  map[string]any{"scopes": []*scopeAudit{scopeForAudit(&scope)}, "permissions": []string{}},
		}, map[string]any{"roleName": target.roleNameOrNil(), "note": "Scope changed — all permission grants cleared. Re-grant for the new scope."})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Scopes updated", clearedResult{
		Success: true, PermissionsCleaned: cleared,
		Note: "All permission grants were cleared. Permissions for the new scope are assigned separately.",
	})
}

// ---- W8: PATCH /users/{id}/profile -------------------------------------------------

type profileField struct {
	key, label string
	max        int
	required   bool
}

var profileFields = []profileField{
	{"firstName", "First name", nameMax, true},
	{"middleName", "Middle name", nameMax, false},
	{"lastName", "Last name", nameMax, true},
	{"employeeId", "Employee ID", employeeIDMax, false},
}

// textField: undefined = untouched; a required field may not be blank; an
// optional one blank = cleared (nil).
func textField(raw any, present bool, f profileField) (value *string, set bool, err error) {
	if !present {
		return nil, false, nil
	}
	s, isString := raw.(string)
	if raw != nil && !isString {
		return nil, false, badRequest("INVALID_FIELD", f.label+" must be text")
	}
	v := jsTrim(s)
	if v == "" {
		if f.required {
			return nil, false, badRequest("INVALID_FIELD", f.label+" is required")
		}
		return nil, true, nil
	}
	if jsLength(v) > f.max {
		return nil, false, badRequest("INVALID_FIELD", fmt.Sprintf("%s must be at most %d characters", f.label, f.max))
	}
	return &v, true, nil
}

func (u *userRow) profileValue(key string) *string {
	switch key {
	case "firstName":
		return &u.FirstName
	case "middleName":
		return u.MiddleName
	case "lastName":
		return &u.LastName
	}
	return u.EmployeeID
}

type profileResult struct {
	Success bool     `json:"success"`
	Updated []string `json:"updated"`
}

// UpdateProfile edits names and the employee ID; the email is never editable.
func (h *Writes) UpdateProfile(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if _, ok := b.get("email"); ok {
		return badRequest("EMAIL_NOT_EDITABLE", "An email address cannot be changed. Deactivate this account and create a new one with the correct address.")
	}
	if err := b.refuseFields("roleId", "scopes", "permissionKeys", "status"); err != nil {
		return err
	}
	type change struct {
		key   string
		value *string
	}
	var requested []change
	for _, f := range profileFields {
		raw, present := b.get(f.key)
		v, set, err := textField(raw, present, f)
		if err != nil {
			return err
		}
		if set {
			requested = append(requested, change{f.key, v})
		}
	}
	expected, hasExpected := b.get("expectedUpdatedAt")
	me, targetID := actorID(r), r.PathValue("id")

	var changed []string
	err = h.inTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		if _, err := assertCanProvision(actor, admin.PermAdminUsersProfilesUpdate); err != nil {
			return err
		}
		target, err := loadSubject(ctx, tx, targetID)
		if err != nil {
			return err
		}
		if target == nil {
			return errUserNotFound
		}
		if err := assertCanManageTarget(actor, target.target()); err != nil {
			return err
		}
		if target.u.Status == statusDeactivated {
			return errDeactivatedEdit
		}
		if err := assertVersion(target.u, expected, hasExpected); err != nil {
			return err
		}
		before, after := orderedMap{}, orderedMap{}
		for _, c := range requested {
			if old := target.u.profileValue(c.key); !sameID(old, c.value) {
				changed = append(changed, c.key)
				before.set(c.key, old)
				after.set(c.key, c.value)
			}
		}
		if len(changed) == 0 {
			return badRequest("NO_CHANGE", "Nothing has changed")
		}
		if v, ok := after.get("employeeId"); ok && v != nil && *v != "" {
			taken, err := exists(ctx, tx, `SELECT 1 FROM "AdminUser" WHERE "employeeId" = $1 AND "id" <> $2 LIMIT 1`, *v, targetID)
			if err != nil {
				return err
			}
			if taken {
				return httpx.NewError(http.StatusConflict, "DUPLICATE_EMPLOYEE_ID", "Another administrator already has this employee ID")
			}
		}
		if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
			return err
		}
		sets, args := []string{}, []any{targetID}
		for _, k := range after.keys {
			args = append(args, after.vals[k])
			sets = append(sets, fmt.Sprintf(`%q = $%d`, k, len(args)))
		}
		args = append(args, now())
		sets = append(sets, fmt.Sprintf(`"updatedAt" = $%d`, len(args)))
		if _, err := tx.Exec(ctx, `UPDATE "AdminUser" SET `+strings.Join(sets, ", ")+` WHERE "id" = $1`, args...); err != nil {
			return err
		}
		return h.auditTx(ctx, tx, me, "admin_user.profile_updated", targetID,
			map[string]any{"before": before.json(), "after": after.json()}, nil)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Profile updated", profileResult{Success: true, Updated: changed})
}

// orderedMap keeps Object.fromEntries order for a changes object.
type orderedMap struct {
	keys []string
	vals map[string]*string
}

func (m *orderedMap) set(k string, v *string) {
	if m.vals == nil {
		m.vals = map[string]*string{}
	}
	m.keys = append(m.keys, k)
	m.vals[k] = v
}

func (m orderedMap) get(k string) (*string, bool) {
	v, ok := m.vals[k]
	return v, ok
}

func (m orderedMap) json() map[string]*string { return m.vals }

// ---- W7: PUT /users/{id}/assignment ------------------------------------------------

type assignmentResult struct {
	Success            bool `json:"success"`
	PermissionsCleared int  `json:"permissionsCleared"`
	RoleChanged        bool `json:"roleChanged"`
	ScopeChanged       bool `json:"scopeChanged"`
}

// UpdateAssignment changes role and scope as ONE validated pair: grants are
// cleared once, the setup reopens, one audit row records both.
func (h *Writes) UpdateAssignment(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := b.refuseFields("permissionKeys", "email", "firstName", "lastName", "middleName", "employeeId"); err != nil {
		return err
	}
	roleID, hasRole := b.get("roleId")
	scopes, hasScopes := b.get("scopes")
	expected, hasExpected := b.get("expectedUpdatedAt")
	roleS, isString := roleID.(string)
	if !truthy(roleID, hasRole) || !isString {
		return badRequest("MISSING_FIELDS", "roleId is required")
	}
	me, targetID := actorID(r), r.PathValue("id")

	var res assignmentResult
	err = h.inTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		actor, actorRow, err := loadActorRow(ctx, tx, me)
		if err != nil {
			return err
		}
		actorScope, err := assertCanProvision(actor, admin.PermAdminUsersRolesAssign)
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
		subj := target.target()
		if err := assertCanManageTarget(actor, subj); err != nil {
			return err
		}
		if target.u.Status == statusDeactivated {
			return errDeactivatedEdit
		}
		if err := assertVersion(target.u, expected, hasExpected); err != nil {
			return err
		}
		role, err := roleByID(ctx, tx, roleS)
		if err != nil {
			return err
		}
		if role == nil {
			return errRoleNotFound
		}
		scope, err := resolveRequestedScope(ctx, tx, actorScope, scopes, hasScopes)
		if err != nil {
			return err
		}
		if err := assertProvisioningScope(actorScope, scope); err != nil {
			return err
		}
		if err := assertAssignableRoleAndScope(role.Name, scope); err != nil {
			return err
		}
		roleChanged := target.u.RoleID == nil || *target.u.RoleID != role.ID
		scopeChanged := subj.Scope == nil || !sameScope(*subj.Scope, scope)
		if !roleChanged && !scopeChanged {
			return badRequest("NO_CHANGE", "The role and scope are unchanged")
		}
		if err := lockVersions(ctx, tx, actorRow.u, target.u); err != nil {
			return err
		}
		if roleChanged {
			if _, err := tx.Exec(ctx, `UPDATE "AdminUser" SET "roleId" = $2, "updatedAt" = $3 WHERE "id" = $1`, targetID, role.ID, now()); err != nil {
				return err
			}
		}
		if scopeChanged {
			if err := replaceScope(ctx, tx, targetID, scope); err != nil {
				return err
			}
		}
		if err := clearGrants(ctx, tx, targetID); err != nil {
			return err
		}
		if err := reopenSetup(ctx, tx, targetID); err != nil {
			return err
		}
		cleared := target.grantKeys()
		res = assignmentResult{Success: true, PermissionsCleared: len(cleared), RoleChanged: roleChanged, ScopeChanged: scopeChanged}
		return h.auditTx(ctx, tx, me, "admin_user.assignment_updated", targetID, map[string]any{
			"before": map[string]any{"roleId": target.u.RoleID, "roleName": target.roleNameOrNil(), "scope": scopeForAudit(subj.Scope), "permissions": cleared},
			"after":  map[string]any{"roleId": role.ID, "roleName": role.Name, "scope": scopeForAudit(&scope), "permissions": []string{}},
		}, map[string]any{"roleChanged": roleChanged, "scopeChanged": scopeChanged, "note": "All permission grants cleared. Re-grant for the new role and scope."})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Role and scope updated", res)
}

// ---- W13: PATCH /users/{id}/availability -------------------------------------------

// availabilityInput is parseAvailabilityInput's result. A date is nil when
// the field was falsy (undefined in Express); valid is false for an Invalid Date.
type availabilityInput struct {
	availability   string
	from, until    *jsDate
	reason         any
	reasonProvided bool
}

type jsDate struct {
	t     time.Time
	valid bool
}

func parseAvailabilityInput(b jsBody) (availabilityInput, error) {
	if !b.present {
		return availabilityInput{}, errBodyUndefined // const { … } = body as {…}
	}
	av, _ := b.get("availability")
	s, _ := av.(string)
	if s != "AVAILABLE" && s != "UNAVAILABLE" {
		return availabilityInput{}, badRequest("INVALID_AVAILABILITY", "availability must be 'AVAILABLE' or 'UNAVAILABLE'")
	}
	date := func(key string) *jsDate {
		v, ok := b.get(key)
		if !truthy(v, ok) {
			return nil
		}
		t, valid := jsNewDate(v)
		return &jsDate{t: t.Truncate(time.Millisecond), valid: valid}
	}
	reason, hasReason := b.get("unavailableReason")
	return availabilityInput{availability: s, from: date("unavailableFrom"), until: date("unavailableUntil"),
		reason: reason, reasonProvided: hasReason}, nil
}

// SetAvailability is the identity-managed "mark unavailable" (W13), which
// follows the full target rule. Express runs it outside a transaction and
// writes its audit fire-and-forget after the update (8F plan §8 #2); Go
// writes the update and its audit in one transaction.
func (h *Writes) SetAvailability(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	in, err := parseAvailabilityInput(b)
	if err != nil {
		return err
	}
	ctx, me, targetID := r.Context(), actorID(r), r.PathValue("id")
	actor, _, err := loadActorRow(ctx, h.DB, me)
	if err != nil {
		return err
	}
	if err := assertActorHolds(actor, admin.PermAdminUsersAccountsManageAvailability); err != nil {
		return err
	}
	target, err := loadSubject(ctx, h.DB, targetID)
	if err != nil {
		return err
	}
	if target == nil {
		return errUserNotFound
	}
	if err := assertCanManageTarget(actor, target.target()); err != nil {
		return err
	}
	if err := assertAvailabilityStatus(target.u); err != nil {
		return err
	}
	updated, err := h.applyAvailabilityChange(ctx, target.u, in, me, false)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Availability updated", updated)
}

// assertAvailabilityStatus: only an activated, not deactivated account has
// an availability (W13; the reviewer routes too since recon 05 PR A, §8 #2).
func assertAvailabilityStatus(u *userRow) error {
	if s := u.Status; s == statusPending || s == statusInvited || s == statusDeactivated {
		return badRequest("INVALID_STATUS", "Cannot change availability for a user with status: "+s)
	}
	return nil
}

// applyAvailabilityChange is shared with the reviewer routes (A1/A2, 8F-2d):
// AVAILABLE clears the unavailable* fields; UNAVAILABLE without a from date
// defaults it to now.
//
// The update and its audit row are one transaction (Express: the update,
// then a fire-and-forget audit).
func (h *Writes) applyAvailabilityChange(ctx context.Context, target *userRow, in availabilityInput, me string, isSelf bool) (*userRow, error) {
	var from, until *time.Time
	var reason *string
	if in.availability == "UNAVAILABLE" {
		t := now()
		from = &t
		for _, d := range []struct {
			in  *jsDate
			out **time.Time
		}{{in.from, &from}, {in.until, &until}} {
			if d.in == nil {
				continue
			}
			if !d.in.valid {
				return nil, errPrismaValidation // an Invalid Date
			}
			v := d.in.t
			*d.out = &v
		}
		// A window may not end before it starts (§8 #30, recon 05 PR A;
		// Express stored it).
		if until != nil && until.Before(*from) {
			return nil, errAvailabilityWindow
		}
		var err error
		if reason, err = optionalText(in.reason, in.reasonProvided); err != nil {
			return nil, err
		}
	}
	var updated *userRow
	err := h.inTx(ctx, func(tx pgx.Tx) error {
		us, err := queryUsers(ctx, tx, `UPDATE "AdminUser" SET "reviewAvailability" = $2::text::"AdminReviewAvailability",
			"unavailableFrom" = $3, "unavailableUntil" = $4, "unavailableReason" = $5, "updatedAt" = $6
			WHERE "id" = $1 RETURNING `+userColumns, target.ID, in.availability, from, until, reason, now())
		if err != nil {
			return err
		}
		if len(us) == 0 {
			return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Record not found.") // P2025
		}
		updated = us[0]
		var reasonMeta any
		if in.reasonProvided {
			reasonMeta = in.reason
		}
		return h.auditTx(ctx, tx, me, "admin_user.availability_changed", target.ID, map[string]any{
			"before": map[string]any{"reviewAvailability": target.ReviewAvailability},
			"after":  map[string]any{"reviewAvailability": in.availability},
		}, map[string]any{"isSelfChange": isSelf, "changedByAdminId": me, "targetAdminId": target.ID, "unavailableReason": reasonMeta})
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// exists runs a query and reports whether it returned a row.
func exists(ctx context.Context, db store.DB, sql string, args ...any) (bool, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := rows.Next()
	return found, rows.Err()
}
