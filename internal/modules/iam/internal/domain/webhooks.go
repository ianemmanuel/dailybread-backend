package domain

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
)

// Provisioner creates a principal on first request (Go ADR-0002 §2.8) for a
// verified token whose Clerk user has none. exists reports whether the realm
// has a principal for the user afterwards.
type Provisioner interface {
	Provision(ctx context.Context, realm auth.Audience, clerkUserID string) (exists bool, err error)
}

// WebhookRealmHealth is one realm's Clerk webhook health (§2.10), for a later
// ERP view. Times are nil when there is nothing to report.
type WebhookRealmHealth struct {
	Realm             string     `json:"realm"`
	Path              string     `json:"path"`
	SecretSet         bool       `json:"secretSet"`
	LastReceived      *time.Time `json:"lastReceived"`
	LastProcessed     *time.Time `json:"lastProcessed"`
	Failures24h       int        `json:"failures24h"`
	OldestUnprocessed *time.Time `json:"oldestUnprocessed"`
	// First-request provisions in the last 24 h: each means a webhook did not
	// arrive. Counted in memory since CountingSince (process start).
	FallbackProvisions24h int       `json:"fallbackProvisions24h"`
	CountingSince         time.Time `json:"countingSince"`
}
