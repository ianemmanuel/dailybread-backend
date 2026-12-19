package identity

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Reads serves the 8F-1 identity reads (8F plan §1.1 R1-R8), each a port of
// its Express service function in admin.user.service.ts and
// admin.permissionSetup.service.ts, with the same response bytes.
type Reads struct{ DB store.DB }

var (
	errUserNotFound      = httpx.NewError(http.StatusNotFound, "USER_NOT_FOUND", "Admin user not found")
	adminUserStatuses    = []string{"pending", "invited", "active", "suspended", "deactivated"} // enum order
	statusActive         = "active"
	statusDeactivated    = "deactivated"
	statusPending        = "pending"
	statusInvited        = "invited"
	statusSuspended      = "suspended"
	closedDeactivatedMsg = "Deactivated administrators hold no permissions"
)

// actorOf is the request's admin as ActorAuthority. Express re-reads the
// actor (loadActor) in the same request; Go's resolver read it moments ago,
// from the same rows.
func actorOf(r *http.Request) (Actor, bool) {
	a, _ := core.ActorFrom(r.Context())
	au, ok := admin.Of(a)
	if !ok {
		return Actor{}, false
	}
	return Actor{ID: a.ID, Role: au.Role, Scope: scopeFrom(au.Scope, au.ScopeValid),
		Perms: setOf(au.Permissions.Keys()), Pool: setOf(au.Pool)}, true
}

// ---- derived from a loaded graph -------------------------------------------

func (g *graph) role(u *userRow) *roleRow {
	if u.RoleID == nil {
		return nil
	}
	return g.roles[*u.RoleID]
}

func (g *graph) scopeRows(u *userRow) []admin.ScopeRow {
	var out []admin.ScopeRow
	for _, s := range g.scopes[u.ID] {
		row := admin.ScopeRow{ID: s.ID, ScopeType: s.ScopeType, CountryID: deref(s.CountryID), MarketplaceAreaID: deref(s.MarketplaceAreaID)}
		if a, ok := g.areas[deref(s.MarketplaceAreaID)]; ok && s.MarketplaceAreaID != nil {
			row.AreaCountryID, row.AreaAuthorized, row.AreaRetired = a.CountryID, a.Authorized, a.Retired
		}
		out = append(out, row)
	}
	return out
}

// scopeOf is scopeOfRows: the target's raw single row, not checked against its role.
func (g *graph) scopeOf(u *userRow) *ResolvedScope {
	s, ok := admin.DeriveScope(g.scopeRows(u))
	return scopeFrom(s, ok)
}

func (g *graph) poolRows(u *userRow) []admin.PermissionRow {
	r := g.role(u)
	if r == nil {
		return nil
	}
	var out []admin.PermissionRow
	for _, p := range g.pools[r.ID] {
		out = append(out, admin.PermissionRow{Key: admin.PermissionKey(p.Key), IsActive: p.IsActive})
	}
	return out
}

// poolOf is the role's CURRENT pool (active keys).
func (g *graph) poolOf(u *userRow) keySet { return setOf(admin.ActivePool(g.poolRows(u))) }

// targetOf builds the TargetSubject: raw scope, EFFECTIVE keys.
func (g *graph) targetOf(u *userRow) Target {
	rec := admin.Record{ID: u.ID, Status: u.Status, RolePool: g.poolRows(u), Scopes: g.scopeRows(u)}
	if r := g.role(u); r != nil {
		rec.RoleName, rec.HasRole = r.Name, true
	}
	for _, gr := range g.grants[u.ID] {
		if gr.perm != nil {
			rec.Grants = append(rec.Grants, admin.PermissionRow{Key: admin.PermissionKey(gr.perm.Key), IsActive: gr.perm.IsActive})
		}
	}
	return Target{ID: u.ID, Role: rec.RoleName, Scope: g.scopeOf(u), Perms: setOf(admin.EffectivePermissions(rec).Keys())}
}

// ---- JSON shapes -------------------------------------------------------------

type setupJSON struct {
	Status     string      `json:"status"`
	OpenedAt   httpx.Time  `json:"openedAt"`
	ResolvedAt *httpx.Time `json:"resolvedAt"`
	ResolvedBy *adminRef   `json:"resolvedBy"`
}

func (g *graph) setupOf(u *userRow) *setupJSON {
	s := g.setups[u.ID]
	if s == nil {
		return nil
	}
	out := &setupJSON{Status: s.Status, OpenedAt: httpx.Time(s.OpenedAt), ResolvedAt: jsTime(s.ResolvedAt)}
	if s.ResolvedByID != nil {
		if r, ok := g.refs[*s.ResolvedByID]; ok {
			out.ResolvedBy = &r
		}
	}
	return out
}

func (g *graph) ref(id *string) *adminRef {
	if id == nil {
		return nil
	}
	if r, ok := g.refs[*id]; ok {
		return &r
	}
	return nil
}

