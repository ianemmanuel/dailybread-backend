package identity

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The identity reads, as the statements Prisma sends for the Express
// service's findMany/findUnique + include calls (captured from Prisma's query
// log, 8F-1): one statement for the parent rows, then one per relation,
// "WHERE <fk> IN (<parent ids>)" with no ORDER BY. Related rows therefore come
// back in the order Postgres yields for exactly these statements, which is the
// order Express returns them in (grants, scope rows). Change them together
// with Express, never alone. Read-only: Express writes these tables until 8F-2.

// SystemUserID is the seeded system actor (Express SYSTEM_USER_ID), never
// listed or shown.
const SystemUserID = "00000000-0000-0000-0000-000000000001"

// userColumns are AdminUser's scalars in Prisma's (schema) order.
const userColumns = `"AdminUser"."id", "AdminUser"."externalAuthId", "AdminUser"."roleId", "AdminUser"."email",
 "AdminUser"."firstName", "AdminUser"."middleName", "AdminUser"."lastName", "AdminUser"."employeeId",
 "AdminUser"."status"::text, "AdminUser"."invitationExpiresAt", "AdminUser"."isActive", "AdminUser"."createdById",
 "AdminUser"."invitationSentCount", "AdminUser"."invitationSentAt", "AdminUser"."invitationSentById",
 "AdminUser"."lastSeenAt", "AdminUser"."deactivatedAt", "AdminUser"."deactivationReason", "AdminUser"."createdAt",
 "AdminUser"."updatedAt", "AdminUser"."reviewAvailability"::text, "AdminUser"."unavailableFrom",
 "AdminUser"."unavailableUntil", "AdminUser"."unavailableReason"`

// userRow is an AdminUser row as Prisma serialises it (schema field order),
// minus externalAuthId.
type userRow struct {
	ID string `json:"id"`
	// ExternalAuthID (the Clerk user id) is never served: no client reads it,
	// and it is an identifier of another system (8F plan §8 #12, recon 05 PR A).
	ExternalAuthID      *string     `json:"-"`
	RoleID              *string     `json:"roleId"`
	Email               string      `json:"email"`
	FirstName           string      `json:"firstName"`
	MiddleName          *string     `json:"middleName"`
	LastName            string      `json:"lastName"`
	EmployeeID          *string     `json:"employeeId"`
	Status              string      `json:"status"`
	InvitationExpiresAt *httpx.Time `json:"invitationExpiresAt"`
	IsActive            bool        `json:"isActive"`
	CreatedByID         *string     `json:"createdById"`
	InvitationSentCount int         `json:"invitationSentCount"`
	InvitationSentAt    *httpx.Time `json:"invitationSentAt"`
	InvitationSentByID  *string     `json:"invitationSentById"`
	LastSeenAt          *httpx.Time `json:"lastSeenAt"`
	DeactivatedAt       *httpx.Time `json:"deactivatedAt"`
	DeactivationReason  *string     `json:"deactivationReason"`
	CreatedAt           httpx.Time  `json:"createdAt"`
	UpdatedAt           httpx.Time  `json:"updatedAt"`
	ReviewAvailability  string      `json:"reviewAvailability"`
	UnavailableFrom     *httpx.Time `json:"unavailableFrom"`
	UnavailableUntil    *httpx.Time `json:"unavailableUntil"`
	UnavailableReason   *string     `json:"unavailableReason"`
}

func scanUser(row pgx.Row) (*userRow, error) {
	var u userRow
	var invExp, invSent, seen, deact, from, until *time.Time
	var created, updated time.Time
	err := row.Scan(&u.ID, &u.ExternalAuthID, &u.RoleID, &u.Email, &u.FirstName, &u.MiddleName, &u.LastName,
		&u.EmployeeID, &u.Status, &invExp, &u.IsActive, &u.CreatedByID, &u.InvitationSentCount, &invSent,
		&u.InvitationSentByID, &seen, &deact, &u.DeactivationReason, &created, &updated, &u.ReviewAvailability,
		&from, &until, &u.UnavailableReason)
	if err != nil {
		return nil, err
	}
	u.InvitationExpiresAt, u.InvitationSentAt, u.LastSeenAt = jsTime(invExp), jsTime(invSent), jsTime(seen)
	u.DeactivatedAt, u.UnavailableFrom, u.UnavailableUntil = jsTime(deact), jsTime(from), jsTime(until)
	u.CreatedAt, u.UpdatedAt = httpx.Time(created), httpx.Time(updated)
	return &u, nil
}

