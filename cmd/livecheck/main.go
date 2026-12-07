// Command livecheck is the 8F-2 same-day verification (runbook
// docs/plans/8F-2-cutover.md §8.4): every admin identity flow, run once
// through the gateway against the dev database, the real development Clerk
// and the real admin webhook (Clerk → ngrok → gateway → Go).
//
//	livecheck run     -out DIR [-gateway URL]  the flows, then cleanup
//	livecheck cleanup -manifest FILE           finish the cleanup of a run that died
//	livecheck tunnel [-gateway URL]            only the webhook-tunnel check (writes nothing)
//
// Each step checks the HTTP status and error code, that the Go backend served
// it (the Express backend's helmet and rate-limit headers are absent), the
// rows, the step's AuditLog row and the Clerk state. The first failure stops
// the flows; cleanup always runs and verifies by count: 0 rows, 0 Clerk
// users, 0 pending invitations.
//
// Safety, as the other harnesses: only sk_test_ keys and *.clerk.accounts.dev
// issuers (from ../DailyBread/apps/backend/.env); only
// livecheck-<marker>-<case>+clerk_test@example.com users; DATABASE_URL on
// localhost; the manifest is written before anything is created. Nothing
// prints a token, a key or a body (the CLI's output goes to -out).
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

const expressEnv = "../DailyBread/apps/backend/.env"

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: livecheck run|cleanup|tunnel [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "cleanup":
		err = cmdCleanup(os.Args[2:])
	case "tunnel":
		err = cmdTunnel(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Printf("livecheck: %v", err)
		os.Exit(1)
	}
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	out := fs.String("out", filepath.Join(os.TempDir(), "livecheck"), "directory for the manifest and the CLI's output (outside the repository)")
	gw := fs.String("gateway", "http://localhost:8080", "the gateway")
	ngrokAPI := fs.String("ngrok-api", "http://localhost:4040", "ngrok's local API, to find the webhook tunnel")
	tunnel := fs.String("tunnel", "", "the webhook tunnel's public URL (default: read from -ngrok-api)")
	rehearseDB := fs.String("rehearse-db", "", "rehearsal: the REAL dev database, for placeholder rows (rehearse.go); DATABASE_URL is then the clone")
	_ = fs.Parse(args)
	ctx := context.Background()
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	clerk, db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if swept, err := harness.SweepStrays(ctx, db); err != nil {
		return err
	} else if swept != "" {
		log.Printf("swept earlier harness strays: %s", swept)
	}
	marker := newMarker()
	m := &manifest{path: filepath.Join(*out, "manifest-"+marker+".json"), Marker: marker, Started: time.Now().UTC()}
	if err := m.save(); err != nil {
		return err
	}
	log.Printf("marker %s; manifest %s", m.Marker, m.path)

	r := &run{ctx: ctx, db: db, clerk: clerk, gw: *gw, m: m, out: *out, ngrokAPI: *ngrokAPI, tunnel: *tunnel}
	if *rehearseDB != "" {
		if r.rh, err = openRehearsal(ctx, *rehearseDB, os.Getenv("DATABASE_URL")); err != nil {
			return err
		}
		defer r.rh.real.Close()
		log.Printf("REHEARSAL: gateway %s, webhook relayed; the real database gets placeholder rows only", *gw)
	}
	flowErr := r.flows()
	log.Printf("cleanup")
	cleanErr := cleanup(ctx, db, clerk, m, log.Printf)
	if r.rh != nil {
		cleanErr = errors.Join(cleanErr, endRehearsal(ctx, r.rh, m.Marker))
	}
	switch {
	case flowErr != nil && cleanErr != nil:
		return fmt.Errorf("FAILED at %w; and %w", flowErr, cleanErr)
	case flowErr != nil:
		return fmt.Errorf("FAILED at %w (cleanup verified)", flowErr)
	case cleanErr != nil:
		return cleanErr
	}
	log.Printf("PASS: %d steps, cleanup verified", r.passed)
	return nil
}

func cmdCleanup(args []string) error {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	path := fs.String("manifest", "", "the run's manifest")
	_ = fs.Parse(args)
	if *path == "" {
		return errors.New("-manifest is required")
	}
	ctx := context.Background()
	clerk, db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	m, err := loadManifest(*path)
	if err != nil {
		return err
	}
	return cleanup(ctx, db, clerk, m, log.Printf)
}

func connect(ctx context.Context) (*harness.Clerk, *pgxpool.Pool, error) {
	cl, err := harness.LoadClerk(expressEnv)
	if err != nil {
		return nil, nil, err
	}
	raw := os.Getenv("DATABASE_URL")
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return nil, nil, errors.New("DATABASE_URL is not set (run through `task live-check`, which loads .env)")
	}
	if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" {
		return nil, nil, fmt.Errorf("DATABASE_URL points at %q, not the local dev database: refusing to run", h)
	}
	db, err := pgxpool.New(ctx, raw)
	if err != nil {
		return nil, nil, err
	}
	return cl[harness.Admin], db, nil
}

func newMarker() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// manifest: what a run created, saved before each creation.
type manifest struct {
	path    string
	Marker  string    `json:"marker"`
	Started time.Time `json:"started"`
	Clerk   []string  `json:"clerkUsers"`
	Admins  []string  `json:"adminUsers"`
	Cleaned bool      `json:"cleaned"`
}

func (m *manifest) save() error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func (m *manifest) addClerk(id string) error { m.Clerk = append(m.Clerk, id); return m.save() }
func (m *manifest) addAdmin(id string) error { m.Admins = append(m.Admins, id); return m.save() }

func (m *manifest) email(name string) string {
	return "livecheck-" + m.Marker + "-" + name + "+clerk_test@example.com"
}

func loadManifest(path string) (*manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &manifest{path: path}
	return m, json.Unmarshal(b, m)
}
