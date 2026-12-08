package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
)

// ---- admin webhook deliveries (8F-2d) -------------------------------------------
//
// Both servers are given the same test signing secret (CLERK_ADMIN_WEBHOOK_SECRET,
// made per run, never the development instance's), so the harness delivers one
// event to each as Clerk (Svix) would. Only the paths both answer alike are
// scripted: a bad signature, a payload without an email and a redelivery are
// the plan's accepted inbox differences (Express 400 and reprocessing; Go 401,
// 200 Permanent and a no-op), proven by the Go tests instead.

// newHookSecret is a Svix signing secret for this run only.
func newHookSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "whsec_" + base64.StdEncoding.EncodeToString(b)
}

// delivery builds a signed POST /webhooks/clerk/admin of the step's event.
// The svix-id is the same on both sides (each side's inbox sees it once).
func (r *runner) delivery(s *side, st step, data io.Reader) (*http.Request, error) {
	d := []byte("null")
	if data != nil {
		var err error
		if d, err = io.ReadAll(data); err != nil {
			return nil, err
		}
	}
	payload, err := json.Marshal(map[string]any{"data": json.RawMessage(d), "object": "event", "type": st.hook})
	if err != nil {
		return nil, fmt.Errorf("event %s: data is not JSON: %w", st.name, err)
	}
	h, err := iamtest.SignWebhook(r.hookSecret, fmt.Sprintf("msg_dualrun_%s_%d", r.marker, r.steps), time.Now(), payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, s.base+"/webhooks/clerk/admin", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// clerkUserJSON is a user.created event's data: one primary address.
func clerkUserJSON(id, email, verification string) *string {
	return s(fmt.Sprintf(`{"id":%q,"object":"user","primary_email_address_id":"idn_1","email_addresses":[{"id":"idn_1","email_address":%q,"verification":{"status":%q}}]}`,
		id, email, verification))
}

// ---- declared differences ---------------------------------------------------------
//
// A step that names one of these is compared only after the rule has checked
// that the difference is exactly the declared one and taken it out. Nothing
// else is ever excused.
//
//   fix20:<fixture>  8F plan §8 #20, declared fix-during-port. On user.deleted
//                    the Express backend audits with adminUserId = the Clerk
//                    user id, which violates AuditLog's foreign key, so its
//                    fire-and-forget logger drops the row. Go writes the row
//                    with adminUserId = the system user and entityId = the
//                    deactivated AdminUser. The rule requires: no
//                    admin_user.deactivated row on the Express side; on the
//                    Go side exactly one, for that fixture, by the system
//                    user, with Express's intended changes and metadata.
//                    capture sets the step's rows of that action aside on
//                    both sides before normalisation (so the extra row takes
//                    no id symbol and later numbering stays aligned);
//                    everything else must still be equal.

const systemUserID = "00000000-0000-0000-0000-000000000001"

// excusedAction is the AuditLog action a rule sets aside before
// normalisation ("" for none).
func excusedAction(rule string) string {
	if strings.HasPrefix(rule, "fix20:") {
		return "admin_user.deactivated"
	}
	return ""
}

func (r *runner) expected(rules string, res [2]*result) error {
	byName := map[string]string{}
	for _, rule := range strings.Split(rules, ",") {
		if rule = strings.TrimSpace(rule); rule == "" {
			continue
		}
		name, arg, _ := strings.Cut(rule, ":")
		if _, ok := map[string]bool{"fix20": true, "fix25": true, "fix26": true, "fix27": true, "event": true, "bodyorder": true}[name]; !ok {
			return fmt.Errorf("unknown rule %q", rule)
		}
		byName[name] = arg
	}
	// In this order: the email first (#25), so the invitation's body (#26)
	// and the rows compare with Express's spelling.
	if arg, ok := byName["fix20"]; ok {
		if err := r.fix20(arg, res); err != nil {
			return err
		}
	}
	if arg, ok := byName["fix25"]; ok {
		if err := r.fix25(arg, res); err != nil {
			return err
		}
	}
	r.declared.mapEmails(res[1])
	if arg, ok := byName["fix26"]; ok {
		if err := r.fix26(arg, res); err != nil {
			return err
		}
	}
	if err := r.declared.expiries(res); err != nil {
		return err
	}
	if arg, ok := byName["fix27"]; ok {
		if err := r.fix27(arg, res); err != nil {
			return err
		}
	}
	r.declared.dropFrozen(res)
	if arg, ok := byName["event"]; ok {
		if err := r.eventRule(arg, res); err != nil {
			return err
		}
	}
	if _, ok := byName["bodyorder"]; ok {
		if err := r.bodyOrderRule(res); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) fix20(fixture string, res [2]*result) error {
	target := r.ids[fixture]
	if target == "" {
		return fmt.Errorf("no fixture %q", fixture)
	}
	clerkID := "user_dualrun_" + r.marker + "_" + strings.ReplaceAll(fixture, "-", "_")
	if n := len(res[0].excused); n != 0 {
		return fmt.Errorf("the Express backend stored %d admin_user.deactivated row(s) (the fix is no longer a difference)", n)
	}
	if n := len(res[1].excused); n != 1 {
		return fmt.Errorf("go wrote %d admin_user.deactivated rows, want 1", n)
	}
	m := res[1].excused[0]
	want := map[string]any{
		"adminUserId": systemUserID, "entityType": "AdminUser", "entityId": target,
		"changes": map[string]any{
			"before": map[string]any{"clerkUserId": clerkID},
			"after":  map[string]any{"status": "deactivated", "clerkUserId": nil},
		},
		"metadata": map[string]any{"trigger": "clerk_webhook", "event": "user.deleted"},
	}
	for k, v := range want {
		a, _ := json.Marshal(m[k])
		b, _ := json.Marshal(v)
		if !bytes.Equal(a, b) {
			return fmt.Errorf("go's admin_user.deactivated row: column %s differs from the declared fix", k)
		}
	}
	return nil
}

// ---- #25-#27: the super-admin CLI (8F-2e) -------------------------------------
//
//   fix25:<fixture>  the address is given upper-cased; Express stores and
//                    invites it as given, Go trimmed and lower-cased. The
//                    rule requires exactly that, then (in this step and every
//                    later one) reads Go's spelling as Express's.
//   fix26:<fixture>  Express invites without expiry; Go sends Express's
//                    body plus expires_in_days 30 and ignore_existing, then
//                    lists the address's pending invitations and revokes the
//                    others, and sets invitationExpiresAt (NOW+30d). The rule
//                    requires exactly that; from then on the account's
//                    invitationExpiresAt must stay null on Express and a
//                    "+30d" stamp on Go, and is then set aside.
//   fix27:<fixture>  a suspended or deactivated account: Express re-invites
//                    it (exit 0, status invited, one invitation); Go refuses
//                    (exit 1, no change, no Clerk call). The account's row is
//                    then set aside on both sides for the rest of the run.

// declared holds the rules' lasting effects: rows that stay different.
type declared struct {
	emails  map[string]string // Go's (normalised) address → Express's
	expires map[string]bool   // Express's address of an account invited by the CLI
	frozen  map[string]bool   // Express's address of a fix27 account
}

func (d *declared) any() bool { return len(d.emails)+len(d.expires)+len(d.frozen) > 0 }

func (r *runner) fix25(fixture string, res [2]*result) error {
	lower, upper := r.email(fixture), strings.ToUpper(r.email(fixture))
	has := func(x *result, v string) bool {
		q := `"` + v + `"`
		for _, rows := range x.state {
			for _, row := range rows {
				if strings.Contains(row, q) {
					return true
				}
			}
		}
		return false
	}
	if !has(res[0], upper) || has(res[0], lower) {
		return fmt.Errorf("the Express backend did not store the address as given")
	}
	if !has(res[1], lower) || has(res[1], upper) {
		return fmt.Errorf("go did not store the normalised address")
	}
	if r.declared.emails == nil {
		r.declared.emails = map[string]string{}
	}
	r.declared.emails[lower] = upper
	return nil
}

// mapEmails reads Go's normalised spellings as Express's (fix25).
func (d *declared) mapEmails(x *result) {
	if len(d.emails) == 0 {
		return
	}
	swap := func(s string) string {
		for lower, upper := range d.emails {
			s = strings.ReplaceAll(s, `"`+lower+`"`, `"`+upper+`"`)
		}
		return s
	}
	for t, rows := range x.state {
		for i := range rows {
			rows[i] = swap(rows[i])
		}
		x.state[t] = rows
	}
	// capture orders AdminUser by email: order again by the new spelling.
	emailKey := func(row string) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(row), &m)
		b, _ := json.Marshal(m["email"])
		return string(b)
	}
	slices.SortStableFunc(x.state["AdminUser"], func(a, b string) int { return strings.Compare(emailKey(a), emailKey(b)) })
	for i := range x.calls {
		x.calls[i] = swap(x.calls[i])
	}
}

func (r *runner) fix26(fixture string, res [2]*result) error {
	email := r.email(fixture)
	if up, ok := r.declared.emails[email]; ok {
		email = up
	}
	ex, gc := res[0].calls, res[1].calls
	if len(ex) != 1 || !strings.HasPrefix(ex[0], "POST /v1/invitations? ") {
		return fmt.Errorf("the Express backend made %d Clerk call(s), want one invitation", len(ex))
	}
	if len(gc) < 2 || !strings.HasPrefix(gc[0], "POST /v1/invitations? ") || !strings.HasPrefix(gc[1], "GET /v1/invitations?status=pending&query=") {
		return fmt.Errorf("go's Clerk calls are not invitation, list, revokes")
	}
	for _, c := range gc[2:] {
		if !strings.HasPrefix(c, "POST /v1/invitations/") || !strings.Contains(c, "/revoke?") {
			return fmt.Errorf("go made a Clerk call other than a revoke after the list")
		}
	}
	var eb, gb map[string]any
	if json.Unmarshal([]byte(strings.TrimPrefix(ex[0], "POST /v1/invitations? ")), &eb) != nil ||
		json.Unmarshal([]byte(strings.TrimPrefix(gc[0], "POST /v1/invitations? ")), &gb) != nil {
		return fmt.Errorf("an invitation body is not JSON")
	}
	if eb["email_address"] != email {
		return fmt.Errorf("the invitation is not for the fixture's address")
	}
	if gb["expires_in_days"] != float64(30) || gb["ignore_existing"] != true || eb["expires_in_days"] != nil {
		return fmt.Errorf("the invitations' expiry fields are not as declared")
	}
	delete(gb, "expires_in_days")
	delete(gb, "ignore_existing")
	a, _ := json.Marshal(eb)
	b, _ := json.Marshal(gb)
	if !bytes.Equal(a, b) {
		return fmt.Errorf("go's invitation body differs beyond the declared fields")
	}
	res[1].calls = res[0].calls
	if r.declared.expires == nil {
		r.declared.expires = map[string]bool{}
	}
	r.declared.expires[email] = true
	return nil
}

var plus30d = regexp.MustCompile(`^(NOW|STEP\d+)\+30d$`)

// expiries checks and sets aside fix26's invitationExpiresAt.
func (d *declared) expiries(res [2]*result) error {
	if len(d.expires) == 0 {
		return nil
	}
	for side, x := range res {
		rows := x.state["AdminUser"]
		for i, row := range rows {
			var m map[string]any
			if json.Unmarshal([]byte(row), &m) != nil {
				continue
			}
			email, _ := m["email"].(string)
			if !d.expires[email] {
				continue
			}
			v, _ := m["invitationExpiresAt"].(string)
			if side == 0 && m["invitationExpiresAt"] != nil {
				return fmt.Errorf("the Express backend set invitationExpiresAt on a CLI-invited account")
			}
			if side == 1 && !plus30d.MatchString(v) {
				return fmt.Errorf("go's CLI-invited account has no 30-day invitationExpiresAt")
			}
			m["invitationExpiresAt"] = nil
			b, _ := json.Marshal(m)
			rows[i] = string(b)
		}
	}
	return nil
}

func (r *runner) fix27(fixture string, res [2]*result) error {
	email := r.email(fixture)
	before := ""
	if res[0].status != 0 || res[1].status != 1 {
		return fmt.Errorf("exit codes express %d, go %d; want 0 and 1", res[0].status, res[1].status)
	}
	if len(res[1].calls) != 0 || len(res[0].calls) != 1 || !strings.HasPrefix(res[0].calls[0], "POST /v1/invitations? ") {
		return fmt.Errorf("clerk calls: express %d, go %d; want one and none", len(res[0].calls), len(res[1].calls))
	}
	status := func(x *result) string {
		for _, row := range x.state["AdminUser"] {
			var m map[string]any
			if json.Unmarshal([]byte(row), &m) == nil && m["email"] == email {
				s, _ := m["status"].(string)
				return s
			}
		}
		return ""
	}
	if before = status(res[1]); before != "suspended" && before != "deactivated" {
		return fmt.Errorf("go's account is %q, want it unchanged (suspended or deactivated)", before)
	}
	if status(res[0]) != "invited" {
		return fmt.Errorf("the Express backend did not re-invite the account")
	}
	if len(res[0].state["AuditLog"])+len(res[1].state["AuditLog"]) != 0 {
		return fmt.Errorf("a resend wrote an audit row")
	}
	res[1].status, res[1].calls = res[0].status, res[0].calls
	if r.declared.frozen == nil {
		r.declared.frozen = map[string]bool{}
	}
	r.declared.frozen[email] = true
	return nil
}

// dropFrozen sets fix27's accounts aside on both sides.
func (d *declared) dropFrozen(res [2]*result) {
	if len(d.frozen) == 0 {
		return
	}
	for _, x := range res {
		var keep []string
		for _, row := range x.state["AdminUser"] {
			var m map[string]any
			if json.Unmarshal([]byte(row), &m) == nil {
				if e, _ := m["email"].(string); d.frozen[e] {
					continue
				}
			}
			keep = append(keep, row)
		}
		x.state["AdminUser"] = keep
	}
}
