// Command superadmin creates a super admin (or re-invites one that never
// activated): the Go port of packages/database/src/commands/create-super-admin.ts
// (8F plan §1.5, §5). Run once at deployment; never an API endpoint.
//
//	superadmin -email admin@example.com -name "First [Middle…] Last"
//	superadmin -email admin@example.com -first First [-middle M] -last Last
//
// The `--` spellings work too. A missing value is asked for on stdin;
// confirmations read y/n lines, from a terminal or a pipe. It needs
// DATABASE_URL and CLERK_ADMIN_SECRET_KEY; CLERK_ADMIN_INVITE_REDIRECT_URL
// defaults to http://localhost:3002/sign-up; CLERK_API_URL (harness only)
// points the Clerk calls elsewhere. `task superadmin -- -email …` loads .env.
//
// Declared fixes against the script (§9): the email is trimmed and
// lower-cased (#25); the invitation expires in 30 days and revokes the
// address's other pending invitations (#26); only a pending or invited
// account is re-invited, a suspended or deactivated one is refused (#27).
//
// Exit status: 0 created, re-invited or aborted at a prompt; 1 refused or failed.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

type flags struct {
	email, name, first, middle, last *string
}

func main() {
	fs := flag.NewFlagSet("superadmin", flag.ExitOnError)
	f := flags{
		email:  fs.String("email", "", "the super admin's email"),
		name:   fs.String("name", "", `"First [Middle…] Last" (wins over -first/-middle/-last)`),
		first:  fs.String("first", "", "first name"),
		middle: fs.String("middle", "", "middle name"),
		last:   fs.String("last", "", "last name"),
	}
	_ = fs.Parse(os.Args[1:])
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	in := &prompter{r: bufio.NewReader(os.Stdin), w: os.Stdout}
	os.Exit(run(context.Background(), f, set, in))
}

func run(ctx context.Context, f flags, set map[string]bool, in *prompter) int {
	var missing []string
	for _, k := range []string{"DATABASE_URL", "CLERK_ADMIN_SECRET_KEY"} {
		if os.Getenv(k) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintln(os.Stderr, "\n❌ Missing required environment variables:")
		for _, k := range missing {
			fmt.Fprintln(os.Stderr, "   -", k)
		}
		return 1
	}
	inviteURL := os.Getenv("CLERK_ADMIN_INVITE_REDIRECT_URL")
	if inviteURL == "" {
		inviteURL = "http://localhost:3002/sign-up"
	}
	fmt.Println("✓ DATABASE_URL:", masked(os.Getenv("DATABASE_URL")))
	fmt.Println("✓ CLERK_ADMIN_SECRET_KEY: loaded")
	fmt.Println("✓ Invite redirect URL:", inviteURL)
	fmt.Println()

	// Email: the flag (checked) or a prompt; then the app's normalisation (#25).
	raw := *f.email
	if set["email"] && !emailRe.MatchString(raw) {
		fmt.Fprintf(os.Stderr, "\n❌ Invalid email: %s\n\n", raw)
		return 1
	}
	if !set["email"] {
		for {
			raw = in.ask("Email")
			if emailRe.MatchString(strings.TrimSpace(raw)) {
				break
			}
			fmt.Println("Enter a valid email address")
		}
	}
	email := iam.NormalizeAdminEmail(raw)
	if email != raw {
		fmt.Printf("✓ Email normalised: %s\n", email)
	}

	pool, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "❌ database:", err)
		return 1
	}
	defer pool.Close()
	sa := iam.NewSuperAdmins(pool, os.Getenv("CLERK_API_URL"), os.Getenv("CLERK_ADMIN_SECRET_KEY"), inviteURL,
		&http.Client{Timeout: 30 * time.Second})

	poolSize, err := sa.PoolSize(ctx)
	switch {
	case errors.Is(err, iam.ErrNoSuperAdminRole):
		fmt.Fprintln(os.Stderr, "❌ super_admin role not found. Sync the permission catalog first:\n\n   task admincatalog -- sync -apply")
		return 1
	case errors.Is(err, iam.ErrSuperAdminPoolEmpty):
		fmt.Fprintln(os.Stderr, "❌ super_admin role exists but has no permissions attached. Sync the permission catalog:\n\n   task admincatalog -- sync -apply")
		return 1
	case err != nil:
		fmt.Fprintln(os.Stderr, "❌", err)
		return 1
	}

	existing, err := sa.Existing(ctx, email)
	if err != nil {
		fmt.Fprintln(os.Stderr, "❌", err)
		return 1
	}
	if existing != nil {
		return resend(ctx, sa, existing, inviteURL, in)
	}

	first, middle, last, ok := resolveName(f, set, in)
	if !ok {
		return 1
	}
	display := strings.Join(nonEmpty(first, deref(middle), last), " ")
	fmt.Println(strings.Repeat("─", 58))
	fmt.Println("  Super Admin")
	fmt.Println()
	fmt.Printf("  Email        : %s\n  First Name   : %s\n  Middle Name  : %s\n  Last Name    : %s\n", email, first, orDash(middle), last)
	fmt.Println("  Role         : Super Admin")
	fmt.Println("  Scope        : GLOBAL")
	fmt.Println(strings.Repeat("─", 58))
	fmt.Println()
	if !in.confirm("Continue?", true) {
		fmt.Println("\nAborted — nothing was created.")
		return 0
	}

	fmt.Printf("\n🔐 Creating super admin: %s <%s>\n\n", display, email)
	id, granted, invitationID, err := sa.Create(ctx, email, first, middle, last)
	var cf *iam.SuperAdminClerkFailure
	if errors.As(err, &cf) {
		fmt.Fprintf(os.Stderr, "\n❌ Clerk invitation failed: %s\n   The admin user record has been rolled back.\n\n", cf.Reason)
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "❌ Script failed:", err)
		return 1
	}
	fmt.Printf("  ✓ AdminUser row created  (id: %s)\n  ✓ %d permissions granted (pool: %d)\n  ✓ GLOBAL scope assigned\n  ✓ bootstrap audit entry written\n", id, granted, poolSize)
	fmt.Printf("  ✓ Invitation sent  (Clerk id: %s, expires in 30 days)\n  ✓ Status: pending → invited\n\n", invitationID)
	fmt.Println("  Next steps:")
	fmt.Println("  1. Accept the invitation from your email")
	fmt.Println("  2. Sign up at:", inviteURL)
	fmt.Println("  3. The webhook will activate your account automatically")
	return 0
}

