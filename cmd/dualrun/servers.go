package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ---- databases -----------------------------------------------------------------

// snapshot copies the dev database into dualrun_seed_<marker> with pg_dump
// (inside the db container; the dev database stays in use by the running
// backends, so it cannot be a template), then makes copies A and B from the
// seed with CREATE DATABASE … TEMPLATE, which are byte-identical.
func (r *runner) snapshot() error {
	seed, a, b := "dualrun_seed_"+r.marker, "dualrun_a_"+r.marker, "dualrun_b_"+r.marker
	create := func(name, template string) error {
		if !isDualrunDB(name) {
			return fmt.Errorf("refusing to create %q", name)
		}
		if err := r.m.add(func() { r.m.Databases = append(r.m.Databases, name) }); err != nil {
			return err
		}
		sql := fmt.Sprintf(`CREATE DATABASE %q`, name)
		if template != "" {
			sql += fmt.Sprintf(` TEMPLATE %q`, template)
		}
		_, err := r.dev.pool.Exec(r.ctx, sql)
		return err
	}
	if err := create(seed, ""); err != nil {
		return err
	}
	container, err := dbContainer()
	if err != nil {
		return err
	}
	script := fmt.Sprintf(`pg_dump -U "$POSTGRES_USER" -d %s --no-owner --no-privileges | psql -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d %s`,
		shellWord(r.dev.name), shellWord(seed))
	if out, err := exec.CommandContext(r.ctx, "docker", "exec", "-i", container, "sh", "-c", script).CombinedOutput(); err != nil {
		return fmt.Errorf("pg_dump | psql into %s: %w (%d bytes of output, see the db container log)", seed, err, len(out))
	}
	if err := create(a, seed); err != nil {
		return err
	}
	if err := create(b, seed); err != nil {
		return err
	}
	r.urlA, r.urlB = r.dbURL(a), r.dbURL(b)
	if r.poolA, err = pgxpool.New(r.ctx, r.urlA); err != nil {
		return err
	}
	if r.poolB, err = pgxpool.New(r.ctx, r.urlB); err != nil {
		return err
	}
	seedPool, err := pgxpool.New(r.ctx, r.dbURL(seed))
	if err != nil {
		return err
	}
	defer seedPool.Close()
	r.known, err = knownIDs(r.ctx, seedPool)
	return err
}

// dbURL is DATABASE_URL with another database name.
func (r *runner) dbURL(name string) string {
	u := *r.dev.url
	u.Path = "/" + name
	return u.String()
}

// prismaURL is the Express backend's DATABASE_URL form for a database.
func prismaURL(goURL string) string {
	u, _ := url.Parse(goURL)
	q := url.Values{"schema": {"public"}}
	u.RawQuery = q.Encode()
	u.Scheme = "postgresql"
	return u.String()
}

func dbContainer() (string, error) {
	out, err := exec.Command("docker", "compose", "ps", "-q", "db").Output()
	id := strings.TrimSpace(string(out))
	if err != nil || id == "" || strings.ContainsAny(id, " \n") {
		return "", errors.New("cannot find the compose `db` container (run from the Go backend, `task up`)")
	}
	return id, nil
}

func shellWord(s string) string {
	if strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		panic("unsafe database name " + s)
	}
	return s
}

// ---- servers ----------------------------------------------------------------------

type server struct {
	name   string
	cmd    *exec.Cmd
	log    *os.File
	exited chan struct{}
}

func portInUse(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 300*time.Millisecond)
	if err == nil {
		_ = c.Close()
		return true
	}
	return false
}

// dotenvKeys are the keys a .env file sets (the Express process must not
// inherit the Go backend's settings from the harness's own environment).
func dotenvKeys(path string) map[string]bool {
	keys := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return keys
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, _, ok := strings.Cut(strings.TrimSpace(sc.Text()), "="); ok && !strings.HasPrefix(k, "#") {
			keys[strings.TrimSpace(k)] = true
		}
	}
	_ = sc.Err() // a partial list only lets more of the harness's environment through
	return keys
}

// dotenvValues reads a .env file's KEY=value lines (quotes trimmed).
func dotenvValues(path string) map[string]string {
	vals := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return vals
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		vals[strings.TrimSpace(k)] = v
	}
	return vals
}

func environ(drop map[string]bool, set map[string]string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] || set[k] != "" {
			continue
		}
		env = append(env, kv)
	}
	for k, v := range set {
		env = append(env, k+"="+v)
	}
	return env
}