type summaryRole struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// summary is summaryOf.
type summary struct {
	ID         string         `json:"id"`
	FirstName  string         `json:"firstName"`
	LastName   string         `json:"lastName"`
	Email      string         `json:"email"`
	Status     string         `json:"status"`
	Role       *summaryRole   `json:"role"`
	Scope      *ResolvedScope `json:"scope"`
	ScopeLabel *string        `json:"scopeLabel"`
}

func (g *graph) summaryOf(u *userRow) summary {
	s := summary{ID: u.ID, FirstName: u.FirstName, LastName: u.LastName, Email: u.Email, Status: u.Status, Scope: g.scopeOf(u)}
	if r := g.role(u); r != nil {
		s.Role = &summaryRole{ID: r.ID, Name: r.Name, DisplayName: r.DisplayName}
	}
	if rows := g.scopes[u.ID]; len(rows) > 0 {
		first := rows[0]
		if a, ok := g.areas[deref(first.MarketplaceAreaID)]; ok && first.MarketplaceAreaID != nil {
			s.ScopeLabel = ptr(a.Name)
		} else if c, ok := g.countries[deref(first.CountryID)]; ok && first.CountryID != nil {
			s.ScopeLabel = ptr(c.Name)
		} else if first.ScopeType == "GLOBAL" {
			s.ScopeLabel = ptr("Global")
		}
	}
	return s
}

// firstCountryName is scopes[0]?.country?.name ?? null.
func (g *graph) firstCountryName(u *userRow) *string {
	if rows := g.scopes[u.ID]; len(rows) > 0 && rows[0].CountryID != nil {
		if c, ok := g.countries[*rows[0].CountryID]; ok {
			return ptr(c.Name)
		}
	}
	return nil
}

// ---- options ------------------------------------------------------------------

type options struct{ delegation, recovery Option }

// optionsFor is the actor's assignment authority over one target, both modes.
func (g *graph) optionsFor(a Actor, u *userRow) options {
	if u.Status == statusDeactivated {
		closed := Option{Code: ptr("INVALID_STATUS"), Message: ptr(closedDeactivatedMsg), Movable: []admin.PermissionKey{}}
		return options{closed, closed}
	}
	t, pool := g.targetOf(u), g.poolOf(u)
	o := options{delegation: assignmentOptions(a, t, pool, ModeDelegation)}
	if a.Perms[recoverKey] {
		o.recovery = assignmentOptions(a, t, pool, ModeRecovery)
	} else {
		o.recovery = Option{Code: ptr("FORBIDDEN"), Movable: []admin.PermissionKey{}}
	}
	return o
}

// ---- R8 GET /users/:id -----------------------------------------------------------

type detailPerm struct {
	grantRow
	Permission *permRow `json:"permission"`
}

type detailCountry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// detailMarket is a MARKET scope's area: its operations name and lifecycle
// (DRAFT, AUTHORIZED, RETIRED; a non-authorized area confers nothing).
type detailMarket struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CountryID string `json:"countryId"`
	Status    string `json:"status"`
}

type detailScope struct {
	ID                string         `json:"id"`
	AdminUserID       string         `json:"adminUserId"`
	ScopeType         string         `json:"scopeType"`
	CountryID         *string        `json:"countryId"`
	MarketplaceAreaID *string        `json:"marketplaceAreaId"`
	Country           *detailCountry `json:"country"`
	Market            *detailMarket  `json:"market"`
}

type detailRole struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	DisplayName string  `json:"displayName"`
	Description *string `json:"description"`
}

// capabilities is capabilitiesFor, in Express's key order.
type capabilities struct {
	Invite             bool `json:"invite"`
	EditProfile        bool `json:"editProfile"`
	ChangeRole         bool `json:"changeRole"`
	ChangeScope        bool `json:"changeScope"`
	Suspend            bool `json:"suspend"`
	Reinstate          bool `json:"reinstate"`
	Reactivate         bool `json:"reactivate"`
	Deactivate         bool `json:"deactivate"`
	ManageAvailability bool `json:"manageAvailability"`
	Delegation         bool `json:"delegation"`
	Recovery           bool `json:"recovery"`
}

type detail struct {
	*userRow
	Permissions      []detailPerm  `json:"permissions"`
	Scopes           []detailScope `json:"scopes"`
	CreatedBy        *adminRef     `json:"createdBy"`
	InvitationSentBy *adminRef     `json:"invitationSentBy"`
	PermissionSetup  *setupJSON    `json:"permissionSetup"`
	Role             *detailRole   `json:"role"`
	IsSelf           bool          `json:"isSelf"`
	Capabilities     capabilities  `json:"capabilities"`
}

