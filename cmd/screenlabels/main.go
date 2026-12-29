// Command screenlabels screens the names of the menus and sections that were
// written before names were screened (docs/menu/PLAN.md, Part 3), once: after the
// customer_menus migration, and before the gateway sends customers to the Go
// backend. A name that is held is shown to customers under a neutral heading until
// somebody reviews it in the ERP; what is on the menu is not touched.
//
// It needs DATABASE_URL. Running it again changes nothing. Exit status: 0 done; 1
// an error, and what was screened before it stays screened.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ianemmanuel/dailybread-backend/internal/app"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	screened, held, err := app.ScreenLabels(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	fmt.Printf("names screened: %d, held for review: %d\n", screened, held)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stopped:", err)
		os.Exit(1)
	}
}