func jsTime(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

type roleRow struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName"`
	Description *string    `json:"description"`
	CreatedAt   httpx.Time `json:"createdAt"`
}

type permRow struct {
	ID          string  `json:"id"`
	Key         string  `json:"key"`
	Module      string  `json:"module"`
	Description *string `json:"description"`
	IsActive    bool    `json:"isActive"`
}

type grantRow struct {
	ID           string     `json:"id"`
	AdminUserID  string     `json:"adminUserId"`
	PermissionID string     `json:"permissionId"`
	GrantedByID  string     `json:"grantedById"`
	GrantedAt    httpx.Time `json:"grantedAt"`
	perm         *permRow   // the definition; nil when missing (an FK makes that impossible)
}

type scopeRow struct {
	ID                string
	AdminUserID       string
	ScopeType         string
	CountryID         *string
	MarketplaceAreaID *string
}

// areaRow is a MARKET scope's area: what authorization needs (country,
// lifecycle) and its operations name for the ERP.
type areaRow struct {
	ID, CountryID, Name string
	Authorized, Retired bool
}

// status is the area's lifecycle as the ERP shows it.
func (a areaRow) status() string {
	switch {
	case a.Retired:
		return "RETIRED"
	case a.Authorized:
		return "AUTHORIZED"
	}
	return "DRAFT"
}

type countryRow struct {
	ID, Name, Code string
}

