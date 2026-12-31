// Package clerkapi reads users from a realm's Clerk Backend API (Go ADR-0002
// §2.8): the source of a principal's profile, never the token or the request.
// It also parses the user object Clerk sends in webhook payloads, which has
// the same shape.
package clerkapi

import (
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

// DefaultBaseURL is Clerk's Backend API.
const DefaultBaseURL = "https://api.clerk.com/v1"

// ErrNotFound: Clerk DEFINITIVELY has no such user (deleted, or a dashboard
// test event's made-up id): HTTP 404 with Clerk's own error code
// resource_not_found. Any other 404 (a proxy, a wrong base URL) is an
// ordinary error, so nothing is ever deleted on an ambiguous answer.
var ErrNotFound = errors.New("clerk: user not found")

// Client is one realm's Backend API client.
type Client struct {
	BaseURL   string // DefaultBaseURL when empty
	SecretKey string
	HTTP      *http.Client
}

// User is the subset of Clerk's user object IAM reads.
type User struct {
	ID                    string         `json:"id"`
	PrimaryEmailAddressID string         `json:"primary_email_address_id"`
	EmailAddresses        []EmailAddress `json:"email_addresses"`
	FirstName             *string        `json:"first_name"`
	LastName              *string        `json:"last_name"`
	PrimaryPhoneNumberID  string         `json:"primary_phone_number_id"`
	PhoneNumbers          []PhoneNumber  `json:"phone_numbers"`
	UpdatedAt             int64          `json:"updated_at"` // Unix ms
}

// EmailAddress is one of a user's addresses.
type EmailAddress struct {
	ID           string `json:"id"`
	EmailAddress string `json:"email_address"`
	// Verification is absent on some hand-fired test events: absent reads as
	// NOT verified (PrimaryEmailVerified).
	Verification *struct {
		Status *string `json:"status"`
	} `json:"verification"`
}

// PhoneNumber is one of a user's phone numbers.
type PhoneNumber struct {
	ID          string `json:"id"`
	PhoneNumber string `json:"phone_number"`
}

// GetUser reads GET /users/{id}.
func (c *Client) GetUser(ctx context.Context, id string) (*User, error) {
	if c == nil || c.SecretKey == "" {
		return nil, errors.New("clerk: the realm has no secret key (CLERK_<REALM>_SECRET_KEY)")
	}
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/users/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.SecretKey)
	res, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL is harmless, but keep errors short and key-free
		}
		return nil, fmt.Errorf("clerk: get user: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusNotFound && clerkCode(body) == "resource_not_found":
		return nil, ErrNotFound
	case res.StatusCode == http.StatusNotFound:
		return nil, errors.New("clerk: get user: HTTP 404 without Clerk's resource_not_found code")
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("clerk: get user: HTTP %d", res.StatusCode) // never the body
	}
	var u User
	if err := json.Unmarshal(body, &u); err != nil {
		return nil, fmt.Errorf("clerk: get user: %w", err)
	}
	return &u, nil
}

// clerkCode is the first error code of a Clerk error body ("" when none).
func clerkCode(body []byte) string {
	var e struct {
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &e) != nil || len(e.Errors) == 0 {
		return ""
	}
	return e.Errors[0].Code
}

// PrimaryEmail is the primary address by its pointer, else the first one
// (seen with some social sign-ups), lower-cased and trimmed; "" when none.
func (u *User) PrimaryEmail() string {
	for _, e := range u.EmailAddresses {
		if e.ID == u.PrimaryEmailAddressID {
			return normalize(e.EmailAddress)
		}
	}
	if len(u.EmailAddresses) > 0 {
		return normalize(u.EmailAddresses[0].EmailAddress)
	}
	return ""
}

// RawPrimaryEmail is extractPrimaryEmail (clerk.webhook.utils.ts): the
// address the primary pointer names, else the first one, NOT normalised; ""
// when the user has none.
func (u *User) RawPrimaryEmail() string {
	for _, e := range u.EmailAddresses {
		if e.ID == u.PrimaryEmailAddressID {
			return e.EmailAddress
		}
	}
	if len(u.EmailAddresses) > 0 {
		return u.EmailAddresses[0].EmailAddress
	}
	return ""
}

// PrimaryEmailVerified is isPrimaryEmailVerified: the address the primary
// pointer names (no fallback) has verification.status "verified".
func (u *User) PrimaryEmailVerified() bool {
	for _, e := range u.EmailAddresses {
		if e.ID == u.PrimaryEmailAddressID {
			return e.Verification != nil && e.Verification.Status != nil && *e.Verification.Status == "verified"
		}
	}
	return false
}

// VerifiedEmails are the addresses Clerk has verified, lower-cased and trimmed.
func (u *User) VerifiedEmails() []string {
	out := []string{}
	for _, e := range u.EmailAddresses {
		if v := e.Verification; v != nil && v.Status != nil && *v.Status == "verified" && normalize(e.EmailAddress) != "" {
			out = append(out, normalize(e.EmailAddress))
		}
	}
	return out
}

// PrimaryPhone is resolved like the email; nil when the user gave none.
func (u *User) PrimaryPhone() *string {
	var p string
	for _, n := range u.PhoneNumbers {
		if n.ID == u.PrimaryPhoneNumberID {
			p = n.PhoneNumber
		}
	}
	if p == "" && len(u.PhoneNumbers) > 0 {
		p = u.PhoneNumbers[0].PhoneNumber
	}
	if p == "" {
		return nil
	}
	return &p
}

// Names are the first and last name, trimmed; nil for one that is not set, as
// after a social sign-up whose provider gave none.
func (u *User) Names() (first, last *string) { return filled(u.FirstName), filled(u.LastName) }

func filled(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	t := strings.TrimSpace(*s)
	return &t
}

// Updated is Clerk's updated_at; the zero time when absent.
func (u *User) Updated() time.Time {
	if u.UpdatedAt <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(u.UpdatedAt).UTC()
}

func normalize(e string) string { return strings.ToLower(strings.TrimSpace(e)) }
