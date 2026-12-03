package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// NewServer returns an http.Server with production timeouts. WriteTimeout is
// generous for exports and uploads; ReadHeaderTimeout guards against slowloris.
func NewServer(addr string, h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// Run serves until ctx is cancelled, then shuts down gracefully: beforeDrain
// runs first (readiness flips to 503), then in-flight requests get up to
// timeout to finish. It returns nil after a clean shutdown.
func Run(ctx context.Context, srv *http.Server, timeout time.Duration, beforeDrain func()) error {
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("httpx: listen %s: %w", srv.Addr, err)
	}
	return Serve(ctx, srv, ln, timeout, beforeDrain)
}

// Serve is Run on an existing listener (tests use port 0).
func Serve(ctx context.Context, srv *http.Server, ln net.Listener, timeout time.Duration, beforeDrain func()) error {
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return fmt.Errorf("httpx: serve: %w", err)
	case <-ctx.Done():
	}

	if beforeDrain != nil {
		beforeDrain()
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("httpx: shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("httpx: serve: %w", err)
	}
	return nil
}