func (g *graph) capabilitiesFor(a Actor, u *userRow) capabilities {
	t := g.targetOf(u)
	can := func(k admin.PermissionKey) bool { return passes(assertActorHolds(a, k), assertCanManageTarget(a, t)) }
	s, pool := u.Status, g.poolOf(u)
	c := capabilities{
		Invite:             can(admin.PermAdminUsersInvitationsSend) && (s == statusPending || s == statusInvited),
		EditProfile:        can(admin.PermAdminUsersProfilesUpdate) && s != statusDeactivated,
		ChangeRole:         can(admin.PermAdminUsersRolesAssign) && s != statusDeactivated,
		ChangeScope:        can(admin.PermAdminUsersRolesAssign) && s != statusDeactivated,
		Suspend:            can(admin.PermAdminUsersAccountsSuspend) && s == statusActive,
		Reinstate:          can(admin.PermAdminUsersAccountsReinstate) && s == statusSuspended,
		Reactivate:         can(admin.PermAdminUsersAccountsReinstate) && s == statusDeactivated,
		Deactivate:         can(admin.PermAdminUsersAccountsDeactivate) && s != statusDeactivated,
		ManageAvailability: can(admin.PermAdminUsersAccountsManageAvailability) && (s == statusActive || s == statusSuspended),
	}
	if s != statusDeactivated {
		c.Delegation = assignmentOptions(a, t, pool, ModeDelegation).Allowed
		c.Recovery = assignmentOptions(a, t, pool, ModeRecovery).Allowed
	}
	return c
}

// Detail serves GET /api/admin/v1/users/{id} (getAdminUser).
func (h *Reads) Detail(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	ctx := r.Context()
	u, err := userByID(ctx, h.DB, r.PathValue("id"))
	if err != nil {
		return err
	}
	if u == nil || u.ID == SystemUserID {
		return errUserNotFound
	}
	g, err := load(ctx, h.DB, []*userRow{u}, include{pools: true, grants: true, setups: true, refs: true})
	if err != nil {
		return err
	}
	if !targetInScope(a.Scope, g.scopeOf(u)) {
		return errUserNotFound
	}
	d := detail{userRow: u, Permissions: []detailPerm{}, Scopes: []detailScope{},
		CreatedBy: g.ref(u.CreatedByID), InvitationSentBy: g.ref(u.InvitationSentByID), PermissionSetup: g.setupOf(u),
		IsSelf: u.ID == a.ID, Capabilities: g.capabilitiesFor(a, u)}
	for _, gr := range g.grants[u.ID] {
		d.Permissions = append(d.Permissions, detailPerm{grantRow: gr, Permission: gr.perm})
	}
	for _, s := range g.scopes[u.ID] {
		ds := detailScope{ID: s.ID, AdminUserID: s.AdminUserID, ScopeType: s.ScopeType, CountryID: s.CountryID, MarketplaceAreaID: s.MarketplaceAreaID}
		if c, ok := g.countries[deref(s.CountryID)]; ok && s.CountryID != nil {
			ds.Country = &detailCountry{ID: c.ID, Name: c.Name, Code: c.Code}
		}
		if a, ok := g.areas[deref(s.MarketplaceAreaID)]; ok && s.MarketplaceAreaID != nil {
			ds.Market = &detailMarket{ID: a.ID, Name: a.Name, CountryID: a.CountryID, Status: a.status()}
		}
		d.Scopes = append(d.Scopes, ds)
	}
	if role := g.role(u); role != nil {
		d.Role = &detailRole{ID: role.ID, Name: role.Name, DisplayName: role.DisplayName, Description: role.Description}
	}
	return httpx.Success(w, http.StatusOK, "Admin user fetched", d)
}

// ---- R6 GET /users/:id/permission-options ---------------------------------------

type poolEntry struct {
	Key         string  `json:"key"`
	Module      string  `json:"module"`
	Description *string `json:"description"`
}

type permissionOptions struct {
	Target      summary     `json:"target"`
	Pool        []poolEntry `json:"pool"`
	Grants      []string    `json:"grants"`
	StaleGrants []string    `json:"staleGrants"`
	Setup       *setupJSON  `json:"setup"`
	Delegation  Option      `json:"delegation"`
	Recovery    Option      `json:"recovery"`
}

