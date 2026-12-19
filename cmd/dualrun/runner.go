package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

type runner struct {
	ctx        context.Context
	dev        *devDB
	clerk      *harness.Clerk
	m          *manifest
	marker     string
	out        string
	expressDir string

	fakeA, fakeB *fakeClerk
	hookSecret   string // both servers' CLERK_ADMIN_WEBHOOK_SECRET (this run's own)
	apiBin       string // the Go API binary (cmd/superadmin is built beside it)
	declared     declared
	excuse       string // the AuditLog action the current step's declared difference concerns
	urlA, urlB   string
	poolA, poolB *pgxpool.Pool
	servers      []*server
	known        map[string]map[string]bool // seed ids per table

	ids      map[string]string           // fixture name → AdminUser id (same on both sides)
	sessions map[string]*harness.Session // actor name → signed-in session
	actorIDs map[string]bool             // AdminUser ids of the actors
	country  string
	kenya    string
	areaA    string
	areaOff  string
	roles    map[string]string // role name → id
	geo      map[string]string // slice-4 country fixture (READY, BARE, …) → id

	sideA, sideB *side
	webhookDown  bool // the first actor's activation never arrived
	steps        int
	diffs        int
	declaredOK   int // steps equal under a declared difference
	retries      int
}

// side is one implementation: its base URL, database, fake Clerk and the
// windows of the steps it ran (for timestamp normalisation).
type side struct {
	name    string
	base    string
	pool    *pgxpool.Pool
	fake    *fakeClerk
	windows []window
	ids     symbols
	seenAL  map[string]bool // AuditLog ids already compared (snapshot + earlier steps)
	seenOB  map[string]bool // OutboxMessage ids already captured
}

func (r *runner) newSide(name string, port int, pool *pgxpool.Pool, fake *fakeClerk) *side {
	seen := map[string]bool{}
	for id := range r.known["AuditLog"] {
		seen[id] = true
	}
	ob := map[string]bool{}
	if rows, err := pool.Query(r.ctx, `SELECT "id" FROM "OutboxMessage"`); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ob[id] = true
			}
		}
		rows.Close()
	}
	return &side{name: name, base: fmt.Sprintf("http://127.0.0.1:%d", port), pool: pool, fake: fake,
		ids: symbols{sym: map[string]string{}}, seenAL: seen, seenOB: ob}
}

type window struct{ from, to time.Time }

func (r *runner) run(only string) (bool, error) {
	if err := r.fixtures(); err != nil {
		return false, fmt.Errorf("fixtures: %w", err)
	}
	log.Printf("fixtures: %d rows, %d Clerk users", len(r.m.Rows), len(r.m.Clerk))
	if err := r.snapshot(); err != nil {
		return false, fmt.Errorf("snapshot: %w", err)
	}
	var err error
	if r.fakeA, err = newFakeClerk(); err != nil {
		return false, err
	}
	if r.fakeB, err = newFakeClerk(); err != nil {
		return false, err
	}
	if err := r.startServers(); err != nil {
		return false, err
	}
	log.Printf("servers up: express :%d (copy A), go :%d (copy B)", expressPort, goPort)
	r.sideA = r.newSide("express", expressPort, r.poolA, r.fakeA)
	r.sideB = r.newSide("go", goPort, r.poolB, r.fakeB)

	ran := 0
	for _, sc := range r.scenarios() {
		if only != "" && sc.name != only {
			continue
		}
		ran++
		if why := r.retired(sc); why != "" {
			log.Printf("%-20s %s", sc.name, why)
			continue
		}
		for i, st := range sc.steps {
			ok, err := r.step(sc.name, st)
			if err != nil {
				return false, fmt.Errorf("%s / %s: %w", sc.name, st.name, err)
			}
			if !ok { // after one difference every later comparison means nothing (§3.2)
				log.Printf("%-20s stopped at step %d/%d", sc.name, i+1, len(sc.steps))
				return false, nil
			}
		}
		log.Printf("%-20s %d/%d steps equal", sc.name, len(sc.steps), len(sc.steps))
	}
	log.Printf("summary: %d step(s), %d equal, %d expected (a declared difference, checked), %d unexpected",
		r.steps, r.steps-r.declaredOK-r.diffs, r.declaredOK, r.diffs)
	log.Printf("§8 #1 retries (Express 409 CONCURRENT_MODIFICATION from its own lastSeenAt write): %d", r.retries)
	if ran == 0 {
		return false, fmt.Errorf("no scenario named %q", only)
	}
	return r.diffs == 0, nil
}

