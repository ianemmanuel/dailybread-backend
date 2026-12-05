// Command admincatalog makes the database's admin permission catalog
// (AdminPermission, AdminRole, AdminRolePermission, the super admins' grants
// and the system user) equal the Go catalog (8F plan §4, ADR-0002 §3.4).
//
//	admincatalog sync                       dry run: print what would change
//	admincatalog sync -apply                apply (refused if it removes anything)
//	admincatalog sync -apply -confirm-removals
//
// It needs DATABASE_URL (load .env first; `task admincatalog -- sync`).
// The sync runs in one transaction under the job lock
// pg_advisory_xact_lock(hashtext('job:admin-catalog-sync')). Exit status:
// 0 done (or dry run), 1 error or refused, 2 usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "sync" {
		fmt.Fprintln(os.Stderr, "usage: admincatalog sync [-apply [-confirm-removals]]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	apply := fs.Bool("apply", false, "commit the changes (default: dry run)")
	confirm := fs.Bool("confirm-removals", false, "allow an apply that deactivates keys or deletes pool rows")
	_ = fs.Parse(os.Args[2:])
	os.Exit(run(context.Background(), *apply, *confirm))
}

func run(ctx context.Context, apply, confirm bool) int {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is not set (load .env)")
		return 1
	}
	fmt.Println("database:", masked(dbURL))
	pool, err := database.Open(ctx, dbURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "database:", err)
		return 1
	}
	defer pool.Close()

	rep, err := iam.SyncAdminCatalog(ctx, pool, iam.CatalogOptions{Apply: apply, ConfirmRemovals: confirm})
	switch {
	case !apply:
		fmt.Println("DRY RUN (nothing written; -apply commits):")
	case rep.Applied:
		fmt.Println("APPLIED:")
	default:
		fmt.Println("NOT APPLIED:")
	}
	fmt.Print(rep.String())
	if errors.Is(err, iam.ErrCatalogRemovalsNeedConfirm) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync failed (rolled back):", err)
		return 1
	}
	return 0
}

// masked is the URL with its password hidden.
func masked(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable)"
	}
	return u.Redacted()
}