// PermissionOptions serves GET /api/admin/v1/users/{id}/permission-options.
func (h *Reads) PermissionOptions(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	ctx := r.Context()
	u, err := userByID(ctx, h.DB, r.PathValue("id"))
	if err != nil {
		return err
	}
	if u == nil || u.ID == SystemUserID {
		return errUserNotFound
	}
	g, err := load(ctx, h.DB, []*userRow{u}, include{pools: true, grants: true, setups: true})
	if err != nil {
		return err
	}
	o := g.optionsFor(a, u)
	canRead := a.Perms[admin.PermAdminUsersProfilesRead] && targetInScope(a.Scope, g.scopeOf(u))
	if !o.delegation.Allowed && !o.recovery.Allowed && !canRead {
		return errUserNotFound
	}
	pool := []poolEntry{}
	if role := g.role(u); role != nil {
		for _, p := range g.pools[role.ID] {
			if p.IsActive {
				pool = append(pool, poolEntry{Key: p.Key, Module: p.Module, Description: p.Description})
			}
		}
	}
	// a.module.localeCompare(b.module) || a.key.localeCompare(b.key); V8's
	// sort is stable, as SortStableFunc.
	slices.SortStableFunc(pool, func(x, y poolEntry) int {
		if c := localeCompare(x.Module, y.Module); c != 0 {
			return c
		}
		return localeCompare(x.Key, y.Key)
	})
	inPool := map[string]bool{}
	for _, p := range pool {
		inPool[p.Key] = true
	}
	out := permissionOptions{Target: g.summaryOf(u), Pool: pool, Grants: []string{}, StaleGrants: []string{},
		Setup: g.setupOf(u), Delegation: o.delegation, Recovery: o.recovery}
	for _, gr := range g.grants[u.ID] {
		if gr.perm == nil {
			continue
		}
		out.Grants = append(out.Grants, gr.perm.Key)
		if !inPool[gr.perm.Key] {
			out.StaleGrants = append(out.StaleGrants, gr.perm.Key)
		}
	}
	return httpx.Success(w, http.StatusOK, "Permission options fetched", out)
}

// ---- R7 GET /users ---------------------------------------------------------------------

type listScopeMarket struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type listScope struct {
	ID                string           `json:"id"`
	AdminUserID       string           `json:"adminUserId"`
	ScopeType         string           `json:"scopeType"`
	CountryID         *string          `json:"countryId"`
	MarketplaceAreaID *string          `json:"marketplaceAreaId"`
	Country           *detailCountry   `json:"country"`
	Market            *listScopeMarket `json:"market"`
}

type listSetup struct {
	Status string `json:"status"`
}

type listUser struct {
	*userRow
	Role            *roleRow    `json:"role"`
	Scopes          []listScope `json:"scopes"`
	PermissionSetup *listSetup  `json:"permissionSetup"`
}

type statusCounts struct {
	Total       int `json:"total"`
	Pending     int `json:"pending"`
	Invited     int `json:"invited"`
	Active      int `json:"active"`
	Suspended   int `json:"suspended"`
	Deactivated int `json:"deactivated"`
}

type userList struct {
	Users        []listUser   `json:"users"`
	Total        int          `json:"total"`
	Page         jsNumber     `json:"page"`
	PageSize     jsNumber     `json:"pageSize"`
	TotalPages   jsNumber     `json:"totalPages"`
	StatusCounts statusCounts `json:"statusCounts"`
}

// queryText is the Express controller's text(): a single non-empty string.
func queryText(r *http.Request, key string) (string, bool) {
	v, ok := r.URL.Query()[key]
	if !ok || len(v) != 1 || v[0] == "" {
		return "", false
	}
	return v[0], true
}

// queryInt is `typeof v === "string" ? parseInt(v, radix) : undefined`; ok
// false is undefined. A repeated parameter is an array in Express: undefined.
func queryInt(r *http.Request, key string, radix int) (float64, bool) {
	v, ok := r.URL.Query()[key]
	if !ok || len(v) != 1 {
		return 0, false
	}
	return parseInt(v[0], radix), true
}

// pageNumber is the list's pageNumber(value, fallback, max).
func pageNumber(v float64, set bool, fallback, max float64) float64 {
	if !set || math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return math.Min(max, math.Max(1, math.Trunc(v)))
}

