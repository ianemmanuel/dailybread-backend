package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The building blocks every 8F-2 write shares, each a port of its
// admin.user.service.ts / admin.permissionSetup.lifecycle.ts counterpart.
// Every write re-reads the actor inside its own transaction (loadActorRow):
// nothing on the request is authority.

var (
	errActorNotActive     = httpx.NewError(http.StatusForbidden, "ACTOR_NOT_ACTIVE", "Your administrator account is not active")
	errRoleNotFound       = httpx.NewError(http.StatusNotFound, "ROLE_NOT_FOUND", "Role not found")
	errConcurrentChange   = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION", "An administrator involved in this change was changed by someone else just now — reload and try again")
	errAccountChanged     = httpx.NewError(http.StatusConflict, "ACCOUNT_CHANGED", "This account was changed by someone else after you opened it — reload to see the latest")
	errExpectedVersion    = httpx.NewError(http.StatusBadRequest, "INVALID_EXPECTED_VERSION", "expectedUpdatedAt must be an ISO timestamp")
	errDeactivatedEdit    = httpx.NewError(http.StatusBadRequest, "INVALID_STATUS", "A deactivated account cannot be edited — reactivate it first")
	errScopeWithoutRole   = httpx.NewError(http.StatusBadRequest, "NO_ROLE", "User has no role assigned — set the role and scope together through the assignment")
	errAvailabilityWindow = httpx.NewError(http.StatusBadRequest, "INVALID_DATE_RANGE", "unavailableUntil cannot be before unavailableFrom")
	errPrismaValidation   = httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "Invalid data provided.") // PrismaClientValidationError
	errPermissionKeys     = httpx.NewError(http.StatusBadRequest, "INVALID_PERMISSION_KEYS", "permissionKeys must be an array of permission keys")
	errDuplicateKeys      = httpx.NewError(http.StatusBadRequest, "DUPLICATE_PERMISSION_KEYS", "permissionKeys contains duplicates")
	permissionKeyShape    = regexp.MustCompile(`^[a-z_]+:[a-z_]+:[a-z_]+$`)
	maxPermissionKeysLen  = 500
)

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// errCode is an httpx.Error's code ("" for any other error).
func errCode(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// now is a write's timestamp at JavaScript's precision (new Date()).
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// subject is SUBJECT_INCLUDE: an AdminUser with its role pool, grants and scope rows.
type subject struct {
	u *userRow
	g *graph
}

// loadSubject is findUnique({ where: { id }, include: SUBJECT_INCLUDE }); nil when absent.
func loadSubject(ctx context.Context, db store.DB, id string) (*subject, error) {
	u, err := userByID(ctx, db, id)
	if err != nil || u == nil {
		return nil, err
	}
	g, err := load(ctx, db, []*userRow{u}, include{pools: true, grants: true})
	if err != nil {
		return nil, err
	}
	return &subject{u: u, g: g}, nil
}

func (s *subject) roleName() string {
	if r := s.g.role(s.u); r != nil {
		return r.Name
	}
	return ""
}

func (s *subject) roleNameOrNil() *string {
	if r := s.g.role(s.u); r != nil {
		return &r.Name
	}
	return nil
}

// target is targetOf: the raw scope (not checked against the role), EFFECTIVE keys.
func (s *subject) target() Target { return s.g.targetOf(s.u) }

// grantKeys is target.permissions.map(g => g.permission.key), in load order.
func (s *subject) grantKeys() []string {
	keys := []string{}
	for _, gr := range s.g.grants[s.u.ID] {
		if gr.perm != nil {
			keys = append(keys, gr.perm.Key)
		}
	}
	return keys
}

// loadActorRow re-reads the acting admin in the write's transaction. Its
// scope IS validated against its role (an invalid assignment authorises
// nothing).
func loadActorRow(ctx context.Context, db store.DB, actorID string) (Actor, *subject, error) {
	s, err := loadSubject(ctx, db, actorID)
	if err != nil {
		return Actor{}, nil, err
	}
	if s == nil || s.u.Status != statusActive {
		return Actor{}, nil, errActorNotActive
	}
	r := s.g.role(s.u)
	rows := s.g.scopeRows(s.u)
	scope, invalid := admin.ResolveScope(s.roleName(), r != nil, rows)
	rec := admin.Record{ID: s.u.ID, Status: s.u.Status, RoleName: s.roleName(), HasRole: r != nil,
		RolePool: s.g.poolRows(s.u), Scopes: rows}
	for _, gr := range s.g.grants[s.u.ID] {
		if gr.perm != nil {
			rec.Grants = append(rec.Grants, admin.PermissionRow{Key: admin.PermissionKey(gr.perm.Key), IsActive: gr.perm.IsActive})
		}
	}
	return Actor{ID: s.u.ID, Role: s.roleName(), Scope: scopeFrom(scope, invalid == ""),
		Perms: setOf(admin.EffectivePermissions(rec).Keys()), Pool: s.g.poolOf(s.u)}, s, nil
}

// lockVersions takes the optimistic locks on the actor and target rows, in id
// order, after authorization and before the first real write; each UPDATE
// holds its row lock until the transaction ends.
func lockVersions(ctx context.Context, db store.DB, rows ...*userRow) error {
	ordered := slices.Clone(rows)
	slices.SortFunc(ordered, func(a, b *userRow) int { return strings.Compare(a.ID, b.ID) })
	for _, u := range ordered {
		tag, err := db.Exec(ctx, `UPDATE "AdminUser" SET "updatedAt" = $3 WHERE "id" = $1 AND "updatedAt" = $2`,
			u.ID, time.Time(u.UpdatedAt), now())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errConcurrentChange
		}
	}
	return nil
}

