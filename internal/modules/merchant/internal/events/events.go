// Package events is Merchant Management's domain events (architecture §9;
// merchant PLAN 1.4): three topics, each payload naming what changed and the
// action, never a copy of the data. They are enqueued in the write's own
// transaction (store.Tx.Enqueue).
package events

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// The topics.
const (
	TopicMerchantChanged = "merchant.merchant.changed"
	TopicOutletChanged   = "merchant.outlet.changed"
	TopicMemberChanged   = "merchant.member.changed"
	// TopicAvailabilityChanged: when an outlet trades was changed (its hours, its
	// merchant's default hours, an override). A schedule opening or closing, and
	// an override lapsing, are the clock's and send nothing: who needs the answer
	// at an instant asks package trading.
	TopicAvailabilityChanged = "merchant.outlet.availability_changed"
	// TopicProfileFlagged: a profile that moderation sent to review. Go owns the
	// decision; admin fan-out (in-app, email) is still Express's, read from this
	// topic's outbox rows: a MIGRATION BRIDGE (merchant PLAN 1.7).
	TopicProfileFlagged = "merchant.profile.flagged"
	// TopicApplicationNotice: an applicant is to be told what happened to their
	// application. Its handler (internal/notify) sends the email; it is not in
	// Topics, which only acknowledges.
	TopicApplicationNotice = "merchant.application.notice"
	// TopicAppealNotice: admins are to be told about an appeal. Go owns the
	// decision; the in-app notification is still Express's, read from this
	// topic's outbox rows, as TopicProfileFlagged's is (MIGRATION BRIDGE).
	TopicAppealNotice = "merchant.appeal.notice"
)

// Topics lists those no handler of ours consumes, for registration.
var Topics = []string{TopicMemberChanged, TopicProfileFlagged, TopicAppealNotice}

// MerchantChanged is TopicMerchantChanged's payload. Action is one of
// approved, suspended, reinstated, banned, legal_entity_linked, legal_entity_unlinked,
// profile_changed, profile_moderated, published, unpublished.
type MerchantChanged struct {
	MerchantID string `json:"merchantId"`
	CountryID  string `json:"countryId"`
	Action     string `json:"action"`
}

// OutletChanged is TopicOutletChanged's payload. Action is one of created,
// reopened, updated, activated, suspended, reinstated, decommissioned, moderated,
// profile_changed.
type OutletChanged struct {
	OutletID   string `json:"outletId"`
	MerchantID string `json:"merchantId"`
	Action     string `json:"action"`
}

// AvailabilityChanged is TopicAvailabilityChanged's payload. Cause is one of
// hours, merchant_hours, override; Mode and ModeUntil are the setting after it.
type AvailabilityChanged struct {
	OutletID   string     `json:"outletId"`
	MerchantID string     `json:"merchantId"`
	Cause      string     `json:"cause"`
	Mode       string     `json:"mode"`
	ModeUntil  *time.Time `json:"modeUntil"`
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

// The kinds of application a notice is about.
const (
	NoticeMerchant = "merchant"
	NoticeOutlet   = "outlet"
)

// ApplicationNotice is TopicApplicationNotice's payload: ids only, no address
// and no words. Event is one of submitted, revision_requested, approved, rejected.
type ApplicationNotice struct {
	Kind          string `json:"kind"`
	ApplicationID string `json:"applicationId"`
	Event         string `json:"event"`
}

// AppealNotice is TopicAppealNotice's payload. Event is one of escalated (to
// the country's escalation receivers), stale_unclaimed (to its stale-alert
// receivers) and resolved (to RecipientAdminID, who logged it).
type AppealNotice struct {
	AppealID         string `json:"appealId"`
	Event            string `json:"event"`
	CountryID        string `json:"countryId"`
	SubjectName      string `json:"subjectName"`
	Outcome          string `json:"outcome,omitempty"` // UPHELD | OVERTURNED
	RecipientAdminID string `json:"recipientAdminId,omitempty"`
}
