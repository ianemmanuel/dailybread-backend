package storefront

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

func TestPurge(t *testing.T) {
	secret, status, calls := strings.Repeat("s", 40), http.StatusOK, 0
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/revalidate" || r.Header.Get("x-revalidate-secret") != secret || string(b) != `{"tag":"city-inventory"}` {
			t.Errorf("%s %s %s", r.Method, r.URL.Path, b)
		}
		w.WriteHeader(status)
	}))
	defer app.Close()
	feed := outbox.Delivery{Payload: []byte(`{"tag":"city-inventory"}`)}
	p := &Purger{URL: app.URL, Secret: secret}
	if err := p.Handle(t.Context(), nil, feed); err != nil || calls != 1 {
		t.Fatalf("%v after %d calls", err, calls)
	}
	status = http.StatusServiceUnavailable // the outbox tries again
	if err := p.Handle(t.Context(), nil, feed); err == nil {
		t.Fatal("a refusal was taken for a delivery")
	}
	if err := p.Handle(t.Context(), nil, outbox.Delivery{Payload: []byte(`{}`)}); err == nil || calls != 2 {
		t.Fatalf("a purge of nothing was sent: %v after %d calls", err, calls)
	}
	for _, unset := range []*Purger{{}, {URL: app.URL}, {Secret: secret}} {
		if err := unset.Handle(t.Context(), nil, feed); err != nil || calls != 2 {
			t.Fatalf("not configured: %v after %d calls", err, calls)
		}
	}
}
