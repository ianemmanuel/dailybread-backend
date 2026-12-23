// Command compliancebackfill brings what existed before Part 3 of Merchant &
// Outlet Management under its rules (docs/merchant/PLAN.md, Part 3), once,
// after the merchant_documents_compliance migration:
//
//   - every application under way gets the requirement set it is judged by;
//   - every document and inspection photo stored before files were sealed gets
//     its SHA-256, recorded as known from now on, not from its upload.
//
// It needs DATABASE_URL and, for the files, the R2_* settings. It prints what it
// did. Running it again changes nothing. Exit status: 0 everything is done; 1
// an error, or files left without a hash: unreadable ones, or all of them when
// storage is not configured. The requirement sets it wrote stay written.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ianemmanuel/dailybread-backend/internal/app"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx))
}

func run(ctx context.Context) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	rep, err := app.BackfillCompliance(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	return report(os.Stdout, os.Stderr, rep, err)
}

// report says what a run did and answers its exit status.
func report(out, errs io.Writer, rep compliance.BackfillReport, err error) int {
	say := func(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	say(out, "requirement sets: %d written, %d applications already had one", rep.Snapshots, rep.SnapshotsKept)
	if rep.FilesSkipped {
		say(out, "files: not looked at, %d wait for a hash", rep.Skipped)
	} else {
		say(out, "files: %d hashed, %d not", rep.Hashed, rep.Unreadable)
	}
	if err != nil {
		say(errs, "stopped: %v", err)
		return 1
	}
	if err := rep.Err(); err != nil {
		say(errs, "incomplete: %v", err)
		return 1
	}
	return 0
}
