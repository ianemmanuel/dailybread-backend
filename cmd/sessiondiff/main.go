// Command sessiondiff is the Express ↔ Go diff harness (Go ADR-0002 §3.1,
// first used for slice 8D's session endpoints). It proves a route move is
// byte-equal before the gateway switches it. Run it with `task session-diff`.
//
//	sessiondiff run     -out DIR   fixture mode: create a principal per case in
//	                               the development Clerk instances and the dev
//	                               database, compare Express and Go with each
//	                               one's real token, then delete everything
//	sessiondiff cleanup -manifest FILE   finish the cleanup of a run that died
//	sessiondiff shadow  -out DIR   shadow mode: proxy between the gateway and
//	                               Express, replaying each session request and
//	                               each identity read (GET /api/admin/v1/users…)
//	                               to Go (set EXPRESS_UPSTREAM=host.docker.internal:8009)
//
// Safety: it refuses any Clerk key but sk_test_, any issuer but
// *.clerk.accounts.dev, any DATABASE_URL but localhost, creates only
// +clerk_test users, writes only the tables in fixtureTables, and records
// every user and row in a manifest before going on. It never prints a token,
// a key or a body; a DIFF names paths and kinds, and both bodies are written
// to -out (keep -out outside the repository).
package main

import (
	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"

	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var sessionPaths = map[string]string{
	"/api/admin/v1/auth/session":    "admin",
	"/api/merchant/v1/auth/session": "merchant",
	"/api/customer/v1/auth/session": "customer",
}

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: sessiondiff run|cleanup|shadow [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "cleanup":
		err = cmdCleanup(os.Args[2:])
	case "shadow":
		err = cmdShadow(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Printf("sessiondiff: %v", err)
		os.Exit(1)
	}
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	out := fs.String("out", "", "directory for the manifest and DIFF bodies (outside the repository)")
	envFile := fs.String("express-env", "../DailyBread/apps/backend/.env", "the Express backend's .env (development Clerk keys)")
	express := fs.String("express", "http://127.0.0.1:8000", "Express backend")
	goURL := fs.String("go", "http://127.0.0.1:8001", "Go backend")
	_ = fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("-out is required")
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	clerk, err := harness.LoadClerk(*envFile)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	db, err := openDevDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if swept, err := harness.SweepStrays(ctx, db); err != nil {
		return err
	} else if swept != "" {
		log.Printf("swept late-webhook side effects of earlier harness runs: %s", swept)
	}
	for _, u := range []string{*express, *goURL} {
		res, err := http.Get(u + "/health")
		if err != nil {
			return fmt.Errorf("%s is not up: %w", u, err)
		}
		_ = res.Body.Close()
	}

	marker := "sd" + strconv.FormatInt(time.Now().Unix(), 36)
	m := &manifest{path: filepath.Join(*out, "manifest-"+marker+".json"), Marker: marker, Started: time.Now().UTC()}
	if err := m.save(); err != nil {
		return err
	}
	log.Printf("manifest: %s", m.path)
	r := &runner{ctx: ctx, fx: &fixtures{db: db, m: m}, clerk: clerk, marker: marker,
		express: strings.TrimSuffix(*express, "/"), goURL: strings.TrimSuffix(*goURL, "/"), out: *out,
		logf: log.Printf, http: &http.Client{Timeout: 20 * time.Second}}

	ok, runErr := runFixtures(ctx, r)
	if runErr != nil {
		log.Printf("run stopped: %v", runErr)
	}
	// Always clean up, on a context that an interrupt does not cancel.
	cleanErr := cleanup(context.Background(), db, clerk, m, log.Printf)
	switch {
	case cleanErr != nil:
		return cleanErr
	case runErr != nil:
		return runErr
	case !ok:
		return fmt.Errorf("not every case is byte-equal")
	}
	log.Printf("every case byte-equal (%d cases)", len(r.cases))
	return nil
}

func cmdCleanup(args []string) error {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	path := fs.String("manifest", "", "the manifest of the run to clean up")
	envFile := fs.String("express-env", "../DailyBread/apps/backend/.env", "the Express backend's .env (development Clerk keys)")
	_ = fs.Parse(args)
	m, err := loadManifest(*path)
	if err != nil {
		return err
	}
	clerk, err := harness.LoadClerk(*envFile)
	if err != nil {
		return err
	}
	db, err := openDevDB(context.Background())
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	if swept, err := harness.SweepStrays(ctx, db); err != nil {
		return err
	} else if swept != "" {
		log.Printf("swept late-webhook side effects of earlier harness runs: %s", swept)
	}
	return cleanup(context.Background(), db, clerk, m, log.Printf)
}

func cmdShadow(args []string) error {
	fs := flag.NewFlagSet("shadow", flag.ExitOnError)
	listen := fs.String("listen", ":8009", "address to listen on")
	express := fs.String("express", "http://127.0.0.1:8000", "Express backend")
	goURL := fs.String("go", "http://127.0.0.1:8001", "Go backend")
	out := fs.String("out", "", "directory for the bodies of a DIFF (required; outside the repository)")
	_ = fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("-out is required")
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	target, err := url.Parse(*express)
	if err != nil {
		return err
	}
	h := &shadow{goURL: strings.TrimSuffix(*goURL, "/"), out: *out, client: &http.Client{Timeout: 15 * time.Second}}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = h.compare
	log.Printf("sessiondiff shadow: %s → %s (shadow %s)", *listen, *express, *goURL)
	srv := &http.Server{Addr: *listen, Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

type shadow struct {
	goURL  string
	out    string
	client *http.Client
	mu     sync.Mutex
	n      int
}

// shadowed names a request shadow mode replays: a session (its realm) or an
// 8F-1 identity read ("identity").
func shadowed(path string) (string, bool) {
	if realm, ok := sessionPaths[path]; ok {
		return realm, true
	}
	if path == "/api/admin/v1/users" || strings.HasPrefix(path, "/api/admin/v1/users/") {
		return "identity", true
	}
	return "", false
}

// compare runs after Express answered and before the client sees it.
func (h *shadow) compare(res *http.Response) error {
	req := res.Request
	realm, ok := shadowed(req.URL.Path)
	if req.Method != http.MethodGet || !ok || !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
		return nil
	}
	expressBody, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	res.Body = io.NopCloser(bytes.NewReader(expressBody))

	goReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, h.goURL+req.URL.RequestURI(), nil)
	if err != nil {
		return err
	}
	goReq.Header.Set("Authorization", req.Header.Get("Authorization"))
	goRes, err := h.client.Do(goReq)
	if err != nil {
		log.Printf("%-8s ERROR   Go backend unreachable: %v", realm, err)
		return nil
	}
	goBody, _ := io.ReadAll(goRes.Body)
	_ = goRes.Body.Close()

	verdict := "MATCH"
	switch {
	case res.StatusCode != goRes.StatusCode:
		verdict = fmt.Sprintf("DIFF status express=%d go=%d", res.StatusCode, goRes.StatusCode)
	case bytes.Equal(expressBody, goBody):
	case realm == "identity" && volatileFields.ReplaceAllString(string(expressBody), `"$1":0`) == volatileFields.ReplaceAllString(string(goBody), `"$1":0`):
		// Express writes the caller's lastSeenAt/updatedAt fire-and-forget on
		// every request; shadow mode cannot tell the caller's row from another,
		// so it says which kind of match this is.
		verdict = "MATCH (but lastSeenAt/updatedAt)"
	default:
		verdict = "DIFF " + strings.Join(harness.JSONDiff(expressBody, goBody), "; ")
	}
	if strings.HasPrefix(verdict, "DIFF") {
		h.mu.Lock()
		h.n++
		base := filepath.Join(h.out, fmt.Sprintf("%s-%03d", realm, h.n))
		h.mu.Unlock()
		_ = os.WriteFile(base+".express.json", expressBody, 0o600)
		_ = os.WriteFile(base+".go.json", goBody, 0o600)
		verdict += " → " + base + ".{express,go}.json"
	}
	what := describe(realm, expressBody)
	if realm == "identity" {
		what = routeName(req.URL.Path) + " " + what
	}
	log.Printf("%-8s %-28s %d %5dB sub#%s  %s", realm, what, res.StatusCode, len(expressBody),
		subHash(req.Header.Get("Authorization")), verdict)
	return nil
}

// describe names the case a body is: the merchant lifecycle state, the admin
// scope tier and whether nav dots are present, the customer's book size, or
// the error code.
func describe(realm string, body []byte) string {
	if realm == "identity" { // data is an object or an array
		var e struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(body, &e) != nil {
			return "unparsable"
		}
		if e.Code != "" {
			return "error " + e.Code
		}
		return "ok"
	}
	var b struct {
		Code string         `json:"code"`
		Data map[string]any `json:"data"`
	}
	if json.Unmarshal(body, &b) != nil {
		return "unparsable"
	}
	if b.Code != "" {
		return "error " + b.Code
	}
	switch realm {
	case "merchant":
		s, _ := b.Data["state"].(string)
		if live, ok := b.Data["setupStatus"].(map[string]any); ok {
			s += fmt.Sprintf(" operational=%v", live["operational"])
		}
		return "state=" + s
	case "admin":
		scope, _ := b.Data["scope"].(map[string]any)
		dots := ""
		for i, k := range []string{"hasOpenComplianceIssues", "hasOpenAppealIssues", "hasFlaggedProfiles", "hasFlaggedMeals"} {
			switch b.Data[k] {
			case true:
				dots += strings.ToUpper("capm"[i : i+1])
			case false:
				dots += "capm"[i : i+1]
			default:
				dots += "-"
			}
		}
		perms, _ := b.Data["permissions"].([]any)
		return fmt.Sprintf("tier=%v valid=%v perms=%d dots=%s", scope["tier"], scope["valid"], len(perms), dots)
	case "customer":
		a, _ := b.Data["addresses"].([]any)
		m, _ := b.Data["markets"].([]any)
		var st []string
		for _, x := range a {
			if sv, ok := x.(map[string]any)["serviceability"].(map[string]any); ok {
				st = append(st, fmt.Sprint(sv["status"]))
			}
		}
		return fmt.Sprintf("addresses=%d markets=%d %s", len(a), len(m), strings.Join(st, ","))
	}
	return ""
}

// subHash identifies a principal across lines without printing anything that
// could be replayed: a short hash of the token's subject.
func subHash(authorization string) string {
	parts := strings.Split(strings.TrimPrefix(authorization, "Bearer "), ".")
	if len(parts) != 3 {
		return "-"
	}
	payload, err := decodeSegment(parts[1])
	if err != nil {
		return "-"
	}
	var c struct {
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(payload, &c)
	sum := sha256.Sum256([]byte(c.Sub))
	return hex.EncodeToString(sum[:3])
}

func decodeSegment(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}
