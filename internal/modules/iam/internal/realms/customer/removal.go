package customer

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TopicClerkDelete deletes the Clerk user of a customer whose account was closed here.
// The account is closed first, and nothing waits for Clerk: every request is refused
// from the closure on, whether or not their sign-in still exists.
const TopicClerkDelete = "iam.customer.clerk_delete"

// removal is the message. The account is closed for good, so nothing that happened
// since can make it wrong to deliver.
type removal struct {
	AccountID   string `json:"consumerAccountId"`
	ClerkUserID string `json:"clerkUserId"`
}

// RegisterRemoval registers the topic's handler. It is never given up on: the customer
// was told that their sign-in goes too.
func RegisterRemoval(o *outbox.Outbox, clerk *clerkapi.Client) {
	o.KeepRetrying(TopicClerkDelete)
	o.Handle(TopicClerkDelete, func(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
		var m removal
		if err := json.Unmarshal(d.Payload, &m); err != nil {
			return outbox.Permanent(err)
		}
		if m.ClerkUserID == "" {
			return outbox.Permanent(errors.New("no Clerk user to delete"))
		}
		return clerk.EnsureDeleted(ctx, m.ClerkUserID)
	})
}

// EnqueueRemoval records it in the closure's own transaction.
func EnqueueRemoval(ctx context.Context, db store.DB, accountID, extID string) (string, error) {
	return outbox.Enqueue(ctx, db, outbox.Message{Topic: TopicClerkDelete, Key: accountID, Payload: removal{accountID, extID}})
}
