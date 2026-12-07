package harness

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Invitation is a Clerk invitation, as the Backend API lists it.
type Invitation struct {
	ID     string `json:"id"`
	Email  string `json:"email_address"`
	Status string `json:"status"` // pending, accepted, revoked, expired
	URL    string `json:"url"`    // carries the ticket
}

// Invitations lists the invitations whose address contains query, in the
// given statuses (Clerk lists only pending ones unless a status is named).
// Only +clerk_test addresses are returned.
func (c *Clerk) Invitations(query string, statuses ...string) ([]Invitation, error) {
	if len(statuses) == 0 {
		statuses = []string{"pending", "accepted", "revoked", "expired"}
	}
	var out []Invitation
	for _, st := range statuses {
		var list []Invitation
		path := "/invitations?limit=100&order_by=-created_at&status=" + url.QueryEscape(st) + "&query=" + url.QueryEscape(query)
		if err := c.backend("GET", path, nil, &list); err != nil {
			return nil, err
		}
		for _, inv := range list {
			if strings.Contains(inv.Email, query) && strings.Contains(inv.Email, "+clerk_test@") {
				out = append(out, inv)
			}
		}
	}
	return out, nil
}

// RevokeInvitation revokes a pending invitation; one already revoked,
// accepted or gone is not an error.
func (c *Clerk) RevokeInvitation(id string) error {
	err := c.backend("POST", "/invitations/"+url.PathEscape(id)+"/revoke", nil, nil)
	var ce *ClerkError
	if errors.As(err, &ce) && (ce.status == http.StatusNotFound || ce.status == http.StatusBadRequest || ce.status == http.StatusUnprocessableEntity) {
		return nil
	}
	return err
}

// UserState is what a harness checks about a Clerk user: whether it exists
// and whether it is banned.
func (c *Clerk) UserState(id string) (exists, banned bool, err error) {
	var u struct {
		Banned bool `json:"banned"`
	}
	err = c.backend("GET", "/users/"+url.PathEscape(id), nil, &u)
	var ce *ClerkError
	if errors.As(err, &ce) && ce.status == http.StatusNotFound {
		return false, false, nil
	}
	return err == nil, u.Banned, err
}

// AcceptInvitation signs up through the Frontend API with the invitation's
// ticket, as the ERP's accept page does (signUp.create({strategy: "ticket"})),
// filling whatever the instance still requires. The ticket verifies the
// email, so Clerk sends a real user.created to the admin webhook. It returns
// the new user's id.
func (c *Clerk) AcceptInvitation(inv Invitation, firstName, lastName string) (string, error) {
	if !strings.Contains(inv.Email, "+clerk_test@") {
		return "", fmt.Errorf("refusing to accept a non-test invitation")
	}
	u, err := url.Parse(inv.URL)
	ticket := ""
	if err == nil {
		// The URL is the Frontend API's /v1/tickets/accept?ticket=…, or the
		// redirect's ?__clerk_ticket=… once accepted in a browser.
		if ticket = u.Query().Get("ticket"); ticket == "" {
			ticket = u.Query().Get("__clerk_ticket")
		}
	}
	if ticket == "" {
		return "", fmt.Errorf("clerk %s: the invitation carries no ticket", c.name)
	}
	var db struct {
		Token string `json:"token"`
	}
	if err := c.frontend("POST", "/v1/dev_browser", "", nil, &db); err != nil {
		return "", err
	}
	// The instance's bot protection (a captcha) guards sign-ups; a testing
	// token is Clerk's documented bypass for automated tests on development
	// instances.
	var tt struct {
		Token string `json:"token"`
	}
	if err := c.backend("POST", "/testing_tokens", nil, &tt); err != nil {
		return "", err
	}
	type signUp struct {
		Response struct {
			ID            string   `json:"id"`
			Status        string   `json:"status"`
			MissingFields []string `json:"missing_fields"`
			CreatedUserID string   `json:"created_user_id"`
		} `json:"response"`
	}
	var res signUp
	if err := c.frontendQ("POST", "/v1/client/sign_ups", db.Token, tt.Token, url.Values{"strategy": {"ticket"}, "ticket": {ticket}}, &res); err != nil {
		return "", err
	}
	if res.Response.Status == "missing_requirements" {
		form := url.Values{}
		for _, f := range res.Response.MissingFields {
			switch f {
			case "password":
				b := make([]byte, 16)
				_, _ = rand.Read(b)
				form.Set("password", "Lc!"+hex.EncodeToString(b)) // never printed, never reused
			case "first_name":
				form.Set("first_name", firstName)
			case "last_name":
				form.Set("last_name", lastName)
			case "legal_accepted":
				form.Set("legal_accepted", "true")
			default:
				return "", fmt.Errorf("clerk %s sign-up requires %q, which the harness cannot fill", c.name, f)
			}
		}
		id := res.Response.ID
		res = signUp{}
		if err := c.frontendQ("PATCH", "/v1/client/sign_ups/"+url.PathEscape(id), db.Token, tt.Token, form, &res); err != nil {
			return "", err
		}
	}
	if res.Response.Status != "complete" || res.Response.CreatedUserID == "" {
		return "", fmt.Errorf("clerk %s ticket sign-up did not complete (status %q, missing %v)", c.name, res.Response.Status, res.Response.MissingFields)
	}
	return res.Response.CreatedUserID, nil
}

// UserJSON is the Backend API's user object, as Clerk puts it in a webhook's data.
func (c *Clerk) UserJSON(id string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := c.backend("GET", "/users/"+id, nil, &raw)
	return raw, err
}
