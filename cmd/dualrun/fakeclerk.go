package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// fakeClerk is the recording Clerk proxy (8F plan §3.2): one per side, so
// each server's calls are attributed to it. It ANSWERS the Backend API
// mutations itself, with Clerk-shaped bodies, and records them — so the two
// runs share no Clerk state, no real invitation or ban is sent, and the calls
// become a compared artifact. Reads authentication may need (GET
// /v1/users/{id}, /v1/jwks) are forwarded to the real development instance,
// with the caller's own sk_test_ key. Anything else answers 501 and is
// recorded, so an unexpected call shows up as a difference.
type fakeClerk struct {
	url   string
	ln    net.Listener
	srv   *http.Server
	mu    sync.Mutex
	calls []clerkCall
	inv   []*invitation
	next  int
}

// clerkCall is one recorded request; the body is the JSON the server sent.
type clerkCall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Query  string          `json:"query,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
}

type invitation struct {
	ID             string          `json:"id"`
	Object         string          `json:"object"`
	EmailAddress   string          `json:"email_address"`
	PublicMetadata json.RawMessage `json:"public_metadata"`
	Revoked        bool            `json:"revoked"`
	Status         string          `json:"status"`
	URL            string          `json:"url"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
	ExpiresAt      *int64          `json:"expires_at"`
}

const realClerkAPI = "https://api.clerk.com"

func newFakeClerk() (*fakeClerk, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &fakeClerk{ln: ln, url: "http://" + ln.Addr().String()}
	f.srv = &http.Server{Handler: http.HandlerFunc(f.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = f.srv.Serve(ln) }()
	return f, nil
}

func (f *fakeClerk) close() { _ = f.srv.Close() }

// take returns and clears the calls recorded since the last take.
func (f *fakeClerk) take() []clerkCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeClerk) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	call := clerkCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery}
	if json.Valid(body) {
		call.Body = body
	} else if len(body) > 0 {
		call.Body, _ = json.Marshal(string(body))
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()

	p := strings.TrimSuffix(r.URL.Path, "/")
	seg := strings.Split(strings.TrimPrefix(p, "/v1/"), "/")
	switch {
	case r.Method == http.MethodPost && p == "/v1/invitations":
		f.createInvitation(w, body)
	case r.Method == http.MethodGet && p == "/v1/invitations":
		f.listInvitations(w, r.URL.Query())
	case r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "invitations" && seg[2] == "revoke":
		f.revokeInvitation(w, seg[1])
	case r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "users" && (seg[2] == "ban" || seg[2] == "unban"):
		writeJSON(w, http.StatusOK, fakeUser(seg[1], seg[2] == "ban"))
	case r.Method == http.MethodDelete && len(seg) == 2 && seg[0] == "users":
		writeJSON(w, http.StatusOK, map[string]any{"object": "user", "id": seg[1], "deleted": true})
	case r.Method == http.MethodGet && (p == "/v1/jwks" || (len(seg) == 2 && seg[0] == "users")):
		f.forward(w, r)
	default:
		writeJSON(w, http.StatusNotImplemented, clerkErr("not_implemented", "dualrun fake Clerk: unexpected call"))
	}
}

func (f *fakeClerk) createInvitation(w http.ResponseWriter, body []byte) {
	var in struct {
		EmailAddress   string          `json:"email_address"`
		PublicMetadata json.RawMessage `json:"public_metadata"`
		ExpiresInDays  *int            `json:"expires_in_days"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.EmailAddress == "" {
		writeJSON(w, http.StatusUnprocessableEntity, clerkErr("form_param_missing", "email_address is required"))
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	now := time.Now().UnixMilli()
	inv := &invitation{ID: fmt.Sprintf("inv_dualrun_%04d", f.next), Object: "invitation", EmailAddress: in.EmailAddress,
		PublicMetadata: in.PublicMetadata, Status: "pending", URL: "https://example.invalid/accept", CreatedAt: now, UpdatedAt: now}
	if len(inv.PublicMetadata) == 0 {
		inv.PublicMetadata = json.RawMessage(`{}`)
	}
	if in.ExpiresInDays != nil {
		exp := now + int64(*in.ExpiresInDays)*24*3600*1000
		inv.ExpiresAt = &exp
	}
	f.inv = append(f.inv, inv)
	writeJSON(w, http.StatusOK, inv)
}

// listInvitations is GET /v1/invitations: newest first, filtered by status
// and by query as a substring of the address (Clerk's behaviour).
func (f *fakeClerk) listInvitations(w http.ResponseWriter, q url.Values) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data := []*invitation{}
	for i := len(f.inv) - 1; i >= 0; i-- {
		inv := f.inv[i]
		if s := q.Get("status"); s != "" && inv.Status != s {
			continue
		}
		if s := q.Get("query"); s != "" && !strings.Contains(inv.EmailAddress, s) {
			continue
		}
		data = append(data, inv)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "total_count": len(data)})
}

func (f *fakeClerk) revokeInvitation(w http.ResponseWriter, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.inv {
		if inv.ID == id {
			inv.Revoked, inv.Status, inv.UpdatedAt = true, "revoked", time.Now().UnixMilli()
			writeJSON(w, http.StatusOK, inv)
			return
		}
	}
	writeJSON(w, http.StatusNotFound, clerkErr("resource_not_found", "not found"))
}

// forward passes a read to the real development instance with the caller's
// key, which must be a development key.
func (f *fakeClerk) forward(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer sk_test_") {
		writeJSON(w, http.StatusForbidden, clerkErr("refused", "dualrun forwards only development (sk_test_) calls"))
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, realClerkAPI+r.URL.RequestURI(), nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, clerkErr("forward_failed", "bad request"))
		return
	}
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, clerkErr("forward_failed", "development instance unreachable"))
		return
	}
	defer func() { _ = res.Body.Close() }()
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// fakeUser is a Clerk User object with the collections the SDK maps over.
func fakeUser(id string, banned bool) map[string]any {
	now := time.Now().UnixMilli()
	return map[string]any{
		"object": "user", "id": id, "banned": banned, "locked": false,
		"email_addresses": []any{}, "phone_numbers": []any{}, "web3_wallets": []any{}, "external_accounts": []any{},
		"saml_accounts": []any{}, "enterprise_accounts": []any{}, "passkeys": []any{},
		"public_metadata": map[string]any{}, "private_metadata": map[string]any{}, "unsafe_metadata": map[string]any{},
		"created_at": now, "updated_at": now,
	}
}

func clerkErr(code, msg string) map[string]any {
	return map[string]any{"errors": []any{map[string]any{"code": code, "message": msg, "long_message": msg}}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
