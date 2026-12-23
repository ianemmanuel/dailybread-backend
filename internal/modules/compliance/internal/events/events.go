// Package events is Compliance's domain events, enqueued in the changing
// write's own transaction (outbox).
package events

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// The topics.
const (
	// TopicOutletClearanceChanged: an outlet's stored clearance changed.
	TopicOutletClearanceChanged = "compliance.outlet_clearance.changed"
	// TopicDocumentChanged: a document was submitted, withdrawn, decided on or
	// expired.
	TopicDocumentChanged = "compliance.document.changed"
	// TopicMerchantNotice: an in-app notice is to be emailed too.
	TopicMerchantNotice = "compliance.merchant_notice"
)

// OutletClearanceChanged is its payload: what changed, never a copy of the data.
type OutletClearanceChanged struct {
	OutletID string `json:"outletId"`
	From     string `json:"from"`
	To       string `json:"to"`
}

// DocumentChanged is its payload.
type DocumentChanged struct {
	Kind       string `json:"kind"` // MERCHANT | OUTLET
	DocumentID string `json:"documentId"`
	Action     string `json:"action"`
}

// MerchantNotice is its payload: the MerchantNotification row.
type MerchantNotice struct {
	NotificationID string `json:"notificationId"`
}

// Register gives the topics without a consumer their acknowledging handler
// (an unhandled topic would be dead-lettered).
func Register(o *outbox.Outbox) {
	for _, t := range []string{TopicOutletClearanceChanged, TopicDocumentChanged} {
		o.Handle(t, func(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
			logger.FromContext(ctx).Info(d.Topic+" acknowledged (no consumer yet)", "outboxId", d.ID, "key", d.Key)
			return nil
		})
	}
}
