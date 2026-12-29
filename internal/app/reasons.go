package app

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons"
)

// reasonCountries names countries for the reasons module.
type reasonCountries struct{ g *geography.Module }

func (c reasonCountries) CountryNames(ctx context.Context, db reasons.DB, ids []string) (map[string]string, error) {
	return c.g.CountryNames(ctx, db, ids)
}
