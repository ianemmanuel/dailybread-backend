// Package app is the composition root: the only package that knows every
// module. It builds the platform services, mounts each module's routes on the
// audience groups and owns the process lifecycle (Go ADR-0001).
package app

import (
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"

	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Module is a business module as the app sees it. Its root package
// (internal/modules/<name>) provides the value; everything else it has lives
// under internal/modules/<name>/internal.
type Module interface {
	// Name is the module's package name, e.g. "iam".
	Name() string
	// RegisterRoutes mounts the module's handlers on the audience groups.
	// Every route passes auth.Required or auth.Public.
	RegisterRoutes(r httpx.Routes)
}

// Jobs is a module with scheduled work (e.g. expiring timed suspensions).
// App.Run runs RunJobs beside the outbox worker until shutdown begins; each
// job takes its advisory lock (ADR-0004), so two processes never overlap.
type Jobs interface {
	RunJobs(ctx context.Context, log *slog.Logger)
}

// Deps are the platform services modules are built from.
type Deps struct {
	Config config.Config
	Log    *slog.Logger
	DB     *pgxpool.Pool
}

// audiencePrefixes is which paths each audience group owns. The path segment
// is not always the audience: /api/meta/v1 is merchant-only in Express.
var audiencePrefixes = map[auth.Audience][]string{
	auth.Admin:    {"/api/admin/v1"},
	auth.Merchant: {"/api/merchant/v1", "/api/meta/v1"},
	auth.Customer: {"/api/customer/v1"},
	auth.Courier:  {"/api/courier/v1"},
}

// internalPrefix is the internal group's (Go ADR-0003 §6). The gateway never
// routes it: Express calls the Go backend directly.
const internalPrefix = "/internal/v1"

// App is a built, not yet running, server.
type App struct {
	deps   Deps
	health *health.Checker
	router *httpx.Router
	outbox *outbox.Outbox
	jobs   []Jobs
	// clerk refuses a Clerk secret key of another instance than its realm's tokens.
	clerk func(context.Context, *slog.Logger) error
}

// New connects to the database and mounts every enabled module.
func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	start := time.Now()
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	log.Info("✓ Database connected", slog.Int64("durationMs", time.Since(start).Milliseconds()))

	deps := Deps{Config: cfg, Log: log, DB: pool}
	hc := health.New(pool)
	mods := newModules(deps)
	router := buildRouter(hc, mods.authenticators(), mods.enabled())
	if cfg.InternalAPISecret == "" {
		log.Warn("INTERNAL_API_SECRET is not set: every /internal/v1 route answers 401")
	}
	if mw := rateLimiting(cfg.RateLimit, mods.iam.IdentifyCaller, mods.internal); mw != nil {
		router.Use(mw)
		log.Info("✓ Rate limiting on", slog.Duration("window", cfg.RateLimit.Window))
	} else {
		log.Warn("Rate limiting is OFF (RATE_LIMIT_ENABLED=false)")
	}
	log.Info("✓ Routes mounted", slog.Int("routes", len(router.Routes())), slog.Int("modules", len(mods.enabled())))
	var jobs []Jobs
	for _, m := range mods.enabled() {
		if j, ok := m.(Jobs); ok {
			jobs = append(jobs, j)
		}
	}
	return &App{deps: deps, health: hc, router: router, outbox: mods.outbox, jobs: jobs, clerk: mods.iam.CheckClerkInstances}, nil
}

// buildRouter mounts health and every module. It touches no database, so the
// route-policy test can call it.
func buildRouter(hc *health.Checker, authns map[auth.Audience]auth.Authenticator, mods []Module) *httpx.Router {
	rt := httpx.NewRouter()
	routes := httpx.Routes{Root: rt.Root()}
	for _, a := range auth.Audiences {
		authn := authns[a]
		if authn == nil {
			authn = auth.DenyAll{}
		}
		g := rt.Group(a, authn, audiencePrefixes[a]...)
		switch a {
		case auth.Admin:
			routes.Admin = g
		case auth.Merchant:
			routes.Merchant = g
		case auth.Customer:
			routes.Customer = g
		case auth.Courier:
			routes.Courier = g
		}
	}
	var internal auth.Authenticator = auth.DenyAll{}
	if a := authns[auth.Internal]; a != nil {
		internal = a
	}
	routes.Internal = rt.Group(auth.Internal, internal, internalPrefix)
	hc.Register(routes.Root)
	for _, m := range mods {
		m.RegisterRoutes(routes)
	}
	return rt
}

// Routes lists every mounted route.
func (a *App) Routes() []httpx.Route { return a.router.Routes() }

// Run serves until ctx is cancelled (SIGINT/SIGTERM), then drains like the
// Express backend: readiness off first, in-flight requests finish within
// SHUTDOWN_TIMEOUT, then the pool closes.
func (a *App) Run(ctx context.Context) error {
	defer a.deps.DB.Close()
	log := a.deps.Log
	if a.deps.Config.ClerkAPIURL == "" { // set, it is the harness's fake Clerk, which is no instance
		if err := a.clerk(ctx, log); err != nil {
			return err
		}
	}
	addr := fmt.Sprintf(":%d", a.deps.Config.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	srv := httpx.NewServer(addr, a.router.Handler(), log)
	// The outbox worker runs until shutdown begins; a delivery in flight
	// finishes its transaction or rolls back, and stays pending either way.
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); a.outbox.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	for _, j := range a.jobs {
		done := make(chan struct{})
		go func() { defer close(done); j.RunJobs(workerCtx, log) }()
		defer func() { stopWorker(); <-done }()
	}
	a.health.MarkReady()
	log.Info("✓ Server listening", slog.String("addr", addr), slog.String("env", string(a.deps.Config.Env)))

	err = httpx.Serve(ctx, srv, ln, a.deps.Config.ShutdownTimeout, func() {
		log.Info("Shutdown signal received — starting graceful shutdown")
		a.health.MarkNotReady()
	})
	if err != nil {
		return err
	}
	log.Info("Graceful shutdown complete")
	return nil
}
