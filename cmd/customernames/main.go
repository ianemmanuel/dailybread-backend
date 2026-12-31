// Command customernames tells apart the first and last names of customers whose
// name was kept as one string, once: after the customer_foundation migration
// (docs/customer/customer.md). It takes only a pair that Clerk gave for that
// customer and that reads exactly as the name that was kept. It never cuts a name
// up, never replaces one a customer has given, and leaves "fullName" as it is;
// everybody else completes their own. It also records which emails Clerk has
// verified, for accounts from before that was kept.
//
//	go run ./cmd/customernames          # says what it would do
//	go run ./cmd/customernames -apply   # does it
//
// It needs DATABASE_URL and CLERK_CUSTOMER_SECRET_KEY, and prints numbers only.
// Running it again is safe, and is what to do when Clerk could not be asked about
// some. Exit status: 0 done; 1 an error, and what was written before it stays.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ianemmanuel/dailybread-backend/internal/app"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
)

func main() {
	apply := flag.Bool("apply", false, "write the names; without it nothing is written")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	r, err := app.ImportCustomerNames(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)), *apply)
	verb := "would be given two names"
	if *apply {
		verb = "given two names"
	}
	fmt.Printf("customers: %d; %s: %d; had them already: %d; left for the customer to complete: %d; Clerk could not be asked about: %d\n",
		r.Accounts, verb, r.Split, r.Already, r.Incomplete, r.Unasked)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stopped:", err)
		os.Exit(1)
	}
}
