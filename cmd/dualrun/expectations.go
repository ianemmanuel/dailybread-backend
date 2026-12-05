package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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

func (r *runner) expected(rule string, res [2]*result) error {
	name, arg, _ := strings.Cut(rule, ":")
	switch name {
	case "fix20":
		return r.fix20(arg, res)
	}
	return fmt.Errorf("unknown rule %q", rule)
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