// ---- fixtures (dev database, before the snapshot) ---------------------------

func (r *runner) email(name string) string {
	return fmt.Sprintf("dualrun-%s-%s+clerk_test@example.com", r.marker, name)
}

func (r *runner) ins(table string, cols []string, vals ...any) (string, error) {
	if !fixtureTables[table] {
		return "", fmt.Errorf("refusing to write table %s", table)
	}
	ph, q := make([]string, len(cols)), make([]string, len(cols))
	for i, c := range cols {
		ph[i], q[i] = fmt.Sprintf("$%d", i+1), `"`+c+`"`
	}
	var id string
	sql := fmt.Sprintf(`INSERT INTO %q (%s) VALUES (%s) RETURNING %q`, table, strings.Join(q, ", "), strings.Join(ph, ", "), keyColumn(table))
	if err := r.dev.pool.QueryRow(r.ctx, sql, vals...).Scan(&id); err != nil {
		return "", fmt.Errorf("insert %s: %w", table, err)
	}
	return id, r.m.add(func() { r.m.Rows = append(r.m.Rows, rowEntry{Table: table, ID: id}) })
}

// adminSpec is one fixture admin. Actors get a Clerk user and sign in;
// targets are rows only.
type adminSpec struct {
	name, role, scope, country, area, status string
	actor, grants                            bool
	middle, employee                         any
	grantKeys                                []string // instead of the whole pool
	setup                                    string   // an AdminPermissionSetup row in this status
	external                                 bool     // linked to a made-up Clerk id (only the fake Clerk sees it)
	expires                                  string   // invitationExpiresAt: "past" or "future" (an hour either side of now)
}