// assertVersion: the account version a form was loaded from; absent = no
// check (API callers).
func assertVersion(u *userRow, expected any, present bool) error {
	if !present {
		return nil
	}
	s, ok := expected.(string)
	if !ok {
		return errExpectedVersion
	}
	t, ok := jsDateParse(s)
	if !ok {
		return errExpectedVersion
	}
	if !t.Equal(time.Time(u.UpdatedAt)) {
		return errAccountChanged
	}
	return nil
}

// auditInTx is an authorization change's audit row, written inside its
// transaction. changes and metadata are JSON values (nil = absent).
func auditInTx(ctx context.Context, db store.DB, actorID, action, entityID string, changes, metadata any) error {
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

// roleRecord is an AdminRole row (findUnique by id).
type roleRecord struct{ ID, Name, DisplayName string }

func roleByID(ctx context.Context, db store.DB, id string) (*roleRecord, error) {
	var r roleRecord
	err := db.QueryRow(ctx, `SELECT "id", "name", "displayName" FROM "AdminRole" WHERE "id" = $1`, id).Scan(&r.ID, &r.Name, &r.DisplayName)
	if isNoRows(err) {
		return nil, nil
	}
	return &r, err
}

// parsePermissionKeys: undefined → none; otherwise an array of at most 500
// well-shaped keys without duplicates.
func parsePermissionKeys(raw any, present bool) ([]string, error) {
	if !present {
		return nil, nil
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) > maxPermissionKeysLen {
		return nil, errPermissionKeys
	}
	keys := make([]string, len(arr))
	for i, k := range arr {
		s, ok := k.(string)
		if !ok || !permissionKeyShape.MatchString(s) {
			return nil, errPermissionKeys
		}
		keys[i] = s
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			return nil, errDuplicateKeys
		}
		seen[k] = true
	}
	return keys, nil
}

// ---- requested scope -----------------------------------------------------------

