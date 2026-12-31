package app

import (
	"context"
	"log/slog"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// ImportCustomerNames runs Customer Management's one-off import of names kept as
// one string, with the modules wired as the server wires them (cmd/customernames).
func ImportCustomerNames(ctx context.Context, cfg config.Config, log *slog.Logger, apply bool) (customer.NamesImported, error) {
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return customer.NamesImported{}, err
	}
	defer pool.Close()
	m := newModules(Deps{Config: cfg, Log: log, DB: pool})
	return m.customer.ImportNames(ctx, m.iam.CustomerNamesFromClerk, apply)
}
