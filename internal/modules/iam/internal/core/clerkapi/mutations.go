package clerkapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The Backend API mutations the admin lifecycle writes make (8F-2c), each
// sent as @clerk/backend 2.x sends it, so the dual-run's recorded calls are
// equal: body keys snake_cased at the top level only (public_metadata keeps
// its keys), query parameters in the SDK's order.

// APIError is a non-2xx answer. Message is Clerk's own reason (the first
// error's long_message, else its message), "" when the body has none;
// StatusText is what the SDK's error.message carries.
type APIError struct {
	Status     int
	Code       string
	Message    string
	StatusText string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("clerk: HTTP %d %s", e.Status, e.Code)
}

// TransportError is a request that got no answer. Its Error is what Node's
// fetch reports ("fetch failed"), which the Express messages carry.
type TransportError struct{ Err error }

func (e *TransportError) Error() string { return "fetch failed" }
func (e *TransportError) Unwrap() error { return e.Err }

// SDKMessage is what Express's `(err as Error).message` holds for err.
func SDKMessage(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.StatusText
	}
	return err.Error()
}

// Reason is Express's invite reason: Clerk's long_message ?? message ?? the
// error's message.
func Reason(err error) string {
	var ae *APIError
	if errors.As(err, &ae) && ae.Message != "" {
		return ae.Message
	}
	return SDKMessage(err)
}

// InvitationParams are the fields sendAdminInvitation passes.
type InvitationParams struct {
	EmailAddress   string
	RedirectURL    string
	PublicMetadata any // a JSON object, sent as is
	ExpiresInDays  int
}

// Invitation is the subset of Clerk's invitation object read here.
type Invitation struct {
	ID           string `json:"id"`
	EmailAddress string `json:"email_address"`
}

// CreateInvitation is ClerkAdminStateService.createInvitation: create with
// notify and ignore_existing, then revoke every OTHER pending invitation for
// the same address (best-effort: a failed list or revoke never fails the
// send, as Promise.allSettled there; a failed list there DOES throw, so it
// does here too).
func (c *Client) CreateInvitation(ctx context.Context, p InvitationParams) (*Invitation, error) {
	var inv Invitation
	body := map[string]any{
		"email_address": p.EmailAddress, "redirect_url": p.RedirectURL, "public_metadata": p.PublicMetadata,
		"expires_in_days": p.ExpiresInDays, "notify": true, "ignore_existing": true,
	}
	if err := c.do(ctx, http.MethodPost, "/invitations", "", body, &inv); err != nil {
		return nil, err
	}
	if _, err := c.revokePending(ctx, p.EmailAddress, inv.ID, false); err != nil {
		return nil, err
	}
	return &inv, nil
}

// RevokePendingInvitations revokes every pending invitation for email (recon
// 05 PR B: deactivation and the emergency lock). Unlike CreateInvitation's
// clean-up, a failed revoke is an error, so the caller's retry repeats it;
// revoking is idempotent. Returns how many it revoked.
func (c *Client) RevokePendingInvitations(ctx context.Context, email string) (int, error) {
	return c.revokePending(ctx, email, "", true)
}

// revokePending lists the address's pending invitations (one page of 100, as
// the SDK call) and revokes each but keep. strict: a failed revoke fails.
func (c *Client) revokePending(ctx context.Context, email, keep string, strict bool) (int, error) {
	email = strings.ToLower(email)
	q := "status=pending&query=" + url.QueryEscape(email) + "&limit=100&paginated=true"
	var list struct {
		Data []Invitation `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/invitations", q, nil, &list); err != nil {
		return 0, err
	}
	n := 0
	for _, other := range list.Data {
		if other.ID == keep || strings.ToLower(other.EmailAddress) != email {
			continue
		}
		err := c.do(ctx, http.MethodPost, "/invitations/"+url.PathEscape(other.ID)+"/revoke", "", nil, nil)
		if err != nil && strict && !IsNotFound(err) {
			return n, err
		}
		if err == nil {
			n++
		}
	}
	return n, nil
}

// IsNotFound: Clerk answered 404 (the user or invitation is already gone).
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// BanUser is users.banUser: Clerk revokes the user's sessions and blocks sign-in.
func (c *Client) BanUser(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/users/"+url.PathEscape(id)+"/ban", "", nil, nil)
}

// UnbanUser is users.unbanUser.
func (c *Client) UnbanUser(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/users/"+url.PathEscape(id)+"/unban", "", nil, nil)
}

// DeleteUser is users.deleteUser.
func (c *Client) DeleteUser(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/users/"+url.PathEscape(id), "", nil, nil)
}

// EnsureDeleted deletes the user, and succeeds only when Clerk definitely has no such
// user any more. A 404 to the deletion is not enough: a proxy or a wrong base URL
// answers one too, and the user would live on with nobody trying again. So it is asked
// for, where only Clerk's own resource_not_found counts.
func (c *Client) EnsureDeleted(ctx context.Context, id string) error {
	err := c.DeleteUser(ctx, id)
	if !IsNotFound(err) {
		return err
	}
	switch _, got := c.GetUser(ctx, id); {
	case errors.Is(got, ErrNotFound):
		return nil
	case got != nil:
		return fmt.Errorf("clerk: the deletion answered 404, and whether the user is gone could not be confirmed: %w", got)
	}
	return errors.New("clerk: the deletion answered 404, but the user still exists")
}

// do sends one request. body nil sends none (the SDK sends no body for a
// request without parameters); out nil discards the answer. Errors never
// carry the key or a body.
func (c *Client) do(ctx context.Context, method, path, query string, body, out any) error {
	if c == nil || c.SecretKey == "" {
		return errors.New("clerk: the realm has no secret key (CLERK_<REALM>_SECRET_KEY)")
	}
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	u := strings.TrimRight(base, "/") + path
	if query != "" {
		u += "?" + query
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.SecretKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return &TransportError{Err: err}
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := &APIError{Status: res.StatusCode, Code: clerkCode(raw), StatusText: http.StatusText(res.StatusCode)}
		var eb struct {
			Errors []struct {
				Message     string `json:"message"`
				LongMessage string `json:"long_message"`
			} `json:"errors"`
		}
		if json.Unmarshal(raw, &eb) == nil && len(eb.Errors) > 0 {
			e.Message = eb.Errors[0].LongMessage
			if e.Message == "" {
				e.Message = eb.Errors[0].Message
			}
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}
