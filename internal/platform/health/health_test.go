package health

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type fakeDB struct{ err error }

func (f *fakeDB) Ping(context.Context) error { return f.err }

func TestProbes(t *testing.T) {
	db := &fakeDB{}
	c := New(db)
	rt := httpx.NewRouter()
	c.Register(rt.Root())
	h := rt.Handler()

	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		b, _ := io.ReadAll(rec.Result().Body)
		return rec.Code, string(b)
	}
	check := func(step, path string, status int, body string) {
		t.Helper()
		if s, b := get(path); s != status || b != body {
			t.Errorf("%s: %s = %d %s, want %d %s", step, path, s, b, status, body)
		}
	}

	const ok, ready, notReady = `{"status":"ok"}`, `{"status":"ready"}`, `{"status":"not ready"}`
	check("starting", "/health", 200, ok)
	check("starting", "/ready", 503, notReady)

	c.MarkReady()
	check("running", "/ready", 200, ready)

	db.err = errors.New("connection refused")
	check("database down", "/ready", 503, notReady)
	check("database down", "/health", 200, ok) // liveness never checks dependencies

	db.err = nil
	c.MarkNotReady()
	check("shutting down", "/ready", 503, notReady)
}
