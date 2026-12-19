package main

import (
	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"

	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The 8F-1 identity reads (8F plan §1.1 R1-R8): every route, for every admin
// actor the session cases create plus four identity admins, against a set of
// target admins (rows only, no Clerk user) covering every status, setup
// state and lane, scope shape and stale grant. Each request goes to Express
// and to Go with the same token; the bodies must be the same bytes.
//
// One declared normalisation (8F plan §5): Express writes the calling admin's
// lastSeenAt and updatedAt fire-and-forget on every request, so where an
// actor's own row appears in a body those two values race. They are
// compared as "present" only on objects whose id is a fixture actor; every
// other byte must match.

const (
	permManage  = "admin_users:permissions:manage"
	permRecover = "admin_users:permissions:recover"
	permRead    = "admin_users:profiles:read"
	systemUser  = "00000000-0000-0000-0000-000000000001"
)

type identityFixtures struct {
	roles   map[string]string // name → id
	actors  []*tcase          // signed-in admins that call the routes
	targets []string          // target admin row ids, in creation order
	marker  string            // the inactive marker permission's key
}

func (r *runner) loadRoles() (map[string]string, error) {
	roles := map[string]string{}
	rows, err := r.fx.db.Query(r.ctx, `SELECT "name", "id" FROM "AdminRole"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			return nil, err
		}
		roles[n] = id
	}
	return roles, rows.Err()
}

// grant gives an admin the permissions named (all of the role's pool when
// keys is nil and roleID is set), recording every row.
func (r *runner) grant(adminID, grantor, roleID string, keys []string) error {
	var sql string
	var args []any
	if keys == nil {
		sql = `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
			SELECT $1, rp."permissionId", $2 FROM "AdminRolePermission" rp WHERE rp."roleId" = $3 RETURNING "id"`
		args = []any{adminID, grantor, roleID}
	} else {
		sql = `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
			SELECT $1, p."id", $2 FROM "AdminPermission" p WHERE p."key" = ANY($3) RETURNING "id"`
		args = []any{adminID, grantor, keys}
	}
	rows, err := r.fx.db.Query(r.ctx, sql, args...)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, g := range ids {
		if err := r.fx.m.addRow("AdminUserPermission", g); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) scope(adminID, tier, country, area string) error {
	var c, a any
	if country != "" {
		c = country
	}
	if area != "" {
		a = area
	}
	_, err := r.ins("AdminUserScope", []string{"adminUserId", "scopeType", "countryId", "marketplaceAreaId"}, adminID, tier, c, a)
	return err
}

// identity creates the identity actors and the targets. It runs after
// admins(), whose cases are actors too.
func (r *runner) identity() error {
	roles, err := r.loadRoles()
	if err != nil {
		return err
	}
	ix := &identityFixtures{roles: roles}
	r.ix = ix

	// The inactive marker permission: granted to a target, never in a pool.
	ix.marker = "sessiondiff:" + r.marker + ":inactive"
	if _, err := r.ins("AdminPermission", []string{"key", "module", "description", "isActive"},
		ix.marker, "sessiondiff", nil, false); err != nil {
		return err
	}

	// ---- the identity actors (signed in) ----
	type actorSpec struct {
		name, role, tier string
		keys             []string // nil = the whole pool
	}
	for _, s := range []actorSpec{
		{"id-global", "identity_admin", "GLOBAL", nil},
		{"id-manage", "identity_admin", "COUNTRY", []string{permManage}},
		{"id-recover", "identity_admin", "COUNTRY", []string{permRecover, permRead}},
		{"id-reader", "identity_admin", "COUNTRY", []string{permRead}},
	} {
		c := &tcase{name: "admin-" + s.name, realm: harness.Admin}
		id, err := r.ins("AdminUser", []string{"email", "firstName", "lastName", "status", "isActive", "roleId", "employeeId"},
			r.email(c.name), "Ident", s.name, "active", true, roles[s.role], "EMP-"+s.name)
		if err != nil {
			return err
		}
		c.rowID = id
		if err := r.grant(id, id, roles[s.role], s.keys); err != nil {
			return err
		}
		country := ""
		if s.tier == "COUNTRY" {
			country = r.country
		}
		if err := r.scope(id, s.tier, country, ""); err != nil {
			return err
		}
		if err := r.user(c); err != nil {
			return err
		}
		if err := r.fx.update(r.ctx, "AdminUser", id, `"externalAuthId" = $2`, c.clerkID); err != nil {
			return err
		}
	}
	// Every admin case is an actor, but admin-country-quiet: it is scoped to
	// the seeded Kenya, whose real admins may be in use while the run goes on.
	for _, c := range r.cases {
		if c.realm == harness.Admin && c.name != "admin-country-quiet" {
			ix.actors = append(ix.actors, c)
		}
	}

	// ---- the targets (rows only) ----
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	ts := func(minutes int) string {
		return base.Add(time.Duration(minutes) * time.Minute).Format("2006-01-02 15:04:05.000")
	}
	grantor := r.countryAdmin
	type targetSpec struct {
		name, role, status  string
		tier, country, area string
		// minutes after base. No two are equal: Postgres orders rows that tie
		// on the ORDER BY key by where they sit in the heap, and Express's own
		// lastSeenAt write moves the actor's row on every request, so tied
		// rows come back in either order from Express itself (8F-1 run 2).
		// Go sends Prisma's statements, and leaves ties to Postgres the same way.
		created int
		setup   string // "" none, PENDING, COMPLETED, CANCELLED
		opened  int
		grants  []string // nil = none; "pool" = the whole pool
		extra   map[string]any
	}
	ke, xc := r.kenya, r.country
	specs := []targetSpec{
		{name: "t-pending", role: "merchant_ops", status: "pending", tier: "COUNTRY", country: xc, created: 1, setup: "PENDING", opened: 1,
			extra: map[string]any{"employeeId": "EMP-T1", "middleName": "M"}},
		{name: "t-invited-expired", role: "merchant_ops", status: "invited", tier: "MARKET", country: xc, area: r.areaA, created: 2, setup: "PENDING", opened: 2,
			extra: map[string]any{"invitationExpiresAt": ts(-60), "invitationSentCount": 2, "invitationSentAt": ts(-90), "invitationSentById": grantor, "createdById": grantor}},
		{name: "t-active-finance", role: "finance", status: "active", tier: "COUNTRY", country: xc, created: 3, setup: "COMPLETED", opened: 3,
			grants: []string{"pool", "merchants:accounts:ban", "@marker"},
			extra:  map[string]any{"reviewAvailability": "UNAVAILABLE", "unavailableFrom": ts(0), "unavailableUntil": ts(600), "unavailableReason": "Leave", "isActive": true}},
		{name: "t-suspended-care", role: "customer_care", status: "suspended", tier: "MARKET", country: xc, area: r.areaB, created: 4, setup: "PENDING", opened: 4},
		{name: "t-deactivated", role: "merchant_ops", status: "deactivated", tier: "COUNTRY", country: xc, created: 5, setup: "CANCELLED", opened: 5, grants: []string{"pool"},
			extra: map[string]any{"deactivatedAt": ts(30), "deactivationReason": "Left"}},
		{name: "t-no-role", status: "active", tier: "COUNTRY", country: xc, created: 14, setup: "PENDING", opened: 13, extra: map[string]any{"isActive": true}},
		{name: "t-no-scope", role: "merchant_ops", status: "active", created: 6, setup: "PENDING", opened: 6, extra: map[string]any{"isActive": true}},
		{name: "t-super", role: "super_admin", status: "active", tier: "GLOBAL", created: 7, setup: "PENDING", opened: 7, extra: map[string]any{"isActive": true}},
		{name: "t-kenya", role: "merchant_ops", status: "active", tier: "COUNTRY", country: ke, created: 8, setup: "PENDING", opened: 8, extra: map[string]any{"isActive": true}},
		{name: "t-draft-market", role: "merchant_ops", status: "active", tier: "MARKET", country: xc, area: r.areaC, created: 9, setup: "PENDING", opened: 9, extra: map[string]any{"isActive": true}},
		{name: "t-global-invited", role: "merchant_ops", status: "invited", tier: "GLOBAL", created: 10, setup: "PENDING", opened: 10},
		{name: "t-identity", role: "identity_admin", status: "active", tier: "COUNTRY", country: xc, created: 11, setup: "PENDING", opened: 11, grants: []string{permRead},
			extra: map[string]any{"isActive": true}},
		{name: "t-identity-market", role: "identity_admin", status: "active", tier: "MARKET", country: xc, area: r.areaA, created: 12, extra: map[string]any{"isActive": true}},
		{name: "t-finance-market", role: "finance", status: "active", tier: "MARKET", country: xc, area: r.areaA, created: 13, setup: "PENDING", opened: 12,
			grants: []string{"finance:discounts:read"}, extra: map[string]any{"isActive": true}},
	}
	for _, s := range specs {
		cols := []string{"email", "firstName", "lastName", "status", "createdAt", "updatedAt"}
		vals := []any{r.email(s.name), "Target", strings.TrimPrefix(s.name, "t-"), s.status, ts(s.created), ts(s.created)}
		if s.role != "" {
			cols, vals = append(cols, "roleId"), append(vals, roles[s.role])
		}
		keys := make([]string, 0, len(s.extra))
		for k := range s.extra {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			cols, vals = append(cols, k), append(vals, s.extra[k])
		}
		id, err := r.ins("AdminUser", cols, vals...)
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		ix.targets = append(ix.targets, id)
		if s.tier != "" {
			if err := r.scope(id, s.tier, s.country, s.area); err != nil {
				return err
			}
		}
		var named []string
		for _, g := range s.grants {
			switch g {
			case "pool":
				if err := r.grant(id, grantor, roles[s.role], nil); err != nil {
					return err
				}
			case "@marker":
				named = append(named, ix.marker)
			default:
				named = append(named, g)
			}
		}
		if len(named) > 0 {
			if err := r.grant(id, grantor, "", named); err != nil {
				return err
			}
		}
		if s.setup != "" {
			cols := []string{"adminUserId", "status", "openedAt"}
			vals := []any{id, s.setup, ts(s.opened)}
			if s.setup != "PENDING" {
				cols, vals = append(cols, "resolvedAt", "resolvedById"), append(vals, ts(s.opened+30), grantor)
			}
			if _, err := r.ins("AdminPermissionSetup", cols, vals...); err != nil {
				return fmt.Errorf("%s setup: %w", s.name, err)
			}
		}
	}
	return nil
}

// identityRequests is every request each actor sends.
func (r *runner) identityRequests(self string) []string {
	ix := r.ix
	const u = "/api/admin/v1/users"
	q := []string{
		u + "/meta/roles",
		u + "/meta/roles/" + ix.roles["merchant_ops"] + "/pool",
		u + "/meta/roles/" + ix.roles["super_admin"] + "/pool",
		u + "/meta/roles/" + ix.roles["finance"] + "/pool",
		u + "/meta/roles/no-such-role/pool",
		u + "/permission-setup/summary",
	}
	for _, s := range []string{"", "mode=recovery", "mode=delegation", "mode=bogus", "search=" + r.marker, "search=%20Target%20",
		"page=2&pageSize=2", "page=0x2&pageSize=1", "page=abc", "pageSize=0", "page=-1", "pageSize=1.7", "pageSize=500", "page=&pageSize=", "page=1&page=2"} {
		q = append(q, u+"/delegable?"+s)
	}
	for _, s := range []string{"", "lane=department", "lane=recovery", "lane=oversight", "lane=bogus", "page=2&pageSize=1",
		"page=abc&pageSize=0", "page=1.7&pageSize=2.9", "page=-3", "pageSize=1000", "page=0x2&pageSize=1"} {
		q = append(q, u+"/permission-setup?"+s)
	}
	for _, s := range []string{"", "status=pending", "status=invited", "status=active", "status=suspended", "status=deactivated", "status=bogus",
		"search=" + r.marker, "search=%25", "search=_", "search=EMP-T1", "roleId=" + ix.roles["merchant_ops"], "countryId=" + r.country,
		"countryId=" + r.kenya, "status=active&countryId=" + r.country + "&search=" + r.marker, "page=2&pageSize=3", "page=abc",
		"pageSize=0", "pageSize=1000", "page=1.7", "page=-1", "page=0x2", "status=&search=", "status=active&status=invited"} {
		q = append(q, u+"?"+s)
	}
	q = append(q, u+"/")
	ids := append(append([]string{}, ix.targets...), self, systemUser, "no-such-admin")
	for _, id := range ids {
		q = append(q, u+"/"+url.PathEscape(id), u+"/"+url.PathEscape(id)+"/permission-options")
	}
	return q
}

var volatileFields = regexp.MustCompile(`"(lastSeenAt|updatedAt)":(null|"[^"]*")`)

// sameIdentityBody is byte equality, but for the declared normalisation.
func sameIdentityBody(e, g []byte, actors map[string]bool) bool {
	if string(e) == string(g) {
		return true
	}
	if volatileFields.ReplaceAllString(string(e), `"$1":0`) != volatileFields.ReplaceAllString(string(g), `"$1":0`) {
		return false
	}
	x, err1 := harness.ParseOrdered(e)
	y, err2 := harness.ParseOrdered(g)
	if err1 != nil || err2 != nil {
		return false
	}
	normalise(x, actors)
	normalise(y, actors)
	return len(harness.DiffNodes("$", x, y)) == 0
}

func normalise(n *harness.Node, actors map[string]bool) {
	if n.Kind == "object" {
		isActor := false
		for i, k := range n.Keys {
			if k == "id" && n.Vals[i].Kind == "string" && actors[n.Vals[i].Lit] {
				isActor = true
			}
		}
		for i, k := range n.Keys {
			if isActor && (k == "lastSeenAt" || k == "updatedAt") {
				n.Vals[i] = &harness.Node{Kind: "null"}
			}
		}
	}
	for _, c := range n.Vals {
		normalise(c, actors)
	}
}

// routeName groups a request for the summary.
func routeName(path string) string {
	p := strings.TrimPrefix(strings.SplitN(path, "?", 2)[0], "/api/admin/v1/users")
	switch {
	case p == "/meta/roles":
		return "R1 roles"
	case strings.HasPrefix(p, "/meta/roles/"):
		return "R2 role pool"
	case p == "/delegable":
		return "R3 delegable"
	case p == "/permission-setup":
		return "R4 setups"
	case p == "/permission-setup/summary":
		return "R5 setup summary"
	case strings.HasSuffix(p, "/permission-options"):
		return "R6 permission options"
	case p == "" || p == "/":
		return "R7 list"
	}
	return "R8 detail"
}

// compareIdentity sends every request for every actor; it reports each DIFF
// and a count per route.
//
// Express's identity code was deleted after the 8F-2 cutover (2026-12-07), so
// there is nothing left to compare against: when Express answers an identity
// read with its catch-all 404, the matrix is skipped and says so. It runs
// again by itself if the routes come back (a rollback).
func (r *runner) compareIdentity(ctx context.Context) (bool, error) {
	probe := r.ix.actors[0]
	ps, err := r.clerk[probe.realm].SignIn(probe.clerkID)
	if err != nil {
		return false, fmt.Errorf("%s sign-in: %w", probe.name, err)
	}
	ptok, err := ps.Token()
	if err != nil {
		return false, fmt.Errorf("%s token: %w", probe.name, err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.express+"/api/admin/v1/users", nil)
	req.Header.Set("Authorization", "Bearer "+ptok)
	if res, err := r.http.Do(req); err != nil {
		return false, fmt.Errorf("express identity probe: %w", err)
	} else {
		_ = res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			r.logf("identity reads (8F-1): skipped, Express no longer serves /api/admin/v1/users (deleted after the 8F-2 cutover)")
			return true, nil
		}
	}
	actors := map[string]bool{}
	for _, c := range r.ix.actors {
		actors[c.rowID] = true
	}
	type tally struct{ match, diff int }
	byRoute := map[string]*tally{}
	ok := true
	n := 0
	for _, c := range r.ix.actors {
		s, err := r.clerk[c.realm].SignIn(c.clerkID)
		if err != nil {
			return false, fmt.Errorf("%s sign-in: %w", c.name, err)
		}
		var tok string
		var minted time.Time
		for _, path := range r.identityRequests(c.rowID) {
			if time.Since(minted) > 30*time.Second {
				if tok, err = s.Token(); err != nil {
					return false, fmt.Errorf("%s token: %w", c.name, err)
				}
				minted = time.Now()
			}
			get := func(base string) (int, []byte, error) {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
				req.Header.Set("Authorization", "Bearer "+tok)
				res, err := r.http.Do(req)
				if err != nil {
					return 0, nil, err
				}
				defer func() { _ = res.Body.Close() }()
				b, err := io.ReadAll(res.Body)
				return res.StatusCode, b, err
			}
			es, eb, err := get(r.express)
			if err != nil {
				return false, fmt.Errorf("express %s: %w", routeName(path), err)
			}
			gs, gb, err := get(r.goURL)
			if err != nil {
				return false, fmt.Errorf("go %s: %w", routeName(path), err)
			}
			rt := routeName(path)
			if byRoute[rt] == nil {
				byRoute[rt] = &tally{}
			}
			if es == gs && sameIdentityBody(eb, gb, actors) {
				byRoute[rt].match++
				continue
			}
			ok = false
			byRoute[rt].diff++
			n++
			var diffs []string
			if es != gs {
				diffs = append(diffs, fmt.Sprintf("status %d vs %d", es, gs))
			}
			diffs = append(diffs, harness.JSONDiff(eb, gb)...)
			base := filepath.Join(r.out, fmt.Sprintf("%s-identity-%03d", r.marker, n))
			_ = os.WriteFile(base+".express.json", eb, 0o600)
			_ = os.WriteFile(base+".go.json", gb, 0o600)
			_ = os.WriteFile(base+".request.txt", []byte(c.name+" "+path+"\n"), 0o600)
			r.logf("DIFF %-29s %-22s #%03d %s", c.name, rt, n, strings.Join(diffs, "; "))
		}
	}
	names := make([]string, 0, len(byRoute))
	for k := range byRoute {
		names = append(names, k)
	}
	sort.Strings(names)
	r.logf("%-24s %6s %6s", "IDENTITY ROUTE", "MATCH", "DIFF")
	for _, k := range names {
		r.logf("%-24s %6d %6d", k, byRoute[k].match, byRoute[k].diff)
	}
	r.logf("  %d actors × %d requests", len(r.ix.actors), len(r.identityRequests("self")))
	return ok, nil
}
