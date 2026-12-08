package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const users = "/api/admin/v1/users"
const reviewers = "/api/admin/v1/merchant-reviewers"

// Geography slice 3: the country reads (C1, C3) and the onboarding list (P7).
const (
	countries = "/api/admin/v1/countries"
	meta      = "/api/meta/v1/countries"
)

// webhookWait is how long Clerk → ngrok → gateway → Go may take.
const webhookWait = 90 * time.Second

func (r *run) flows() error {
	var (
		actorEmail  = r.m.email("actor")
		targetEmail = r.m.email("target")
		actor       string // AdminUser ids
		target      string
		countryID   string
		roles       = map[string]string{}
		k1, k2      string // two keys of merchant_ops' pool
		firstInv    string
	)
	steps := []struct {
		name string
		fn   func() error
	}{
		{"8.1 routing: the moved paths are Go's, the control is Express's", func() error {
			for _, c := range []struct{ method, path string }{
				{"GET", users}, {"POST", users}, {"PATCH", users + "/x/profile"},
				{"GET", reviewers + "/unavailable"}, {"PATCH", reviewers + "/me/availability"},
			} {
				res, err := r.send(c.method, c.path, nil, false)
				if err != nil {
					return err
				}
				if err := res.expect(c.method+" "+c.path, 401, "MISSING_TOKEN", "go"); err != nil {
					return err
				}
			}
			res, err := r.send("POST", "/webhooks/clerk/admin", nil, false)
			if err != nil {
				return err
			}
			if err := res.expect("POST /webhooks/clerk/admin", 401, "INVALID_WEBHOOK_SIGNATURE", "go"); err != nil {
				return err
			}
			// Geography slice 3: the country reads are Go's (GET only, one
			// segment); slice 4: the seven country writes (PATCH only). The
			// other /countries routes stay in Express.
			for _, p := range []string{countries, countries + "/", countries + "/kenya", meta} {
				res, err := r.send("GET", p, nil, false)
				if err != nil {
					return err
				}
				if err := res.expect("GET "+p, 401, "MISSING_TOKEN", "go"); err != nil {
					return err
				}
			}
			for _, a := range []string{"activate", "deactivate", "ready-for-merchants", "not-ready-for-merchants",
				"ready-for-customers", "not-ready-for-customers", "inspection-policy", "activate/"} {
				res, err := r.send("PATCH", countries+"/kenya/"+a, nil, false)
				if err != nil {
					return err
				}
				if err := res.expect("PATCH "+countries+"/kenya/"+a, 401, "MISSING_TOKEN", "go"); err != nil {
					return err
				}
			}
			for _, c := range []struct{ method, path string }{
				{"GET", countries + "/insights/onboarding"}, {"GET", countries + "/kenya/merchant-types"},
				{"GET", countries + "/kenya/merchants"}, {"POST", countries + "/kenya/merchant-types"},
				{"POST", countries + "/kenya/cities"}, {"PATCH", countries + "/kenya"}, {"POST", countries},
			} {
				res, err := r.send(c.method, c.path, nil, false)
				if err != nil {
					return err
				}
				if res.served != "express" {
					return fmt.Errorf("control %s %s was served by %s, want express", c.method, c.path, res.served)
				}
			}
			for _, p := range []string{"/api/admin/v1/merchants", "/webhooks/flutterwave"} {
				res, err := r.send(map[bool]string{true: "POST", false: "GET"}[strings.HasPrefix(p, "/webhooks")], p, nil, false)
				if err != nil {
					return err
				}
				if res.served != "express" {
					return fmt.Errorf("control %s was served by %s, want express", p, res.served)
				}
			}
			return nil
		}},
		{"tunnel: Clerk's webhook path reaches the gateway and Go", func() error {
			return verifyTunnel(r.ctx, r.ngrokAPI, r.tunnel, r.gw, "/webhooks/clerk/merchant", "/webhooks/clerk/admin")
		}},
		{"fixtures: roles, a country, two merchant_ops pool keys", func() error {
			rows, err := r.db.Query(r.ctx, `SELECT "name", "id" FROM "AdminRole"`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var n, id string
				if err := rows.Scan(&n, &id); err != nil {
					return err
				}
				roles[n] = id
			}
			if err := rows.Err(); err != nil {
				return err
			}
			if roles["merchant_ops"] == "" || roles["finance"] == "" || roles["super_admin"] == "" {
				return errors.New("roles merchant_ops, finance, super_admin not all seeded")
			}
			if err := r.db.QueryRow(r.ctx, `SELECT "id" FROM "Country" ORDER BY "createdAt", "id" LIMIT 1`).Scan(&countryID); err != nil {
				return fmt.Errorf("no country: %w", err)
			}
			return r.db.QueryRow(r.ctx, `SELECT min(p."key"), max(p."key") FROM (SELECT p."key" FROM "AdminRolePermission" rp
				JOIN "AdminPermission" p ON p."id" = rp."permissionId" WHERE rp."roleId" = $1 AND p."isActive"
				ORDER BY p."key" LIMIT 2) p`, roles["merchant_ops"]).Scan(&k1, &k2)
		}},

		// 1. Super-admin CLI → the actor, accepted through the real webhook.
		{"CLI: create a super admin (invited, all grants, 30-day invitation)", func() error {
			out, code, err := r.superadmin("create", "-email", actorEmail, "-name", "Live Check")
			if err != nil {
				return err
			}
			if code != 0 {
				return fmt.Errorf("exit %d (output in %s)", code, out)
			}
			if actor, err = r.adminByEmail(actorEmail); err != nil {
				return err
			}
			if err := r.m.addAdmin(actor); err != nil {
				return err
			}
			a, err := r.admin(actor)
			if err != nil {
				return err
			}
			pool, err := r.count(`SELECT count(*) FROM "AdminRolePermission" rp JOIN "AdminPermission" p ON p."id" = rp."permissionId"
				WHERE rp."roleId" = $1 AND p."isActive"`, roles["super_admin"])
			if err != nil {
				return err
			}
			audits, err := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, actor)
			if err != nil {
				return err
			}
			inv, err := r.pending(actorEmail)
			if err != nil {
				return err
			}
			return errors.Join(want("status", a.Status, "invited"), want("role", a.Role, "super_admin"),
				want("scope", a.ScopeType, "GLOBAL"), want("grants", len(a.Grants), pool), want("audit rows", audits, 1),
				want("pending Clerk invitations", len(inv), 1))
		}},
		{"CLI actor accepts → admin webhook in Go activates it", func() error {
			return r.accept(actor, actorEmail, "Live", "Check")
		}},
		{"CLI again on the active account: refused, exit 1, writes nothing", func() error {
			rowsBefore, _ := r.count(`SELECT count(*) FROM "AdminUser" WHERE "email" LIKE $1`, "%"+r.m.Marker+"%")
			auditBefore, _ := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, actor)
			before, err := r.admin(actor)
			if err != nil {
				return err
			}
			out, code, err := r.superadmin("again", "-email", actorEmail, "-name", "Live Check")
			if err != nil {
				return err
			}
			b, _ := os.ReadFile(out)
			rowsAfter, _ := r.count(`SELECT count(*) FROM "AdminUser" WHERE "email" LIKE $1`, "%"+r.m.Marker+"%")
			auditAfter, _ := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, actor)
			after, err := r.admin(actor)
			if err != nil {
				return err
			}
			inv, err := r.pending(actorEmail)
			if err != nil {
				return err
			}
			return errors.Join(want("exit", code, 1), want("says "+cliActiveRefusal, bytes.Contains(b, []byte(cliActiveRefusal)), true),
				want("rows", rowsAfter, rowsBefore), want("audit rows", auditAfter, auditBefore),
				want("updatedAt unchanged", after.UpdatedAt.Equal(before.UpdatedAt), true), want("pending invitations", len(inv), 0))
		}},
		{"lastSeenAt advances on a request, updatedAt does not", func() error {
			sess, err := r.clerk.SignIn(*mustExt(r, actor))
			if err != nil {
				return err
			}
			r.sess = sess
			before, err := r.admin(actor)
			if err != nil {
				return err
			}
			if _, err := r.call("GET", users+"/"+actor, nil, 200, ""); err != nil {
				return err
			}
			var after *adminRow
			if err := waitFor(10*time.Second, func() (bool, error) {
				after, err = r.admin(actor)
				return err == nil && after.LastSeenAt != nil && (before.LastSeenAt == nil || after.LastSeenAt.After(*before.LastSeenAt)), err
			}); err != nil {
				return fmt.Errorf("lastSeenAt: %w (is IAM_ADMIN_LAST_SEEN=true in the running Go backend?)", err)
			}
			return want("updatedAt unchanged", after.UpdatedAt.Equal(before.UpdatedAt), true)
		}},

		// 2-4. Create, invite, re-invite against real Clerk, accept.
		{"geography slice 3: C1 and C3 through the gateway, served by Go", func() error {
			var slug, id string
			if err := r.db.QueryRow(r.ctx, `SELECT "slug", "id" FROM "Country" WHERE "id" = $1`, countryID).Scan(&slug, &id); err != nil {
				return err
			}
			var total int
			if err := r.db.QueryRow(r.ctx, `SELECT count(*) FROM "Country"`).Scan(&total); err != nil {
				return err
			}
			res, err := r.call("GET", countries, nil, 200, "")
			if err != nil {
				return err
			}
			var list struct {
				Countries []struct {
					ID    string          `json:"id"`
					Count json.RawMessage `json:"_count"`
				} `json:"countries"`
				Total    int `json:"total"`
				PageSize int `json:"pageSize"`
			}
			if err := json.Unmarshal(res.Data, &list); err != nil {
				return err
			}
			if err := want("C1 total", list.Total, total); err != nil {
				return err
			}
			if err := want("C1 page size", len(list.Countries), min(10, total)); err != nil {
				return err
			}
			if len(list.Countries) > 0 && len(list.Countries[0].Count) == 0 {
				return errors.New("C1: a GLOBAL admin's rows lack _count")
			}
			for _, ref := range []string{slug, id} {
				res, err := r.call("GET", countries+"/"+ref, nil, 200, "")
				if err != nil {
					return err
				}
				var c struct {
					ID        string          `json:"id"`
					Checklist json.RawMessage `json:"checklist"`
				}
				if err := json.Unmarshal(res.Data, &c); err != nil {
					return err
				}
				if err := want("C3 "+ref+" id", c.ID, id); err != nil {
					return err
				}
				if len(c.Checklist) == 0 {
					return fmt.Errorf("C3 %s: a GLOBAL admin's country lacks its checklist", ref)
				}
			}
			_, err = r.call("GET", countries+"/no-such-country-"+r.m.Marker, nil, 404, "NOT_FOUND")
			return err
		}},
		{"geography slice 4: a country write through the gateway, served by Go, then reverted", func() error {
			// Kenya's inspection policy, changed and changed back: the one
			// write that touches no go-live state and enqueues no event.
			var id, slug, policy, status string
			if err := r.db.QueryRow(r.ctx, `SELECT "id", "slug", "outletInspectionPolicy"::text, "status"::text FROM "Country" WHERE "code" = 'KE'`).Scan(&id, &slug, &policy, &status); err != nil {
				return err
			}
			ke := countries + "/" + slug
			other := map[string]string{"NONE": "ALL", "MEAL_PLAN_ONLY": "ALL", "ALL": "MEAL_PLAN_ONLY"}[policy]
			outboxBefore, err := r.count(`SELECT count(*) FROM "OutboxMessage" WHERE "key" = $1`, id)
			if err != nil {
				return err
			}
			for _, p := range []string{other, policy} {
				var before time.Time
				if err := r.db.QueryRow(r.ctx, `SELECT "updatedAt" FROM "Country" WHERE "id" = $1`, id).Scan(&before); err != nil {
					return err
				}
				if _, err := r.call("PATCH", ke+"/inspection-policy", map[string]any{"policy": p}, 200, ""); err != nil {
					return err
				}
				var got string
				var after time.Time
				if err := r.db.QueryRow(r.ctx, `SELECT "outletInspectionPolicy"::text, "updatedAt" FROM "Country" WHERE "id" = $1`, id).Scan(&got, &after); err != nil {
					return err
				}
				audits, err := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityType" = 'Country' AND "entityId" = $1
					AND "action" = 'country.inspection_policy_changed' AND "adminUserId" = $2 AND "changes"->'after'->>'outletInspectionPolicy' = $3`, id, actor, p)
				if err != nil {
					return err
				}
				if err := errors.Join(want("policy", got, p), want("updatedAt advanced", after.After(before), true), want("audit row (same transaction)", audits >= 1, true)); err != nil {
					return err
				}
			}
			outboxAfter, err := r.count(`SELECT count(*) FROM "OutboxMessage" WHERE "key" = $1`, id)
			if err != nil {
				return err
			}
			if err := want("outbox messages for an inspection-policy change", outboxAfter, outboxBefore); err != nil {
				return err
			}
			// Refusals write nothing: an invalid policy, an unknown ref, and
			// the lifecycle no-op for Kenya's current status.
			if _, err := r.call("PATCH", ke+"/inspection-policy", map[string]any{"policy": "nope"}, 400, "INVALID_POLICY"); err != nil {
				return err
			}
			if _, err := r.call("PATCH", countries+"/no-such-country-"+r.m.Marker+"/activate", nil, 404, "NOT_FOUND"); err != nil {
				return err
			}
			noop, code := "deactivate", "ALREADY_INACTIVE"
			if status == "ACTIVE" {
				noop, code = "activate", "ALREADY_ACTIVE"
			}
			_, err = r.call("PATCH", ke+"/"+noop, nil, 400, code)
			return err
		}},
		{"W1 create a merchant_ops COUNTRY admin: pending, no grants", func() error {
			res, err := r.call("POST", users, map[string]any{
				"firstName": "Live", "lastName": "Target", "email": targetEmail, "roleId": roles["merchant_ops"],
				"scopes": []map[string]any{{"scopeType": "COUNTRY", "countryId": countryID}},
			}, 201, "")
			if err != nil {
				return err
			}
			var d struct{ ID string }
			if err := json.Unmarshal(res.Data, &d); err != nil || d.ID == "" {
				return fmt.Errorf("no id in the response")
			}
			target = d.ID
			if err := r.m.addAdmin(target); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			n, _ := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1 AND "action" = 'admin_user.created'`, target)
			return errors.Join(want("status", a.Status, "pending"), want("role", a.Role, "merchant_ops"), want("scope", a.ScopeType, "COUNTRY"),
				want("grants", len(a.Grants), 0), want("created audit", n, 1))
		}},
		{"W2 invite: invited, sender, setup open, one Clerk invitation", func() error {
			if err := r.audited(target, "admin_user.invited", func() error {
				_, err := r.call("POST", users+"/"+target+"/invite", nil, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			inv, err := r.pending(targetEmail)
			if err != nil {
				return err
			}
			if len(inv) == 1 {
				firstInv = inv[0].ID
			}
			return errors.Join(want("status", a.Status, "invited"), want("invitationSentById", deref(a.InvitedByID), actor),
				want("invitationSentCount", a.InviteCount, 1), want("setup", deref(a.SetupStatus), "PENDING"), want("pending invitations", len(inv), 1))
		}},
		{"W2 re-invite against real Clerk: one live invitation, the first revoked", func() error {
			if err := r.audited(target, "admin_user.invited", func() error {
				_, err := r.call("POST", users+"/"+target+"/invite", nil, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			inv, err := r.pending(targetEmail)
			if err != nil {
				return err
			}
			all, err := r.clerk.Invitations(strings.TrimSuffix(targetEmail, "@example.com"))
			if err != nil {
				return err
			}
			firstStatus := ""
			for _, i := range all {
				if i.ID == firstInv {
					firstStatus = i.Status
				}
			}
			newID := ""
			if len(inv) == 1 {
				newID = inv[0].ID
			}
			return errors.Join(want("invitationSentCount", a.InviteCount, 2), want("pending invitations", len(inv), 1),
				want("a new invitation", newID != "" && newID != firstInv, true), want("first invitation", firstStatus, "revoked"))
		}},
		{"accept the re-sent invitation → admin webhook in Go activates; setup untouched", func() error {
			if err := r.accept(target, targetEmail, "Live", "Target"); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return want("setup", deref(a.SetupStatus), "PENDING")
		}},

		// 5. Grants.
		{"W4 recovery grants two pool keys: setup completed", func() error {
			if err := r.audited(target, "admin_user.permissions_updated", func() error {
				_, err := r.call("PUT", users+"/"+target+"/permissions/recovery",
					map[string]any{"permissionKeys": []string{k1, k2}, "expectedGrants": []string{}}, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("grants", sameKeys(a.Grants, []string{k1, k2}), true), want("setup", deref(a.SetupStatus), "COMPLETED"))
		}},
		{"W3 ordinary delegation revokes one key, then grants it back", func() error {
			for _, c := range []struct{ keys, expected []string }{{[]string{k1}, []string{k1, k2}}, {[]string{k1, k2}, []string{k1}}} {
				if err := r.audited(target, "admin_user.permissions_updated", func() error {
					_, err := r.call("PUT", users+"/"+target+"/permissions", map[string]any{"permissionKeys": c.keys, "expectedGrants": c.expected}, 200, "")
					return err
				}); err != nil {
					return err
				}
				a, err := r.admin(target)
				if err != nil {
					return err
				}
				if !sameKeys(a.Grants, c.keys) {
					return fmt.Errorf("grants %v, want %v", a.Grants, c.keys)
				}
			}
			return nil
		}},
		{"W3 stale expectedGrants → 409 PERMISSIONS_CHANGED, or PERMISSION_SETUP_COMPLETED for an empty one; nothing written", func() error {
			audits, _ := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, target)
			for _, c := range staleGrantCases(k1, k2) {
				if _, err := r.call("PUT", users+"/"+target+"/permissions", map[string]any{"permissionKeys": []string{k1}, "expectedGrants": c.expected}, 409, c.code); err != nil {
					return err
				}
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			after, _ := r.count(`SELECT count(*) FROM "AuditLog" WHERE "entityId" = $1`, target)
			return errors.Join(want("grants kept", sameKeys(a.Grants, []string{k1, k2}), true), want("audit rows", after, audits))
		}},

		// 6. Profile and assignment.
		{"W8 profile: name and employee id", func() error {
			before, err := r.admin(target)
			if err != nil {
				return err
			}
			emp := "LC-" + r.m.Marker
			if err := r.audited(target, "admin_user.profile_updated", func() error {
				_, err := r.call("PATCH", users+"/"+target+"/profile",
					map[string]any{"firstName": "Livia", "employeeId": emp, "expectedUpdatedAt": version(before.UpdatedAt)}, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("firstName", a.FirstName, "Livia"), want("employeeId", deref(a.EmployeeID), emp))
		}},
		{"W8 stale expectedUpdatedAt → 409 ACCOUNT_CHANGED", func() error {
			_, err := r.call("PATCH", users+"/"+target+"/profile",
				map[string]any{"firstName": "Stale", "expectedUpdatedAt": "2020-01-01T00:00:00.000Z"}, 409, "ACCOUNT_CHANGED")
			if err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return want("firstName", a.FirstName, "Livia")
		}},
		{"W7 assignment: role + scope in one request, grants cleared, one audit row", func() error {
			before, err := r.admin(target)
			if err != nil {
				return err
			}
			if err := r.audited(target, "admin_user.assignment_updated", func() error {
				_, err := r.call("PUT", users+"/"+target+"/assignment", map[string]any{"roleId": roles["finance"],
					"scopes": []map[string]any{{"scopeType": "GLOBAL"}}, "expectedUpdatedAt": version(before.UpdatedAt)}, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("role", a.Role, "finance"), want("scope", a.ScopeType, "GLOBAL"), want("grants", len(a.Grants), 0))
		}},
		{"W7 stale assignment → 409 ACCOUNT_CHANGED", func() error {
			_, err := r.call("PUT", users+"/"+target+"/assignment", map[string]any{"roleId": roles["merchant_ops"],
				"scopes": []map[string]any{{"scopeType": "GLOBAL"}}, "expectedUpdatedAt": "2020-01-01T00:00:00.000Z"}, 409, "ACCOUNT_CHANGED")
			return err
		}},
		{"W5 role, W6 scopes (single-field routes)", func() error {
			if err := r.audited(target, "admin_user.role_updated", func() error {
				_, err := r.call("PATCH", users+"/"+target+"/role", map[string]any{"roleId": roles["merchant_ops"]}, 200, "")
				return err
			}); err != nil {
				return err
			}
			if err := r.audited(target, "admin_user.scopes_updated", func() error {
				_, err := r.call("PATCH", users+"/"+target+"/scopes",
					map[string]any{"scopes": []map[string]any{{"scopeType": "COUNTRY", "countryId": countryID}}}, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("role", a.Role, "merchant_ops"), want("scope", a.ScopeType, "COUNTRY"), want("country", deref(a.ScopeCountry), countryID))
		}},

		// 7. Availability.
		{"A1 own, A2 and W13 the target's; A3 lists both", func() error {
			unavailable := map[string]any{"availability": "UNAVAILABLE", "unavailableReason": "livecheck"}
			for _, c := range []struct{ entity, method, path string }{
				{actor, "PATCH", reviewers + "/me/availability"},
				{target, "PATCH", reviewers + "/" + target + "/availability"},
				{target, "PATCH", users + "/" + target + "/availability"},
			} {
				if err := r.audited(c.entity, "admin_user.availability_changed", func() error {
					_, err := r.call(c.method, c.path, unavailable, 200, "")
					return err
				}); err != nil {
					return err
				}
				a, err := r.admin(c.entity)
				if err != nil {
					return err
				}
				if a.Availability != "UNAVAILABLE" {
					return fmt.Errorf("%s: availability %s", c.path, a.Availability)
				}
			}
			res, err := r.call("GET", reviewers+"/unavailable", nil, 200, "")
			if err != nil {
				return err
			}
			ids, err := unavailableIDs(res.Data)
			if err != nil {
				return err
			}
			if !slices.Contains(ids, actor) || !slices.Contains(ids, target) {
				return errors.New("A3 does not list both admins")
			}
			// Back to available (the actor's own and the target's).
			for _, c := range []struct{ entity, path string }{{actor, reviewers + "/me/availability"}, {target, users + "/" + target + "/availability"}} {
				if err := r.audited(c.entity, "admin_user.availability_changed", func() error {
					_, err := r.call("PATCH", c.path, map[string]any{"availability": "AVAILABLE"}, 200, "")
					return err
				}); err != nil {
					return err
				}
			}
			return nil
		}},

		// 8. Lifecycle with Clerk.
		{"W9 suspend: suspended, Clerk user banned", func() error {
			if err := r.audited(target, "admin_user.suspended", func() error {
				_, err := r.call("POST", users+"/"+target+"/suspend", map[string]any{"reason": "livecheck"}, 200, "")
				return err
			}); err != nil {
				return err
			}
			return r.lifecycleState(target, "suspended", true, true)
		}},
		{"W10 reinstate: active, Clerk user unbanned", func() error {
			if err := r.audited(target, "admin_user.reinstated", func() error {
				_, err := r.call("POST", users+"/"+target+"/reinstate", nil, 200, "")
				return err
			}); err != nil {
				return err
			}
			return r.lifecycleState(target, "active", true, false)
		}},
		{"W12 deactivate: Clerk user deleted, grants deleted, no open setup", func() error {
			if err := r.audited(target, "admin_user.deactivated", func() error {
				_, err := r.call("POST", users+"/"+target+"/deactivate", map[string]any{"reason": "livecheck"}, 200, "")
				return err
			}); err != nil {
				return err
			}
			// Clerk then delivers user.deleted; Go must leave the row as W12 left it.
			if err := r.relay("user.deleted", r.m.Clerk[len(r.m.Clerk)-1]); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("grants", len(a.Grants), 0), want("no open setup", deref(a.SetupStatus) != "PENDING", true),
				r.lifecycleState(target, "deactivated", false, false))
		}},
		{"W11 reactivate: pending, no grants, no identity link", func() error {
			if err := r.audited(target, "admin_user.reactivated", func() error {
				_, err := r.call("POST", users+"/"+target+"/reactivate", nil, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			return errors.Join(want("status", a.Status, "pending"), want("grants", len(a.Grants), 0), want("externalAuthId", a.ExternalAuthID == nil, true))
		}},
		{"W2 invite again: invited, one pending Clerk invitation", func() error {
			if err := r.audited(target, "admin_user.invited", func() error {
				_, err := r.call("POST", users+"/"+target+"/invite", nil, 200, "")
				return err
			}); err != nil {
				return err
			}
			a, err := r.admin(target)
			if err != nil {
				return err
			}
			inv, err := r.pending(targetEmail)
			if err != nil {
				return err
			}
			return errors.Join(want("status", a.Status, "invited"), want("pending invitations", len(inv), 1))
		}},
	}

	for _, s := range steps {
		if err := r.step(s.name, s.fn); err != nil {
			return err
		}
	}
	return nil
}

func mustExt(r *run, id string) *string {
	a, err := r.admin(id)
	if err != nil || a.ExternalAuthID == nil {
		s := ""
		return &s
	}
	return a.ExternalAuthID
}

// accept signs up with the address's one pending invitation and waits for the
// admin webhook (in Go) to activate the row and record the delivery processed.
func (r *run) accept(id, email, first, last string) error {
	inv, err := r.pending(email)
	if err != nil {
		return err
	}
	if len(inv) != 1 {
		return fmt.Errorf("%d pending invitations, want 1", len(inv))
	}
	if err := r.placeholder(email); err != nil {
		return err
	}
	clerkID, err := r.clerk.AcceptInvitation(inv[0], first, last)
	if clerkID != "" {
		if err := r.m.addClerk(clerkID); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := r.relay("user.created", clerkID); err != nil {
		return err
	}
	var a *adminRow
	if err := waitFor(webhookWait, func() (bool, error) {
		a, err = r.admin(id)
		return err == nil && a.Status == "active" && deref(a.ExternalAuthID) == clerkID, err
	}); err != nil {
		return fmt.Errorf("activation by the webhook: %w", err)
	}
	err = waitFor(15*time.Second, func() (bool, error) {
		n, err := r.count(`SELECT count(*) FROM "ClerkWebhookEvent" WHERE "realm" = 'admin' AND "type" = 'user.created'
			AND "clerkUserId" = $1 AND "status" = 'processed'`, clerkID)
		return n == 1, err
	})
	if err != nil {
		var rows int
		_ = r.db.QueryRow(r.ctx, `SELECT count(*) FROM "ClerkWebhookEvent" WHERE "clerkUserId" = $1`, clerkID).Scan(&rows)
		return fmt.Errorf("activated, but Go's inbox has %d row(s) for the delivery, want 1 processed: "+
			"if 0, another backend handled the webhook (does the tunnel reach the gateway?): %w", rows, err)
	}
	return nil
}

// lifecycleState checks the row's status and the Clerk user (exists, banned).
func (r *run) lifecycleState(id, status string, exists, banned bool) error {
	a, err := r.admin(id)
	if err != nil {
		return err
	}
	var clerkID string
	for _, c := range r.m.Clerk { // the target's is the last Clerk user created
		clerkID = c
	}
	var gotExists, gotBanned bool
	err = waitFor(10*time.Second, func() (bool, error) {
		var e error
		gotExists, gotBanned, e = r.clerk.UserState(clerkID)
		return gotExists == exists && gotBanned == banned, e
	})
	return errors.Join(want("status", a.Status, status), want("Clerk user exists", gotExists, exists), want("Clerk user banned", gotBanned, banned), err)
}

// superadmin runs cmd/superadmin (built once into -out), answering yes to
// its confirmation. Its output goes to a file, never to the log.
func (r *run) superadmin(name string, args ...string) (outFile string, code int, err error) {
	bin := filepath.Join(r.out, "superadmin"+exeSuffix())
	if _, err := os.Stat(bin); err != nil {
		if b, err := exec.Command("go", "build", "-o", bin, "./cmd/superadmin").CombinedOutput(); err != nil {
			return "", 0, fmt.Errorf("build cmd/superadmin: %w: %s", err, b)
		}
	}
	outFile = filepath.Join(r.out, "superadmin-"+r.m.Marker+"-"+name+".txt")
	f, err := os.Create(outFile)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	cmd := exec.Command(bin, args...)
	cmd.Stdin = strings.NewReader("y\ny\n")
	cmd.Stdout, cmd.Stderr = f, f
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return outFile, ee.ExitCode(), nil
	}
	return outFile, 0, err
}

func exeSuffix() string {
	if os.PathSeparator == '\\' {
		return ".exe"
	}
	return ""
}

// cliActiveRefusal is cmd/superadmin's refusal for an email whose admin is
// already active (TestCLIRefusalMatchesSuperadmin keeps the two in step).
const cliActiveRefusal = "An active admin user already exists for"

// staleGrantCases are W3's stale saves on a target holding k1 and k2 whose
// setup W4 completed. An empty baseline there means "someone else finished
// the setup" (Express's and Go's assertGrantsUnchanged), not a plain change.
func staleGrantCases(k1, k2 string) []struct {
	expected []string
	code     string
} {
	return []struct {
		expected []string
		code     string
	}{
		{[]string{k2}, "PERMISSIONS_CHANGED"},
		{[]string{}, "PERMISSION_SETUP_COMPLETED"},
	}
}

// unavailableIDs reads A3's list: each entry names its admin "adminUserId"
// (admin.reviewerAvailability.service.ts; Go's unavailableReviewer).
func unavailableIDs(data json.RawMessage) ([]string, error) {
	var list []struct {
		AdminUserID string `json:"adminUserId"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("unavailable list: %w", err)
	}
	ids := []string{}
	for _, l := range list {
		if l.AdminUserID == "" {
			return nil, errors.New("unavailable list: an entry without adminUserId")
		}
		ids = append(ids, l.AdminUserID)
	}
	return ids, nil
}