// resolveRequestedScope turns a request's scopes into one validated scope:
// shape first (assertSingleScopeShape), then the rows it names. A CITY's
// country is the city's own; a supplied one that disagrees is refused.
func resolveRequestedScope(ctx context.Context, db store.DB, requested any, present bool) (ResolvedScope, error) {
	arr, isArr := requested.([]any)
	if !present || requested == nil || (isArr && len(arr) == 0) {
		return ResolvedScope{}, badRequest("SCOPE_REQUIRED", "Choose the administrator's scope: global, one country, or one city")
	}
	singleRequired := badRequest("SINGLE_SCOPE_REQUIRED", "An admin has exactly one scope: global, one country, or one city")
	if !isArr {
		return ResolvedScope{}, singleRequired
	}
	for _, e := range arr {
		switch e.(type) {
		case map[string]any, []any: // typeof "object", truthy
		default:
			return ResolvedScope{}, singleRequired
		}
	}
	if len(arr) != 1 {
		return ResolvedScope{}, singleRequired
	}
	entry, _ := arr[0].(map[string]any) // an array entry has no scopeType: "Unknown scope type"
	field := func(k string) (any, bool) {
		if entry == nil {
			return nil, false
		}
		v, ok := entry[k]
		return v, ok
	}
	country, hasCountry := field("countryId")
	city, hasCity := field("cityId")
	shape := func(msg string) error { return badRequest("INVALID_SCOPE_SHAPE", msg) }
	st, _ := field("scopeType")
	var tier admin.Tier
	switch st {
	case "GLOBAL":
		if truthy(country, hasCountry) || truthy(city, hasCity) {
			return ResolvedScope{}, shape("A global scope names no country or city")
		}
		return ResolvedScope{Tier: admin.TierGlobal}, nil
	case "COUNTRY":
		if !truthy(country, hasCountry) || truthy(city, hasCity) {
			return ResolvedScope{}, shape("A country scope names exactly one country and no city")
		}
		tier, hasCity = admin.TierCountry, false
	case "CITY":
		if !truthy(city, hasCity) {
			return ResolvedScope{}, shape("A city scope names exactly one city")
		}
		tier, hasCountry = admin.TierCity, truthy(country, hasCountry) // a falsy country is dropped
	default:
		return ResolvedScope{}, shape("Unknown scope type")
	}
	countryID, okCountry := country.(string)
	cityID, okCity := city.(string)
	if (hasCountry && !okCountry) || (hasCity && !okCity) {
		return ResolvedScope{}, shape("Scope ids must be strings")
	}

	if tier == admin.TierCountry {
		var id string
		err := db.QueryRow(ctx, `SELECT "id" FROM "Country" WHERE "id" = $1`, countryID).Scan(&id)
		if isNoRows(err) {
			return ResolvedScope{}, httpx.NewError(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
		}
		if err != nil {
			return ResolvedScope{}, err
		}
		return ResolvedScope{Tier: admin.TierCountry, CountryID: &id}, nil
	}
	var id, cityCountry, status string
	err := db.QueryRow(ctx, `SELECT "id", "countryId", "status"::text FROM "City" WHERE "id" = $1`, cityID).Scan(&id, &cityCountry, &status)
	if isNoRows(err) {
		return ResolvedScope{}, httpx.NewError(http.StatusNotFound, "CITY_NOT_FOUND", "City not found")
	}
	if err != nil {
		return ResolvedScope{}, err
	}
	if hasCountry && countryID != cityCountry {
		return ResolvedScope{}, badRequest("COUNTRY_MISMATCH", "That city is not in that country")
	}
	if status != "ACTIVE" {
		return ResolvedScope{}, badRequest("CITY_INACTIVE", "That city is not active")
	}
	return ResolvedScope{Tier: admin.TierCity, CountryID: &cityCountry, CityID: &id}, nil
}

// scopeAudit is scopeForAudit: {scopeType, countryId, cityId}, or null.
type scopeAudit struct {
	ScopeType admin.Tier `json:"scopeType"`
	CountryID *string    `json:"countryId"`
	CityID    *string    `json:"cityId"`
}

func scopeForAudit(s *ResolvedScope) *scopeAudit {
	if s == nil {
		return nil
	}
	return &scopeAudit{ScopeType: s.Tier, CountryID: s.CountryID, CityID: s.CityID}
}

// rawScopes is target.scopes.map(s => ({ scopeType, countryId, cityId })).
func (s *subject) rawScopes() []scopeAudit {
	out := []scopeAudit{}
	for _, r := range s.g.scopes[s.u.ID] {
		out = append(out, scopeAudit{ScopeType: admin.Tier(r.ScopeType), CountryID: r.CountryID, CityID: r.CityID})
	}
	return out
}

// replaceScope is deleteMany + create of the one AdminUserScope row.
func replaceScope(ctx context.Context, db store.DB, adminUserID string, s ResolvedScope) error {
	if _, err := db.Exec(ctx, `DELETE FROM "AdminUserScope" WHERE "adminUserId" = $1`, adminUserID); err != nil {
		return err
	}
	return insertScope(ctx, db, adminUserID, s)
}

func insertScope(ctx context.Context, db store.DB, adminUserID string, s ResolvedScope) error {
	_, err := db.Exec(ctx, `INSERT INTO "AdminUserScope" ("adminUserId", "scopeType", "countryId", "cityId")
		VALUES ($1, $2::text::"AdminScopeType", $3, $4)`, adminUserID, string(s.Tier), s.CountryID, s.CityID)
	return err
}

// clearGrants is adminUserPermission.deleteMany({ where: { adminUserId } }).
func clearGrants(ctx context.Context, db store.DB, adminUserID string) error {
	_, err := db.Exec(ctx, `DELETE FROM "AdminUserPermission" WHERE "adminUserId" = $1`, adminUserID)
	return err
}

// ---- the AdminPermissionSetup lifecycle (admin.permissionSetup.lifecycle.ts) ----
//
// Each transition runs inside the transaction of the write that causes it and
// is conditional on the state it moves from, so retries and concurrent writers
// are harmless.

// openSetup: an invitation was sent; open the setup if the account still
// holds no grants. Idempotent across resends; a CANCELLED setup reopens.
func openSetup(ctx context.Context, db store.DB, adminUserID string) error {
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM "AdminUserPermission" WHERE "adminUserId" = $1`, adminUserID).Scan(&n); err != nil || n > 0 {
		return err
	}
	t := now()
	if _, err := db.Exec(ctx, `INSERT INTO "AdminPermissionSetup" ("adminUserId", "status", "openedAt", "updatedAt")
		VALUES ($1, 'PENDING', $2, $2) ON CONFLICT DO NOTHING`, adminUserID, t); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE "AdminPermissionSetup" SET "status" = 'PENDING', "openedAt" = $2, "resolvedAt" = NULL,
		"resolvedById" = NULL, "updatedAt" = $2 WHERE "adminUserId" = $1 AND "status" = 'CANCELLED'`, adminUserID, now())
	return err
}

