package main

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

// The webhook tunnel must reach the gateway, never a backend (CLAUDE.md
// "Webhook tunnel"). Clerk delivers the admin webhook through it, so a
// tunnel pointing at the Express backend sends every real delivery to
// Express even after the gateway switch: the 8F-2 cutover's first live run
// saw exactly that (an admin activated, but no row in Go's inbox). A /health
// probe cannot tell: both backends answer it 200.

// ngrokTunnel is one tunnel from ngrok's local API.
type ngrokTunnel struct {
	PublicURL string `json:"public_url"`
	Config    struct {
		Addr string `json:"addr"`
	} `json:"config"`
}

// findTunnel reads ngrok's local API (api, e.g. http://localhost:4040) and
// returns the https tunnel's public URL and the local address it forwards to.
func findTunnel(ctx context.Context, api string) (public, addr string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(api, "/")+"/api/tunnels", nil)
	if err != nil {
		return "", "", err
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return "", "", fmt.Errorf("ngrok's local API (%s) is not answering: is the tunnel up? %w", api, err)
	}
	defer func() { _ = res.Body.Close() }()
	var body struct {
		Tunnels []ngrokTunnel `json:"tunnels"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return "", "", fmt.Errorf("ngrok's local API: %w", err)
	}
	for _, t := range body.Tunnels {
		if strings.HasPrefix(t.PublicURL, "https://") {
			return t.PublicURL, t.Config.Addr, nil
		}
	}
	return "", "", errors.New("ngrok has no https tunnel")
}

// forwardsToGateway reports whether a tunnel's local address is the gateway's
// port (addr "http://localhost:8080" or "8080" for gateway http://localhost:8080).
func forwardsToGateway(addr, gateway string) bool {
	g, err := url.Parse(gateway)
	if err != nil {
		return false
	}
	port := g.Port()
	if port == "" {
		port = "80"
	}
	a := addr
	if !strings.Contains(a, "://") {
		a = "http://" + a
	}
	u, err := url.Parse(a)
	if err != nil {
		return false
	}
	p := u.Port()
	if p == "" {
		p = u.Host // a bare port: "8080"
	}
	return p == port
}

// checkTunnel proves the path Clerk uses reaches Go: an unsigned POST to the
// admin webhook through the public URL must be refused by Go's webhook core
// (401 INVALID_WEBHOOK_SIGNATURE, no Express headers).
func checkTunnel(ctx context.Context, public string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(public, "/")+"/webhooks/clerk/admin", nil)
	if err != nil {
		return err
	}
	req.Header.Set("ngrok-skip-browser-warning", "1")
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("the tunnel: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var env struct {
		Code string `json:"code"`
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	_ = json.Unmarshal(b, &env)
	if by := servedBy(res.Header); by != "go" {
		return fmt.Errorf("the webhook tunnel's /webhooks/clerk/admin was served by %s, not Go: point the tunnel at the gateway", by)
	}
	if res.StatusCode != http.StatusUnauthorized || env.Code != "INVALID_WEBHOOK_SIGNATURE" {
		return fmt.Errorf("the webhook tunnel's /webhooks/clerk/admin answered %d %q, want 401 INVALID_WEBHOOK_SIGNATURE (Go's webhook core)", res.StatusCode, env.Code)
	}
	return nil
}
