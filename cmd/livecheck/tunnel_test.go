package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The 8F-2 cutover's first live run: ngrok forwarded to the Express backend
// (:8000) instead of the gateway (:8080), so the real admin webhook reached
// Express after the switch. Both checks below fail on that setup.

func TestForwardsToGateway(t *testing.T) {
	const gw = "http://localhost:8080"
	for addr, want := range map[string]bool{
		"http://localhost:8080": true,
		"localhost:8080":        true,
		"8080":                  true,
		"http://localhost:8000": false, // the 8F-2 incident
		"8000":                  false,
		"http://localhost:3002": false,
	} {
		if got := forwardsToGateway(addr, gw); got != want {
			t.Errorf("forwardsToGateway(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestFindTunnel(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tunnels":[{"public_url":"https://x.ngrok-free.dev","config":{"addr":"http://localhost:8000"}}]}`))
	}))
	defer api.Close()
	public, addr, err := findTunnel(context.Background(), api.URL)
	if err != nil || public != "https://x.ngrok-free.dev" || addr != "http://localhost:8000" {
		t.Fatalf("findTunnel = %q %q %v", public, addr, err)
	}
	if forwardsToGateway(addr, "http://localhost:8080") {
		t.Fatal("a tunnel to :8000 must not pass")
	}
}

// expressLike answers as the Express backend does: helmet's headers, and its
// own refusal of an unsigned admin webhook.
func expressLike() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"error","code":"BAD_REQUEST"}`))
	}))
}

func goLike() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/webhooks/clerk/") || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"error","code":"INVALID_WEBHOOK_SIGNATURE"}`))
	}))
}

func TestCheckTunnel(t *testing.T) {
	ex := expressLike()
	defer ex.Close()
	err := checkTunnel(context.Background(), ex.URL, "/webhooks/clerk/admin")
	if err == nil || !strings.Contains(err.Error(), "served by express") {
		t.Fatalf("a tunnel reaching Express: got %v, want a 'served by express' refusal", err)
	}
	g := goLike()
	defer g.Close()
	if err := verifyTunnel(context.Background(), "", g.URL, "http://localhost:8080", "/webhooks/clerk/merchant", "/webhooks/clerk/admin"); err != nil {
		t.Fatalf("a tunnel reaching Go: %v", err)
	}
}