func (r *runner) fixtures() error {
	m := r.marker
	var err error
	iamLive := iamRetired(r.expressDir) == ""
	if r.country, err = r.ins("Country",
		[]string{"name", "code", "currency", "currencyCode", "phoneCode", "slug", "status", "readyForCustomerOperations"},
		"Dualrun "+m, "Y"+strings.ToUpper(m), "KES", "KES", "+998", "dualrun-"+m, "ACTIVE", true); err != nil {
		return err
	}
	// A MARKET scope is a marketplace area (slice 13): one authorized, one
	// still a draft (an invalid scope). Far from any real area.
	square := `{"type":"Polygon","coordinates":[[[-170,-70],[-169.99,-70],[-169.99,-69.99],[-170,-69.99],[-170,-70]]]}`
	if r.areaA, err = r.ins("MarketplaceArea", []string{"countryId", "name", "publicName", "slug", "timezone", "boundaries", "authorizedAt"},
		r.country, "Dualton", "Dualton", "dualrun-"+m+"-dualton", "Africa/Nairobi", square, time.Now().UTC()); err != nil {
		return err
	}
	if r.areaOff, err = r.ins("MarketplaceArea", []string{"countryId", "name", "publicName", "slug", "timezone"},
		r.country, "Shutton", "Shutton", "dualrun-"+m+"-shutton", "Africa/Nairobi"); err != nil {
		return err
	}
	if err := r.dev.pool.QueryRow(r.ctx, `SELECT "id" FROM "Country" WHERE "code" = 'KE'`).Scan(&r.kenya); err != nil {
		return fmt.Errorf("the seeded KE country: %w", err)
	}
	r.roles = map[string]string{}
	rows, err := r.dev.pool.Query(r.ctx, `SELECT "name", "id" FROM "AdminRole"`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			rows.Close()
			return err
		}
		r.roles[n] = id
	}
	rows.Close()

	specs := []adminSpec{
		// Actors.
		{name: "super", role: "super_admin", scope: "GLOBAL", actor: true, grants: true},
		{name: "idglobal", role: "identity_admin", scope: "GLOBAL", actor: true, grants: true},
		{name: "idcountry", role: "identity_admin", scope: "COUNTRY", country: r.country, actor: true, grants: true},
		{name: "idkenya", role: "identity_admin", scope: "COUNTRY", country: "KE", actor: true, grants: true},
		{name: "ops", role: "merchant_ops", scope: "COUNTRY", country: r.country, actor: true, grants: true},
		{name: "opsmarket", role: "merchant_ops", scope: "MARKET", country: r.country, area: "A", actor: true, grants: true},
		// Targets.
		{name: "t-ops", role: "merchant_ops", scope: "COUNTRY", country: r.country, grants: true, middle: "Mid", employee: "E-1"},
		{name: "t-market", role: "finance", scope: "MARKET", country: r.country, area: "A"},
		{name: "t-market-off", role: "customer_care", scope: "MARKET", country: r.country, area: "OFF"},
		{name: "t-global", role: "finance", scope: "GLOBAL"},
		{name: "t-kenya", role: "merchant_ops", scope: "COUNTRY", country: "KE"},
		{name: "t-noscope", role: "courier_ops"},
		{name: "t-norole", scope: "COUNTRY", country: r.country},
		{name: "t-idadmin", role: "identity_admin", scope: "COUNTRY", country: r.country, grants: true},
		{name: "t-super", role: "super_admin", scope: "GLOBAL", grants: true},
		{name: "t-deact", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "deactivated"},
		{name: "t-pending", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending"},
		{name: "t-avail", role: "merchant_ops", scope: "COUNTRY", country: r.country},
		{name: "t-edit", role: "merchant_ops", scope: "COUNTRY", country: r.country, middle: "Q", employee: "E-9"},
		// 8F-2b: grants.
		{name: "lead", role: "merchant_ops", scope: "COUNTRY", country: r.country, actor: true,
			grantKeys: []string{"admin_users:permissions:manage", "merchants:accounts:read", "merchants:accounts:suspend"}},
		{name: "t-g1", role: "merchant_ops", scope: "COUNTRY", country: r.country},
		{name: "t-g2", role: "merchant_ops", scope: "COUNTRY", country: r.country, grants: true},
		{name: "t-setup", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "invited", setup: "PENDING"},
		{name: "t-susp", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "suspended"},
		{name: "t-fin", role: "finance", scope: "COUNTRY", country: r.country},
		{name: "t-courier-noscope", role: "courier_ops"},
		{name: "t-norole2", scope: "COUNTRY", country: r.country},
		{name: "t-gdeact", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "deactivated"},
		// 8F-2c: the lifecycle with Clerk.
		{name: "t-inv", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending", middle: "Inv"},
		{name: "t-inv-norole", scope: "COUNTRY", country: r.country, status: "pending"},
		{name: "t-inv-granted", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending", grants: true},
		{name: "t-life", role: "merchant_ops", scope: "COUNTRY", country: r.country, external: true, grants: true},
		{name: "t-life2", role: "finance", scope: "COUNTRY", country: r.country, status: "invited", setup: "PENDING", external: true},
		{name: "t-life3", role: "merchant_ops", scope: "COUNTRY", country: r.country},
		{name: "t-ldeact", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "deactivated"},
		// 8F-2d: the admin webhook's targets (user.created by email,
		// user.deleted by the made-up Clerk id; only the fake Clerk sees them).
		{name: "wh-invited", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "invited", expires: "future"},
		{name: "wh-pending", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending"},
		{name: "wh-expired", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "invited", expires: "past"},
		{name: "wh-unverified", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "invited", expires: "future"},
		{name: "wh-active", role: "merchant_ops", scope: "COUNTRY", country: r.country, external: true, grants: true},
		{name: "wh-susp", role: "finance", scope: "COUNTRY", country: r.country, status: "suspended", external: true},
		{name: "wh-flow", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending"},
		// 8F-2d: reviewer availability (A1-A3).
		{name: "t-rev1", role: "merchant_ops", scope: "COUNTRY", country: r.country},
		{name: "t-rev2", role: "merchant_ops", scope: "MARKET", country: r.country, area: "A"},
		{name: "t-rev-ke", role: "merchant_ops", scope: "COUNTRY", country: "KE"},
		// 8F-2e: the super-admin CLI's existing accounts.
		{name: "sa-pending", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "pending"},
		{name: "sa-susp", role: "merchant_ops", scope: "COUNTRY", country: r.country, status: "suspended", grants: true},
		{name: "sa-deact", role: "finance", scope: "COUNTRY", country: r.country, status: "deactivated"},
	}
	if !iamLive { // its actors and targets would only cost Clerk users
		specs = nil
	}
	if countryRetired(r.expressDir) == "" {
		if err := r.countryFixtures(); err != nil {
			return err
		}
		specs = append(specs, r.countrySpecs()...)
	}
	r.ids = map[string]string{}
	r.sessions = map[string]*harness.Session{}
	r.actorIDs = map[string]bool{}
	for _, s := range specs {
		if err := r.admin(s); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	if !iamLive {
		return nil
	}
	return r.applications()
}

// applications gives the A3 reviewers a caseload: open applications
// (SUBMITTED, UNDER_REVIEW, NEEDS_REVISION) count, the others do not.
func (r *runner) applications() error {
	var merchantType string
	if err := r.dev.pool.QueryRow(r.ctx, `SELECT "id" FROM "MerchantType" ORDER BY "id" LIMIT 1`).Scan(&merchantType); err != nil {
		return fmt.Errorf("a seeded merchant type: %w", err)
	}
	for _, a := range []struct{ reviewer, country, status string }{
		{"t-rev1", r.country, "SUBMITTED"}, {"t-rev1", r.country, "UNDER_REVIEW"}, {"t-rev1", r.country, "NEEDS_REVISION"},
		{"t-rev1", r.country, "APPROVED"}, {"t-rev1", r.country, "DRAFT"}, {"t-rev1", r.country, "REJECTED"},
		{"t-rev-ke", r.kenya, "SUBMITTED"},
	} {
		if _, err := r.ins("MerchantApplication", []string{"countryId", "merchantTypeId", "status", "assignedReviewerId", "legalBusinessName"},
			a.country, merchantType, a.status, r.ids[a.reviewer], "Dualrun "+r.marker); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) admin(s adminSpec) error {
	status := s.status
	if status == "" {
		status = "active"
	}
	var roleID any
	if s.role != "" {
		roleID = r.roles[s.role]
	}
	// An actor's row is INVITED before its Clerk user exists, and the admin
	// webhook (gateway → the running Express backend, :8000) activates it:
	// waiting for that proves Clerk's user.created was handled while the row
	// exists, so no delivery can arrive after cleanup and find nothing (which
	// the webhook records as security.unauthorized_admin_signup).
	if s.actor {
		status = "invited"
	}
	id, err := r.ins("AdminUser", []string{"email", "firstName", "middleName", "lastName", "status", "isActive", "roleId", "employeeId"},
		r.email(s.name), "Dual", s.middle, strings.TrimPrefix(s.name, "t-"), status, status == "active", roleID, s.employee)
	if err != nil {
		return err
	}
	r.ids[s.name] = id
	if s.expires != "" {
		at := time.Now().UTC().Add(time.Hour)
		if s.expires == "past" {
			at = time.Now().UTC().Add(-time.Hour)
		}
		if _, err := r.dev.pool.Exec(r.ctx, `UPDATE "AdminUser" SET "invitationExpiresAt" = $2, "updatedAt" = CURRENT_TIMESTAMP WHERE "id" = $1`, id, at); err != nil {
			return err
		}
	}
	if s.external {
		if _, err := r.dev.pool.Exec(r.ctx, `UPDATE "AdminUser" SET "externalAuthId" = $2, "updatedAt" = CURRENT_TIMESTAMP WHERE "id" = $1`,
			id, "user_dualrun_"+r.marker+"_"+strings.ReplaceAll(s.name, "-", "_")); err != nil {
			return err
		}
	}
	if s.grants && s.role != "" {
		gr, err := r.dev.pool.Query(r.ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
			SELECT $1, rp."permissionId", $1 FROM "AdminRolePermission" rp WHERE rp."roleId" = $2 RETURNING "id"`, id, roleID)
		if err != nil {
			return err
		}
		var gids []string
		for gr.Next() {
			var g string
			if err := gr.Scan(&g); err != nil {
				gr.Close()
				return err
			}
			gids = append(gids, g)
		}
		gr.Close()
		if err := r.m.add(func() {
			for _, g := range gids {
				r.m.Rows = append(r.m.Rows, rowEntry{Table: "AdminUserPermission", ID: g})
			}
		}); err != nil {
			return err
		}
	}
	if len(s.grantKeys) > 0 {
		var gids []string
		gr, err := r.dev.pool.Query(r.ctx, `INSERT INTO "AdminUserPermission" ("adminUserId", "permissionId", "grantedById")
			SELECT $1, p."id", $1 FROM "AdminPermission" p WHERE p."key" = ANY($2) RETURNING "id"`, id, s.grantKeys)
		if err != nil {
			return err
		}
		for gr.Next() {
			var g string
			if err := gr.Scan(&g); err != nil {
				gr.Close()
				return err
			}
			gids = append(gids, g)
		}
		gr.Close()
		if len(gids) != len(s.grantKeys) {
			return fmt.Errorf("granted %d of %d keys", len(gids), len(s.grantKeys))
		}
		if err := r.m.add(func() {
			for _, g := range gids {
				r.m.Rows = append(r.m.Rows, rowEntry{Table: "AdminUserPermission", ID: g})
			}
		}); err != nil {
			return err
		}
	}
	if s.setup != "" {
		if _, err := r.ins("AdminPermissionSetup", []string{"adminUserId", "status"}, id, s.setup); err != nil {
			return err
		}
	}
	if s.scope != "" {
		var country, area any
		switch s.country {
		case "":
		case "KE":
			country = r.kenya
		case "READY":
			country = r.geo["READY"]
		default:
			country = s.country
		}
		switch s.area {
		case "A":
			area = r.areaA
		case "OFF":
			area = r.areaOff
		}
		if _, err := r.ins("AdminUserScope", []string{"adminUserId", "scopeType", "countryId", "marketplaceAreaId"}, id, s.scope, country, area); err != nil {
			return err
		}
	}
	if !s.actor {
		return nil
	}
	r.actorIDs[id] = true
	cid, err := r.clerk.CreateUser(r.email(s.name))
	if err != nil {
		return err
	}
	if err := r.m.add(func() { r.m.Clerk = append(r.m.Clerk, cid) }); err != nil {
		return err
	}
	if err := r.activate(id, cid); err != nil {
		return err
	}
	sess, err := r.clerk.SignIn(cid)
	if err != nil {
		return err
	}
	r.sessions[s.name] = sess
	return nil
}

// ---- one step ------------------------------------------------------------------

type step struct {
	name   string
	actor  string
	method string
	path   string  // may hold {id:NAME}
	body   *string // nil = no body; placeholders {id:…} {ver:…} {country} {areaA} {areaOff} {kenya} {role:…} {email:…}
	ctype  string  // default application/json when there is a body
	// hook, when set, makes the step a signed admin webhook delivery of
	// this event type (body = the event's data) instead of a request.
	hook string
	// expect names the declared differences (expectations.go) the step
	// shows, comma-separated.
	expect string
	// cli, when set, makes the step a run of the super-admin command with
	// these arguments (cli.go), answering its prompts in order.
	cli     []string
	answers []answer
}

type result struct {
	status int
	body   []byte
	state  map[string][]string // table → canonical rows
	calls  []string
	// excused are this step's AuditLog rows of the declared difference's
	// action, raw (before normalisation, so they take no id symbol), set
	// aside for the rule to check (expectations.go).
	excused []map[string]any
	// outbox are this step's new OutboxMessage rows, raw (declared by an
	// event rule; any undeclared one is a difference).
	outbox []outboxRow
}

var placeholder = regexp.MustCompile(`\{(id|ver|role|email|upper|new):([a-z0-9-]+)\}|\{(country|areaA|areaOff|kenya)\}|\{geo:([A-Z]+):(slug|id)\}`)

// resolve fills a template for one side (generated ids and versions differ).
func (r *runner) resolve(s *side, tpl string) (string, error) {
	var ferr error
	out := placeholder.ReplaceAllStringFunc(tpl, func(p string) string {
		g := placeholder.FindStringSubmatch(p)
		if g[4] != "" {
			id := r.geo[g[4]]
			if g[5] == "id" {
				return id
			}
			return "dualrun-" + r.marker + "-" + strings.ToLower(g[4])
		}
		switch g[3] {
		case "country":
			return r.country
		case "areaA":
			return r.areaA
		case "areaOff":
			return r.areaOff
		case "kenya":
			return r.kenya
		}
		name := g[2]
		switch g[1] {
		case "id":
			return r.ids[name]
		case "role":
			return r.roles[strings.ReplaceAll(name, "-", "_")]
		case "email":
			return r.email(name)
		case "upper":
			return strings.ToUpper(r.email(name))
		}
		var id string
		if err := s.pool.QueryRow(r.ctx, `SELECT "id" FROM "AdminUser" WHERE "email" = $1`, r.email(name)).Scan(&id); err != nil {
			ferr = fmt.Errorf("resolve %s on %s: %w", p, s.name, err)
			return ""
		}
		if g[1] == "new" {
			return id
		}
		var v time.Time
		if err := s.pool.QueryRow(r.ctx, `SELECT "updatedAt" FROM "AdminUser" WHERE "id" = $1`, id).Scan(&v); err != nil {
			ferr = err
		}
		return v.UTC().Format("2006-01-02T15:04:05.000Z")
	})
	return out, ferr
}

func (r *runner) step(scenario string, st step) (bool, error) {
	r.steps++
	var tok string
	var err error
	if st.hook == "" && st.cli == nil {
		if tok, err = r.sessions[st.actor].Token(); err != nil {
			return false, fmt.Errorf("token for %s: %w", st.actor, err)
		}
	}
	r.excuse = excusedAction(st.expect)
	defer func() { r.excuse = "" }()
	var res [2]*result
	if res[1], err = r.send(r.sideB, st, tok); err != nil {
		return false, err
	}
	for attempt := 0; ; attempt++ {
		if res[0], err = r.send(r.sideA, st, tok); err != nil {
			return false, err
		}
		if attempt == maxRetries || !spuriousConflict(res[0], res[1]) {
			if attempt > 0 {
				log.Printf("  %s / %s: %d §8 #1 retr%s", scenario, st.name, attempt, map[bool]string{true: "y", false: "ies"}[attempt == 1])
			}
			break
		}
		r.retries++
		time.Sleep(time.Duration(50+attempt*50) * time.Millisecond)
		r.sideA.windows = r.sideA.windows[:len(r.sideA.windows)-1] // the retry is the same step
	}
	label := scenario + " / " + st.name
	if st.expect != "" || r.declared.any() {
		if err := r.expected(st.expect, res); err != nil {
			r.diffs++
			log.Printf("DIFF %s: declared difference %s not as declared: %v", label, st.expect, err)
			r.saveDiff(label, res)
			return false, nil
		}
	}
	diffs := compare(res[0], res[1], r.actorIDs)
	if len(diffs) == 0 && st.expect != "" {
		r.declaredOK++
	}
	if st.expect != "" {
		r.record(label+" ["+st.expect+": go's row checked]", res[0])
	} else {
		r.record(label, res[0])
	}
	if len(diffs) == 0 {
		return true, nil
	}
	r.diffs++
	log.Printf("DIFF %s (%d %s → express %d, go %d): %s", label, len(res[0].body), st.method, res[0].status, res[1].status, strings.Join(diffs, "; "))
	r.saveDiff(label, res)
	return false, nil
}

// send runs one step on one side and captures the result once the side is
// quiet: the response, then the state after its asynchronous writes (Express
// writes some audit rows fire-and-forget) have landed.
func (r *runner) send(s *side, st step, tok string) (*result, error) {
	if st.cli != nil {
		return r.sendCLI(s, st)
	}
	path, err := r.resolve(s, st.path)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if st.body != nil {
		b, err := r.resolve(s, *st.body)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(b)
	}
	_ = s.fake.take()
	from := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Millisecond)
	var req *http.Request
	if st.hook != "" {
		if req, err = r.delivery(s, st, body); err != nil {
			return nil, err
		}
	} else {
		req, _ = http.NewRequestWithContext(r.ctx, st.method, s.base+path, body)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if st.body != nil && st.hook == "" {
		ct := st.ctype
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.name, err)
	}
	rb, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if err := r.quiesce(s); err != nil {
		return nil, err
	}
	s.windows = append(s.windows, window{from: from, to: time.Now().UTC().Add(time.Millisecond)})
	res, err := r.capture(s, rb, s.fake.take())
	if err != nil {
		return nil, err
	}
	res.status = resp.StatusCode
	return res, nil
}

// quiesce waits until the side's AuditLog count is stable for 500 ms (at most 5 s).
func (r *runner) quiesce(s *side) error {
	last, stable := -1, time.Now()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := s.pool.QueryRow(r.ctx, `SELECT count(*) FROM "AuditLog"`).Scan(&n); err != nil {
			return err
		}
		if n != last {
			last, stable = n, time.Now()
		} else if time.Since(stable) >= 500*time.Millisecond {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%s: AuditLog still changing after 5 s", s.name)
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9-]+`)

// saveDiff writes both sides' artifacts to -out (never printed).
func (r *runner) saveDiff(label string, res [2]*result) {
	dir := filepath.Join(r.out, "diff-"+r.marker, fmt.Sprintf("%03d-%s", r.steps, strings.Trim(unsafeName.ReplaceAllString(label, "-"), "-")))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	for i, n := range []string{"express", "go"} {
		var b bytes.Buffer
		fmt.Fprintf(&b, "status %d\n\nbody:\n%s\n\nclerk calls:\n%s\n", res[i].status, res[i].body, strings.Join(res[i].calls, "\n"))
		state, _ := json.MarshalIndent(res[i].state, "", " ")
		b.WriteString("\nstate:\n")
		b.Write(state)
		_ = os.WriteFile(filepath.Join(dir, n+".txt"), b.Bytes(), 0o600)
	}
}

// maxRetries bounds the §8 #1 retry rule.
const maxRetries = 20

// spuriousConflict is the §8 #1 retry rule (normalise.go): the Express
// backend answered 409 CONCURRENT_MODIFICATION and the Go backend did not.
func spuriousConflict(express, golang *result) bool {
	return express.status == http.StatusConflict && golang.status != http.StatusConflict &&
		bytes.Contains(express.body, []byte(`"code":"CONCURRENT_MODIFICATION"`))
}

// activate links an actor's row to its Clerk user. Normally the admin
// webhook does it (awaitActivation). When it does not arrive for the first
// actor, the webhook tunnel is down: the harness links every actor itself
// and warns that Clerk will deliver those user.created events late, after
// cleanup, where they leave strays that the next run (or `dualrun sweep`)
// removes.
func (r *runner) activate(id, clerkID string) error {
	if !r.webhookDown {
		err := r.awaitActivation(id, clerkID)
		if err == nil || !errors.Is(err, errNotActivated) {
			return err
		}
		r.webhookDown = true
		log.Printf("WARNING: the admin webhook is not delivering (is ngrok → gateway :8080 → Express :8000 up?). " +
			"Actors are linked by the harness instead; Clerk will deliver their user.created events late, " +
			"and the next harness run (or `dualrun sweep`) removes what those deliveries write.")
	}
	_, err := r.dev.pool.Exec(r.ctx, `UPDATE "AdminUser" SET "status" = 'active', "isActive" = true, "externalAuthId" = $2,
		"updatedAt" = CURRENT_TIMESTAMP WHERE "id" = $1`, id, clerkID)
	return err
}

var errNotActivated = errors.New("the admin webhook did not activate a harness actor")

// awaitActivation waits until the admin webhook has activated an actor's row
// (status active, linked to its Clerk user), then records the webhook's
// admin_user.activated audit row in the manifest: AuditLog.adminUserId is
// ON DELETE SET NULL, so the row would outlive the fixture otherwise.
func (r *runner) awaitActivation(id, clerkID string) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		var status string
		var linked *string
		if err := r.dev.pool.QueryRow(r.ctx, `SELECT "status"::text, "externalAuthId" FROM "AdminUser" WHERE "id" = $1`, id).Scan(&status, &linked); err != nil {
			return err
		}
		if status == "active" && linked != nil && *linked == clerkID {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w within 60 s", errNotActivated)
		}
		time.Sleep(250 * time.Millisecond)
	}
	// The webhook writes its audit row fire-and-forget, after the update.
	deadline = time.Now().Add(10 * time.Second)
	for {
		rows, err := r.dev.pool.Query(r.ctx, `SELECT "id" FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'admin_user.activated'`, id)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, a)
		}
		rows.Close()
		if len(ids) > 0 {
			return r.m.add(func() {
				for _, a := range ids {
					r.m.Rows = append(r.m.Rows, rowEntry{Table: "AuditLog", ID: a})
				}
			})
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("an actor was activated but its admin_user.activated audit row did not appear within 10 s")
		}
		time.Sleep(250 * time.Millisecond)
	}
}

var codeRe = regexp.MustCompile(`"code":"([A-Z_]+)"`)

// record appends a step's outcome (status and error code only, never a body)
// to steps-<marker>.txt in -out, so a reviewer can check that each step
// reached the outcome it was written for, not merely the same one twice.
func (r *runner) record(label string, res *result) {
	code := "-"
	if m := codeRe.FindSubmatch(res.body); m != nil {
		code = string(m[1])
	}
	f, err := os.OpenFile(filepath.Join(r.out, "steps-"+r.marker+".txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	// What the step wrote, by name only: its audit actions and its Clerk
	// mutations (method and path shape), so a 200 that did nothing is told
	// apart from one that refused or activated.
	var did []string
	for _, row := range res.state["AuditLog"] {
		var m struct {
			Action string `json:"action"`
		}
		if json.Unmarshal([]byte(row), &m) == nil {
			did = append(did, m.Action)
		}
	}
	for _, c := range res.calls {
		method, rest, _ := strings.Cut(c, " ")
		path, _, _ := strings.Cut(rest, "?")
		did = append(did, "clerk:"+method+" "+clerkPathShape.ReplaceAllString(path, "/{id}"))
	}
	_, _ = fmt.Fprintf(f, "%-60s %d %-28s %s\n", label, res.status, code, strings.Join(did, ", "))
}

// clerkPathShape hides the ids in a Clerk call's path.
var clerkPathShape = regexp.MustCompile(`/(user_|inv_|#)[^/]*`)