// List serves GET /api/admin/v1/users (listAdminUsers).
func (h *Reads) List(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	ctx := r.Context()
	status, hasStatus := queryText(r, "status")
	if hasStatus && !slices.Contains(adminUserStatuses, status) {
		return httpx.NewError(http.StatusBadRequest, "INVALID_STATUS_FILTER", "Unknown status: "+status)
	}
	roleID, hasRole := queryText(r, "roleId")
	countryID, hasCountry := queryText(r, "countryId")
	search, _ := queryText(r, "search")
	search = strings.TrimFunc(search, isJSSpace)
	pv, pset := queryInt(r, "page", 10)
	sv, sset := queryInt(r, "pageSize", 10)
	page := pageNumber(pv, pset, 1, math.MaxFloat64)
	if page > 9007199254740991 { // Number.MAX_SAFE_INTEGER, the default max
		page = 9007199254740991
	}
	pageSize := pageNumber(sv, sset, 20, 100)

	b := &sqlb{}
	and := []string{inScopeWhere(b, `"AdminUser"`, a.Scope)}
	if hasStatus {
		and = append(and, `"AdminUser"."status" = CAST(`+b.p(status)+`::text AS "AdminUserStatus")`)
	}
	if hasRole {
		and = append(and, `"AdminUser"."roleId" = `+b.p(roleID))
	}
	if hasCountry {
		// A MARKET row's "countryId" is its area's own (composite foreign key).
		and = append(and, `EXISTS(SELECT 1 FROM "AdminUserScope" AS "t2" WHERE "t2"."countryId" = `+
			b.p(countryID)+` AND "t2"."adminUserId" = "AdminUser"."id")`)
	}
	if search != "" {
		and = append(and, searchWhere(b, search, "email", "firstName", "lastName", "employeeId"))
	}
	where := "(" + strings.Join(and, " AND ") + ")"
	whereArgs := slices.Clone(b.args)

	limit, offset := b.p(int64(pageSize)), b.p(int64((page-1)*pageSize))
	users, err := queryUsers(ctx, h.DB, `SELECT `+userColumns+` FROM "AdminUser" WHERE `+where+
		` ORDER BY "AdminUser"."createdAt" DESC LIMIT `+limit+` OFFSET `+offset, b.args...)
	if err != nil {
		return err
	}
	var total int
	if err := h.DB.QueryRow(ctx, `SELECT COUNT(*) FROM (SELECT "AdminUser"."id" FROM "AdminUser" WHERE `+where+`) AS "sub"`, whereArgs...).Scan(&total); err != nil {
		return err
	}
	counts, err := h.countByStatus(ctx, a.Scope)
	if err != nil {
		return err
	}
	g, err := load(ctx, h.DB, users, include{setupShort: true})
	if err != nil {
		return err
	}
	out := userList{Users: []listUser{}, Total: total, Page: jsNumber(page), PageSize: jsNumber(pageSize),
		TotalPages: jsNumber(math.Ceil(float64(total) / pageSize)), StatusCounts: counts}
	for _, u := range users {
		lu := listUser{userRow: u, Role: g.role(u), Scopes: []listScope{}}
		for _, s := range g.scopes[u.ID] {
			ls := listScope{ID: s.ID, AdminUserID: s.AdminUserID, ScopeType: s.ScopeType, CountryID: s.CountryID, MarketplaceAreaID: s.MarketplaceAreaID}
			if c, ok := g.countries[deref(s.CountryID)]; ok && s.CountryID != nil {
				ls.Country = &detailCountry{ID: c.ID, Name: c.Name, Code: c.Code}
			}
			if a, ok := g.areas[deref(s.MarketplaceAreaID)]; ok && s.MarketplaceAreaID != nil {
				ls.Market = &listScopeMarket{ID: a.ID, Name: a.Name}
			}
			lu.Scopes = append(lu.Scopes, ls)
		}
		if s := g.setups[u.ID]; s != nil {
			lu.PermissionSetup = &listSetup{Status: s.Status}
		}
		out.Users = append(out.Users, lu)
	}
	return httpx.Success(w, http.StatusOK, "Admin users fetched", out)
}

// countByStatus is countAdminsByStatus: the actor's whole scoped population.
func (h *Reads) countByStatus(ctx context.Context, scope *ResolvedScope) (statusCounts, error) {
	b := &sqlb{}
	where := inScopeWhere(b, `"AdminUser"`, scope)
	by := map[string]int{}
	err := each(ctx, h.DB, `SELECT COUNT(*), "AdminUser"."status"::text FROM "AdminUser" WHERE `+where+` GROUP BY "AdminUser"."status"`,
		b.args, func(r pgxRows) error {
			var n int
			var s string
			if err := r.Scan(&n, &s); err != nil {
				return err
			}
			by[s] = n
			return nil
		})
	c := statusCounts{Pending: by["pending"], Invited: by["invited"], Active: by["active"], Suspended: by["suspended"], Deactivated: by["deactivated"]}
	c.Total = c.Pending + c.Invited + c.Active + c.Suspended + c.Deactivated
	return c, err
}

// ---- R1, R2 roles ------------------------------------------------------------------------

type roleListEntry struct {
	roleRow
	AllowedScopes []admin.Tier `json:"allowedScopes"`
	Assignable    bool         `json:"assignable"`
}

// Roles serves GET /api/admin/v1/users/meta/roles (listRoles).
func (h *Reads) Roles(w http.ResponseWriter, r *http.Request) error {
	out := []roleListEntry{}
	err := each(r.Context(), h.DB, `SELECT "id", "name", "displayName", "description", "createdAt" FROM "AdminRole" WHERE "AdminRole"."name" <> $1 ORDER BY "AdminRole"."name" ASC OFFSET $2`,
		[]any{"system", 0}, func(rows pgxRows) error {
			var e roleListEntry
			var at time.Time
			if err := rows.Scan(&e.ID, &e.Name, &e.DisplayName, &e.Description, &at); err != nil {
				return err
			}
			e.CreatedAt = httpx.Time(at)
			e.AllowedScopes = admin.AllowedTiers(e.Name)
			if e.AllowedScopes == nil {
				e.AllowedScopes = []admin.Tier{}
			}
			e.Assignable = !notAssignable(e.Name) && len(e.AllowedScopes) > 0
			out = append(out, e)
			return nil
		})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Roles fetched", out)
}