// resend is the existing-account branch.
func resend(ctx context.Context, sa *iam.SuperAdmins, c *iam.SuperAdminCandidate, inviteURL string, in *prompter) int {
	if c.Status == "active" {
		fmt.Fprintf(os.Stderr, "❌ An active admin user already exists for %s\n   id: %s\n\n", c.Email, c.ID)
		return 1
	}
	if !iam.SuperAdminResendAllowed(c.Status) { // #27
		fmt.Fprintf(os.Stderr, "❌ The admin user for %s is %s; this command re-invites only accounts that never activated.\n   id: %s\n", c.Email, c.Status, c.ID)
		if c.Status == "suspended" {
			fmt.Fprintln(os.Stderr, "   Reinstate it in the ERP (Identity → the account → Reinstate).")
		} else {
			fmt.Fprintln(os.Stderr, "   Reactivate it in the ERP (Identity → the account → Reactivate), then send the invitation there.")
		}
		return 1
	}
	role := "—"
	if c.RoleName != nil {
		role = *c.RoleName
	}
	fmt.Printf("⚠  An admin user already exists for %s but hasn't activated yet.\n   id: %s, status: %s, role: %s\n\n", c.Email, c.ID, c.Status, role)
	if !in.confirm("Resend the Clerk invitation to this existing account instead of creating a new one?", true) {
		fmt.Println("\nAborted — nothing changed.")
		return 0
	}
	fmt.Printf("\n🔁 Resending invitation to: %s <%s>\n\n", c.DisplayName(), c.Email)
	invitationID, err := sa.Resend(ctx, c)
	var cf *iam.SuperAdminClerkFailure
	if errors.As(err, &cf) {
		fmt.Fprintf(os.Stderr, "\n❌ Clerk invitation failed: %s\n\n", cf.Reason)
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "❌ Script failed:", err)
		return 1
	}
	fmt.Printf("   ✓ Invitation sent  (Clerk id: %s, expires in 30 days)\n   ✓ Status: %s → invited\n\n", invitationID, c.Email)
	fmt.Println("  Next steps:")
	fmt.Println("  1. Accept the invitation from your email")
	fmt.Println("  2. Sign up at:", inviteURL)
	fmt.Println("  3. The webhook will activate the account automatically")
	return 0
}

// resolveName is the script's: -name split into first / middle… / last
// (wins), else -first/-middle/-last, each prompted when missing.
func resolveName(f flags, set map[string]bool, in *prompter) (first string, middle *string, last string, ok bool) {
	if set["name"] {
		parts := strings.Fields(*f.name)
		if len(parts) < 2 {
			fmt.Fprintf(os.Stderr, "\n❌ --name must include at least a first and last name: %q\n\n", *f.name)
			return "", nil, "", false
		}
		if len(parts) > 2 {
			m := strings.Join(parts[1:len(parts)-1], " ")
			middle = &m
		}
		return parts[0], middle, parts[len(parts)-1], true
	}
	first = *f.first
	if !set["first"] {
		first = in.askRequired("First name", "First name is required")
	}
	m := *f.middle
	if !set["middle"] {
		m = in.ask("Middle name (optional)")
	}
	if t := strings.TrimSpace(m); t != "" {
		middle = &t
	}
	last = *f.last
	if !set["last"] {
		last = in.askRequired("Last name", "Last name is required")
	}
	return first, middle, last, true
}

// prompter reads answers line by line from a terminal or a pipe.
type prompter struct {
	r *bufio.Reader
	w io.Writer
}

func (p *prompter) ask(q string) string {
	_, _ = fmt.Fprintf(p.w, "? %s ", q)
	line, err := p.r.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(os.Stderr, "\nno input: aborted")
		os.Exit(1)
	}
	return strings.TrimRight(line, "\r\n")
}

func (p *prompter) askRequired(q, msg string) string {
	for {
		if v := p.ask(q); strings.TrimSpace(v) != "" {
			return v
		}
		_, _ = fmt.Fprintln(p.w, msg)
	}
}

// confirm is inquirer's confirm: y/yes or n/no, empty takes the default.
func (p *prompter) confirm(q string, def bool) bool {
	hint := "(y/N)"
	if def {
		hint = "(Y/n)"
	}
	for {
		switch strings.ToLower(strings.TrimSpace(p.ask(q + " " + hint))) {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
}

func masked(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable)"
	}
	return u.Redacted()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func orDash(s *string) string {
	if s == nil {
		return "—"
	}
	return *s
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}
