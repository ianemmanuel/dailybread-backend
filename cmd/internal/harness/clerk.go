package harness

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
	"strconv"
	"strings"
	"time"
)

// A minimal Clerk client for development instances only. Every secret key
// must start with sk_test_; anything else stops the run before a request is
// made. Errors never carry a key, a token or a response body.

type Realm string

const (
	Admin    Realm = "admin"
	Merchant Realm = "merchant"
	Customer Realm = "customer"
)

var Realms = []Realm{Admin, Merchant, Customer}

// origins are the apps' origins, sent as Origin when the Frontend API mints a
// token, so azp is what a browser session would carry.
var Origins = map[Realm]string{
	Admin:    "http://localhost:3002",
	Merchant: "http://localhost:3000",
	Customer: "http://localhost:3003",
}

type Clerk struct {
	name   Realm
	secret string // sk_test_…
	fapi   string // the instance's Frontend API origin (its issuer)
	http   *http.Client
}

// LoadClerk reads CLERK_<REALM>_SECRET_KEY and CLERK_<REALM>_ISSUER from the
// Express backend's .env (the development instances).
func LoadClerk(envFile string) (map[Realm]*Clerk, error) {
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
	out := map[Realm]*Clerk{}
	for _, r := range Realms {
		up := strings.ToUpper(string(r))
		key, iss := vals["CLERK_"+up+"_SECRET_KEY"], strings.TrimSuffix(vals["CLERK_"+up+"_ISSUER"], "/")
		if !strings.HasPrefix(key, "sk_test_") {
			return nil, fmt.Errorf("CLERK_%s_SECRET_KEY is missing or not a development (sk_test_) key: refusing to run", up)
		}
		u, err := url.Parse(iss)
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Host, ".clerk.accounts.dev") {
			return nil, fmt.Errorf("CLERK_%s_ISSUER is not a development instance (*.clerk.accounts.dev): refusing to run", up)
		}
		out[r] = &Clerk{name: r, secret: key, fapi: iss, http: &http.Client{Timeout: 20 * time.Second}}
	}
	return out, nil
}

// ClerkError is a failed call, described without its body.
type ClerkError struct {
	call   string
	status int
	code   string
}

func (e *ClerkError) Error() string {
	return fmt.Sprintf("clerk %s: HTTP %d %s", e.call, e.status, e.code)
}

// do sends req, waiting out a rate limit (429) up to eight times (backoff capped at 60 s): the
// development instance limits sign-ins per IP, and a harness signs in several
// actors in a row. Request bodies are strings/bytes readers, so GetBody
// replays them.
func (c *Clerk) do(req *http.Request, call string, out any) error {
	var res *http.Response
	for attempt := 0; ; attempt++ {
		var err error
		if attempt > 0 && req.GetBody != nil {
			if req.Body, err = req.GetBody(); err != nil {
				return err
			}
		}
		res, err = c.http.Do(req)
		if err != nil {
			return fmt.Errorf("clerk %s: %w", call, errors.Unwrap(err))
		}
		if res.StatusCode != http.StatusTooManyRequests || attempt == 8 {
			break
		}
		wait := min(2*time.Second<<attempt, 60*time.Second)
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 && s <= 60 {
			wait = time.Duration(s) * time.Second
		}
		_ = res.Body.Close()
		time.Sleep(wait)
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
		return &ClerkError{call: call, status: res.StatusCode, code: code}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (c *Clerk) backend(method, path string, body any, out any) error {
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

// CreateUser creates a test user. The email must be a +clerk_test address.
func (c *Clerk) CreateUser(email string) (string, error) {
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

func (c *Clerk) DeleteUser(id string) error {
	err := c.backend("DELETE", "/users/"+url.PathEscape(id), nil, nil)
	var ce *ClerkError
	if errors.As(err, &ce) && ce.status == http.StatusNotFound {
		return nil // already gone
	}
	return err
}

// UsersMatching lists the ids of users whose email contains marker.
func (c *Clerk) UsersMatching(marker string) ([]string, error) {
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
type Session struct {
	realm     *Clerk
	devBrowse string // the development instance's browser token
	id        string
}

// SignIn signs the user in through the Frontend API with a sign-in token
// (strategy "ticket"), as a browser at the app's origin would. Its tokens are
// therefore exactly the kind the apps send, azp included.
func (c *Clerk) SignIn(userID string) (*Session, error) {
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
	s := &Session{realm: c, devBrowse: db.Token}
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
func (s *Session) Token() (string, error) {
	var t struct {
		JWT string `json:"jwt"`
	}
	err := s.realm.frontend("POST", "/v1/client/sessions/"+url.PathEscape(s.id)+"/tokens", s.devBrowse, url.Values{}, &t)
	if err == nil && strings.Count(t.JWT, ".") != 2 {
		err = fmt.Errorf("clerk %s: no token in the response", s.realm.name)
	}
	return t.JWT, err
}

func (c *Clerk) frontend(method, path, devBrowser string, form url.Values, out any) error {
	return c.frontendQ(method, path, devBrowser, "", form, out)
}

// frontendQ is frontend with a testing token (Clerk's bot-protection bypass
// for development instances, from POST /testing_tokens), when not empty.
func (c *Clerk) frontendQ(method, path, devBrowser, testingToken string, form url.Values, out any) error {
	q := url.Values{}
	if devBrowser != "" {
		q.Set("__clerk_db_jwt", devBrowser)
	}
	if testingToken != "" {
		q.Set("__clerk_testing_token", testingToken)
	}
	u := c.fapi + path
	if len(q) > 0 {
		u += "?" + q.Encode()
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
	req.Header.Set("Origin", Origins[c.name])
	return c.do(req, string(c.name)+" frontend "+strings.SplitN(path, "/tokens", 2)[0], out)
}

// ClaimFacts reports, without the token, what the harness must know about it.
func ClaimFacts(jwt string) (azp string, sub string) {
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
