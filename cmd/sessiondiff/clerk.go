package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// A minimal Clerk client for development instances only. Every secret key
// must start with sk_test_; anything else stops the run before a request is
// made. Errors never carry a key, a token or a response body.

type realmName string

const (
	realmAdmin    realmName = "admin"
	realmMerchant realmName = "merchant"
	realmCustomer realmName = "customer"
)

var realms = []realmName{realmAdmin, realmMerchant, realmCustomer}

// origins are the apps' origins, sent as Origin when the Frontend API mints a
// token, so azp is what a browser session would carry.
var origins = map[realmName]string{
	realmAdmin:    "http://localhost:3002",
	realmMerchant: "http://localhost:3000",
	realmCustomer: "http://localhost:3003",
}

type clerkRealm struct {
	name   realmName
	secret string // sk_test_…
	fapi   string // the instance's Frontend API origin (its issuer)
	http   *http.Client
}

// loadClerk reads CLERK_<REALM>_SECRET_KEY and CLERK_<REALM>_ISSUER from the
// Express backend's .env (the development instances).
func loadClerk(envFile string) (map[realmName]*clerkRealm, error) {
	f, err := os.Open(envFile)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", envFile, err)
	}
	defer func() { _ = f.Close() }()
	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || strings.HasPrefix(k, "#") || !strings.HasPrefix(k, "CLERK_") {
			continue
		}
		vals[k] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	out := map[realmName]*clerkRealm{}
	for _, r := range realms {
		up := strings.ToUpper(string(r))
		key, iss := vals["CLERK_"+up+"_SECRET_KEY"], strings.TrimSuffix(vals["CLERK_"+up+"_ISSUER"], "/")
		if !strings.HasPrefix(key, "sk_test_") {
			return nil, fmt.Errorf("CLERK_%s_SECRET_KEY is missing or not a development (sk_test_) key: refusing to run", up)
		}
		u, err := url.Parse(iss)
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Host, ".clerk.accounts.dev") {
			return nil, fmt.Errorf("CLERK_%s_ISSUER is not a development instance (*.clerk.accounts.dev): refusing to run", up)
		}
		out[r] = &clerkRealm{name: r, secret: key, fapi: iss, http: &http.Client{Timeout: 20 * time.Second}}
	}
	return out, nil
}

// clerkError is a failed call, described without its body.
type clerkError struct {
	call   string
	status int
	code   string
}

func (e *clerkError) Error() string {
	return fmt.Sprintf("clerk %s: HTTP %d %s", e.call, e.status, e.code)
}

func (c *clerkRealm) do(req *http.Request, call string, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("clerk %s: %w", call, errors.Unwrap(err))
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Errors []struct {
				Code string `json:"code"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(b, &e)
		code := ""
		if len(e.Errors) > 0 {
			code = e.Errors[0].Code
		}
		return &clerkError{call: call, status: res.StatusCode, code: code}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (c *clerkRealm) backend(method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "https://api.clerk.com/v1"+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, string(c.name)+" "+method+" "+strings.SplitN(path, "?", 2)[0], out)
}

// createUser creates a test user. The email must be a +clerk_test address.
func (c *clerkRealm) createUser(email string) (string, error) {
	if !strings.Contains(email, "+clerk_test@") {
		return "", fmt.Errorf("refusing to create a non-test user")
	}
	var u struct {
		ID string `json:"id"`
	}
	err := c.backend("POST", "/users", map[string]any{
		"email_address": []string{email}, "skip_password_requirement": true,
	}, &u)
	return u.ID, err
}

func (c *clerkRealm) deleteUser(id string) error {
	err := c.backend("DELETE", "/users/"+url.PathEscape(id), nil, nil)
	var ce *clerkError
	if errors.As(err, &ce) && ce.status == http.StatusNotFound {
		return nil // already gone
	}
	return err
}

// usersMatching lists the ids of users whose email contains marker.
func (c *clerkRealm) usersMatching(marker string) ([]string, error) {
	var users []struct {
		ID             string `json:"id"`
		EmailAddresses []struct {
			Email string `json:"email_address"`
		} `json:"email_addresses"`
	}
	if err := c.backend("GET", "/users?limit=100&query="+url.QueryEscape(marker), nil, &users); err != nil {
		return nil, err
	}
	var ids []string
	for _, u := range users {
		for _, e := range u.EmailAddresses {
			if strings.Contains(e.Email, marker) && strings.Contains(e.Email, "+clerk_test@") {
				ids = append(ids, u.ID)
				break
			}
		}
	}
	return ids, nil
}

// session is a signed-in browser session, held through the Frontend API the
// way the apps' browsers hold theirs.
type session struct {
	realm     *clerkRealm
	devBrowse string // the development instance's browser token
	id        string
}

// signIn signs the user in through the Frontend API with a sign-in token
// (strategy "ticket"), as a browser at the app's origin would. Its tokens are
// therefore exactly the kind the apps send, azp included.
func (c *clerkRealm) signIn(userID string) (*session, error) {
	var ticket struct {
		Token string `json:"token"`
	}
	if err := c.backend("POST", "/sign_in_tokens", map[string]any{"user_id": userID, "expires_in_seconds": 600}, &ticket); err != nil {
		return nil, err
	}
	var db struct {
		Token string `json:"token"`
	}
	if err := c.frontend("POST", "/v1/dev_browser", "", nil, &db); err != nil {
		return nil, err
	}
	s := &session{realm: c, devBrowse: db.Token}
	var res struct {
		Response struct {
			Status           string `json:"status"`
			CreatedSessionID string `json:"created_session_id"`
		} `json:"response"`
	}
	form := url.Values{"strategy": {"ticket"}, "ticket": {ticket.Token}}
	if err := c.frontend("POST", "/v1/client/sign_ins", s.devBrowse, form, &res); err != nil {
		return nil, err
	}
	if res.Response.Status != "complete" || res.Response.CreatedSessionID == "" {
		return nil, fmt.Errorf("clerk %s sign-in did not complete (status %q)", c.name, res.Response.Status)
	}
	s.id = res.Response.CreatedSessionID
	return s, nil
}

// token mints a fresh session token (they live about 60 s).
func (s *session) token() (string, error) {
	var t struct {
		JWT string `json:"jwt"`
	}
	err := s.realm.frontend("POST", "/v1/client/sessions/"+url.PathEscape(s.id)+"/tokens", s.devBrowse, url.Values{}, &t)
	if err == nil && strings.Count(t.JWT, ".") != 2 {
		err = fmt.Errorf("clerk %s: no token in the response", s.realm.name)
	}
	return t.JWT, err
}

func (c *clerkRealm) frontend(method, path, devBrowser string, form url.Values, out any) error {
	u := c.fapi + path
	if devBrowser != "" {
		u += "?__clerk_db_jwt=" + url.QueryEscape(devBrowser)
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		return err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Origin", origins[c.name])
	return c.do(req, string(c.name)+" frontend "+strings.SplitN(path, "/tokens", 2)[0], out)
}

// claimFacts reports, without the token, what the harness must know about it.
func claimFacts(jwt string) (azp string, sub string) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return "", ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ""
	}
	var c struct {
		AZP string `json:"azp"`
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(b, &c)
	return c.AZP, c.Sub
}
