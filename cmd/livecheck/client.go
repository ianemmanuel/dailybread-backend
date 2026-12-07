package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

// expressHeaders are sent by the Express backend (helmet) and never by the
// Go backend: a response through the gateway that carries one was served by
// Express. Not RateLimit-Policy: Go sends it too since recon 05 PR C.
var expressHeaders = []string{"Content-Security-Policy"}

// servedBy names the backend that answered: "express" or "go".
func servedBy(h http.Header) string {
	for _, k := range expressHeaders {
		if h.Get(k) != "" {
			return "express"
		}
	}
	return "go"
}

type run struct {
	ctx    context.Context
	db     *pgxpool.Pool
	clerk  *harness.Clerk
	gw     string
	m      *manifest
	out    string
	passed int

	ngrokAPI, tunnel string // the webhook tunnel (tunnel.go)

	rh *rehearsal // nil on a real run (rehearse.go)

	sess  *harness.Session // the actor's
	tok   string
	tokAt time.Time
}

// response is the Express-compatible envelope.
type response struct {
	status int
	Code   string          `json:"code"`
	Data   json.RawMessage `json:"data"`
	served string          // "go" or "express"
}

// send makes one request through the gateway, as the actor when signedIn.
func (r *run) send(method, path string, body any, signedIn bool) (*response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(r.ctx, method, r.gw+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if signedIn {
		if r.tok == "" || time.Since(r.tokAt) > 30*time.Second {
			if r.tok, err = r.sess.Token(); err != nil {
				return nil, err
			}
			r.tokAt = time.Now()
		}
		req.Header.Set("Authorization", "Bearer "+r.tok)
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	out := &response{status: res.StatusCode, served: servedBy(res.Header)}
	_ = json.Unmarshal(b, out)
	return out, nil
}

// call is send as the actor, requiring the Go backend and the given status
// (and error code, when not empty).
func (r *run) call(method, path string, body any, status int, code string) (*response, error) {
	res, err := r.send(method, path, body, true)
	if err != nil {
		return nil, err
	}
	return res, res.expect(method+" "+path, status, code, "go")
}

func (res *response) expect(what string, status int, code, served string) error {
	if res.served != served {
		return fmt.Errorf("%s was served by %s, want %s", what, res.served, served)
	}
	if res.status != status || res.Code != code {
		return fmt.Errorf("%s: got %d %q, want %d %q", what, res.status, res.Code, status, code)
	}
	return nil
}

// step runs one named check; the first failure stops the flows.
func (r *run) step(name string, fn func() error) error {
	if err := fn(); err != nil {
		r.logf("FAIL  %s: %v", name, err)
		return fmt.Errorf("%s: %w", name, err)
	}
	r.passed++
	r.logf("ok    %s", name)
	return nil
}

func (r *run) logf(format string, a ...any) {
	fmt.Printf(time.Now().Format("15:04:05")+" "+format+"\n", a...)
}

// ---- database reads ----

type adminRow struct {
	ID, Email, Status, Role     string
	ExternalAuthID, InvitedByID *string
	InviteCount                 int
	FirstName                   string
	EmployeeID                  *string
	Availability                string
	UpdatedAt                   time.Time
	LastSeenAt                  *time.Time
	ScopeType                   string
	ScopeCountry                *string
	Grants                      []string
	SetupStatus                 *string
}

func (r *run) admin(id string) (*adminRow, error) {
	a := &adminRow{ID: id}
	err := r.db.QueryRow(r.ctx, `SELECT u."email", u."status"::text, coalesce(ro."name", ''), u."externalAuthId",
			u."invitationSentById", u."invitationSentCount", u."firstName", u."employeeId",
			u."reviewAvailability"::text, u."updatedAt", u."lastSeenAt",
			coalesce((SELECT s."scopeType"::text FROM "AdminUserScope" s WHERE s."adminUserId" = u."id" LIMIT 1), ''),
			(SELECT s."countryId" FROM "AdminUserScope" s WHERE s."adminUserId" = u."id" LIMIT 1),
			coalesce((SELECT array_agg(p."key" ORDER BY p."key") FROM "AdminUserPermission" g
				JOIN "AdminPermission" p ON p."id" = g."permissionId" WHERE g."adminUserId" = u."id"), '{}'),
			(SELECT st."status"::text FROM "AdminPermissionSetup" st WHERE st."adminUserId" = u."id")
		FROM "AdminUser" u LEFT JOIN "AdminRole" ro ON ro."id" = u."roleId" WHERE u."id" = $1`, id).Scan(
		&a.Email, &a.Status, &a.Role, &a.ExternalAuthID, &a.InvitedByID, &a.InviteCount, &a.FirstName, &a.EmployeeID,
		&a.Availability, &a.UpdatedAt, &a.LastSeenAt, &a.ScopeType, &a.ScopeCountry, &a.Grants, &a.SetupStatus)
	return a, err
}

func (r *run) adminByEmail(email string) (string, error) {
	var id string
	err := r.db.QueryRow(r.ctx, `SELECT "id" FROM "AdminUser" WHERE "email" = $1`, email).Scan(&id)
	return id, err
}

func (r *run) count(sql string, args ...any) (int, error) {
	var n int
	err := r.db.QueryRow(r.ctx, sql, args...).Scan(&n)
	return n, err
}

// audited runs a write and requires exactly one new AuditLog row for entity,
// with the given action.
func (r *run) audited(entity, action string, write func() error) error {
	before, err := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, entity)
	if err != nil {
		return err
	}
	if err := write(); err != nil {
		return err
	}
	var n int
	var last string
	err = r.db.QueryRow(r.ctx, `SELECT count(*), coalesce((SELECT "action" FROM "AuditLog" WHERE "entityId" = $1
		ORDER BY "createdAt" DESC, "id" DESC LIMIT 1), '') FROM "AuditLog" WHERE "entityId" = $1`, entity).Scan(&n, &last)
	if err != nil {
		return err
	}
	if n != before+1 || last != action {
		return fmt.Errorf("audit: %d new row(s), latest %q; want 1, %q", n-before, last, action)
	}
	return nil
}

// version is updatedAt as the ERP sends it.
func version(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func want[T comparable](what string, got, wantV T) error {
	if got != wantV {
		return fmt.Errorf("%s = %v, want %v", what, got, wantV)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func sameKeys(got, wantK []string) bool {
	g, w := slices.Clone(got), slices.Clone(wantK)
	slices.Sort(g)
	slices.Sort(w)
	return slices.Equal(g, w)
}

// pending lists the pending Clerk invitations for one address.
func (r *run) pending(email string) ([]harness.Invitation, error) {
	all, err := r.clerk.Invitations(strings.TrimSuffix(email, "@example.com"))
	if err != nil {
		return nil, err
	}
	var out []harness.Invitation
	for _, inv := range all {
		if inv.Email == email && inv.Status == "pending" {
			out = append(out, inv)
		}
	}
	return out, nil
}

// waitFor polls cond every second until it holds or timeout passes.
func waitFor(timeout time.Duration, cond func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		ok, err := cond()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not within %s", timeout)
		}
		time.Sleep(time.Second)
	}
}
