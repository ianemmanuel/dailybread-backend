// Command sessiondiff is the Express ↔ Go diff harness for the session
// endpoints (Go ADR-0002 §3.1, slice 8D). It runs in SHADOW mode, so it needs
// real Clerk tokens and nothing else: it sits between the local gateway and
// the Express backend, passes every request through unchanged, and for each
// GET /api/{admin,merchant,customer}/v1/auth/session that carries a bearer
// token it replays the same request, same token, to the Go backend and
// compares the two responses byte for byte. The apps only ever see Express's
// answer.
//
//	go run ./cmd/sessiondiff -out <dir outside the repo>
//	EXPRESS_UPSTREAM=host.docker.internal:8009 docker compose up -d --no-deps gateway
//	… sign in to each app and open pages that load the session …
//	docker compose up -d --no-deps gateway   # back to Express
//
// One line per compared request goes to stdout: realm, the lifecycle state or
// scope tier the body reports, and MATCH or DIFF. It never prints a token or a
// body. On a DIFF both bodies are written to -out (they hold personal data,
// so -out must be outside the repository and is never committed).
package main

import (
	"bytes"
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
	"path/filepath"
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
	listen := flag.String("listen", ":8009", "address to listen on")
	express := flag.String("express", "http://127.0.0.1:8000", "Express backend")
	goURL := flag.String("go", "http://127.0.0.1:8001", "Go backend")
	out := flag.String("out", "", "directory for the bodies of a DIFF (required; outside the repository)")
	flag.Parse()
	if *out == "" {
		log.Fatal("sessiondiff: -out is required")
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		log.Fatal(err)
	}
	target, err := url.Parse(*express)
	if err != nil {
		log.Fatal(err)
	}
	h := &harness{goURL: strings.TrimSuffix(*goURL, "/"), out: *out, client: &http.Client{Timeout: 15 * time.Second}}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = h.compare
	log.Printf("sessiondiff: %s → %s (shadow %s)", *listen, *express, *goURL)
	srv := &http.Server{Addr: *listen, Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

type harness struct {
	goURL  string
	out    string
	client *http.Client
	mu     sync.Mutex
	n      int
}

// compare runs after Express answered and before the client sees it.
func (h *harness) compare(res *http.Response) error {
	req := res.Request
	realm, ok := sessionPaths[req.URL.Path]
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
	case !bytes.Equal(expressBody, goBody):
		verdict = "DIFF body"
		if canonical(expressBody) == canonical(goBody) {
			verdict = "DIFF key order only"
		}
	}
	if verdict != "MATCH" {
		h.mu.Lock()
		h.n++
		base := filepath.Join(h.out, fmt.Sprintf("%s-%03d", realm, h.n))
		h.mu.Unlock()
		_ = os.WriteFile(base+".express.json", expressBody, 0o600)
		_ = os.WriteFile(base+".go.json", goBody, 0o600)
		verdict += " → " + base + ".{express,go}.json"
	}
	log.Printf("%-8s %-28s %d %5dB sub#%s  %s", realm, describe(realm, expressBody), res.StatusCode, len(expressBody),
		subHash(req.Header.Get("Authorization")), verdict)
	return nil
}

// describe names the case a body is: the merchant lifecycle state, the admin
// scope tier and whether nav dots are present, the customer's book size, or
// the error code.
func describe(realm string, body []byte) string {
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
		if live, ok := b.Data["goLiveStatus"].(map[string]any); ok {
			s += fmt.Sprintf(" canGoLive=%v", live["canGoLive"])
		}
		return "state=" + s
	case "admin":
		scope, _ := b.Data["scope"].(map[string]any)
		dots := 0
		for _, k := range []string{"hasOpenComplianceIssues", "hasOpenAppealIssues", "hasFlaggedProfiles", "hasFlaggedMeals"} {
			if _, ok := b.Data[k]; ok {
				dots++
			}
		}
		return fmt.Sprintf("tier=%v valid=%v dots=%d", scope["tier"], scope["valid"], dots)
	case "customer":
		a, _ := b.Data["addresses"].([]any)
		m, _ := b.Data["markets"].([]any)
		return fmt.Sprintf("addresses=%d markets=%d", len(a), len(m))
	}
	return ""
}

// canonical re-encodes JSON with sorted keys, to tell key order from content.
func canonical(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return string(b)
	}
	out, _ := json.Marshal(v)
	return string(out)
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
