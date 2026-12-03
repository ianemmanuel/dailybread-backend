// Package health serves /health (liveness) and /ready (readiness) with the
// Express backend's bodies.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Pinger is satisfied by *pgxpool.Pool.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Checker answers the probes. It starts NOT ready.
type Checker struct {
	db          Pinger
	pingTimeout time.Duration
	ready       atomic.Bool
}

// New returns a Checker that pings db for readiness.
func New(db Pinger) *Checker { return &Checker{db: db, pingTimeout: time.Second} }

// MarkReady is called once startup has finished.
func (c *Checker) MarkReady() { c.ready.Store(true) }

// MarkNotReady is called first thing on shutdown, so a load balancer stops
// sending traffic before connections drain.
func (c *Checker) MarkNotReady() { c.ready.Store(false) }

// Register mounts GET /health and GET /ready on the root group, both public.
func (c *Checker) Register(root *httpx.Group) {
	// Liveness: the process can answer at all. No dependency checks, so a
	// database blip never gets the container restarted.
	root.Handle("GET /health", auth.Public, func(w http.ResponseWriter, _ *http.Request) error {
		return httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	// Readiness: started, not shutting down, and the database answers.
	root.Handle("GET /ready", auth.Public, func(w http.ResponseWriter, r *http.Request) error {
		if !c.ready.Load() {
			return notReady(w)
		}
		ctx, cancel := context.WithTimeout(r.Context(), c.pingTimeout)
		defer cancel()
		if err := c.db.Ping(ctx); err != nil {
			logger.FromContext(r.Context()).Warn("readiness: database ping failed", slog.Any("err", err))
			return notReady(w)
		}
		return httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
}

func notReady(w http.ResponseWriter) error {
	return httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not ready"})
}
