// Package events is Compliance's domain events, enqueued in the changing
// write's own transaction (outbox).
package events

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TopicOutletClearanceChanged is enqueued when an outlet's stored clearance
// changes (or is held).
const TopicOutletClearanceChanged = "compliance.outlet_clearance.changed"

// OutletClearanceChanged is its payload: what changed, never a copy of the data.
type OutletClearanceChanged struct {
	OutletID string `json:"outletId"`
	From     string `json:"from"`
	To       string `json:"to"`
	Action   string `json:"action"` // recomputed | held | reconciled
}

// Register gives the topic its acknowledging handler (no consumer yet; an
// unhandled topic would be dead-lettered).
func Register(o *outbox.Outbox) {
	o.Handle(TopicOutletClearanceChanged, func(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
		logger.FromContext(ctx).Info(d.Topic+" acknowledged (no consumer yet)", "outboxId", d.ID, "key", d.Key)
		return nil
	})
}
