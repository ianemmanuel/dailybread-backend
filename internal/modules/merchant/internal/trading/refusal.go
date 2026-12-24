package trading

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

var unavailable = map[string]*httpx.Error{
	"geography":  httpx.NewError(http.StatusServiceUnavailable, "GEOGRAPHY_UNAVAILABLE", "Outlet locations can't be checked right now. Please try again in a moment."),
	"compliance": httpx.NewError(http.StatusServiceUnavailable, "CLEARANCE_UNAVAILABLE", "Document clearance can't be checked right now. Please try again in a moment."),
	"finance":    httpx.NewError(http.StatusServiceUnavailable, "FINANCE_UNAVAILABLE", "Payout details can't be checked right now. Please try again in a moment."),
	"catalogue":  httpx.NewError(http.StatusServiceUnavailable, "CATALOGUE_UNAVAILABLE", "Listings can't be checked right now. Please try again in a moment."),
}

// Refusal turns "another module cannot answer" into its 503, logged; any other
// error stays as it is.
func Refusal(ctx context.Context, err error) error {
	var u *Unavailable
	if !errors.As(err, &u) {
		return err
	}
	logger.FromContext(ctx).Warn("outlet trading: a fact is unavailable", slog.String("of", u.Of), slog.Any("err", u.Err))
	return unavailable[u.Of]
}