// RolePool serves GET /api/admin/v1/users/meta/roles/{roleId}/pool
// (getRolePermissionPool): active definitions, by module only, as Prisma
// orders it (ties in the order Postgres yields them for this statement).
func (h *Reads) RolePool(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var permIDs []string
	err := each(ctx, h.DB, `SELECT "AdminRolePermission"."roleId", "AdminRolePermission"."permissionId" FROM "AdminRolePermission" LEFT JOIN "AdminPermission" AS "orderby_1" ON ("orderby_1"."id") = ("AdminRolePermission"."permissionId") LEFT JOIN "AdminPermission" AS "j0" ON ("j0"."id") = ("AdminRolePermission"."permissionId") WHERE ("AdminRolePermission"."roleId" = $1 AND ("j0"."isActive" = $2 AND ("j0"."id" IS NOT NULL))) ORDER BY "orderby_1"."module" ASC OFFSET $3`,
		[]any{r.PathValue("roleId"), true, 0}, func(rows pgxRows) error {
			var role, perm string
			if err := rows.Scan(&role, &perm); err != nil {
				return err
			}
			permIDs = append(permIDs, perm)
			return nil
		})
	if err != nil {
		return err
	}
	defs, err := permissions(ctx, h.DB, permIDs)
	if err != nil {
		return err
	}
	out := []permRow{}
	for _, id := range permIDs {
		if p, ok := defs[id]; ok {
			out = append(out, p)
		}
	}
	return httpx.Success(w, http.StatusOK, "Role permission pool fetched", out)
}

// ---- R3 GET /users/delegable -------------------------------------------------------------

type delegableRow struct {
	summary
	GrantCount int  `json:"grantCount"`
	Delegation bool `json:"delegation"`
	Recovery   bool `json:"recovery"`
}

type delegableList struct {
	Users      []delegableRow `json:"users"`
	Total      int            `json:"total"`
	Page       jsNumber       `json:"page"`
	PageSize   jsNumber       `json:"pageSize"`
	TotalPages jsNumber       `json:"totalPages"`
}

// optionalInt is the delegable controller's `v ? parseInt(v) : undefined`:
// no radix (so "0x10" is 16), and an empty string is undefined.
func optionalInt(r *http.Request, key string) (float64, bool) {
	v, ok := r.URL.Query()[key]
	if !ok || len(v) == 0 {
		return 0, false
	}
	if len(v) > 1 { // an array: truthy, parseInt(String(array)) reads the first element
		return parseInt(strings.Join(v, ","), 0), true
	}
	if v[0] == "" {
		return 0, false
	}
	return parseInt(v[0], 0), true
}

// Delegable serves GET /api/admin/v1/users/delegable (listDelegableAdmins).
func (h *Reads) Delegable(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	ctx := r.Context()
	q := r.URL.Query()
	mode := ""
	if v, ok := q["mode"]; ok && len(v) == 1 {
		mode = v[0]
	}
	search := ""
	if v, ok := q["search"]; ok && len(v) == 1 {
		search = strings.TrimFunc(v[0], isJSSpace)
	}
	page, pageSize := 1.0, 20.0
	if v, ok := optionalInt(r, "page"); ok {
		page = v
	}
	if v, ok := optionalInt(r, "pageSize"); ok {
		pageSize = v
	}
	page = jsMax(1, page)
	pageSize = jsMin(100, jsMax(1, pageSize))

	b := &sqlb{}
	and := []string{
		inScopeWhere(b, `"AdminUser"`, a.Scope),
		`"AdminUser"."id" <> ` + b.p(a.ID),
		`"AdminUser"."status" <> CAST(` + b.p(statusDeactivated) + `::text AS "AdminUserStatus")`,
	}
	if search != "" {
		and = append(and, searchWhere(b, search, "email", "firstName", "lastName"))
	}
	users, err := queryUsers(ctx, h.DB, `SELECT `+userColumns+` FROM "AdminUser" WHERE (`+strings.Join(and, " AND ")+
		`) ORDER BY "AdminUser"."firstName" ASC, "AdminUser"."lastName" ASC OFFSET `+b.p(0), b.args...)
	if err != nil {
		return err
	}
	g, err := load(ctx, h.DB, users, include{pools: true, grants: true, setups: true})
	if err != nil {
		return err
	}
	rows := []delegableRow{}
	for _, u := range users {
		o := g.optionsFor(a, u)
		row := delegableRow{summary: g.summaryOf(u), GrantCount: len(g.grants[u.ID]),
			Delegation: o.delegation.Allowed, Recovery: o.recovery.Allowed}
		keep := row.Delegation || row.Recovery
		switch mode {
		case "recovery":
			keep = row.Recovery
		case "delegation":
			keep = row.Delegation
		}
		if keep {
			rows = append(rows, row)
		}
	}
	total := len(rows)
	s, e := jsSlice(total, (page-1)*pageSize, page*pageSize)
	return httpx.Success(w, http.StatusOK, "Delegable administrators fetched", delegableList{
		Users: rows[s:e], Total: total, Page: jsNumber(page), PageSize: jsNumber(pageSize),
		TotalPages: jsNumber(math.Ceil(float64(total) / pageSize)),
	})
}

