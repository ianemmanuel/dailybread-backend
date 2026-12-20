// Package events is Merchant Management's domain events (architecture §9;
// merchant PLAN 1.4): three topics, each payload naming what changed and the
// action, never a copy of the data. They are enqueued in the write's own
// transaction (store.Tx.Enqueue).
package events

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// The topics.
const (
	TopicMerchantChanged = "merchant.merchant.changed"
	TopicOutletChanged   = "merchant.outlet.changed"
	TopicMemberChanged   = "merchant.member.changed"
	// TopicProfileFlagged: a profile that moderation sent to review. Go owns the
	// decision; admin fan-out (in-app, email) is still Express's, read from this
	// topic's outbox rows: a MIGRATION BRIDGE (merchant PLAN 1.7).
	TopicProfileFlagged = "merchant.profile.flagged"
)

// Topics lists them, for registration.
var Topics = []string{TopicMerchantChanged, TopicOutletChanged, TopicMemberChanged, TopicProfileFlagged}

// MerchantChanged is TopicMerchantChanged's payload. Action is one of
// suspended, reinstated, banned, legal_entity_linked, legal_entity_unlinked,
// profile_changed, profile_moderated, published, unpublished.
type MerchantChanged struct {
	MerchantID string `json:"merchantId"`
	CountryID  string `json:"countryId"`
	Action     string `json:"action"`
}

// OutletChanged is TopicOutletChanged's payload. Action is one of created,
// updated, activated, suspended, reinstated, decommissioned, moderated,
// availability_changed, hours_changed, profile_changed.
type OutletChanged struct {
	OutletID   string `json:"outletId"`
	MerchantID string `json:"merchantId"`
	Action     string `json:"action"`
}

// MemberChanged is TopicMemberChanged's payload. Action is one of invited,
// invitation_revoked, invitation_resent, joined, reconciled, role_changed,
// scope_changed, removed, left.
type MemberChanged struct {
	MemberID   string `json:"memberId"`
	MerchantID string `json:"merchantId"`
	Action     string `json:"action"`
}

// Acknowledge is every topic's handler until a consumer exists (an
// unhandled topic would be dead-lettered, Go ADR-0003 §9).
func Acknowledge(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info(d.Topic+" acknowledged (no consumer yet)", "outboxId", d.ID, "key", d.Key)
	return nil
}

// Register gives every topic its acknowledging handler.
func Register(o *outbox.Outbox) {
	for _, t := range Topics {
		o.Handle(t, Acknowledge)
	}
}

// ProfileFlagged is TopicProfileFlagged's payload: what the admin fan-out needs.
type ProfileFlagged struct {
	ProfileID    string `json:"profileId"`
	MerchantID   string `json:"merchantId"`
	MerchantName string `json:"merchantName"`
	CountryID    string `json:"countryId"`
	DisplayName  string `json:"displayName"`
	Flags        any    `json:"flags"`   // [{field, reason, match?}]
	Context      string `json:"context"` // created | updated
}