func (r *runner) start(name string, cmd *exec.Cmd, port int) (*server, error) {
	f, err := os.Create(filepath.Join(r.out, name+"-"+r.marker+".log"))
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("start %s: %w", name, err)
	}
	s := &server{name: name, cmd: cmd, log: f, exited: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(s.exited) }()
	r.servers = append(r.servers, s)
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return s, nil
			}
		}
		select {
		case <-s.exited:
			return nil, fmt.Errorf("%s exited before becoming healthy (log: %s)", name, f.Name())
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("%s did not become healthy on :%d (log: %s)", name, port, f.Name())
}

// startServers builds and starts the Go backend on copy B and the Express
// backend on copy A, each pointed at its own fake Clerk.
func (r *runner) startServers() error {
	bin := filepath.Join(r.out, "dualrun-api-"+r.marker)
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.CommandContext(r.ctx, "go", "build", "-o", bin, "./cmd/api").CombinedOutput(); err != nil {
		return fmt.Errorf("go build ./cmd/api: %w\n%s", err, out)
	}
	r.apiBin = bin
	if out, err := exec.CommandContext(r.ctx, "go", "build", "-o", r.superadminBin(), "./cmd/superadmin").CombinedOutput(); err != nil {
		return fmt.Errorf("go build ./cmd/superadmin: %w\n%s", err, out)
	}
	goCmd := exec.CommandContext(context.Background(), bin)
	// The admin lifecycle writes (8F-2c) call Clerk with the admin realm's
	// key and send the invitation's redirect URL: Go takes both from the
	// Express backend's .env, so the two sides' Clerk calls can be equal.
	// The key reaches only the fake Clerk (which forwards reads to the
	// development instance; LoadClerk already refused a non-sk_test_ key).
	//
	// 8F-2d: both sides verify admin webhook deliveries with this run's own
	// signing secret, and Go writes lastSeenAt (IAM_ADMIN_LAST_SEEN; off in
	// every real environment until the cutover) so the run proves it never
	// disturbs a write (rule 4 ignores the column on actors' rows).
	exEnv := dotenvValues(filepath.Join(r.expressDir, ".env"))
	r.hookSecret = newHookSecret()
	goCmd.Env = environ(nil, map[string]string{
		"PORT": strconv.Itoa(goPort), "DATABASE_URL": r.urlB, "CLERK_API_URL": r.fakeB.url, "LOG_LEVEL": "warn",
		"CLERK_ADMIN_SECRET_KEY":          exEnv["CLERK_ADMIN_SECRET_KEY"],
		"CLERK_ADMIN_INVITE_REDIRECT_URL": exEnv["CLERK_ADMIN_INVITE_REDIRECT_URL"],
		"CLERK_ADMIN_WEBHOOK_SECRET":      r.hookSecret,
		"IAM_ADMIN_LAST_SEEN":             "true",
		CountryHarnessVariable:            "placeholder",
	})
	if _, err := r.start("go", goCmd, goPort); err != nil {
		return err
	}

	tsx := filepath.Join(r.expressDir, "node_modules", "tsx", "dist", "cli.mjs")
	if _, err := os.Stat(tsx); err != nil {
		return fmt.Errorf("tsx not installed in %s (corepack pnpm install)", r.expressDir)
	}
	exCmd := exec.CommandContext(context.Background(), "node", tsx, "--env-file=.env", "src/index.ts")
	exCmd.Dir = r.expressDir
	exCmd.Env = environ(dotenvKeys(".env"), map[string]string{
		"PORT": strconv.Itoa(expressPort), "DATABASE_URL": prismaURL(r.urlA), "CLERK_API_URL": r.fakeA.url,
		"NODE_ENV": "development", "CLERK_ADMIN_WEBHOOK_SECRET": r.hookSecret,
		CountryHarnessVariable: "placeholder",
	})
	_, err := r.start("express", exCmd, expressPort)
	return err
}

func (r *runner) stopServers() {
	for _, s := range r.servers {
		if s.cmd.Process != nil {
			if runtime.GOOS == "windows" { // node spawns children; take the tree
				_ = exec.Command("taskkill", "/PID", strconv.Itoa(s.cmd.Process.Pid), "/T", "/F").Run()
			} else {
				_ = s.cmd.Process.Kill()
			}
			<-s.exited
		}
		_ = s.log.Close()
	}
	r.servers = nil
	for _, p := range []*pgxpool.Pool{r.poolA, r.poolB} {
		if p != nil {
			p.Close()
		}
	}
	r.poolA, r.poolB = nil, nil
	for _, f := range []*fakeClerk{r.fakeA, r.fakeB} {
		if f != nil {
			f.close()
		}
	}
}