// ---- R4, R5 the pending permission-setup queue --------------------------------------------

const maxPending = 500 // MAX_PENDING (8F plan §8 #17: truncates silently)

type setupTarget struct {
	summary
	CountryName *string `json:"countryName"`
}

type visibleSetup struct {
	OpenedAt httpx.Time `json:"openedAt"`
	classification
	Target setupTarget `json:"target"`
}

type laneCounts struct {
	Total      int `json:"total"`
	Attention  int `json:"attention"`
	Department int `json:"department"`
	Recovery   int `json:"recovery"`
	Oversight  int `json:"oversight"`
}

func (h *Reads) visibleSetups(ctx context.Context, a Actor) ([]visibleSetup, error) {
	b := &sqlb{}
	pending := b.p("PENDING")
	scope := inScopeWhere(b, `"j0"`, a.Scope)
	sql := `SELECT "AdminPermissionSetup"."adminUserId", "AdminPermissionSetup"."openedAt" FROM "AdminPermissionSetup" LEFT JOIN "AdminUser" AS "j0" ON ("j0"."id") = ("AdminPermissionSetup"."adminUserId") WHERE ("AdminPermissionSetup"."status" = CAST(` +
		pending + `::text AS "AdminPermissionSetupStatus") AND (` + scope + ` AND "j0"."id" <> ` + b.p(a.ID) +
		` AND "j0"."status" <> CAST(` + b.p(statusDeactivated) + `::text AS "AdminUserStatus") AND ("j0"."id" IS NOT NULL))) ORDER BY "AdminPermissionSetup"."openedAt" ASC LIMIT ` +
		b.p(maxPending) + ` OFFSET ` + b.p(0)
	type pendingRow struct {
		user     string
		openedAt time.Time
	}
	var rows []pendingRow
	if err := each(ctx, h.DB, sql, b.args, func(r pgxRows) error {
		var x pendingRow
		if err := r.Scan(&x.user, &x.openedAt); err != nil {
			return err
		}
		rows = append(rows, x)
		return nil
	}); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, len(rows))
	for i, x := range rows {
		ids[i] = x.user
	}
	users, err := queryUsers(ctx, h.DB, `SELECT `+userColumns+` FROM "AdminUser" WHERE "AdminUser"."id" = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	g, err := load(ctx, h.DB, users, include{pools: true, grants: true, setups: true})
	if err != nil {
		return nil, err
	}
	byID := map[string]*userRow{}
	var roleNames []string
	for _, u := range users {
		byID[u.ID] = u
		if role := g.role(u); role != nil && !slices.Contains(roleNames, role.Name) {
			roleNames = append(roleNames, role.Name)
		}
	}
	cands, err := delegates(ctx, h.DB, roleNames)
	if err != nil {
		return nil, err
	}
	var out []visibleSetup
	for _, x := range rows {
		u := byID[x.user]
		if u == nil {
			continue
		}
		t := g.targetOf(u)
		c := classifySetup(a, t, g.poolOf(u), departmentStaffed(cands, t))
		if c == nil {
			continue
		}
		out = append(out, visibleSetup{OpenedAt: httpx.Time(x.openedAt), classification: *c,
			Target: setupTarget{summary: g.summaryOf(u), CountryName: g.firstCountryName(u)}})
	}
	return out, nil
}

// delegates are the potential department delegates of the given roles:
// effectivelyHoldsWhere(MANAGE) (active; an active grant of the key; the key
// in the role's current pool; a scope row of a tier the role allows, its area
// active) — as candidates with their raw scope.
func delegates(ctx context.Context, db store.DB, roleNames []string) ([]candidate, error) {
	if len(roleNames) == 0 {
		return nil, nil
	}
	sql := `SELECT u."id", r."name", s."scopeType"::text, s."countryId", s."marketplaceAreaId", ma."countryId",
       COALESCE(ma."authorizedAt" IS NOT NULL, false), COALESCE(ma."retiredAt" IS NOT NULL, false)
FROM "AdminUser" u
JOIN "AdminRole" r ON r."id" = u."roleId"
LEFT JOIN "AdminUserScope" s ON s."adminUserId" = u."id"
LEFT JOIN "MarketplaceArea" ma ON ma."id" = s."marketplaceAreaId"
WHERE u."status" = 'active' AND r."name" = ANY($1)
  AND EXISTS (SELECT 1 FROM "AdminUserPermission" g JOIN "AdminPermission" p ON p."id" = g."permissionId"
              WHERE g."adminUserId" = u."id" AND p."key" = $2 AND p."isActive")
  AND EXISTS (SELECT 1 FROM "AdminRolePermission" rp JOIN "AdminPermission" p ON p."id" = rp."permissionId"
              WHERE rp."roleId" = r."id" AND p."key" = $2 AND p."isActive")`
	type row struct {
		role  string
		scope admin.ScopeRow
	}
	byUser := map[string][]row{}
	var order []string
	err := each(ctx, db, sql, []any{roleNames, string(manageKey)}, func(r pgxRows) error {
		var id, role string
		var st, country, area, areaCountry *string
		var authorized, retired bool
		if err := r.Scan(&id, &role, &st, &country, &area, &areaCountry, &authorized, &retired); err != nil {
			return err
		}
		if _, seen := byUser[id]; !seen {
			order = append(order, id)
			byUser[id] = nil
		}
		if st != nil {
			byUser[id] = append(byUser[id], row{role: role, scope: admin.ScopeRow{ScopeType: *st, CountryID: deref(country),
				MarketplaceAreaID: deref(area), AreaCountryID: deref(areaCountry), AreaAuthorized: authorized, AreaRetired: retired}})
		} else {
			byUser[id] = append(byUser[id], row{role: role})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []candidate
	for _, id := range order {
		rs := byUser[id]
		role := rs[0].role
		var scopes []admin.ScopeRow
		ok := false
		for _, x := range rs {
			if x.scope.ScopeType == "" {
				continue
			}
			scopes = append(scopes, x.scope)
			// the rule's scope clause: a tier the role allows, and no area or an
			// authorized, non-retired one
			if slices.Contains(admin.AllowedTiers(role), admin.Tier(x.scope.ScopeType)) &&
				(x.scope.MarketplaceAreaID == "" || (x.scope.AreaAuthorized && !x.scope.AreaRetired)) {
				ok = true
			}
		}
		if !ok {
			continue
		}
		s, valid := admin.DeriveScope(scopes)
		out = append(out, candidate{ID: id, Role: role, Scope: scopeFrom(s, valid)})
	}
	return out, nil
}

func countsOf(setups []visibleSetup) laneCounts {
	c := laneCounts{Total: len(setups)}
	for _, s := range setups {
		if s.Attention {
			c.Attention++
		}
		switch s.Lane {
		case LaneDepartment:
			c.Department++
		case LaneRecovery:
			c.Recovery++
		case LaneOversight:
			c.Oversight++
		}
	}
	return c
}

// SetupSummary serves GET /api/admin/v1/users/permission-setup/summary.
func (h *Reads) SetupSummary(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	setups, err := h.visibleSetups(r.Context(), a)
	if err != nil {
		return err
	}
	c := countsOf(setups)
	return httpx.Success(w, http.StatusOK, "Pending permission setup summary fetched", struct {
		Total     int `json:"total"`
		Attention int `json:"attention"`
	}{c.Total, c.Attention})
}

type setupPage struct {
	Setups     []visibleSetup `json:"setups"`
	Total      int            `json:"total"`
	Page       jsNumber       `json:"page"`
	PageSize   jsNumber       `json:"pageSize"`
	TotalPages jsNumber       `json:"totalPages"`
	Counts     laneCounts     `json:"counts"`
}

// Setups serves GET /api/admin/v1/users/permission-setup (listPermissionSetups).
func (h *Reads) Setups(w http.ResponseWriter, r *http.Request) error {
	a, _ := actorOf(r)
	var lane Lane
	if v, ok := r.URL.Query()["lane"]; ok && len(v) == 1 && slices.Contains(lanes, Lane(v[0])) {
		lane = Lane(v[0])
	}
	page, pageSize := 1.0, 20.0
	if v, ok := queryInt(r, "page", 10); ok {
		page = v
	}
	if v, ok := queryInt(r, "pageSize", 10); ok {
		pageSize = v
	}
	page = math.Max(1, jsTruthyNumber(math.Trunc(page), 1))
	pageSize = math.Min(100, math.Max(1, jsTruthyNumber(math.Trunc(pageSize), 20)))

	setups, err := h.visibleSetups(r.Context(), a)
	if err != nil {
		return err
	}
	rows := setups
	if lane != "" {
		rows = nil
		for _, s := range setups {
			if s.Lane == lane {
				rows = append(rows, s)
			}
		}
	}
	s, e := jsSlice(len(rows), (page-1)*pageSize, page*pageSize)
	out := setupPage{Setups: append([]visibleSetup{}, rows[s:e]...), Total: len(rows), Page: jsNumber(page),
		PageSize: jsNumber(pageSize), TotalPages: jsNumber(math.Max(1, math.Ceil(float64(len(rows))/pageSize))),
		Counts: countsOf(setups)}
	return httpx.Success(w, http.StatusOK, "Pending permission setups fetched", out)
}
