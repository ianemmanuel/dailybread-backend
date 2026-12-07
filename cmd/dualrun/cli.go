package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ---- the super-admin CLI (8F-2e) ---------------------------------------------------
//
// A cli step runs the bootstrap command on each side: the Express backend's
// packages/database/src/commands/create-super-admin.ts (tsx) against copy A
// and the Go cmd/superadmin against copy B, each pointed at its side's fake
// Clerk with the same arguments. Each prompt is answered when its text has
// appeared (inquirer closes a prompt whose input arrived early). The step's
// status is the exit code; the console text is not compared (8F plan §5),
// the rows and the Clerk calls are.

// answer replies to the prompt whose text contains waitFor.
type answer struct{ waitFor, reply string }

// superadminBin is built next to the API binary (startServers).
func (r *runner) superadminBin() string {
	bin := filepath.Join(r.out, "dualrun-superadmin-"+r.marker)
	if strings.HasSuffix(r.apiBin, ".exe") {
		bin += ".exe"
	}
	return bin
}

func (r *runner) cliCommand(s *side, args []string) (*exec.Cmd, error) {
	exEnv := dotenvValues(filepath.Join(r.expressDir, ".env"))
	set := map[string]string{
		"CLERK_ADMIN_SECRET_KEY":          exEnv["CLERK_ADMIN_SECRET_KEY"],
		"CLERK_ADMIN_INVITE_REDIRECT_URL": exEnv["CLERK_ADMIN_INVITE_REDIRECT_URL"],
		"CLERK_API_URL":                   s.fake.url,
	}
	if s == r.sideB {
		set["DATABASE_URL"] = r.urlB
		cmd := exec.CommandContext(r.ctx, r.superadminBin(), args...)
		cmd.Env = environ(nil, set)
		return cmd, nil
	}
	dbPkg := filepath.Join(r.expressDir, "..", "..", "packages", "database")
	tsx := filepath.Join(dbPkg, "node_modules", "tsx", "dist", "cli.mjs")
	if _, err := os.Stat(tsx); err != nil {
		return nil, fmt.Errorf("tsx not installed in %s", dbPkg)
	}
	set["DATABASE_URL"] = prismaURL(r.urlA)
	cmd := exec.CommandContext(r.ctx, "node", append([]string{tsx, strings.TrimPrefix(expressSuperadminCLI, "../../packages/database/")}, args...)...)
	cmd.Dir = dbPkg
	cmd.Env = environ(dotenvKeys(".env"), set)
	return cmd, nil
}

// lockedBuffer collects a process's output while the harness reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// runCLI runs one side's command, answering its prompts, and returns its
// exit code. The output goes to cli-<side>-<marker>.log in -out, never to
// the console.
func (r *runner) runCLI(s *side, st step) (int, error) {
	args := make([]string, len(st.cli))
	for i, a := range st.cli {
		v, err := r.resolve(s, a)
		if err != nil {
			return 0, err
		}
		args[i] = v
	}
	cmd, err := r.cliCommand(s, args)
	if err != nil {
		return 0, err
	}
	logf, err := os.OpenFile(filepath.Join(r.out, "cli-"+s.name+"-"+r.marker+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = logf.Close() }()
	_, _ = fmt.Fprintf(logf, "\n=== %s\n", st.name)
	out := &lockedBuffer{}
	cmd.Stdout = io.MultiWriter(out, logf)
	cmd.Stderr = cmd.Stdout
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	seen := 0
	for _, a := range st.answers {
		deadline := time.Now().Add(90 * time.Second)
		for {
			text := out.String()
			if i := strings.Index(text[seen:], a.waitFor); i >= 0 {
				seen += i + len(a.waitFor)
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				_ = waitExit(done)
				return 0, fmt.Errorf("%s: no prompt %q within 90 s (see %s)", s.name, a.waitFor, logf.Name())
			}
			select {
			case err := <-done: // exited without asking: the step's outcome
				_ = stdin.Close()
				return exitCode(err)
			case <-time.After(100 * time.Millisecond):
			}
		}
		time.Sleep(300 * time.Millisecond) // the prompt is drawn before it reads
		if _, err := io.WriteString(stdin, a.reply+"\n"); err != nil {
			return 0, err
		}
	}
	select {
	case err := <-done:
		_ = stdin.Close()
		return exitCode(err)
	case <-time.After(2 * time.Second):
	}
	_ = stdin.Close()
	select {
	case err := <-done:
		return exitCode(err)
	case <-time.After(120 * time.Second):
		_ = cmd.Process.Kill()
		_ = waitExit(done)
		return 0, fmt.Errorf("%s: the command did not exit within 120 s", s.name)
	}
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if errors.Is(err, context.Canceled) {
		return 0, err
	}
	return 0, err
}

// sendCLI is send for a cli step: the command instead of a request.
func (r *runner) sendCLI(s *side, st step) (*result, error) {
	_ = s.fake.take()
	from := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Millisecond)
	code, err := r.runCLI(s, st)
	if err != nil {
		return nil, err
	}
	if err := r.quiesce(s); err != nil {
		return nil, err
	}
	s.windows = append(s.windows, window{from: from, to: time.Now().UTC().Add(time.Millisecond)})
	res, err := r.capture(s, nil, s.fake.take())
	if err != nil {
		return nil, err
	}
	res.status = code
	return res, nil
}

// waitExit waits for a killed command's Wait (its error is the kill's).
func waitExit(done <-chan error) error { return <-done }