// adminRef is ADMIN_REF_SELECT: {id, firstName, lastName, email}.
type adminRef struct {
	ID        string `json:"id"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
}

type setupRow struct {
	AdminUserID  string
	Status       string
	OpenedAt     time.Time
	ResolvedAt   *time.Time
	ResolvedByID *string
}

// include says which relations a read loads (the Express include it mirrors).
type include struct {
	pools      bool // role.permissions.permission (SUBJECT/OPTIONS/DETAIL)
	grants     bool // permissions.permission
	setups     bool // permissionSetup (with resolvedBy unless setupStatus)
	refs       bool // createdBy, invitationSentBy (DETAIL)
	setupShort bool // permissionSetup: { status } only (the list)
}

// graph is a set of AdminUser rows with the relations one read loaded.
type graph struct {
	users     []*userRow
	roles     map[string]*roleRow
	pools     map[string][]permRow // roleId → its pool definitions
	grants    map[string][]grantRow
	scopes    map[string][]scopeRow
	areas     map[string]areaRow
	countries map[string]countryRow
	setups    map[string]*setupRow
	refs      map[string]adminRef
}

// sqlb collects positional arguments for a statement being built.
type sqlb struct{ args []any }

func (b *sqlb) p(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

// inScopeWhere is adminsInScopeWhere as Prisma renders it, on the AdminUser
// reference u ("AdminUser" or a join alias). nil scope: nothing.
func inScopeWhere(b *sqlb, u string, s *ResolvedScope) string {
	if s == nil {
		return "FALSE"
	}
	notSystem := fmt.Sprintf(`%s."id" <> %s`, u, b.p(SystemUserID))
	switch s.Tier {
	case "GLOBAL":
		return notSystem
	case "COUNTRY":
		// A MARKET row's "countryId" is its area's own (composite foreign
		// key), so a country contains its markets without reading the area.
		if s.CountryID == nil || *s.CountryID == "" {
			return "FALSE"
		}
		return fmt.Sprintf(`(%s AND EXISTS(SELECT 1 FROM "AdminUserScope" AS "t0" WHERE "t0"."scopeType" IN ('COUNTRY', 'MARKET') AND "t0"."countryId" = %s AND "t0"."adminUserId" = %s."id"))`,
			notSystem, b.p(*s.CountryID), u)
	case "MARKET":
		if s.MarketplaceAreaID == nil || *s.MarketplaceAreaID == "" {
			return "FALSE"
		}
		return fmt.Sprintf(`(%s AND EXISTS(SELECT 1 FROM "AdminUserScope" AS "t0" WHERE "t0"."scopeType" = 'MARKET' AND "t0"."marketplaceAreaId" = %s AND "t0"."adminUserId" = %s."id"))`,
			notSystem, b.p(*s.MarketplaceAreaID), u)
	}
	return "FALSE"
}

// searchWhere is the insensitive "contains" OR over cols, as Prisma renders
// it: ILIKE with the term between '%', its own wildcards left as they are.
func searchWhere(b *sqlb, term string, cols ...string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = fmt.Sprintf(`"AdminUser"."%s" ILIKE %s`, c, b.p("%"+term+"%"))
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// queryUsers runs a parent statement selecting userColumns.
func queryUsers(ctx context.Context, db store.DB, sql string, args ...any) ([]*userRow, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*userRow
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// userByID is findUnique({ where: { id } }).
func userByID(ctx context.Context, db store.DB, id string) (*userRow, error) {
	us, err := queryUsers(ctx, db, `SELECT `+userColumns+` FROM "AdminUser" WHERE ("AdminUser"."id" = $1 AND 1=1) LIMIT $2 OFFSET $3`, id, 1, 0)
	if err != nil || len(us) == 0 {
		return nil, err
	}
	return us[0], nil
}

// uniq returns the non-empty values in first-seen order, as Prisma collects
// the keys of a relation load.
func uniq(vals ...*string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		if v != nil && !seen[*v] {
			seen[*v] = true
			out = append(out, *v)
		}
	}
	return out
}

// load fetches the relations of users that inc asks for.
func load(ctx context.Context, db store.DB, users []*userRow, inc include) (*graph, error) {
	g := &graph{users: users, roles: map[string]*roleRow{}, pools: map[string][]permRow{},
		grants: map[string][]grantRow{}, scopes: map[string][]scopeRow{}, areas: map[string]areaRow{},
		countries: map[string]countryRow{}, setups: map[string]*setupRow{}, refs: map[string]adminRef{}}
	if len(users) == 0 {
		return g, nil
	}
	ids := make([]*string, len(users))
	roleIDs := make([]*string, len(users))
	var refIDs []*string
	for i, u := range users {
		ids[i], roleIDs[i] = &u.ID, u.RoleID
		refIDs = append(refIDs, u.CreatedByID, u.InvitationSentByID)
	}
	userIDs := uniq(ids...)

	if err := each(ctx, db, `SELECT "id", "name", "displayName", "description", "createdAt" FROM "AdminRole" WHERE "id" = ANY($1)`,
		[]any{uniq(roleIDs...)}, func(r pgx.Rows) error {
			var x roleRow
			var at time.Time
			if err := r.Scan(&x.ID, &x.Name, &x.DisplayName, &x.Description, &at); err != nil {
				return err
			}
			x.CreatedAt = httpx.Time(at)
			g.roles[x.ID] = &x
			return nil
		}); err != nil {
		return nil, err
	}

	if inc.pools && len(g.roles) > 0 {
		type rp struct{ role, perm string }
		var links []rp
		if err := each(ctx, db, `SELECT "roleId", "permissionId" FROM "AdminRolePermission" WHERE "roleId" = ANY($1)`,
			[]any{uniq(roleIDs...)}, func(r pgx.Rows) error {
				var x rp
				if err := r.Scan(&x.role, &x.perm); err != nil {
					return err
				}
				links = append(links, x)
				return nil
			}); err != nil {
			return nil, err
		}
		permIDs := make([]*string, len(links))
		for i := range links {
			permIDs[i] = &links[i].perm
		}
		defs, err := permissions(ctx, db, uniq(permIDs...))
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			if p, ok := defs[l.perm]; ok {
				g.pools[l.role] = append(g.pools[l.role], p)
			}
		}
	}

	if inc.grants {
		var all []grantRow
		if err := each(ctx, db, `SELECT "id", "adminUserId", "permissionId", "grantedById", "grantedAt" FROM "AdminUserPermission" WHERE "adminUserId" = ANY($1)`,
			[]any{userIDs}, func(r pgx.Rows) error {
				var x grantRow
				var at time.Time
				if err := r.Scan(&x.ID, &x.AdminUserID, &x.PermissionID, &x.GrantedByID, &at); err != nil {
					return err
				}
				x.GrantedAt = httpx.Time(at)
				all = append(all, x)
				return nil
			}); err != nil {
			return nil, err
		}
		permIDs := make([]*string, len(all))
		for i := range all {
			permIDs[i] = &all[i].PermissionID
		}
		defs, err := permissions(ctx, db, uniq(permIDs...))
		if err != nil {
			return nil, err
		}
		for _, x := range all {
			if p, ok := defs[x.PermissionID]; ok {
				x.perm = &p
			}
			g.grants[x.AdminUserID] = append(g.grants[x.AdminUserID], x)
		}
	}

	var areaIDs, countryIDs []*string
	if err := each(ctx, db, `SELECT "id", "adminUserId", "scopeType"::text, "countryId", "marketplaceAreaId" FROM "AdminUserScope" WHERE "adminUserId" = ANY($1)`,
		[]any{userIDs}, func(r pgx.Rows) error {
			var x scopeRow
			if err := r.Scan(&x.ID, &x.AdminUserID, &x.ScopeType, &x.CountryID, &x.MarketplaceAreaID); err != nil {
				return err
			}
			g.scopes[x.AdminUserID] = append(g.scopes[x.AdminUserID], x)
			areaIDs, countryIDs = append(areaIDs, x.MarketplaceAreaID), append(countryIDs, x.CountryID)
			return nil
		}); err != nil {
		return nil, err
	}
	if ids := uniq(areaIDs...); len(ids) > 0 {
		if err := each(ctx, db, `SELECT "id", "countryId", "name", "authorizedAt" IS NOT NULL, "retiredAt" IS NOT NULL FROM "MarketplaceArea" WHERE "id" = ANY($1)`,
			[]any{ids}, func(r pgx.Rows) error {
				var x areaRow
				if err := r.Scan(&x.ID, &x.CountryID, &x.Name, &x.Authorized, &x.Retired); err != nil {
					return err
				}
				g.areas[x.ID] = x
				return nil
			}); err != nil {
			return nil, err
		}
	}
	if ids := uniq(countryIDs...); len(ids) > 0 {
		if err := each(ctx, db, `SELECT "id", "name", "code" FROM "Country" WHERE "id" = ANY($1)`,
			[]any{ids}, func(r pgx.Rows) error {
				var x countryRow
				if err := r.Scan(&x.ID, &x.Name, &x.Code); err != nil {
					return err
				}
				g.countries[x.ID] = x
				return nil
			}); err != nil {
			return nil, err
		}
	}

	if inc.setups || inc.setupShort {
		if err := each(ctx, db, `SELECT "adminUserId", "status"::text, "openedAt", "resolvedAt", "resolvedById" FROM "AdminPermissionSetup" WHERE "adminUserId" = ANY($1)`,
			[]any{userIDs}, func(r pgx.Rows) error {
				var x setupRow
				if err := r.Scan(&x.AdminUserID, &x.Status, &x.OpenedAt, &x.ResolvedAt, &x.ResolvedByID); err != nil {
					return err
				}
				g.setups[x.AdminUserID] = &x
				refIDs = append(refIDs, x.ResolvedByID)
				return nil
			}); err != nil {
			return nil, err
		}
	}
	if inc.refs || inc.setups {
		if ids := uniq(refIDs...); len(ids) > 0 {
			if err := each(ctx, db, `SELECT "id", "firstName", "lastName", "email" FROM "AdminUser" WHERE "id" = ANY($1)`,
				[]any{ids}, func(r pgx.Rows) error {
					var x adminRef
					if err := r.Scan(&x.ID, &x.FirstName, &x.LastName, &x.Email); err != nil {
						return err
					}
					g.refs[x.ID] = x
					return nil
				}); err != nil {
				return nil, err
			}
		}
	}
	return g, nil
}

func permissions(ctx context.Context, db store.DB, ids []string) (map[string]permRow, error) {
	out := map[string]permRow{}
	if len(ids) == 0 {
		return out, nil
	}
	err := each(ctx, db, `SELECT "id", "key", "module", "description", "isActive" FROM "AdminPermission" WHERE "id" = ANY($1)`,
		[]any{ids}, func(r pgx.Rows) error {
			var x permRow
			if err := r.Scan(&x.ID, &x.Key, &x.Module, &x.Description, &x.IsActive); err != nil {
				return err
			}
			out[x.ID] = x
			return nil
		})
	return out, err
}

// each runs sql and calls fn for every row.
func each(ctx context.Context, db store.DB, sql string, args []any, fn func(pgx.Rows) error) error {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type pgxRows = pgx.Rows
