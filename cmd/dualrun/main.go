// Command dualrun is the write-parity harness for slice 8F-2 (8F plan §3.2).
// The same scripted actions are executed by the Express backend against
// database copy A and by the Go backend against copy B, both cloned from one
// snapshot of the dev database; every step must give equal response bytes,
// equal resulting rows in every table it may touch, and equal Clerk calls,
// after the normalisation rules in normalise.go (and nothing else).
//
//	dualrun run     -out DIR [-only NAME]  fixtures, snapshot, both servers,
//	                                       every scenario, then cleanup
//	dualrun cleanup -manifest FILE         finish the cleanup of a run that died
//	dualrun sweep                          remove late-webhook side effects of
//	                                       earlier harness runs (also run first
//	                                       by run and cleanup)
//
// Run it with `task dual-run` (loads .env). It starts its own servers — Go on
// :8011 and Express on :8012 — and never touches :8000 or :8001. Both use the
// harness's recording fake Clerk (fakeclerk.go) for Clerk's Backend API.
//
// Safety, enforced in code (as sessiondiff): only sk_test_ keys and
// *.clerk.accounts.dev issuers; only +clerk_test users carrying the run's
// marker; DATABASE_URL on localhost; the dev database is only read
// (pg_dump) and receives only the manifested fixture rows; the only databases
// created or dropped are dualrun_{seed,a,b}_<marker>, and only by the run
// that created them. Everything is in the manifest before it is used, and
// cleanup runs even when a step fails, then verifies by count: 0 fixture
// rows, 0 Clerk users, 0 dualrun_ databases. No token, key or body is
// printed: a DIFF names a table, row and column or a JSON path, and both
// bodies go to -out (keep it outside the repository).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

const (
	goPort      = 8011
	expressPort = 8012
)

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: dualrun run|cleanup [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "cleanup":
		err = cmdCleanup(os.Args[2:])
	case "sweep":
		err = cmdSweep()
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Printf("dualrun: %v", err)
		os.Exit(1)
	}
}

// devDB is the dev database: its pool, URL and name.
type devDB struct {
	pool *pgxpool.Pool
	url  *url.URL
	name string
}

func openDev(ctx context.Context) (*devDB, error) {
	raw := os.Getenv("DATABASE_URL")
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return nil, errors.New("DATABASE_URL is not set (run through `task dual-run`, which loads .env)")
	}
	if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
		return nil, fmt.Errorf("DATABASE_URL points at %q, not the local dev database: refusing to run", h)
	}
	name := filepath.Base(u.Path)
	if name == "" || name == "/" || isDualrunDB(name) {
		return nil, fmt.Errorf("DATABASE_URL names no database, or a dualrun copy: refusing to run")
	}
	pool, err := pgxpool.New(ctx, raw)
	if err != nil {
		return nil, err
	}
	return &devDB{pool: pool, url: u, name: name}, nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	out := fs.String("out", "", "directory for the manifest, server logs and DIFF bodies (outside the repository)")
	expressDir := fs.String("express-dir", "../DailyBread/apps/backend", "the Express backend (its .env holds the development Clerk keys)")
	only := fs.String("only", "", "run only the scenario with this name")
	_ = fs.Parse(args)
	if *out == "" {
		return errors.New("-out is required")
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	dir, err := filepath.Abs(*expressDir)
	if err != nil {
		return err
	}
	*expressDir = dir
	clerk, err := harness.LoadClerk(filepath.Join(*expressDir, ".env"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dev, err := openDev(ctx)
	if err != nil {
		return err
	}
	defer dev.pool.Close()
	if swept, err := harness.SweepStrays(ctx, dev.pool); err != nil {
		return err
	} else if swept != "" {
		log.Printf("swept late-webhook side effects of earlier harness runs: %s", swept)
	}
	for _, p := range []int{goPort, expressPort} {
		if portInUse(p) {
			return fmt.Errorf("port %d is in use: the harness starts its own servers there", p)
		}
	}

	marker := "dr" + strconv.FormatInt(time.Now().Unix(), 36)
	m := &manifest{path: filepath.Join(*out, "manifest-"+marker+".json"), Marker: marker, Started: time.Now().UTC()}
	if err := m.save(); err != nil {
		return err
	}
	log.Printf("manifest: %s", m.path)
	r := &runner{ctx: ctx, dev: dev, clerk: clerk[harness.Admin], m: m, marker: marker, out: *out,
		expressDir: *expressDir}

	ok, runErr := r.run(*only)
	if runErr != nil {
		log.Printf("run stopped: %v", runErr)
	}
	r.stopServers()
	cleanErr := cleanup(context.Background(), dev, clerk[harness.Admin], m, log.Printf)
	switch {
	case cleanErr != nil:
		return cleanErr
	case runErr != nil:
		return runErr
	case !ok:
		return errors.New("not every step is equal")
	}
	if r.webhookDown {
		log.Printf("admin webhook: NOT delivering — late deliveries will leave strays for the next run's sweep")
	} else {
		log.Printf("admin webhook: verified (it activated every actor while its row existed; no late delivery is possible)")
	}
	log.Printf("every step equal (%d steps)", r.steps)
	return nil
}

func cmdCleanup(args []string) error {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	path := fs.String("manifest", "", "the manifest of the run to clean up")
	expressDir := fs.String("express-dir", "../DailyBread/apps/backend", "the Express backend (its .env holds the development Clerk keys)")
	_ = fs.Parse(args)
	m, err := loadManifest(*path)
	if err != nil {
		return err
	}
	clerk, err := harness.LoadClerk(filepath.Join(*expressDir, ".env"))
	if err != nil {
		return err
	}
	dev, err := openDev(context.Background())
	if err != nil {
		return err
	}
	defer dev.pool.Close()
	if swept, err := harness.SweepStrays(context.Background(), dev.pool); err != nil {
		return err
	} else if swept != "" {
		log.Printf("swept late-webhook side effects of earlier harness runs: %s", swept)
	}
	return cleanup(context.Background(), dev, clerk[harness.Admin], m, log.Printf)
}

func cmdSweep() error {
	dev, err := openDev(context.Background())
	if err != nil {
		return err
	}
	defer dev.pool.Close()
	swept, err := harness.SweepStrays(context.Background(), dev.pool)
	if err != nil {
		return err
	}
	if swept == "" {
		swept = "nothing"
	}
	log.Printf("swept (older than %s): %s", harness.StrayAge, swept)
	return nil
}
