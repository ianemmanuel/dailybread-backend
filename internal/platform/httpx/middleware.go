package httpx

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// CorrelationHeader is the Express backend's request-id header.
const CorrelationHeader = "X-Correlation-Id"

// correlate trusts an inbound x-correlation-id (as Express does, e.g. from a
// load balancer), generates a UUID otherwise, always echoes it, and puts a
// logger carrying correlationId into the request context.
func correlate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(CorrelationHeader)
		if id == "" || len(id) > 128 {
			id = newUUID()
		}
		w.Header().Set(CorrelationHeader, id)
		log := slog.Default().With(slog.String("correlationId", id))
		next.ServeHTTP(w, r.WithContext(logger.WithContext(r.Context(), log)))
	})
}

// accessLog logs each request once it completes, at Express's levels:
// 5xx error, 4xx warn, 3xx debug, otherwise info. Headers are never logged
// (they carry tokens).
func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		level := slog.LevelInfo
		switch {
		case rec.status >= 500:
			level = slog.LevelError
		case rec.status >= 400:
			level = slog.LevelWarn
		case rec.status >= 300:
			level = slog.LevelDebug
		}
		logger.FromContext(r.Context()).Log(r.Context(), level,
			fmt.Sprintf("→ %s %s %d", r.Method, r.URL.Path, rec.status),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("statusCode", rec.status),
			slog.Int64("durationMs", time.Since(start).Milliseconds()),
		)
	})
}

// recoverPanics turns a handler panic into 500 INTERNAL_SERVER_ERROR and logs
// the stack. http.ErrAbortHandler is re-raised, as net/http expects.
func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(p)
			}
			logger.FromContext(r.Context()).Error("panic",
				slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
			if rec, ok := w.(*statusRecorder); ok && rec.wrote {
				return // too late for a body; the access log records the status already sent
			}
			WriteError(w, r, errInternal)
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// newUUID returns a random (version 4) UUID.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