// completeSetup: a non-empty grant was saved; the first one completes the setup.
func completeSetup(ctx context.Context, db store.DB, adminUserID, actorID string) error {
	t := now()
	_, err := db.Exec(ctx, `UPDATE "AdminPermissionSetup" SET "status" = 'COMPLETED', "resolvedAt" = $3, "resolvedById" = $2,
		"updatedAt" = $3 WHERE "adminUserId" = $1 AND "status" = 'PENDING'`, adminUserID, actorID, t)
	return err
}

// reopenSetup: a role or scope change cleared the grants of a set-up account.
func reopenSetup(ctx context.Context, db store.DB, adminUserID string) error {
	_, err := db.Exec(ctx, `UPDATE "AdminPermissionSetup" SET "status" = 'PENDING', "openedAt" = $2, "resolvedAt" = NULL,
		"resolvedById" = NULL, "updatedAt" = $2 WHERE "adminUserId" = $1 AND "status" = 'COMPLETED'`, adminUserID, now())
	return err
}

// cancelSetup: the account was deactivated while its setup was pending.
func cancelSetup(ctx context.Context, db store.DB, adminUserID, actorID string) error {
	t := now()
	_, err := db.Exec(ctx, `UPDATE "AdminPermissionSetup" SET "status" = 'CANCELLED', "resolvedAt" = $3, "resolvedById" = $2,
		"updatedAt" = $3 WHERE "adminUserId" = $1 AND "status" = 'PENDING'`, adminUserID, actorID, t)
	return err
}

// resetSetup: reactivation starts a new cycle; the next invitation opens a fresh setup.
func resetSetup(ctx context.Context, db store.DB, adminUserID string) error {
	_, err := db.Exec(ctx, `DELETE FROM "AdminPermissionSetup" WHERE "adminUserId" = $1`, adminUserID)
	return err
}
